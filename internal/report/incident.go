package report

import (
	"fmt"
	"strings"
	"time"
)

// IncidentConfig is declared before the drill runs (drills/incident/config.yaml).
type IncidentConfig struct {
	Warmup            time.Duration `json:"warmup"`            // load before the fault (6 m: the 5 m window holds >= 100 attempts)
	AlertBound        time.Duration `json:"alertBound"`        // wait for the alert at most this long (10 m)
	PollEvery         time.Duration `json:"pollEvery"`         // alert polling (5 s)
	Window            time.Duration `json:"window"`            // recovery window (60 s)
	MinAttempts       int           `json:"minAttempts"`       // valid attempts a clean window needs (20)
	CleanWindows      int           `json:"cleanWindows"`      // consecutive clean windows that complete recovery (5)
	RecoveryBound     time.Duration `json:"recoveryBound"`     // fail without recovery this long after the rollback (15 m)
	CountTolerance    float64       `json:"countTolerance"`    // JSONL against Prometheus (0.01)
	AttemptsPerSecond float64       `json:"attemptsPerSecond"` // the declared load (2)
}

// DefaultIncidentConfig is plan R20 and KTD13.
func DefaultIncidentConfig() IncidentConfig {
	return IncidentConfig{Warmup: 6 * time.Minute, AlertBound: 10 * time.Minute, PollEvery: 5 * time.Second, Window: time.Minute,
		MinAttempts: 20, CleanWindows: 5, RecoveryBound: 15 * time.Minute, CountTolerance: 0.01, AttemptsPerSecond: 2}
}

// AlertPoll is one poll of Prometheus's /api/v1/alerts.
type AlertPoll struct {
	TS       time.Time `json:"ts"`
	Firing   bool      `json:"firing"`
	State    string    `json:"state"`    // inactive, pending, firing
	ActiveAt time.Time `json:"activeAt"` // the rule's activeAt, when pending or firing
}

// IncidentInput is everything the incident report is built from.
type IncidentInput struct {
	Config      IncidentConfig
	RunID       string
	Attempts    []Attempt
	Events      []Event
	BadRelease  string
	RollbackRel string
	// FaultTS is the bad release's switching timestamp (the node's record).
	FaultTS time.Time
	// RollbackTS is the rollback release's switching timestamp; zero if the
	// rollback never switched.
	RollbackTS time.Time
	// RollbackCommandTS is when the driver ran `platform rollback`.
	RollbackCommandTS time.Time
	Polls             []AlertPoll
	// Prometheus process_start_time_seconds at the start and end of the run.
	PromStartBefore, PromStartAfter float64
	// loadgen_attempts_total by outcome, read while the client was idle
	// before the run and after it.
	PromCountsBefore, PromCountsAfter map[string]float64
	RunStart, RunEnd                  time.Time
	Meta                              map[string]string
}

// Window is one recovery window.
type Window struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Valid    int       `json:"valid"`
	Failed   int       `json:"failed"`
	Clean    bool      `json:"clean"`
	CleanRun int       `json:"cleanRun"` // consecutive clean windows ending here
}

// IncidentReport is the drill's timeline and measurements.
type IncidentReport struct {
	RunID    string   `json:"runId"`
	Outcome  string   `json:"outcome"` // PASS, FAIL: <reason>, INVALID: <reason>
	Flags    []string `json:"flags"`
	Label    string   `json:"label"`
	Config   IncidentConfig
	Times    map[string]time.Time `json:"times"`
	Seconds  map[string]float64   `json:"seconds"` // durations from the fault
	Alert    AlertPoll            `json:"alert"`   // the first firing poll
	Windows  []Window             `json:"windows"`
	Phases   []Stats              `json:"phases"`
	Counts   []CountCheck         `json:"counts"`
	Releases map[string]string    `json:"releases"`
	Meta     map[string]string    `json:"meta"`
	Polls    int                  `json:"polls"`
	Notes    []string             `json:"notes,omitempty"`
}

// MeasurementLabel heads every drill figure (R18).
const MeasurementLabel = "drill measurement, not an SLO result"

