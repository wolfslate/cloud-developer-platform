// Package report builds drill reports from raw data (plan KTD13): the load
// client's JSONL, the node's release records, alert polls and Prometheus
// readings. It never claims an SLO was met: every figure is labelled a drill
// measurement.
package report

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"sort"
	"time"

	"ch.local/cloud-developer-platform/internal/safejson"
)

// TimeLayout is the JSONL timestamp format (RFC 3339 UTC, milliseconds).
const TimeLayout = "2006-01-02T15:04:05.000Z"

// Line is one JSONL line of the load client: an attempt or an event.
type Line struct {
	Type      string `json:"type"`
	RunID     string `json:"run_id"`
	Seq       int64  `json:"seq"`
	Op        string `json:"op,omitempty"`
	Key       string `json:"key,omitempty"`
	StartTS   string `json:"start_ts,omitempty"`
	EndTS     string `json:"end_ts,omitempty"`
	Status    int    `json:"status,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	RecordID  int64  `json:"record_id,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Event     string `json:"event,omitempty"`
	TS        string `json:"ts,omitempty"`
	Phase     string `json:"phase,omitempty"`
}

// Attempt is a parsed attempt line.
type Attempt struct {
	Seq      int64
	Op       string
	Key      string
	Start    time.Time
	End      time.Time
	Status   int
	Outcome  string
	Latency  time.Duration
	RecordID int64
	Detail   string
}

// Valid reports whether the attempt counts toward the SLI (KTD11).
func (a Attempt) Valid() bool { return a.Outcome != "invalid" }

// Failed reports whether the attempt is a valid one that did not succeed.
func (a Attempt) Failed() bool { return a.Valid() && a.Outcome != "ok" }

// Event is a parsed event line.
type Event struct {
	Name  string
	TS    time.Time
	Phase string
	Seq   int64
}

// Outcomes are the client's outcome classes.
var Outcomes = []string{"ok", "http_error", "timeout", "conn_error", "invalid"}

// ParseJSONL reads the client's JSONL: lines split on "\n" from bytes,
// each decoded strictly; every line must carry runID. Attempts come back
// sorted by start time.
func ParseJSONL(r io.Reader, runID string) ([]Attempt, []Event, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, err
	}
	var attempts []Attempt
	var events []Event
	known := map[string]bool{}
	for _, o := range Outcomes {
		known[o] = true
	}
	lines := bytes.Split(b, []byte("\n"))
	if len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1] // the newline after the last line
	}
	for i, raw := range lines {
		if len(raw) == 0 {
			return nil, nil, fmt.Errorf("line %d is empty", i+1)
		}
		// The client writes compact JSON: a raw control byte (CR, tab, ...)
		// means the file was changed after it was written.
		if bytes.IndexFunc(raw, func(r rune) bool { return r < 0x20 }) >= 0 {
			return nil, nil, fmt.Errorf("line %d holds a raw control character", i+1)
		}
		var l Line
		if err := safejson.Decode(raw, &l); err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if l.RunID != runID {
			return nil, nil, fmt.Errorf("line %d belongs to run %q, not %q", i+1, l.RunID, runID)
		}
		switch l.Type {
		case "attempt":
			start, err1 := time.Parse(TimeLayout, l.StartTS)
			end, err2 := time.Parse(TimeLayout, l.EndTS)
			if err1 != nil || err2 != nil || !known[l.Outcome] {
				return nil, nil, fmt.Errorf("line %d: bad attempt", i+1)
			}
			attempts = append(attempts, Attempt{Seq: l.Seq, Op: l.Op, Key: l.Key, Start: start, End: end, Status: l.Status,
				Outcome: l.Outcome, Latency: time.Duration(l.LatencyMS) * time.Millisecond, RecordID: l.RecordID, Detail: l.Detail})
		case "event":
			ts, err := time.Parse(TimeLayout, l.TS)
			if err != nil || l.Event == "" {
				return nil, nil, fmt.Errorf("line %d: bad event", i+1)
			}
			events = append(events, Event{Name: l.Event, TS: ts, Phase: l.Phase, Seq: l.Seq})
		default:
			return nil, nil, fmt.Errorf("line %d: unknown type %q", i+1, l.Type)
		}
	}
	sort.SliceStable(attempts, func(i, j int) bool { return attempts[i].Start.Before(attempts[j].Start) })
	return attempts, events, nil
}

