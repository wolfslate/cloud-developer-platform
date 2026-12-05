package report

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)

// synth makes valid attempts at 2/s from `from` for d, with latency 40 ms;
// fail decides, per attempt start, whether it fails (http_error).
func synth(from time.Time, d time.Duration, fail func(time.Time, int64) bool) []Attempt {
	var out []Attempt
	seq := int64(0)
	for t := from; t.Before(from.Add(d)); t = t.Add(500 * time.Millisecond) {
		seq++
		a := Attempt{Seq: seq, Op: "create", Start: t, End: t.Add(40 * time.Millisecond), Status: 201, Outcome: "ok", Latency: 40 * time.Millisecond}
		if fail(t, seq) {
			a.Status, a.Outcome = 500, "http_error"
		}
		out = append(out, a)
	}
	return out
}

type scenario struct {
	fault, alert, rollback time.Time
	attempts               []Attempt
	polls                  []AlertPoll
}

// standard: warm-up 6 min from t0, fault at t0+6m (every 4th attempt fails
// from fault+0.25s), alert firing at fault+3m30s, rollback switch 10 s
// after, clean afterwards, load until rollback+10m.
func standard() scenario {
	fault := t0.Add(6 * time.Minute)
	alert := fault.Add(210 * time.Second)
	rollback := alert.Add(10 * time.Second)
	attempts := synth(t0, 26*time.Minute, func(t time.Time, seq int64) bool {
		return !t.Before(fault.Add(250*time.Millisecond)) && t.Before(rollback) && seq%4 == 0
	})
	var polls []AlertPoll
	for t := t0; t.Before(rollback); t = t.Add(5 * time.Second) {
		p := AlertPoll{TS: t, State: "inactive"}
		if !t.Before(alert) {
			p.Firing, p.State, p.ActiveAt = true, "firing", fault.Add(150*time.Second)
		}
		polls = append(polls, p)
	}
	return scenario{fault, alert, rollback, attempts, polls}
}

func (s scenario) input() IncidentInput {
	before := map[string]float64{"ok": 100, "http_error": 3}
	after := map[string]float64{}
	for k, v := range before {
		after[k] = v
	}
	for _, a := range s.attempts {
		after[a.Outcome]++
	}
	return IncidentInput{Config: DefaultIncidentConfig(), RunID: "incident-test", Attempts: s.attempts, BadRelease: "records/r2", RollbackRel: "records/r3",
		FaultTS: s.fault, RollbackTS: s.rollback, RollbackCommandTS: s.rollback.Add(-3 * time.Second), Polls: s.polls,
		PromStartBefore: 1000, PromStartAfter: 1000, PromCountsBefore: before, PromCountsAfter: after,
		RunStart: t0, RunEnd: t0.Add(26 * time.Minute), Meta: map[string]string{"commit": "abc"}}
}

func TestIncidentTimelineFromRawData(t *testing.T) {
	s := standard()
	r := BuildIncident(s.input())
	if r.Outcome != "PASS" || len(r.Flags) != 0 {
		t.Fatalf("outcome %s flags %v", r.Outcome, r.Flags)
	}
	// The first failing attempt: the first start at or after fault+250ms
	// whose sequence number is a multiple of 4.
	var wantFirst time.Time
	for _, a := range s.attempts {
		if !a.Start.Before(s.fault.Add(250*time.Millisecond)) && a.Seq%4 == 0 {
			wantFirst = a.Start
			break
		}
	}
	for name, want := range map[string]time.Time{
		"fault": s.fault, "firstFailure": wantFirst, "alert": s.alert, "alertActiveAt": s.fault.Add(150 * time.Second),
		"recoveryAction": s.rollback, "recovered": s.rollback.Add(5 * time.Minute),
	} {
		if got := r.Times[name]; !got.Equal(want) {
			t.Errorf("%s = %s, want %s", name, Stamp(got), Stamp(want))
		}
	}
	if r.Seconds["alert"] != 210 || r.Seconds["recovered"] != 520 {
		t.Errorf("seconds %v", r.Seconds)
	}
	if len(r.Windows) != 5 {
		t.Fatalf("windows %+v", r.Windows)
	}
	for i, w := range r.Windows {
		if w.Valid != 120 || w.Failed != 0 || !w.Clean || w.CleanRun != i+1 {
			t.Fatalf("window %d %+v", i, w)
		}
	}
	fault := r.Phases[1]
	if fault.Name != "fault" || fault.Valid != 440 || fault.Failed != 110 || *fault.SuccessRatio != 0.75 {
		t.Fatalf("fault phase %+v", fault)
	}
	md := r.Markdown()
	for _, want := range []string{"Outcome: **PASS**", MeasurementLabel, "records/r2", "| fault | "} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
}