// BuildIncident computes the incident report (KTD13): fault time is the bad
// release's switching timestamp; the first failed request is the earliest
// start of a failed valid attempt after it; alert time is the first firing
// poll; the recovery action is the rollback release's switching timestamp.
// Recovery windows are consecutive windows from the rollback switch; a
// window with a valid failure or fewer than MinAttempts valid attempts
// resets the count, CleanWindows in a row complete recovery, and none
// within RecoveryBound fails the drill.
func BuildIncident(in IncidentInput) IncidentReport {
	cfg := in.Config
	r := IncidentReport{RunID: in.RunID, Label: MeasurementLabel, Config: cfg, Times: map[string]time.Time{}, Seconds: map[string]float64{},
		Releases: map[string]string{"bad": in.BadRelease, "rollback": in.RollbackRel}, Meta: in.Meta, Polls: len(in.Polls)}
	r.Times["runStart"], r.Times["runEnd"] = in.RunStart, in.RunEnd
	r.Times["fault"] = in.FaultTS
	r.Times["rollbackCommand"] = in.RollbackCommandTS
	r.Times["recoveryAction"] = in.RollbackTS

	for _, a := range in.Attempts {
		if a.Failed() && !a.Start.Before(in.FaultTS) {
			r.Times["firstFailure"] = a.Start
			break
		}
	}
	for _, p := range in.Polls {
		if p.Firing && !p.TS.Before(in.FaultTS) {
			r.Alert = p
			r.Times["alert"] = p.TS
			r.Times["alertActiveAt"] = p.ActiveAt
			break
		}
	}

	var outcome []string
	if in.PromStartBefore != in.PromStartAfter {
		outcome = append(outcome, "INVALID: prometheus_restarted")
	}
	alert := r.Times["alert"]
	if alert.IsZero() || alert.Sub(in.FaultTS) > cfg.AlertBound {
		outcome = append(outcome, "FAIL: alert_not_fired")
		if !alert.IsZero() {
			r.Notes = append(r.Notes, "the alert fired after the bound")
		}
	}
	if in.RollbackTS.IsZero() {
		outcome = append(outcome, "FAIL: no_recovery_action")
	} else {
		r.Windows = RecoveryWindows(in.Attempts, in.RollbackTS, cfg, in.RunEnd)
		if len(r.Windows) > 0 && r.Windows[len(r.Windows)-1].CleanRun >= cfg.CleanWindows {
			r.Times["recovered"] = r.Windows[len(r.Windows)-1].End
		} else {
			outcome = append(outcome, "FAIL: recovery_not_reached")
		}
	}

	for name, t := range r.Times {
		if !t.IsZero() && !in.FaultTS.IsZero() && name != "runStart" && name != "runEnd" {
			r.Seconds[name] = t.Sub(in.FaultTS).Seconds()
		}
	}

	end := r.Times["recovered"]
	if end.IsZero() {
		end = in.RunEnd
	}
	rollback := in.RollbackTS
	if rollback.IsZero() {
		rollback = in.RunEnd
	}
	r.Phases = []Stats{
		Summarise("warmup", in.Attempts, in.RunStart, in.FaultTS),
		Summarise("fault", in.Attempts, in.FaultTS, rollback),
		Summarise("recovery", in.Attempts, rollback, end),
		Summarise("whole run", in.Attempts, in.RunStart, in.RunEnd.Add(time.Millisecond)),
	}

	r.Counts = CheckCounts(in.Attempts, in.PromCountsBefore, in.PromCountsAfter, cfg.CountTolerance)
	for _, c := range r.Counts {
		if c.Flagged {
			r.Flags = append(r.Flags, fmt.Sprintf("count_mismatch: %s JSONL %d, Prometheus %.0f", c.Outcome, c.JSONL, c.Prom))
		}
	}
	if len(outcome) == 0 {
		r.Outcome = "PASS"
	} else {
		r.Outcome = strings.Join(outcome, "; ")
	}
	return r
}

// RecoveryWindows walks consecutive windows from the rollback switch until
// recovery completes, the bound passes, or the data ends.
func RecoveryWindows(attempts []Attempt, from time.Time, cfg IncidentConfig, dataEnd time.Time) []Window {
	var out []Window
	run := 0
	for start := from; start.Before(from.Add(cfg.RecoveryBound)); start = start.Add(cfg.Window) {
		end := start.Add(cfg.Window)
		if end.After(dataEnd) {
			break // an incomplete window is never counted
		}
		w := Window{Start: start, End: end}
		for _, a := range attempts {
			if a.Start.Before(start) || !a.Start.Before(end) || !a.Valid() {
				continue
			}
			w.Valid++
			if a.Failed() {
				w.Failed++
			}
		}
		w.Clean = w.Failed == 0 && w.Valid >= cfg.MinAttempts
		if w.Clean {
			run++
		} else {
			run = 0
		}
		w.CleanRun = run
		out = append(out, w)
		if run >= cfg.CleanWindows {
			break
		}
	}
	return out
}

