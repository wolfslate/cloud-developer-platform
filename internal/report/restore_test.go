package report

import (
	"strings"
	"testing"
	"time"
)

func restoreInput() RestoreInput {
	point := t0.Add(2 * time.Minute)
	resumed := point.Add(15 * time.Second)
	failure := resumed.Add(60 * time.Second)
	var attempts []Attempt
	id := int64(0)
	for t := t0; t.Before(failure.Add(30 * time.Second)); t = t.Add(time.Second) {
		if !t.Before(point) && t.Before(resumed) {
			continue // paused
		}
		id++
		attempts = append(attempts, Attempt{Seq: id, Op: "create", Key: "r-" + time.Duration(id).String(), Start: t, End: t.Add(30 * time.Millisecond),
			Status: 201, Outcome: "ok", Latency: 30 * time.Millisecond, RecordID: id})
	}
	maxAcked := int64(120) // the 120 creates before the point
	checks := []Check{{Name: "schema version", Pass: true, Detail: ""}, {Name: "record identities", Pass: true, Detail: ""}, {Name: "replay", Pass: true, Detail: ""}}
	return RestoreInput{Config: RestoreConfig{RTO: 10 * time.Minute, RPO: 5 * time.Minute, FailureDelay: time.Minute, DrainTimeout: 10 * time.Second},
		RunID: "restore-test", Attempts: attempts, RestorePoint: point, MaxAcknowledgedID: maxAcked, FailureTS: failure,
		Steps: map[string]time.Time{"restore-db up": failure.Add(20 * time.Second)}, VerifiedTS: failure.Add(150 * time.Second), Checks: checks,
		Negatives:       []Check{{Name: "corrupted artifact", Pass: true, Detail: ""}, {Name: "wrong schema version", Pass: true, Detail: ""}, {Name: "restore without roles", Pass: true, Detail: ""}},
		PromStartBefore: 1, PromStartAfter: 1, RunStart: t0, RunEnd: failure.Add(30 * time.Second)}
}

func TestRestoreRTORPOAndMissingWrites(t *testing.T) {
	in := restoreInput()
	r := BuildRestore(in)
	if r.Outcome != "PASS" || !r.RecoveryDeclared {
		t.Fatalf("outcome %s declared %v", r.Outcome, r.RecoveryDeclared)
	}
	if *r.RTOSeconds != 150 || r.RPOSeconds != 75 {
		t.Fatalf("RTO %v RPO %v", *r.RTOSeconds, r.RPOSeconds)
	}
	// Creates acknowledged after the point and before the failure: one per
	// second from resume (15 s after the point) for 60 s.
	if len(r.Missing) != 60 || r.Missing[0].ID != 121 || r.Missing[59].ID != 180 {
		t.Fatalf("missing %d: %v .. %v", len(r.Missing), r.Missing[0], r.Missing[len(r.Missing)-1])
	}
	if !r.MissingWindow[0].Equal(in.RestorePoint.Add(15*time.Second+30*time.Millisecond)) || !r.MissingWindow[1].Before(in.FailureTS) {
		t.Fatalf("window %v", r.MissingWindow)
	}
	if md := r.Markdown(); !strings.Contains(md, "Recovery declared: **true**") || !strings.Contains(md, "121 (") {
		t.Fatalf("markdown:\n%s", md)
	}
}

// R25: a failed verification declares no recovery and gives no RTO.
func TestFailedVerificationDeclaresNoRecovery(t *testing.T) {
	in := restoreInput()
	in.Checks[1] = Check{Name: "record identities", Pass: false, Detail: "missing on the target [7]"}
	r := BuildRestore(in)
	if r.RecoveryDeclared || r.RTOSeconds != nil || !strings.Contains(r.Outcome, "FAIL: verification (no recovery declared)") {
		t.Fatalf("%+v", r)
	}
}

func TestNegativeCaseThatDidNotFailFailsTheDrill(t *testing.T) {
	in := restoreInput()
	in.Negatives[0].Pass = false
	if r := BuildRestore(in); r.Outcome != "FAIL: negative_case_corrupted_artifact" || !r.RecoveryDeclared {
		t.Fatalf("outcome %q", r.Outcome)
	}
}

func TestRTOAndRPOAgainstTheirTargets(t *testing.T) {
	in := restoreInput()
	in.VerifiedTS = in.FailureTS.Add(11 * time.Minute)
	if r := BuildRestore(in); r.Outcome != "FAIL: rto_over_target" {
		t.Fatalf("RTO over: %q", r.Outcome)
	}
	in = restoreInput()
	in.FailureTS = in.RestorePoint.Add(6 * time.Minute)
	in.VerifiedTS = in.FailureTS.Add(time.Minute)
	if r := BuildRestore(in); !strings.Contains(r.Outcome, "FAIL: rpo_over_target") {
		t.Fatalf("RPO over: %q", r.Outcome)
	}
}
