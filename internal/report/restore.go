package report

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// RestoreConfig is declared before the drill (drills/restore/config.yaml).
type RestoreConfig struct {
	RTO          time.Duration `json:"rto"`          // target: declared failure to end of verification (10 m)
	RPO          time.Duration `json:"rpo"`          // target: restore point to declared failure (5 m)
	FailureDelay time.Duration `json:"failureDelay"` // after the load resumes (60 s)
	DrainTimeout time.Duration `json:"drainTimeout"` // in-flight writes must reach 0 within this (10 s)
}

// Check is one verification item; Pass means it behaved as required.
type Check struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

// RestoreInput is everything the restore report is built from.
type RestoreInput struct {
	Config   RestoreConfig
	RunID    string
	Attempts []Attempt
	// RestorePoint is when the backup's consistent boundary was taken: the
	// write gate closed and in-flight writes drained to 0.
	RestorePoint      time.Time
	MaxAcknowledgedID int64
	FailureTS         time.Time            // the declared failure (RTO clock start)
	Steps             map[string]time.Time // timed steps of the recovery, by name
	VerifiedTS        time.Time            // end of verification (RTO clock end)
	Checks            []Check              // R23 verification, in order
	Negatives         []Check              // the negative cases, each must have failed as expected
	Retained          []string             // artifacts left in place, with their removal command
	PromStartBefore   float64
	PromStartAfter    float64
	CountsBefore      map[string]float64
	CountsAfter       map[string]float64
	RunStart, RunEnd  time.Time
	Meta              map[string]string
}

// Missing is an acknowledged write the restore does not hold.
type Missing struct {
	ID      int64     `json:"id"`
	Key     string    `json:"key"`
	AckedAt time.Time `json:"ackedAt"`
}

// RestoreReport is the drill's result.
type RestoreReport struct {
	RunID            string               `json:"runId"`
	Outcome          string               `json:"outcome"`
	RecoveryDeclared bool                 `json:"recoveryDeclared"`
	Label            string               `json:"label"`
	Config           RestoreConfig        `json:"config"`
	RestorePoint     time.Time            `json:"restorePoint"`
	FailureTS        time.Time            `json:"failureTs"`
	VerifiedTS       time.Time            `json:"verifiedTs"`
	RTOSeconds       *float64             `json:"rtoSeconds"`
	RPOSeconds       float64              `json:"rpoSeconds"`
	Steps            map[string]time.Time `json:"steps"`
	Checks           []Check              `json:"checks"`
	Negatives        []Check              `json:"negatives"`
	Missing          []Missing            `json:"missing"`
	MissingWindow    [2]time.Time         `json:"missingWindow"`
	Retained         []string             `json:"retained"`
	Phases           []Stats              `json:"phases"`
	Counts           []CountCheck         `json:"counts"`
	Flags            []string             `json:"flags"`
	Meta             map[string]string    `json:"meta"`
}

// BuildRestore computes the restore report (R24): RTO from the declared
// failure to the end of verification, RPO from the restore point to the
// declared failure, and the acknowledged writes the restore lacks: creates
// acknowledged before the failure with an ID above the backup's maximum.
// Recovery is declared only when every verification check passed (R25).
func BuildRestore(in RestoreInput) RestoreReport {
	r := RestoreReport{RunID: in.RunID, Label: MeasurementLabel, Config: in.Config, RestorePoint: in.RestorePoint, FailureTS: in.FailureTS,
		VerifiedTS: in.VerifiedTS, Steps: in.Steps, Checks: in.Checks, Negatives: in.Negatives, Retained: in.Retained, Meta: in.Meta}
	r.RPOSeconds = in.FailureTS.Sub(in.RestorePoint).Seconds()
	r.RecoveryDeclared = len(in.Checks) > 0 && !in.VerifiedTS.IsZero()
	for _, c := range in.Checks {
		r.RecoveryDeclared = r.RecoveryDeclared && c.Pass
	}
	if r.RecoveryDeclared {
		rto := in.VerifiedTS.Sub(in.FailureTS).Seconds()
		r.RTOSeconds = &rto
	}
	for _, a := range in.Attempts {
		if a.Op == "create" && a.Outcome == "ok" && a.RecordID > in.MaxAcknowledgedID && a.End.Before(in.FailureTS) {
			r.Missing = append(r.Missing, Missing{ID: a.RecordID, Key: a.Key, AckedAt: a.End})
		}
	}
	sort.Slice(r.Missing, func(i, j int) bool { return r.Missing[i].ID < r.Missing[j].ID })
	if len(r.Missing) > 0 {
		first, last := r.Missing[0].AckedAt, r.Missing[0].AckedAt
		for _, m := range r.Missing {
			if m.AckedAt.Before(first) {
				first = m.AckedAt
			}
			if m.AckedAt.After(last) {
				last = m.AckedAt
			}
		}
		r.MissingWindow = [2]time.Time{first, last}
	}
	r.Phases = []Stats{
		Summarise("before the backup", in.Attempts, in.RunStart, in.RestorePoint),
		Summarise("restore point to declared failure", in.Attempts, in.RestorePoint, in.FailureTS),
		Summarise("whole run", in.Attempts, in.RunStart, in.RunEnd.Add(time.Millisecond)),
	}
	r.Counts = CheckCounts(in.Attempts, in.CountsBefore, in.CountsAfter, DefaultCountTolerance)
	for _, c := range r.Counts {
		if c.Flagged {
			r.Flags = append(r.Flags, fmt.Sprintf("count_mismatch: %s JSONL %d, Prometheus %.0f", c.Outcome, c.JSONL, c.Prom))
		}
	}
	var out []string
	if in.PromStartBefore != in.PromStartAfter {
		out = append(out, "INVALID: prometheus_restarted")
	}
	for _, n := range in.Negatives {
		if !n.Pass {
			out = append(out, "FAIL: negative_case_"+strings.ReplaceAll(n.Name, " ", "_"))
		}
	}
	if !r.RecoveryDeclared {
		out = append(out, "FAIL: verification (no recovery declared)")
	} else if *r.RTOSeconds > in.Config.RTO.Seconds() {
		out = append(out, "FAIL: rto_over_target")
	}
	if r.RPOSeconds > in.Config.RPO.Seconds() {
		out = append(out, "FAIL: rpo_over_target")
	}
	if len(out) == 0 {
		r.Outcome = "PASS"
	} else {
		r.Outcome = strings.Join(out, "; ")
	}
	return r
}

