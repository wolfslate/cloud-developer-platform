package node

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodManifest = `contractVersion: platform.ch/v1
serviceId: records
image: registry:5000/ch/records@sha256:1111111111111111111111111111111111111111111111111111111111111111
port: 8080
readinessPath: /readyz
resources:
  requests: {cpu: 100m, memory: 64Mi}
  limits: {cpu: 250m, memory: 128Mi}
secretRefs:
  DATABASE_PASSWORD_FILE: secret://records-db-app
telemetry:
  metricsPath: /metrics
`

func newTestAPI(t *testing.T) (*httptest.Server, *Engine, *fakeRuntime) {
	t.Helper()
	e, rt, _ := newTestEngine(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "records-db-app-a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := &API{Engine: e, Leases: NewLeases(t.TempDir(), time.Minute), Secrets: NewSecrets(dir, dir, t.TempDir(), "postgres"),
		Services: []string{"records"}, Token: func() (string, error) { return "tok", nil }}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return srv, e, rt
}

func call(t *testing.T, srv *httptest.Server, method, path, token, body string, header ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func deployBodyOf(manifest string) string {
	b, _ := json.Marshal(map[string]any{"manifest": manifest, "renderedHash": "sha256:x"})
	return string(b)
}

func TestAPINeedsTheToken(t *testing.T) {
	srv, _, _ := newTestAPI(t)
	for _, tok := range []string{"", "wrong"} {
		if code, out := call(t, srv, "POST", "/v1/services/records/deploy", tok, deployBodyOf(goodManifest)); code != 401 || out["error"] != "unauthorized" {
			t.Fatalf("token %q: %d %v", tok, code, out)
		}
	}
	if code, _ := call(t, srv, "GET", "/healthz", "", ""); code != 200 {
		t.Fatalf("healthz: %d", code)
	}
}

// A deploy sent straight to the node is validated there too (KTD1).
func TestNodeRevalidatesDeploys(t *testing.T) {
	srv, _, rt := newTestAPI(t)
	inline := strings.Replace(goodManifest, "secretRefs:", "env:\n  DB_PASSWORD: plaintext\nsecretRefs:", 1)
	tagged := strings.Replace(goodManifest, "@sha256:1111111111111111111111111111111111111111111111111111111111111111", ":latest", 1)
	for name, m := range map[string]string{"inline secret": inline, "tag": tagged} {
		code, out := call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(m))
		if code != 400 || out["error"] != "invalid_manifest" {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		if strings.Contains(strings.ToLower(jsonString(out)), "plaintext") {
			t.Fatalf("%s: the answer repeats the value: %v", name, out)
		}
	}
	if code, out := call(t, srv, "POST", "/v1/services/other/deploy", "tok", deployBodyOf(goodManifest)); code != 400 || out["error"] != "unknown_service" {
		t.Fatalf("unknown service: %d %v", code, out)
	}
	if len(rt.calls) != 0 {
		t.Fatalf("an invalid deploy reached the runtime: %v", rt.calls)
	}
}

func TestDeployIsAcceptedAndConflictsAndLeases(t *testing.T) {
	srv, e, rt := newTestAPI(t)
	rt.block = make(chan struct{})
	code, op := call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(goodManifest))
	if code != 202 || op["state"] != "running" {
		t.Fatalf("deploy: %d %v", code, op)
	}
	code, out := call(t, srv, "POST", "/v1/services/records/rollback", "tok", "")
	if code != 409 || out["holder"] != op["id"] {
		t.Fatalf("rollback during deploy: %d %v", code, out)
	}
	if code, st := call(t, srv, "GET", "/v1/services/records", "tok", ""); code != 200 || !strings.Contains(jsonString(st), `"state":"running"`) {
		t.Fatalf("status during deploy: %d %v", code, st)
	}
	close(rt.block)
	e.Wait()

	if code, _ := call(t, srv, "POST", "/v1/lease", "tok", `{"runId":"run-1","owner":"demo"}`); code != 200 {
		t.Fatalf("lease: %d", code)
	}
	code, out = call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(goodManifest))
	if code != 423 || !strings.Contains(jsonString(out), "run-1") {
		t.Fatalf("deploy without the run ID while leased: %d %v", code, out)
	}
	if code, _ := call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(goodManifest), "X-Run-ID", "run-1"); code != 202 {
		t.Fatalf("deploy by the holder: %d", code)
	}
	e.Wait()
}

func TestSecretEndpointNeverReturnsTheValue(t *testing.T) {
	srv, _, _ := newTestAPI(t)
	code, out := call(t, srv, "GET", "/v1/secrets/records-db-app-a", "tok", "")
	if code != 200 || out["version"] != float64(1) || strings.Contains(jsonString(out), `"x"`) {
		t.Fatalf("existing secret: %d %v", code, out)
	}
	if code, _ := call(t, srv, "GET", "/v1/secrets/missing", "tok", ""); code != 404 {
		t.Fatalf("missing secret: %d", code)
	}
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
