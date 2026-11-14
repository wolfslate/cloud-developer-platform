package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"

	"ch.local/cloud-developer-platform/internal/report"
)

// line is either kind of JSONL line.
type line struct {
	Attempt
	Event string `json:"event"`
	TS    string `json:"ts"`
	Phase string `json:"phase"`
}

func readLog(t *testing.T, path string) (attempts []line, events []line) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
		var l line
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("line %q: %v", raw, err)
		}
		switch l.Type {
		case "attempt":
			attempts = append(attempts, l)
		case "event":
			events = append(events, l)
		default:
			t.Fatalf("line of type %q", l.Type)
		}
	}
	return attempts, events
}

// recordServer acknowledges creates with increasing IDs, answers reads, and
// refuses a create without an idempotency key (400), like the record service.
func recordServer(t *testing.T) *httptest.Server {
	var next atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.Header.Get("Idempotency-Key") == "":
			w.WriteHeader(400)
		case r.Method == http.MethodPost:
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"id":` + strconv.FormatInt(next.Add(1), 10) + `}`))
		default:
			_, _ = w.Write([]byte(`{"id":1}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runFor(t *testing.T, dir, id string, cfg Config, met *Metrics, d time.Duration) *Run {
	t.Helper()
	r, err := StartRun(dir, id, cfg, met)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(d)
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	return r
}

