package report

import (
	"strings"
	"testing"
	"time"
)

// A 30 s outage at t0+60s: attempts fail from the stop until the first
// success 4 s after the start.
func outageInput() FaultInput {
	stop := t0.Add(60 * time.Second)
	start := stop.Add(30 * time.Second)
	back := start.Add(4 * time.Second)
	attempts := synth(t0, 3*time.Minute, func(t time.Time, _ int64) bool { return !t.Before(stop) && t.Before(back) })
	return FaultInput{Kind: "outage", RunID: "outage-test", Attempts: attempts, FaultStart: stop, FaultEnd: start, RecoveryBound: time.Minute,
		MaxFailures: 100, Checks: []Check{{Name: "readiness answered 503 during the outage", Pass: true, Detail: ""}}, PromStartBefore: 1, PromStartAfter: 1,
		RunStart: t0, RunEnd: t0.Add(3 * time.Minute)}
}

func TestOutageWindowFailuresAndFirstSuccess(t *testing.T) {
	in := outageInput()
	r := BuildFault(in)
	if r.Outcome != "PASS" {
		t.Fatalf("outcome %s", r.Outcome)
	}
	if r.Failures != 68 || r.FailuresOutside != 0 || !r.FirstFailure.Equal(in.FaultStart) {
		t.Fatalf("failures %d outside %d first %s", r.Failures, r.FailuresOutside, Stamp(r.FirstFailure))
	}
	if want := in.FaultEnd.Add(4 * time.Second); !r.FirstSuccess.Equal(want) || *r.RecoverySeconds != 4 {
		t.Fatalf("first success %s (%v s)", Stamp(r.FirstSuccess), *r.RecoverySeconds)
	}
	// The last failure starts at back-500ms; the first success after it at
	// back: 34 s after the stop.
	if want := in.FaultEnd.Add(4 * time.Second); !r.FirstSuccessAfterLastFailure.Equal(want) || *r.ImpactSeconds != 34 {
		t.Fatalf("first success after the last failure %s, impact %v", Stamp(r.FirstSuccessAfterLastFailure), *r.ImpactSeconds)
	}
	if !strings.Contains(r.Markdown(), "| Failed valid attempts | 68 (bound 100)") {
		t.Fatal(r.Markdown())
	}
}

func TestFailuresOutsideTheFaultAreNotBounded(t *testing.T) {
	in := outageInput()
	late := in.FaultEnd.Add(time.Minute)
	for i := range in.Attempts {
		if in.Attempts[i].Start.Equal(late) {
			in.Attempts[i].Outcome = "timeout"
		}
	}
	if r := BuildFault(in); r.FailuresOutside != 1 || !strings.Contains(r.Outcome, "FAIL: failures_outside_the_fault") {
		t.Fatalf("outside %d outcome %q", r.FailuresOutside, r.Outcome)
	}
}

// A rotation's bound is 0 failures; one failure fails it, none passes.
func TestRotationBoundIsZeroFailures(t *testing.T) {
	start := t0.Add(time.Minute)
	switched := start.Add(3 * time.Second)
	clean := synth(t0, 2*time.Minute, func(time.Time, int64) bool { return false })
	in := FaultInput{Kind: "rotation", RunID: "rotation-test", Attempts: clean, FaultStart: start, FaultEnd: switched, RecoveryBound: time.Minute,
		Checks: []Check{{Name: "retired member refused", Pass: true, Detail: ""}}, PromStartBefore: 1, PromStartAfter: 1, RunStart: t0, RunEnd: t0.Add(2 * time.Minute)}
	if r := BuildFault(in); r.Outcome != "PASS" || r.Failures != 0 {
		t.Fatalf("clean rotation: %q %d", r.Outcome, r.Failures)
	}
	one := synth(t0, 2*time.Minute, func(t time.Time, _ int64) bool { return t.Equal(start.Add(time.Second)) })
	in.Attempts = one
	if r := BuildFault(in); r.Failures != 1 || !strings.Contains(r.Outcome, "FAIL: 1 failures over the bound of 0") {
		t.Fatalf("one failure: %q", r.Outcome)
	}
	in.Attempts = clean
	in.Checks[0].Pass = false
	if r := BuildFault(in); r.Outcome != "FAIL: retired_member_refused" {
		t.Fatalf("retired member not refused: %q", r.Outcome)
	}
}

func TestNoSuccessAfterTheFaultFails(t *testing.T) {
	in := outageInput()
	in.Attempts = synth(t0, 3*time.Minute, func(t time.Time, _ int64) bool { return !t.Before(in.FaultStart) })
	if r := BuildFault(in); !strings.Contains(r.Outcome, "FAIL: no_recovery_within_bound") || r.RecoverySeconds != nil {
		t.Fatalf("%q", r.Outcome)
	}
}