// Markdown renders the report.
func (r RestoreReport) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Restore drill %s\n\n", r.RunID)
	fmt.Fprintf(&b, "Outcome: **%s**. Recovery declared: **%v**. Scope: local. Every figure is a %s.\n\n", r.Outcome, r.RecoveryDeclared, r.Label)
	for _, f := range r.Flags {
		fmt.Fprintf(&b, "- Flag: %s\n", f)
	}
	rto := "not measured (no recovery declared)"
	if r.RTOSeconds != nil {
		rto = fmt.Sprintf("%.1f s (target %s)", *r.RTOSeconds, r.Config.RTO)
	}
	fmt.Fprintf(&b, "| | |\n|---|---|\n| Restore point | %s |\n| Declared failure | %s |\n| Verification ended | %s |\n| RTO | %s |\n| RPO | %.1f s (target %s) |\n| Acknowledged writes missing after restore | %d, acknowledged %s to %s |\n\n",
		Stamp(r.RestorePoint), Stamp(r.FailureTS), Stamp(r.VerifiedTS), rto, r.RPOSeconds, r.Config.RPO, len(r.Missing), Stamp(r.MissingWindow[0]), Stamp(r.MissingWindow[1]))
	b.WriteString("## Timed steps (UTC; seconds from the declared failure)\n\n| Step | Time | Seconds |\n|---|---|---|\n")
	type kv struct {
		k string
		t time.Time
	}
	var steps []kv
	for k, t := range r.Steps {
		steps = append(steps, kv{k, t})
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].t.Before(steps[j].t) })
	for _, s := range steps {
		fmt.Fprintf(&b, "| %s | %s | %.1f |\n", s.k, Stamp(s.t), s.t.Sub(r.FailureTS).Seconds())
	}
	b.WriteString("\n## Verification (R23)\n\n| Check | Pass | Detail |\n|---|---|---|\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "| %s | %v | %s |\n", c.Name, c.Pass, c.Detail)
	}
	b.WriteString("\n## Negative cases (each must fail; run before the timed restore)\n\n| Case | Failed as required | Detail |\n|---|---|---|\n")
	for _, c := range r.Negatives {
		fmt.Fprintf(&b, "| %s | %v | %s |\n", c.Name, c.Pass, c.Detail)
	}
	b.WriteString("\n## Missing acknowledged writes\n\n")
	if len(r.Missing) == 0 {
		b.WriteString("None.\n")
	} else {
		var parts []string
		for _, m := range r.Missing {
			parts = append(parts, fmt.Sprintf("%d (%s)", m.ID, Stamp(m.AckedAt)))
		}
		b.WriteString(strings.Join(parts, ", ") + "\n")
	}
	b.WriteString("\n## Retained after the drill\n\n")
	for _, x := range r.Retained {
		fmt.Fprintf(&b, "- %s\n", x)
	}
	b.WriteString("\n" + PhaseTable(r.Phases))
	b.WriteString("\n" + CountTable(r.Counts))
	b.WriteString("\n" + MetaTable(r.Meta))
	return b.String()
}
