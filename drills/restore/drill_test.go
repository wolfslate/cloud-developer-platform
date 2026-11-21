package restore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The drain aborts when in-flight writes stay above 0 for the timeout, and
// returns as soon as they reach 0.
func TestDrain(t *testing.T) {
	stuck := func() (int64, error) { return 2, nil }
	start := time.Now()
	err := Drain(context.Background(), stuck, 150*time.Millisecond, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "2 writes still in flight") || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("stuck writes: %v after %s", err, time.Since(start))
	}
	n := int64(3)
	draining := func() (int64, error) { n--; return n, nil }
	if err := Drain(context.Background(), draining, time.Second, time.Millisecond); err != nil {
		t.Fatalf("draining writes: %v", err)
	}
}

func TestRestoreManifestRewritesOnlyItsTwoLines(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "templates", "go-records", "service.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "service.yaml")
	_ = os.WriteFile(path, src, 0o644)
	got, err := restoreManifest(path, "records-restore")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nserviceId: records-restore\n", "secret://records-restore-db-app\n"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("manifest lacks %q", want)
		}
	}
	if strings.Count(string(got), "\n") != strings.Count(string(src), "\n") {
		t.Error("line count changed")
	}
	_ = os.WriteFile(path, []byte("serviceId: other\n"), 0o644)
	if _, err := restoreManifest(path, "records-restore"); err == nil {
		t.Error("a manifest without the expected lines was rewritten")
	}
}

func TestConfigsAreStrict(t *testing.T) {
	if _, err := LoadConfig(filepath.Join("config.yaml")); err != nil {
		t.Fatalf("the committed config: %v", err)
	}
	b, _ := os.ReadFile("config.yaml")
	bad := filepath.Join(t.TempDir(), "c.yaml")
	_ = os.WriteFile(bad, append(b, []byte("rtoSecond: 1\n")...), 0o644)
	if _, err := LoadConfig(bad); err == nil {
		t.Fatal("an unknown key was accepted")
	}
}

// A JSONL without the run's stop event (a partial file) builds no report.
func TestRebuildRefusesAPartialJSONL(t *testing.T) {
	dir := t.TempDir()
	tl := `{"runId":"r","config":{"service":"records","restoreService":"records-restore","rtoSeconds":600,"rpoSeconds":300,"failureDelaySeconds":60,"drainTimeoutSeconds":10,"warmupSeconds":1,"backupDir":"/b","restoreUrl":"u"},` +
		`"restorePoint":"2026-10-12T10:00:00Z","maxAcknowledgedId":0,"failureTs":"2026-10-12T10:01:00Z","steps":{},"verifiedTs":"2026-10-12T10:02:00Z","checks":[],"negatives":[],"retained":[],` +
		`"source":{"records":0,"receipts":0,"maxId":0,"sequenceLast":0,"schemaVersion":1,"checksum":""},"target":{"records":0,"receipts":0,"maxId":0,"sequenceLast":0,"schemaVersion":1,"checksum":""},` +
		`"manifest":{"backupId":"","environment":"","schemaVersion":0,"backupTimestamp":"0001-01-01T00:00:00Z","maxAcknowledgedId":0,"rowCounts":null,"logicalChecksum":"","artifactChecksum":""},` +
		`"promStartBefore":1,"promStartAfter":1,"countsBefore":{},"countsAfter":{},"meta":{}}`
	_ = os.WriteFile(filepath.Join(dir, "timeline.json"), []byte(tl), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "attempts.jsonl"), []byte(`{"type":"event","run_id":"r","event":"start","ts":"2026-10-12T10:00:00.000Z","seq":0}`+"\n"), 0o644)
	if _, err := Rebuild(dir); err == nil || !strings.Contains(err.Error(), "start or stop event") {
		t.Fatalf("a JSONL without its stop event: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "attempts.jsonl"), []byte(`{"type":"event","run_id":"r","event":"start","ts":"2026-10-12T10:00:00.000Z","seq":0}`+"\n"+`{"type":"event","run_id":"r","event":"stop","ts":"2026-10-12T10:03:00.000Z","seq":0}`+"\n"), 0o644)
	if _, err := Rebuild(dir); err != nil {
		t.Fatalf("a complete JSONL: %v", err)
	}
}

// The hygiene check passes on the facts of a correct restore and fails on
// each way a restore can lose them (failing controls, ID83).
func TestHygieneCheckFailsWhenAFactIsLost(t *testing.T) {
	good := func() Hygiene {
		return Hygiene{Settings: map[string]string{
			"records_app_a": "lock_timeout=4s,statement_timeout=10s",
			"records_app_b": "lock_timeout=4s,statement_timeout=10s",
			"records_owner": "lock_timeout=10s,statement_timeout=60s",
		}, CanLogin: map[string]bool{"records_app_a": true, "records_app_b": false}, Active: "records_app_a"}
	}
	if c := good().Check(); !c.Pass {
		t.Fatalf("a correct restore: %+v", c)
	}
	for name, mutate := range map[string]func(*Hygiene){
		"PUBLIC has TEMPORARY":           func(h *Hygiene) { h.TempPublic = true },
		"an app member has TEMPORARY":    func(h *Hygiene) { h.TempB = true },
		"platform_ops has TEMPORARY":     func(h *Hygiene) { h.TempOps = true },
		"a member lost its lock timeout": func(h *Hygiene) { h.Settings["records_app_a"] = "statement_timeout=10s" },
		"a member has no settings":       func(h *Hygiene) { delete(h.Settings, "records_app_b") },
		"the owner lost its timeouts":    func(h *Hygiene) { h.Settings["records_owner"] = "" },
		"the inactive member can log in": func(h *Hygiene) { h.CanLogin["records_app_b"] = true },
		"the active member cannot":       func(h *Hygiene) { h.CanLogin["records_app_a"] = false },
		"no active member known":         func(h *Hygiene) { h.Active = "" },
	} {
		h := good()
		mutate(&h)
		if c := h.Check(); c.Pass {
			t.Errorf("%s: passes", name)
		}
	}
}
