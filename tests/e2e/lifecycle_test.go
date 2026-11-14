//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	nodeURL  = "http://node:7070"
	proxyURL = "http://node:8080"
	service  = "records"
)

// platform runs the CLI with the test's run ID and returns its exit status
// and combined output.
func platform(t *testing.T, runID string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command("platform", args...)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "PLATFORM_RUN_ID="+runID)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("platform %v: %v", args, err)
	}
	return code, string(out)
}

func nodeCall(t *testing.T, method, path, runID string, body any) (int, []byte) {
	t.Helper()
	tok, err := os.ReadFile("/secrets/ops/node-admin-token")
	if err != nil {
		t.Fatal(err)
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, nodeURL+path, rd)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
	req.Header.Set("X-Run-ID", runID)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// client opens a connection per request, so a node restart or a proxy
// switch is never hidden behind a reused connection.
var client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

type serviceState struct {
	Service struct {
		Serving  string `json:"serving"`
		Releases []struct {
			ReleaseID     string `json:"releaseId"`
			Kind          string `json:"kind"`
			Phase         string `json:"phase"`
			FailureReason string `json:"failureReason"`
			RunID         string `json:"runId"`
		} `json:"releases"`
		Op struct {
			ID        string `json:"id"`
			State     string `json:"state"`
			ErrorCode string `json:"errorCode"`
			ReleaseID string `json:"releaseId"`
		} `json:"op"`
	} `json:"service"`
}

func state(t *testing.T, runID string) serviceState {
	t.Helper()
	code, b := nodeCall(t, http.MethodGet, "/v1/services/"+service, runID, nil)
	if code != 200 {
		t.Fatalf("status: %d %s", code, b)
	}
	var s serviceState
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// probe reads one record through the proxy every 50 ms and counts answers
// other than 200.
type probe struct {
	ok, failed atomic.Int64
	mu         sync.Mutex
	failures   []string
	stop       chan struct{}
	done       chan struct{}
}

func startProbe(path string) *probe {
	p := &probe{stop: make(chan struct{}), done: make(chan struct{})}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	go func() {
		defer close(p.done)
		for {
			select {
			case <-p.stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			resp, err := client.Get(proxyURL + path)
			if err == nil {
				_ = resp.Body.Close()
			}
			if err != nil || resp.StatusCode != 200 {
				p.failed.Add(1)
				p.mu.Lock()
				p.failures = append(p.failures, fmt.Sprintf("%s %v %v", time.Now().UTC().Format(time.RFC3339Nano), err, statusOf(resp)))
				p.mu.Unlock()
				continue
			}
			p.ok.Add(1)
		}
	}()
	return p
}

func statusOf(r *http.Response) any {
	if r == nil {
		return nil
	}
	return r.StatusCode
}

// requireUnknownService stops the test unless the node answers 404
// unknown_service: the test works only on a service it creates, so its
// destroy can never remove one it did not make.
func requireUnknownService(t *testing.T, runID string) {
	t.Helper()
	code, b := nodeCall(t, http.MethodGet, "/v1/services/"+service, runID, nil)
	var e struct{ Error string }
	_ = json.Unmarshal(b, &e)
	if code != 404 || e.Error != "unknown_service" {
		t.Fatalf("the node already has state for %s (or could not say): %d %s; this test only works on a service it creates", service, code, b)
	}
}

// requireOwnReleases stops the test unless every release of the service was
// made by this run; it runs right before the destroy.
func requireOwnReleases(t *testing.T, runID string) {
	t.Helper()
	rels := state(t, runID).Service.Releases
	for _, r := range rels {
		if r.RunID != runID {
			t.Fatalf("release %s carries run %q, not %s; not destroying a service this run did not make", r.ReleaseID, r.RunID, runID)
		}
	}
	if len(rels) == 0 {
		t.Fatal("the service has no releases")
	}
}

// TestFailedDeploysKeepServing is the M2 exit check: with a release serving
// and a probe client reading through the proxy, a bad image, a missing
// secret and a failing readiness check each end in a failed release with its
// reason while the previous release keeps serving every request. A manifest
// that hands a release the owner credential, a member of the pair or another
// service's secret is refused by the CLI and by the node. A credential
// rotation then switches the login member against the live database, still
// without a failed request.
func TestFailedDeploysKeepServing(t *testing.T) {
	runID := fmt.Sprintf("e2e-failures-%d", time.Now().Unix())
	requireUnknownService(t, runID)
	if code, out := platform(t, runID, "lease", "acquire", runID, "failure-deploys"); code != 0 {
		t.Fatalf("lease: %s", out)
	}
	t.Cleanup(func() { platform(t, runID, "lease", "release", runID) })
	requireUnknownService(t, runID)
	dir := filepath.Join(repoRoot, "services", service)
	if _, err := os.Lstat(dir); err == nil {
		t.Fatalf("services/%s exists; remove it first", service)
	}
	t.Cleanup(func() {
		if b, _ := os.ReadFile(filepath.Join(dir, ".platform-created")); string(b) == service+" run="+runID+"\n" {
			_ = os.RemoveAll(dir)
		}
	})
	for _, args := range [][]string{{"create", service}, {"build", service}, {"deploy", "services/" + service + "/service.yaml"}} {
		if code, out := platform(t, runID, args...); code != 0 {
			t.Fatalf("platform %v: exit %d\n%s", args, code, out)
		}
	}
	good := state(t, runID).Service.Serving
	checkDatabaseHygiene(t, "records_app_a")
	rec := writeRecord(t, runID+"-seed")
	p := startProbe(fmt.Sprintf("/v1/records/%d", rec.ID))
	t.Logf("serving %s; probe reading /v1/records/%d through %s every 50 ms", good, rec.ID, proxyURL)

	manifest, err := os.ReadFile(filepath.Join(dir, "service.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	variant := func(name, old, new string) string {
		if !strings.Contains(string(manifest), old) {
			t.Fatalf("manifest has no %q", old)
		}
		path := filepath.Join(repoRoot, "runs", runID+"-"+name+".yaml")
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(strings.Replace(string(manifest), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(repoRoot, path)
		return rel
	}
	imageLine := strings.SplitN(string(manifest)[strings.Index(string(manifest), "image: "):], "\n", 2)[0]
	base := koYAMLBase(t)

	cases := []struct {
		name, reason string
		deploy       func() (int, string)
	}{
		{"bad image", "image_pull", func() (int, string) {
			// An image the registry has but the node cannot run: the
			// distroless base has no entrypoint binary.
			return platform(t, runID, "deploy", variant("bad-image", imageLine, "image: "+base))
		}},
		{"missing secret", "secret_missing", func() (int, string) {
			// Sent straight to the node: the CLI would refuse the unknown
			// reference before calling it.
			m := strings.Replace(string(manifest), "secretRefs:\n", "secretRefs:\n  OTHER_FILE: secret://records-no-such-secret\n", 1)
			code, b := nodeCall(t, http.MethodPost, "/v1/services/"+service+"/deploy", runID, map[string]any{"manifest": m, "renderedHash": "sha256:not-rendered"})
			if code != 202 {
				return code, string(b)
			}
			var op struct{ ID, State string }
			_ = json.Unmarshal(b, &op)
			for op.State == "running" || op.State == "" {
				time.Sleep(500 * time.Millisecond)
				_, b = nodeCall(t, http.MethodGet, "/v1/operations/"+op.ID, runID, nil)
				_ = json.Unmarshal(b, &op)
			}
			return 1, string(b)
		}},
		{"failed readiness", "readiness_timeout", func() (int, string) {
			return platform(t, runID, "deploy", "--readiness-timeout", "10s", variant("bad-readiness", "readinessPath: /readyz", "readinessPath: /not-ready"))
		}},
	}
	// The owner credential, a member of the pair and another service's
	// credential (the review's live reproduction): the CLI refuses each
	// before calling the node, and the node refuses each sent to it
	// directly. No release is made.
	before := len(state(t, runID).Service.Releases)
	for _, ref := range []string{"records-db-owner", "records-db-app-a", "records-restore-db-app"} {
		path := variant("secret-"+ref, "secretRefs:\n", "secretRefs:\n  OWNER_PW_FILE: secret://"+ref+"\n")
		if code, out := platform(t, runID, "deploy", path); code != 2 || !strings.Contains(out, "secret_not_allowed") {
			t.Errorf("CLI deploy referencing %s: exit %d, want 2 with secret_not_allowed\n%s", ref, code, out)
		}
		m, _ := os.ReadFile(filepath.Join(repoRoot, path))
		code, b := nodeCall(t, http.MethodPost, "/v1/services/"+service+"/deploy", runID, map[string]any{"manifest": string(m), "renderedHash": "sha256:not-rendered"})
		if code != 400 || !strings.Contains(string(b), "secret_not_allowed") {
			t.Errorf("node deploy referencing %s: %d %s, want 400 secret_not_allowed", ref, code, b)
		}
		// The secret endpoint never confirms an owner credential or one
		// member of a pair. records-restore-db-app is the restore
		// instance's own pair (a configured service, ID74), so the node
		// answers for it: what is refused is records referencing it.
		want := 404
		if ref == "records-restore-db-app" {
			want = 200
		}
		code, b = nodeCall(t, http.MethodGet, "/v1/secrets/"+ref, runID, nil)
		if code != want {
			t.Errorf("secret endpoint for %s: %d %s, want %d", ref, code, b, want)
		}
		t.Logf("%s: refused by the CLI (exit 2) and the node (400 secret_not_allowed); the secret endpoint answers %d", ref, code)
	}
	// ID87: the restore instance cannot be pointed at the live server. The
	// CLI and the node refuse a manifest that sets the database endpoint,
	// and the node gains no state for records-restore.
	restoreAtLive := strings.Replace(strings.Replace(string(manifest), "serviceId: records\n", "serviceId: records-restore\n", 1),
		"secretRefs:\n  DATABASE_PASSWORD_FILE: secret://records-db-app\n", "secretRefs:\n  DATABASE_PASSWORD_FILE: secret://records-restore-db-app\n", 1)
	restoreAtLive = strings.Replace(restoreAtLive, "env:\n", "env:\n  DATABASE_HOST: postgres\n", 1)
	rpath := filepath.Join(repoRoot, "runs", runID+"-restore-at-live.yaml")
	_ = os.WriteFile(rpath, []byte(restoreAtLive), 0o644)
	rrel, _ := filepath.Rel(repoRoot, rpath)
	if code, out := platform(t, runID, "deploy", rrel); code != 2 || !strings.Contains(out, "reserved_env_name") {
		t.Errorf("CLI deploy of records-restore at the live server: exit %d\n%s", code, out)
	}
	if code, b := nodeCall(t, http.MethodPost, "/v1/services/records-restore/deploy", runID, map[string]any{"manifest": restoreAtLive, "renderedHash": "sha256:not-rendered"}); code != 400 || !strings.Contains(string(b), "reserved_env_name") {
		t.Errorf("node deploy of records-restore at the live server: %d %s", code, b)
	}
	if code, b := nodeCall(t, http.MethodGet, "/v1/services/records-restore", runID, nil); code != 404 {
		t.Errorf("the refused deploy left records-restore state: %d %s", code, b)
	}
	t.Log("records-restore with DATABASE_HOST: postgres: refused by the CLI (exit 2) and the node (400 reserved_env_name); no state")

	if after := len(state(t, runID).Service.Releases); after != before {
		t.Errorf("a refused deploy made a release: %d releases, was %d", after, before)
	}

	for _, c := range cases {
		code, out := c.deploy()
		s := state(t, runID).Service
		last := s.Releases[len(s.Releases)-1]
		t.Logf("%s: exit %d; op %s %s %s; release %s %s(%s); serving %s; probe so far ok=%d failed=%d",
			c.name, code, s.Op.ID, s.Op.State, s.Op.ErrorCode, last.ReleaseID, last.Phase, last.FailureReason, s.Serving, p.ok.Load(), p.failed.Load())
		if code != 1 || s.Op.State != "failed" || s.Op.ErrorCode != c.reason || last.Phase != "failed" || last.FailureReason != c.reason {
			t.Errorf("%s: want a failed release with %s; exit %d\n%s", c.name, c.reason, code, out)
		}
		if s.Serving != good {
			t.Errorf("%s: serving %s, want %s still serving", c.name, s.Serving, good)
		}
	}
	// Rotation against the live database: the new release logs in as the
	// other member, which then is the only member that can log in.
	if code, out := platform(t, runID, "secret", "rotate", service, service+"-db-app"); code != 0 {
		t.Errorf("rotation: exit %d\n%s", code, out)
	}
	s := state(t, runID).Service
	last := s.Releases[len(s.Releases)-1]
	t.Logf("rotation: release %s %s %s; serving %s; probe so far ok=%d failed=%d", last.ReleaseID, last.Kind, last.Phase, s.Serving, p.ok.Load(), p.failed.Load())
	if last.Kind != "rotation" || s.Serving != last.ReleaseID {
		t.Errorf("rotation: last release %+v, serving %s", last, s.Serving)
	}
	checkDatabaseHygiene(t, "records_app_b")
	writeRecord(t, runID+"-after-rotation")

	close(p.stop)
	<-p.done
	t.Logf("probe: %d requests answered 200, %d failed", p.ok.Load(), p.failed.Load())
	if p.failed.Load() != 0 || p.ok.Load() == 0 {
		t.Errorf("the probe saw failures: %v", p.failures)
	}
	requireOwnReleases(t, runID)
	if code, out := platform(t, runID, "destroy", service); code != 0 {
		t.Fatalf("destroy: %s", out)
	}
}

// writeRecord creates a record through the proxy: the serving release can
// write with its login member.
func writeRecord(t *testing.T, key string) (rec struct {
	ID int64 `json:"id"`
}) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, proxyURL+"/v1/records", strings.NewReader(`{"probe":true}`))
	req.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("write a record: %v %v", err, statusOf(resp))
	}
	defer func() { _ = resp.Body.Close() }()
	_ = json.NewDecoder(resp.Body).Decode(&rec)
	return rec
}

// checkDatabaseHygiene asserts the node's role setup on the live database
// (CLAUDE.md, PostgreSQL privilege hygiene): nobody but the owner may create
// temporary objects, the application's login roles carry lock and statement
// timeouts, only the active member (login) can log in, and the app group
// cannot write the migrations table. It connects as platform_ops, the only
// role dev has.
func checkDatabaseHygiene(t *testing.T, login string) {
	t.Helper()
	pw, err := os.ReadFile("/secrets/ops/platform-ops")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig("host=postgres user=platform_ops dbname=records sslmode=disable connect_timeout=5")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Password = strings.TrimSpace(string(pw))
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("platform_ops cannot connect to the service database: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var appATemp, appBTemp, opsTemp, publicTemp bool
	if err := conn.QueryRow(ctx, `SELECT has_database_privilege('records_app_a', 'records', 'TEMPORARY'),
		has_database_privilege('records_app_b', 'records', 'TEMPORARY'),
		has_database_privilege('platform_ops', 'records', 'TEMPORARY'),
		EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
		        WHERE d.datname = 'records' AND a.grantee = 0 AND a.privilege_type = 'TEMPORARY')`).Scan(&appATemp, &appBTemp, &opsTemp, &publicTemp); err != nil {
		t.Fatal(err)
	}
	if appATemp || appBTemp || opsTemp || publicTemp {
		t.Errorf("TEMPORARY on database records: records_app_a=%v records_app_b=%v platform_ops=%v PUBLIC=%v, want all false", appATemp, appBTemp, opsTemp, publicTemp)
	}
	for _, role := range []string{"records_app_a", "records_app_b"} {
		var config []string
		var canLogin bool
		if err := conn.QueryRow(ctx, `SELECT coalesce(rolconfig, '{}'), rolcanlogin FROM pg_roles WHERE rolname = $1`, role).Scan(&config, &canLogin); err != nil {
			t.Fatal(err)
		}
		got := strings.Join(config, ",")
		if !strings.Contains(got, "lock_timeout=4s") || !strings.Contains(got, "statement_timeout=10s") {
			t.Errorf("%s settings %q, want lock_timeout=4s and statement_timeout=10s", role, got)
		}
		if canLogin != (role == login) {
			t.Errorf("%s rolcanlogin=%v; only %s should log in", role, canLogin, login)
		}
		t.Logf("%s settings: %s; rolcanlogin=%v", role, got, canLogin)
	}
	var groupWrites bool
	if err := conn.QueryRow(ctx, `SELECT has_table_privilege('records_app', 'public.schema_migrations', 'INSERT')
		OR has_table_privilege('records_app', 'public.schema_migrations', 'UPDATE')
		OR has_table_privilege('records_app', 'public.schema_migrations', 'DELETE')`).Scan(&groupWrites); err != nil {
		t.Fatal(err)
	}
	if groupWrites {
		t.Error("records_app may write public.schema_migrations; only the owner records schema versions")
	}
	t.Logf("TEMPORARY on database records: records_app_a=%v records_app_b=%v platform_ops=%v PUBLIC=%v; records_app writes schema_migrations=%v", appATemp, appBTemp, opsTemp, publicTemp, groupWrites)
}