// Markdown renders the report.
func (r IncidentReport) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Incident drill %s\n\n", r.RunID)
	fmt.Fprintf(&b, "Outcome: **%s**. Scope: local. Every figure is a %s.\n\n", r.Outcome, r.Label)
	for _, f := range r.Flags {
		fmt.Fprintf(&b, "- Flag: %s\n", f)
	}
	if len(r.Flags) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("## Timeline (UTC; seconds from the fault)\n\n| Event | Time | Seconds |\n|---|---|---|\n")
	for _, k := range []struct{ key, label string }{
		{"runStart", "Load started"},
		{"fault", "Fault: bad release " + r.Releases["bad"] + " switched in"},
		{"firstFailure", "First failed valid request (start)"},
		{"alertActiveAt", "Alert rule active (pending since)"},
		{"alert", "Alert firing (first poll that showed it)"},
		{"rollbackCommand", "`platform rollback records` run"},
		{"recoveryAction", "Recovery action: rollback release " + r.Releases["rollback"] + " switched in"},
		{"recovered", fmt.Sprintf("Recovered: end of %d consecutive clean %s windows", r.Config.CleanWindows, r.Config.Window)},
		{"runEnd", "Load stopped"},
	} {
		t := r.Times[k.key]
		sec := "-"
		if v, ok := r.Seconds[k.key]; ok {
			sec = fmt.Sprintf("%.1f", v)
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", k.label, Stamp(t), sec)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "\nNote: %s.\n", n)
	}
	fmt.Fprintf(&b, "\nAlert polls: %d, every %s.\n", r.Polls, r.Config.PollEvery)
	b.WriteString("\n## Recovery windows\n\n| Start | Valid | Failed | Clean | Clean in a row |\n|---|---|---|---|---|\n")
	for _, w := range r.Windows {
		fmt.Fprintf(&b, "| %s | %d | %d | %v | %d |\n", Stamp(w.Start), w.Valid, w.Failed, w.Clean, w.CleanRun)
	}
	b.WriteString("\n" + PhaseTable(r.Phases))
	b.WriteString("\n" + CountTable(r.Counts))
	b.WriteString("\n" + MetaTable(r.Meta))
	return b.String()
}

// PhaseTable renders phase statistics.
func PhaseTable(phases []Stats) string {
	var b strings.Builder
	b.WriteString("## Phases (" + MeasurementLabel + ")\n\n| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |\n|---|---|---|---|---|---|---|---|---|---|\n")
	for _, p := range phases {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %d | %s | %s | %s | %s |\n", p.Name, Stamp(p.From), Stamp(p.To), p.Valid, p.Failed, p.Invalid,
			pct(p.SuccessRatio), pct(p.Within250ms), latency(p.LatencyMS), outcomes(p.ByOutcome))
	}
	return b.String()
}

// CountTable renders the JSONL against Prometheus check.
func CountTable(counts []CountCheck) string {
	var b strings.Builder
	b.WriteString("## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)\n\n| Outcome | JSONL | Prometheus | Flagged |\n|---|---|---|---|\n")
	for _, c := range counts {
		fmt.Fprintf(&b, "| %s | %d | %.0f | %v |\n", c.Outcome, c.JSONL, c.Prom, c.Flagged)
	}
	return b.String()
}

// MetaTable renders the run's recorded conditions (R27).
func MetaTable(meta map[string]string) string {
	var b strings.Builder
	b.WriteString("## Conditions\n\n| | |\n|---|---|\n")
	for _, k := range sortedKeys(meta) {
		fmt.Fprintf(&b, "| %s | %s |\n", k, strings.ReplaceAll(meta[k], "|", "\\|"))
	}
	return b.String()
}

func pct(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f%%", *v*100)
}

func latency(m map[string]int64) string {
	if len(m) == 0 {
		return "-"
	}
	return fmt.Sprintf("%d / %d / %d / %d", m["p50"], m["p90"], m["p99"], m["max"])
}

func outcomes(m map[string]int) string {
	var parts []string
	for _, o := range Outcomes {
		if m[o] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", o, m[o]))
		}
	}
	return strings.Join(parts, ", ")
}
