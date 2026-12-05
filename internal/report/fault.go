package report

import (
	"fmt"
	"strings"
	"time"
)

// FaultInput is a database outage or credential rotation drill's raw data
// (plan U14, R21).
type FaultInput struct {
	Kind     string // "outage" or "rotation"
	RunID    string
	Attempts []Attempt
	// FaultStart and FaultEnd bound the fault: for an outage, PostgreSQL
	// stopped (host done time) and started again; for a rotation, the
	// rotate command started and the new version's release switched in.
	FaultStart, FaultEnd time.Time
	// RecoveryBound: the first success after FaultEnd must come within it.
	RecoveryBound time.Duration
	// MaxFailures is the declared bound on failed valid attempts (0 for a
	// rotation).
	MaxFailures      int
	Checks           []Check // drill-specific checks (readiness, serving release, retired login)
	CountsBefore     map[string]float64
	CountsAfter      map[string]float64
	PromStartBefore  float64
	PromStartAfter   float64
	RunStart, RunEnd time.Time
	Steps            map[string]time.Time
	Meta             map[string]string
}

// FaultReport is the result.
type FaultReport struct {
	RunID           string    `json:"runId"`
	Kind            string    `json:"kind"`
	Outcome         string    `json:"outcome"`
	Label           string    `json:"label"`
	FaultStart      time.Time `json:"faultStart"`
	FaultEnd        time.Time `json:"faultEnd"`
	FirstFailure    time.Time `json:"firstFailure"`
	LastFailure     time.Time `json:"lastFailure"`
	FirstSuccess    time.Time `json:"firstSuccessAfter"` // first ok valid attempt started at or after FaultEnd
	RecoverySeconds *float64  `json:"recoverySeconds"`   // FirstSuccess - FaultEnd
	// FirstSuccessAfterLastFailure is the first ok valid attempt started
	// after the last failed one; ImpactSeconds runs to it from FaultStart
	// (for the outage, the stop request).
	FirstSuccessAfterLastFailure time.Time            `json:"firstSuccessAfterLastFailure"`
	ImpactSeconds                *float64             `json:"impactSeconds"`
	Failures                     int                  `json:"failures"`        // failed valid attempts in the run
	FailuresOutside              int                  `json:"failuresOutside"` // ... started outside [FaultStart, FirstSuccess]
	ByOutcome                    map[string]int       `json:"byOutcome"`       // failed attempts by outcome
	MaxFailures                  int                  `json:"maxFailures"`
	Checks                       []Check              `json:"checks"`
	Steps                        map[string]time.Time `json:"steps"`
	Phases                       []Stats              `json:"phases"`
	Counts                       []CountCheck         `json:"counts"`
	Flags                        []string             `json:"flags"`
	Meta                         map[string]string    `json:"meta"`
}