// A window with 19 valid attempts resets the clean count; with 20 it does
// not (both sides of the minimum).
func TestNineteenAttemptsResetTheCleanWindows(t *testing.T) {
	for _, c := range []struct {
		keep      int
		recovered time.Duration
	}{{19, 7 * time.Minute}, {20, 5 * time.Minute}} {
		s := standard()
		w2 := s.rollback.Add(time.Minute)
		kept, out := 0, s.attempts[:0:0]
		for _, a := range s.attempts {
			if !a.Start.Before(w2) && a.Start.Before(w2.Add(time.Minute)) {
				if kept == c.keep {
					continue
				}
				kept++
			}
			out = append(out, a)
		}
		s.attempts = out
		r := BuildIncident(s.input())
		if got := r.Times["recovered"]; !got.Equal(s.rollback.Add(c.recovered)) {
			t.Errorf("%d attempts in window 2: recovered at %s, want rollback+%s", c.keep, Stamp(got), c.recovered)
		}
		if c.keep == 19 && (r.Windows[1].Clean || r.Windows[1].CleanRun != 0 || r.Windows[1].Valid != 19) {
			t.Errorf("window 2 %+v", r.Windows[1])
		}
	}
}

func TestAlertThatNeverFiresFailsTheDrill(t *testing.T) {
	s := standard()
	for i := range s.polls {
		s.polls[i].Firing, s.polls[i].State = false, "pending"
	}
	r := BuildIncident(s.input())
	if r.Outcome != "FAIL: alert_not_fired" || !r.Times["alert"].IsZero() || !r.Times["recoveryAction"].Equal(s.rollback) {
		t.Fatalf("outcome %q alert %s recovery %s", r.Outcome, Stamp(r.Times["alert"]), Stamp(r.Times["recoveryAction"]))
	}
	// An alert after the 10-minute bound fails the same way.
	s = standard()
	late := s.fault.Add(11 * time.Minute)
	s.polls = []AlertPoll{{TS: late, Firing: true, State: "firing"}}
	if r := BuildIncident(s.input()); !strings.Contains(r.Outcome, "FAIL: alert_not_fired") {
		t.Fatalf("a late alert: %q", r.Outcome)
	}
}

func TestPrometheusRestartInvalidatesTheRun(t *testing.T) {
	in := standard().input()
	in.PromStartAfter = in.PromStartBefore + 30
	if r := BuildIncident(in); !strings.HasPrefix(r.Outcome, "INVALID: prometheus_restarted") {
		t.Fatalf("outcome %q", r.Outcome)
	}
}

func TestNoRecoveryWithinTheBoundFails(t *testing.T) {
	s := standard()
	for i := range s.attempts {
		if s.attempts[i].Start.After(s.rollback) && s.attempts[i].Seq%50 == 0 {
			s.attempts[i].Outcome = "timeout"
		}
	}
	if r := BuildIncident(s.input()); r.Outcome != "FAIL: recovery_not_reached" {
		t.Fatalf("outcome %q", r.Outcome)
	}
}

// A JSONL and Prometheus count mismatch above 1% is flagged; one within 1%
// is not.
func TestCountMismatchAboveOnePercentIsFlagged(t *testing.T) {
	for _, c := range []struct {
		extra   float64
		flagged bool
	}{{0.02, true}, {0.005, false}} {
		in := standard().input()
		jsonl := in.PromCountsAfter["ok"] - in.PromCountsBefore["ok"]
		in.PromCountsAfter["ok"] += jsonl * c.extra
		r := BuildIncident(in)
		if got := len(r.Flags) == 1 && strings.HasPrefix(r.Flags[0], "count_mismatch: ok"); got != c.flagged {
			t.Errorf("%.1f%% more in Prometheus: flags %v", c.extra*100, r.Flags)
		}
	}
}

func TestParseJSONLRefusesForeignAndBrokenLines(t *testing.T) {
	good := `{"type":"event","run_id":"r","event":"start","ts":"2026-10-12T10:00:00.000Z","seq":0}` + "\n" +
		`{"type":"attempt","run_id":"r","seq":1,"op":"create","key":"r-1","start_ts":"2026-10-12T10:00:00.500Z","end_ts":"2026-10-12T10:00:00.540Z","status":201,"outcome":"ok","latency_ms":40,"record_id":7}` + "\n"
	attempts, events, err := ParseJSONL(strings.NewReader(good), "r")
	if err != nil || len(attempts) != 1 || len(events) != 1 || attempts[0].RecordID != 7 || attempts[0].Latency != 40*time.Millisecond {
		t.Fatalf("%v %v %v", attempts, events, err)
	}
	for name, bad := range map[string]string{
		"another run":   strings.Replace(good, `"run_id":"r","seq":1`, `"run_id":"x","seq":1`, 1),
		"unknown field": strings.Replace(good, `"record_id":7`, `"record_id":7,"extra":1`, 1),
		"duplicate key": strings.Replace(good, `"record_id":7`, `"record_id":7,"record_id":8`, 1),
		"blank line":    strings.Replace(good, "\n", "\n\n", 1),
		"bad outcome":   strings.Replace(good, `"outcome":"ok"`, `"outcome":"fine"`, 1),
		"CR in line":    strings.Replace(good, "\n", "\r\n", 1),
	} {
		if _, _, err := ParseJSONL(strings.NewReader(bad), "r"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