// Stats summarises the attempts started in [From, To).
type Stats struct {
	Name           string           `json:"name"`
	From           time.Time        `json:"from"`
	To             time.Time        `json:"to"`
	Valid          int              `json:"valid"`
	Failed         int              `json:"failed"`
	Invalid        int              `json:"invalid"`
	ByOutcome      map[string]int   `json:"byOutcome"`
	SuccessRatio   *float64         `json:"successRatio"`   // nil without valid attempts
	Within250ms    *float64         `json:"within250ms"`    // share of valid attempts
	LatencyMS      map[string]int64 `json:"latencyMs"`      // p50, p90, p99, max over valid attempts
	AttemptsPerSec *float64         `json:"attemptsPerSec"` // valid attempts per second
}

// Summarise computes Stats for attempts started in [from, to).
func Summarise(name string, attempts []Attempt, from, to time.Time) Stats {
	st := Stats{Name: name, From: from, To: to, ByOutcome: map[string]int{}, LatencyMS: map[string]int64{}}
	var lat []int64
	within := 0
	for _, a := range attempts {
		if a.Start.Before(from) || !a.Start.Before(to) {
			continue
		}
		st.ByOutcome[a.Outcome]++
		if !a.Valid() {
			st.Invalid++
			continue
		}
		st.Valid++
		if a.Failed() {
			st.Failed++
		}
		lat = append(lat, a.Latency.Milliseconds())
		if a.Latency <= 250*time.Millisecond {
			within++
		}
	}
	if st.Valid > 0 {
		ok := float64(st.Valid-st.Failed) / float64(st.Valid)
		w := float64(within) / float64(st.Valid)
		st.SuccessRatio, st.Within250ms = &ok, &w
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		for _, q := range []struct {
			name string
			p    float64
		}{{"p50", 0.5}, {"p90", 0.9}, {"p99", 0.99}} {
			st.LatencyMS[q.name] = lat[nearestRank(len(lat), q.p)]
		}
		st.LatencyMS["max"] = lat[len(lat)-1]
	}
	if secs := to.Sub(from).Seconds(); secs > 0 {
		r := float64(st.Valid) / secs
		st.AttemptsPerSec = &r
	}
	return st
}

// nearestRank is the index of the p-quantile in n sorted values.
func nearestRank(n int, p float64) int {
	i := int(math.Ceil(p*float64(n))) - 1
	if i < 0 {
		return 0
	}
	return i
}

// DefaultCountTolerance is the share by which the JSONL and the Prometheus
// counter may differ before a report flags it (KTD13).
const DefaultCountTolerance = 0.01

// CountCheck compares the JSONL count of one outcome with the Prometheus
// counter's increase over the same run.
type CountCheck struct {
	Outcome string  `json:"outcome"`
	JSONL   int     `json:"jsonl"`
	Prom    float64 `json:"prometheus"`
	Flagged bool    `json:"flagged"` // the two differ by more than the tolerance
}

// CheckCounts compares JSONL counts with Prometheus counter differences
// (end minus start reading, both taken while the client was idle). A
// difference above tolerance (a fraction of the larger count, at least one
// attempt) is flagged.
func CheckCounts(attempts []Attempt, start, end map[string]float64, tolerance float64) []CountCheck {
	jsonl := map[string]int{}
	for _, a := range attempts {
		jsonl[a.Outcome]++
	}
	var out []CountCheck
	for _, o := range Outcomes {
		prom := end[o] - start[o]
		diff := math.Abs(prom - float64(jsonl[o]))
		limit := math.Max(tolerance*math.Max(prom, float64(jsonl[o])), 0)
		out = append(out, CountCheck{Outcome: o, JSONL: jsonl[o], Prom: prom, Flagged: diff > limit && diff >= 1})
	}
	return out
}

// Stamp formats a time for reports.
func Stamp(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.UTC().Format(TimeLayout)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