// BuildFault counts the failures, where they fall, and the first success
// after the fault. The errors are bounded when every failure starts inside
// [FaultStart, FirstSuccess] and there are at most MaxFailures of them.
func BuildFault(in FaultInput) FaultReport {
	r := FaultReport{RunID: in.RunID, Kind: in.Kind, Label: MeasurementLabel, FaultStart: in.FaultStart, FaultEnd: in.FaultEnd,
		MaxFailures: in.MaxFailures, Checks: in.Checks, Steps: in.Steps, Meta: in.Meta, ByOutcome: map[string]int{}}
	for _, a := range in.Attempts {
		if a.Valid() && a.Outcome == "ok" && !a.Start.Before(in.FaultEnd) {
			r.FirstSuccess = a.Start
			break
		}
	}
	end := r.FirstSuccess
	if end.IsZero() {
		end = in.RunEnd
	}
	for _, a := range in.Attempts {
		if !a.Failed() {
			continue
		}
		r.Failures++
		r.ByOutcome[a.Outcome]++
		if r.FirstFailure.IsZero() || a.Start.Before(r.FirstFailure) {
			r.FirstFailure = a.Start
		}
		if a.Start.After(r.LastFailure) {
			r.LastFailure = a.Start
		}
		if a.Start.Before(in.FaultStart) || a.Start.After(end) {
			r.FailuresOutside++
		}
	}
	if !r.FirstSuccess.IsZero() {
		s := r.FirstSuccess.Sub(in.FaultEnd).Seconds()
		r.RecoverySeconds = &s
	}
	if !r.LastFailure.IsZero() {
		for _, a := range in.Attempts {
			if a.Valid() && a.Outcome == "ok" && a.Start.After(r.LastFailure) {
				r.FirstSuccessAfterLastFailure = a.Start
				s := a.Start.Sub(in.FaultStart).Seconds()
				r.ImpactSeconds = &s
				break
			}
		}
	}
	r.Phases = []Stats{
		Summarise("before the fault", in.Attempts, in.RunStart, in.FaultStart),
		Summarise("fault", in.Attempts, in.FaultStart, in.FaultEnd),
		Summarise("after the fault", in.Attempts, in.FaultEnd, in.RunEnd.Add(time.Millisecond)),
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
	switch {
	case r.FirstSuccess.IsZero() || r.FirstSuccess.Sub(in.FaultEnd) > in.RecoveryBound:
		out = append(out, "FAIL: no_recovery_within_bound")
	}
	if r.FailuresOutside > 0 {
		out = append(out, "FAIL: failures_outside_the_fault")
	}
	if r.Failures > in.MaxFailures {
		out = append(out, fmt.Sprintf("FAIL: %d failures over the bound of %d", r.Failures, in.MaxFailures))
	}
	for _, c := range in.Checks {
		if !c.Pass {
			out = append(out, "FAIL: "+strings.ReplaceAll(c.Name, " ", "_"))
		}
	}
	if len(out) == 0 {
		r.Outcome = "PASS"
	} else {
		r.Outcome = strings.Join(out, "; ")
	}
	return r
}

// Markdown renders the report.
func (r FaultReport) Markdown() string {
	var b strings.Builder
	title := map[string]string{"outage": "Database outage drill", "rotation": "Credential rotation drill"}[r.Kind]
	fmt.Fprintf(&b, "# %s %s\n\nOutcome: **%s**. Scope: local. Every figure is a %s.\n\n", title, r.RunID, r.Outcome, r.Label)
	for _, f := range r.Flags {
		fmt.Fprintf(&b, "- Flag: %s\n", f)
	}
	rec, impact := "none", "none"
	if r.RecoverySeconds != nil {
		rec = fmt.Sprintf("%.1f s", *r.RecoverySeconds)
	}
	if r.ImpactSeconds != nil {
		impact = fmt.Sprintf("%.1f s", *r.ImpactSeconds)
	}
	fmt.Fprintf(&b, "| | |\n|---|---|\n| Fault start | %s |\n| Fault end | %s |\n| Failed valid attempts | %d (bound %d), by outcome %s |\n| First and last failure (start) | %s, %s |\n| Failures outside the fault | %d |\n| First success after the fault | %s |\n| Recovery (first success after the fault ended) | %s |\n| First success after the last failure | %s |\n| Impact (fault start to that success) | %s |\n\n",
		Stamp(r.FaultStart), Stamp(r.FaultEnd), r.Failures, r.MaxFailures, outcomes(r.ByOutcome), Stamp(r.FirstFailure), Stamp(r.LastFailure),
		r.FailuresOutside, Stamp(r.FirstSuccess), rec, Stamp(r.FirstSuccessAfterLastFailure), impact)
	b.WriteString("## Checks\n\n| Check | Pass | Detail |\n|---|---|---|\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "| %s | %v | %s |\n", c.Name, c.Pass, c.Detail)
	}
	b.WriteString("\n## Steps (UTC)\n\n| Step | Time |\n|---|---|\n")
	for _, k := range sortedKeys(r.Steps) {
		fmt.Fprintf(&b, "| %s | %s |\n", k, Stamp(r.Steps[k]))
	}
	b.WriteString("\n" + PhaseTable(r.Phases))
	b.WriteString("\n" + CountTable(r.Counts))
	b.WriteString("\n" + MetaTable(r.Meta))
	return b.String()
}
