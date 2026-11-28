package drill

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ch.local/cloud-developer-platform/internal/report"
)

// testEnv is an Env against a fake node (known services answer 200) and a
// fake `platform` on PATH whose create writes the real marker format.
func testEnv(t *testing.T, known ...string) *Env {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, k := range known {
			if r.URL.Path == "/v1/services/"+k {
				_, _ = w.Write([]byte(`{"service":{"id":"` + k + `"}}`))
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/v1/services/") {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"unknown_service"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	bin := t.TempDir()
	script := "#!/bin/sh\ncase $1 in\n  lease) echo \"lease $2\" >> \"$FAKE_LOG\" ;;\n" +
		"  create) [ ! -e services/$2 ] || exit 2; mkdir -p services/$2 && printf '%s run=%s\\n' \"$2\" \"$PLATFORM_RUN_ID\" > services/$2/.platform-created ;;\n" +
		"  *) exit 2 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "platform"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_LOG", filepath.Join(bin, "log"))
	root := t.TempDir()
	out := filepath.Join(root, "runs", "r1")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(out, "driver.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return &Env{Kind: "test", RunID: "r1", Out: out, Root: root, NodeURL: srv.URL, client: srv.Client(), log: f, token: "t"}
}

func leaseCalls(t *testing.T) string {
	b, _ := os.ReadFile(os.Getenv("FAKE_LOG"))
	return strings.TrimSpace(string(b))
}

// A services/records this run did not create survives every refusal path,
// and the lease is given back whenever it was taken.
func TestBeginNeverTouchesAServiceCopyItDidNotCreate(t *testing.T) {
	for _, c := range []struct {
		name   string
		marker string // "" for none
		known  []string
		lease  string // the lease calls expected
	}{
		{"another run's copy", "records run=other\n", nil, "lease acquire\nlease release"},
		{"a copy without a marker", "", nil, "lease acquire\nlease release"},
		{"the node already knows records", "records run=other\n", []string{"records"}, ""},
		{"the node already knows the restore instance", "", []string{"records-restore"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := testEnv(t, c.known...)
			dir := filepath.Join(e.Root, "services", "records")
			_ = os.MkdirAll(filepath.Join(dir, "cmd"), 0o755)
			if c.marker != "" {
				_ = os.WriteFile(filepath.Join(dir, CreatedMarker), []byte(c.marker), 0o644)
			}
			s, err := e.Begin("records", "records-restore")
			if err == nil || s != nil {
				t.Fatalf("Begin accepted: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "cmd")); err != nil {
				t.Fatalf("the existing copy was touched: %v", err)
			}
			if got := leaseCalls(t); got != c.lease {
				t.Fatalf("lease calls %q, want %q", got, c.lease)
			}
		})
	}
}

// Close removes only the copy this run created, and only while its marker
// names this run; a changed marker is reported, not swallowed.
func TestCloseRemovesOnlyThisRunsCopy(t *testing.T) {
	e := testEnv(t)
	s, err := e.Begin("records")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.Root, "services", "records")
	if b, _ := os.ReadFile(filepath.Join(dir, CreatedMarker)); string(b) != MarkerFor("records", "r1") {
		t.Fatalf("marker %q", b)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("this run's copy was kept")
	}

	e = testEnv(t)
	s, err = e.Begin("records")
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(e.Root, "services", "records")
	_ = os.WriteFile(filepath.Join(dir, CreatedMarker), []byte(MarkerFor("records", "someone-else")), 0o644)
	if err := s.Close(); err == nil || !strings.Contains(err.Error(), "does not name run r1") {
		t.Fatalf("a marker of another run: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a copy whose marker names another run was removed")
	}
}

func TestRunBoundsNeedsStartAndStop(t *testing.T) {
	t0 := time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)
	ev := []report.Event{{Name: "start", TS: t0}, {Name: "phase", TS: t0.Add(time.Second)}, {Name: "stop", TS: t0.Add(time.Minute)}}
	if s, e, err := RunBounds(ev); err != nil || !s.Equal(t0) || !e.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%s %s %v", s, e, err)
	}
	if _, _, err := RunBounds(ev[:2]); err == nil {
		t.Fatal("no stop event accepted")
	}
	if _, _, err := RunBounds(ev[1:]); err == nil {
		t.Fatal("no start event accepted")
	}
}