func parse(t *testing.T, ts string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02T15:04:05.000Z", ts)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Open loop, scaled down tenfold from KTD11 (2/s, 2 s timeout, server
// sleeping 3 s): against a server slower than the timeout, the client still
// starts one attempt per interval and records each as timeout after the
// timeout, never waiting for a reply before the next start.
func TestSlowServerStillGetsAttemptsOnSchedule(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	cfg := Config{Target: slow.URL, Interval: 50 * time.Millisecond, Timeout: 200 * time.Millisecond, Concurrency: 8, InvalidEvery: time.Hour}
	r := runFor(t, t.TempDir(), "slow", cfg, nil, 1025*time.Millisecond)
	attempts, _ := readLog(t, r.log.Path())
	if len(attempts) < 17 || len(attempts) > 22 {
		t.Fatalf("%d attempts in about 1 s at one per 50 ms", len(attempts))
	}
	var starts []time.Time
	for _, a := range attempts {
		if a.Outcome != OutcomeTimeout || a.LatencyMS < 190 || a.LatencyMS > 290 {
			t.Fatalf("attempt %+v, want a timeout after about 200 ms", a.Attempt)
		}
		starts = append(starts, parse(t, a.StartTS))
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap > 90*time.Millisecond {
			t.Fatalf("a %s gap between starts: the schedule waited for a reply", gap)
		}
	}
}

func TestStoppedServerIsConnErrorAndStillValid(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	met := NewMetrics()
	cfg := Config{Target: url, Interval: 20 * time.Millisecond, Timeout: 200 * time.Millisecond, Concurrency: 8, InvalidEvery: time.Hour}
	r := runFor(t, t.TempDir(), "gone", cfg, met, 210*time.Millisecond)
	attempts, _ := readLog(t, r.log.Path())
	if len(attempts) == 0 {
		t.Fatal("no attempts")
	}
	for _, a := range attempts {
		if a.Outcome != OutcomeConnError || !Valid(a.Outcome) || a.Status != 0 {
			t.Fatalf("attempt %+v", a.Attempt)
		}
	}
	if got := counter(t, met, OutcomeConnError); got != float64(len(attempts)) {
		t.Fatalf("conn_error counter %v, JSONL %d", got, len(attempts))
	}
}

func TestInvalidRequestIsCountedApart(t *testing.T) {
	srv := recordServer(t)
	met := NewMetrics()
	cfg := Config{Target: srv.URL, Interval: time.Hour, Timeout: time.Second, Concurrency: 8, InvalidEvery: 40 * time.Millisecond}
	r := runFor(t, t.TempDir(), "invalid", cfg, met, 230*time.Millisecond)
	attempts, _ := readLog(t, r.log.Path())
	if len(attempts) < 4 {
		t.Fatalf("%d invalid attempts", len(attempts))
	}
	for _, a := range attempts {
		if a.Op != "invalid" || a.Outcome != OutcomeInvalid || a.Status != 400 || a.Key != "" {
			t.Fatalf("attempt %+v", a.Attempt)
		}
	}
	if got := counter(t, met, OutcomeInvalid); got != float64(len(attempts)) {
		t.Fatalf("invalid counter %v, JSONL %d", got, len(attempts))
	}
	for _, o := range []string{OutcomeOK, OutcomeHTTPError, OutcomeTimeout, OutcomeConnError} {
		if got := counter(t, met, o); got != 0 {
			t.Fatalf("valid counter %s = %v", o, got)
		}
	}
	if n := histogramCount(t, met); n != 0 {
		t.Fatalf("an invalid request reached the latency histogram (%d)", n)
	}
}

// Odd sequence numbers create with key <run>-<seq>; even ones read an
// acknowledged ID; the same run ID reads the same IDs.
func TestCreatesAndReadsAlternateDeterministically(t *testing.T) {
	reads := func(dir string) []int64 {
		srv := recordServer(t)
		cfg := Config{Target: srv.URL, Interval: 15 * time.Millisecond, Timeout: time.Second, Concurrency: 8, InvalidEvery: time.Hour}
		r, err := StartRun(dir, "same", cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		for r.seq.Load() < 30 {
			time.Sleep(5 * time.Millisecond)
		}
		_ = r.Stop()
		attempts, _ := readLog(t, r.log.Path())
		sort.Slice(attempts, func(i, j int) bool { return attempts[i].Seq < attempts[j].Seq })
		var ids []int64
		for _, a := range attempts[:30] {
			switch {
			case a.Seq%2 == 1 && (a.Op != "create" || a.Key != "same-"+strconv.FormatInt(a.Seq, 10)):
				t.Fatalf("odd attempt %+v", a.Attempt)
			case a.Seq%2 == 0 && a.Op != "read":
				t.Fatalf("even attempt %+v", a.Attempt)
			case a.Outcome != OutcomeOK:
				t.Fatalf("attempt %+v", a.Attempt)
			}
			if a.Op == "read" {
				ids = append(ids, a.RecordID)
			}
		}
		return ids
	}
	a, b := reads(t.TempDir()), reads(t.TempDir())
	if len(a) != 15 {
		t.Fatalf("%d reads", len(a))
	}
	if jsonOf(a) != jsonOf(b) {
		t.Fatalf("reads differ for the same run ID: %v vs %v", a, b)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Pause stops new attempts within one tick and writes a pause event; resume
// continues the sequence with the next number.
func TestPauseAndResume(t *testing.T) {
	srv := recordServer(t)
	cfg := Config{Target: srv.URL, Interval: 20 * time.Millisecond, Timeout: time.Second, Concurrency: 8, InvalidEvery: time.Hour}
	r, err := StartRun(t.TempDir(), "pause", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := r.Pause(); err != nil {
		t.Fatal(err)
	}
	atPause := r.seq.Load()
	time.Sleep(200 * time.Millisecond)
	if got := r.seq.Load(); got != atPause {
		t.Fatalf("seq went from %d to %d while paused", atPause, got)
	}
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	_ = r.Stop()
	attempts, events := readLog(t, r.log.Path())
	var names []string
	for _, e := range events {
		names = append(names, e.Event)
	}
	if strings.Join(names, ",") != "start,pause,resume,stop" {
		t.Fatalf("events %v", names)
	}
	seqs := map[int64]bool{}
	for _, a := range attempts {
		if seqs[a.Seq] {
			t.Fatalf("seq %d twice", a.Seq)
		}
		seqs[a.Seq] = true
	}
	for i := int64(1); i <= int64(len(attempts)); i++ {
		if !seqs[i] {
			t.Fatalf("seq %d missing among %d attempts: the sequence did not continue", i, len(attempts))
		}
	}
	if int64(len(attempts)) <= atPause+1 {
		t.Fatalf("no attempts after resume (%d, paused at %d)", len(attempts), atPause)
	}
	pauseTS, resumeTS := parse(t, events[1].TS), parse(t, events[2].TS)
	for _, a := range attempts {
		if s := parse(t, a.StartTS); s.After(pauseTS.Add(cfg.Interval)) && s.Before(resumeTS) {
			t.Fatalf("attempt %d started at %s while paused (%s to %s)", a.Seq, a.StartTS, events[1].TS, events[2].TS)
		}
	}
}

// Two runs write to their own directories, and every line carries its own
// run's ID; a second active run is refused.
func TestTwoRunsKeepSeparateFiles(t *testing.T) {
	srv := recordServer(t)
	dir := t.TempDir()
	ctl := &Control{RunsDir: dir, Target: srv.URL, Metrics: NewMetrics(), Token: "tok", Config: func(target string) Config {
		return Config{Target: target, Interval: 20 * time.Millisecond, Timeout: time.Second, Concurrency: 8, InvalidEvery: 50 * time.Millisecond}
	}}
	api := httptest.NewServer(ctl.Handler())
	t.Cleanup(api.Close)
	do := func(method, path, body, token string) int {
		req, _ := http.NewRequest(method, api.URL+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	post := func(path, body string) int { return do(http.MethodPost, path, body, "tok") }
	// Without the token, or with another, every control call is refused.
	for _, tok := range []string{"", "wrong"} {
		if code := do(http.MethodPost, "/runs", `{"runId":"run-x"}`, tok); code != 401 {
			t.Fatalf("start with token %q: %d", tok, code)
		}
		if code := do(http.MethodGet, "/runs/run-x/attempts.jsonl", "", tok); code != 401 {
			t.Fatalf("download with token %q: %d", tok, code)
		}
	}
	if code := do(http.MethodGet, "/metrics", "", ""); code != 200 {
		t.Fatalf("metrics without a token: %d", code)
	}
	if code := post("/runs", `{"runId":"run-a"}`); code != 201 {
		t.Fatalf("start a: %d", code)
	}
	if code := post("/runs", `{"runId":"run-b"}`); code != 409 {
		t.Fatalf("a second active run: %d", code)
	}
	time.Sleep(120 * time.Millisecond)
	if code := post("/runs/run-a/stop", ""); code != 200 {
		t.Fatalf("stop a: %d", code)
	}
	if code := post("/runs", `{"runId":"run-a"}`); code != 409 {
		t.Fatalf("reusing a run ID: %d", code)
	}
	if code := post("/runs", `{"runId":"run-b"}`); code != 201 {
		t.Fatalf("start b: %d", code)
	}
	time.Sleep(120 * time.Millisecond)
	_ = post("/runs/run-b/stop", "")
	for _, id := range []string{"run-a", "run-b"} {
		attempts, events := readLog(t, filepath.Join(dir, id, "attempts.jsonl"))
		if len(attempts) == 0 {
			t.Fatalf("%s: no attempts", id)
		}
		for _, l := range append(attempts, events...) {
			if l.RunID != id {
				t.Fatalf("%s: a line of run %q", id, l.RunID)
			}
		}
		req, _ := http.NewRequest(http.MethodGet, api.URL+"/runs/"+id+"/attempts.jsonl", nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		served := new(bytes.Buffer)
		_, _ = served.ReadFrom(resp.Body)
		_ = resp.Body.Close()
		onDisk, _ := os.ReadFile(filepath.Join(dir, id, "attempts.jsonl"))
		if !bytes.Equal(served.Bytes(), onDisk) {
			t.Fatalf("%s: the served JSONL differs from the file", id)
		}
	}
}

// Every series exists at zero before the first attempt, so a rate over a
// fresh client is 0, not absent.
func TestCountersExistAtZeroBeforeTheFirstAttempt(t *testing.T) {
	met := NewMetrics()
	for _, o := range Outcomes {
		if got := counter(t, met, o); got != 0 {
			t.Fatalf("%s = %v", o, got)
		}
	}
	if n := histogramCount(t, met); n != 0 {
		t.Fatal("histogram not empty")
	}
	if v := gauge(t, met); v != 0 {
		t.Fatalf("last attempt %v", v)
	}
}

// The JSONL count equals the counters (the U10 verification, in small).
func TestJSONLMatchesTheCounters(t *testing.T) {
	srv := recordServer(t)
	met := NewMetrics()
	cfg := Config{Target: srv.URL, Interval: 10 * time.Millisecond, Timeout: time.Second, Concurrency: 8, InvalidEvery: 35 * time.Millisecond}
	r := runFor(t, t.TempDir(), "match", cfg, met, 300*time.Millisecond)
	attempts, _ := readLog(t, r.log.Path())
	by := map[string]int{}
	for _, a := range attempts {
		by[a.Outcome]++
	}
	for _, o := range Outcomes {
		if got := counter(t, met, o); got != float64(by[o]) {
			t.Fatalf("%s: counter %v, JSONL %d", o, got, by[o])
		}
	}
	if gauge(t, met) == 0 {
		t.Fatal("last-attempt gauge not set")
	}
	// The report builder reads the same file strictly.
	f, err := os.Open(r.log.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	parsed, events, err := report.ParseJSONL(f, "match")
	if err != nil || len(parsed) != len(attempts) || len(events) != 2 {
		t.Fatalf("report.ParseJSONL: %d attempts, %d events, %v", len(parsed), len(events), err)
	}
}

func family(t *testing.T, met *Metrics, name string) *dto.MetricFamily {
	t.Helper()
	fams, err := met.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fams {
		if f.GetName() == name {
			return f
		}
	}
	t.Fatalf("no %s", name)
	return nil
}

func counter(t *testing.T, met *Metrics, outcome string) float64 {
	t.Helper()
	for _, m := range family(t, met, "loadgen_attempts_total").GetMetric() {
		if m.GetLabel()[0].GetValue() == outcome {
			return m.GetCounter().GetValue()
		}
	}
	t.Fatalf("no series for outcome %s", outcome)
	return 0
}

func histogramCount(t *testing.T, met *Metrics) uint64 {
	return family(t, met, "loadgen_attempt_duration_seconds").GetMetric()[0].GetHistogram().GetSampleCount()
}

func gauge(t *testing.T, met *Metrics) float64 {
	return family(t, met, "loadgen_last_attempt_timestamp_seconds").GetMetric()[0].GetGauge().GetValue()
}

// At the concurrency cap an attempt is not sent: it is logged as unsent,
// a failed valid attempt, and never more than the cap are in flight.
func TestConcurrencyCapLogsUnsentAttempts(t *testing.T) {
	var inflight, peak atomic.Int64
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inflight.Add(1)
		defer inflight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	t.Cleanup(slow.Close)
	met := NewMetrics()
	cfg := Config{Target: slow.URL, Interval: 20 * time.Millisecond, Timeout: time.Second, Concurrency: 2, InvalidEvery: time.Hour}
	r := runFor(t, t.TempDir(), "cap", cfg, met, 500*time.Millisecond)
	attempts, _ := readLog(t, r.log.Path())
	unsent, sent := 0, 0
	for _, a := range attempts {
		switch {
		case a.Op == "unsent":
			unsent++
			if a.Outcome != OutcomeConnError || a.Detail != "concurrency_cap" || a.Status != 0 || !Valid(a.Outcome) {
				t.Fatalf("unsent attempt %+v", a.Attempt)
			}
		default:
			sent++
		}
	}
	if unsent == 0 || sent == 0 {
		t.Fatalf("sent %d, unsent %d", sent, unsent)
	}
	if p := peak.Load(); p > 2 {
		t.Fatalf("%d requests in flight, over the cap of 2", p)
	}
	if got := counter(t, met, OutcomeConnError); got != float64(unsent) {
		t.Fatalf("conn_error counter %v, unsent %d", got, unsent)
	}
}