// RequireRules passes only when Prometheus reports every named alert rule
// loaded and ok; a server with no rules (the ID82 failure) is refused.
func TestRequireRules(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) }))
	t.Cleanup(srv.Close)
	e := testEnv(t)
	e.PromURL = srv.URL
	loaded := `{"status":"success","data":{"groups":[{"rules":[` +
		`{"name":"RecordsFailureRatioHigh","type":"alerting","health":"ok"},` +
		`{"name":"LoadgenTelemetryMissing","type":"alerting","health":"ok"},` +
		`{"name":"loadgen:telemetry_fresh","type":"recording","health":"ok"}]}]}}`
	for name, c := range map[string]struct {
		answer string
		ok     bool
	}{
		"both loaded":   {loaded, true},
		"no rules":      {`{"status":"success","data":{"groups":[]}}`, false},
		"one unhealthy": {strings.Replace(loaded, `"LoadgenTelemetryMissing","type":"alerting","health":"ok"`, `"LoadgenTelemetryMissing","type":"alerting","health":"err"`, 1), false},
		"one missing":   {strings.Replace(loaded, `"RecordsFailureRatioHigh"`, `"SomethingElse"`, 1), false},
	} {
		answer = c.answer
		if err := e.RequireRules("RecordsFailureRatioHigh", "LoadgenTelemetryMissing"); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A destroy of the run's service since the run started that kept its
// database step is a leftover (ID96); an earlier destroy, another service's,
// or a removed step is not.
func TestLeftoversDatabaseKeptByTheRunsDestroy(t *testing.T) {
	var inventory string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/inventory" {
			_, _ = w.Write([]byte(inventory))
			return
		}
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":"unknown_service"}`))
	}))
	t.Cleanup(srv.Close)
	e := testEnv(t)
	e.NodeURL, e.LoadgenURL, e.Kind = srv.URL, srv.URL, "fault-outage"
	e.RunID = "fault-outage-20261013t000719z-42"
	step := func(service, finished, state string) string {
		return `{"service":"` + service + `","finished":"` + finished + `","steps":[{"kind":"process","name":"x","state":"removed"},{"kind":"database","name":"` + service + `","state":"` + state + `"}]}`
	}
	for name, c := range map[string]struct {
		destroyed string
		left      int
	}{
		"kept after the start":            {step("records", "2026-10-13T00:08:00.000Z", "retained"), 1},
		"kept in the start second":        {step("records", "2026-10-13T00:07:19.500Z", "retained"), 1},
		"removed":                         {step("records", "2026-10-13T00:08:00.000Z", "removed"), 0},
		"kept before the start":           {step("records", "2026-10-13T00:07:18.999Z", "retained"), 0},
		"another service's":               {step("records-restore", "2026-10-13T00:08:00.000Z", "retained"), 0},
		"kept, unparseable finished time": {step("records", "soon", "retained"), 1},
	} {
		inventory = `{"lease":null,"destroyed":[` + c.destroyed + `]}`
		left, err := e.Leftovers()
		if err != nil || len(left) != c.left {
			t.Errorf("%s: %v %v", name, left, err)
		}
	}
	// A run ID without a start time counts every destroy of its services.
	e.RunID = "r1"
	inventory = `{"lease":null,"destroyed":[` + step("records", "2020-01-01T00:00:00.000Z", "retained") + `]}`
	if left, err := e.Leftovers(); err != nil || len(left) != 1 {
		t.Errorf("no start time: %v %v", left, err)
	}
}

// Leftovers names each thing a run left on the stack, and nothing when the
// stack is clean.
func TestLeftovers(t *testing.T) {
	node := map[string]string{} // path -> body; a missing path is 404
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := node[r.URL.Path]; ok {
			_, _ = w.Write([]byte(b))
			return
		}
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":"unknown_service"}`))
	}))
	t.Cleanup(srv.Close)
	e := testEnv(t)
	e.NodeURL, e.LoadgenURL, e.Kind = srv.URL, srv.URL, "restore"
	node["/v1/inventory"] = `{"lease":null}`
	if left, err := e.Leftovers(); err != nil || len(left) != 0 {
		t.Fatalf("a clean stack: %v %v", left, err)
	}
	node["/v1/services/records-restore"] = `{"service":{"id":"records-restore","serving":"records-restore/r1"}}`
	node["/v1/inventory"] = `{"lease":{"runId":"r1"}}`
	node["/runs/r1"] = `{"runId":"r1","ended":false}`
	_ = os.MkdirAll(filepath.Join(e.Root, "services", "records"), 0o755)
	_ = os.WriteFile(filepath.Join(e.Root, "services", "records", CreatedMarker), []byte(MarkerFor("records", "r1")), 0o644)
	left, err := e.Leftovers()
	if err != nil || len(left) != 4 {
		t.Fatalf("leftovers %v %v", left, err)
	}
	// Another run's lease and copy are not this run's leftovers.
	node["/v1/inventory"] = `{"lease":{"runId":"other"}}`
	_ = os.WriteFile(filepath.Join(e.Root, "services", "records", CreatedMarker), []byte(MarkerFor("records", "other")), 0o644)
	node["/runs/r1"] = `{"runId":"r1","ended":true}`
	if left, err := e.Leftovers(); err != nil || len(left) != 1 {
		t.Fatalf("only the node state should remain: %v %v", left, err)
	}
}
