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
	for _, name := range []string{"records-db-app-a", "records-db-app-b", "records-db-owner", "records-api-key", "billing-api-key", "node-admin-token"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Engine: e, Leases: NewLeases(t.TempDir(), time.Minute), Secrets: NewSecrets(dir, dir, t.TempDir(), "postgres"),
		Services: []string{"records", "records-restore"}, Token: func() (string, error) { return "tok", nil }}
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
	code, out := call(t, srv, "GET", "/v1/secrets/records-api-key", "tok", "")
	if code != 200 || out["version"] != float64(1) || strings.Contains(jsonString(out), `"x"`) {
		t.Fatalf("existing secret: %d %v", code, out)
	}
	if code, _ := call(t, srv, "GET", "/v1/secrets/missing", "tok", ""); code != 404 {
		t.Fatalf("missing secret: %d", code)
	}
	// A pair answers its active member's role name, never a value.
	if code, out := call(t, srv, "GET", "/v1/secrets/records-db-app", "tok", ""); code != 200 || out["activeMember"] != "records_app_a" || strings.Contains(jsonString(out), `"x"`) {
		t.Fatalf("pair: %d %v", code, out)
	}
}

// The endpoint never confirms an owner credential, one member of a pair,
// or a secret no service of the node may reference, even when it exists.
func TestSecretEndpointHidesOwnerAndMemberSecrets(t *testing.T) {
	srv, _, _ := newTestAPI(t)
	for _, name := range []string{"records-db-owner", "records-db-app-a", "records-db-app-b", "billing-api-key", "node-admin-token"} {
		if code, out := call(t, srv, "GET", "/v1/secrets/"+name, "tok", ""); code != 404 || out["error"] != "secret_not_found" {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
}

// The live reproduction of the review: a manifest that hands the owner
// credential to a release is refused by the node, whatever the CLI did.
func TestNodeRefusesOwnerAndForeignSecretReferences(t *testing.T) {
	srv, e, _ := newTestAPI(t)
	for _, ref := range []string{"records-db-owner", "records-db-app-a", "records-restore-db-app", "records-restore-api-key"} {
		m := strings.Replace(goodManifest, "DATABASE_PASSWORD_FILE: secret://records-db-app", "OWNER_PW_FILE: secret://"+ref, 1)
		code, out := call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(m))
		if code != 400 || (out["error"] != "invalid_manifest" && out["error"] != "secret_not_allowed") {
			t.Fatalf("%s: %d %v", ref, code, out)
		}
	}
	e.Wait()
	if svc, _ := e.store.Load("records"); svc != nil {
		t.Fatalf("a refused deploy left state: %s", phases(svc))
	}
}

func TestRequestBodiesAreStrict(t *testing.T) {
	srv, _, _ := newTestAPI(t)
	for _, body := range []string{
		`{"runId":"a","runId":"b","owner":"x"}`,
		`{"runId":"a","owner":"x"} {}`,
		`{"runId":"a","owner":"x","extra":1}`,
		"{\"runId\":\"a\xff\",\"owner\":\"x\"}",
	} {
		if code, _ := call(t, srv, "POST", "/v1/lease", "tok", body); code != 400 {
			t.Fatalf("%q: %d", body, code)
		}
	}
}

func TestImageEndpointRecordsOnlyTheServiceImages(t *testing.T) {
	srv, e, _ := newTestAPI(t)
	body := func(repo, variant string) string {
		return `{"digest":"` + goodDigest + `","repository":"` + repo + `","variant":"` + variant + `"}`
	}
	for _, b := range []string{
		body("registry:5000/ch/base", ""),
		body("registry:5000/ch/records-restore", ""),
		body("elsewhere:5000/ch/records", ""),
		body("registry:5000/ch/records-drillbad", ""),
		body("registry:5000/ch/records", "drillbad"),
	} {
		if code, out := call(t, srv, "POST", "/v1/services/records/images", "tok", b); code != 400 || out["error"] != "image_not_allowed" {
			t.Fatalf("%s: %d %v", b, code, out)
		}
	}
	if code, out := call(t, srv, "POST", "/v1/services/records/images", "tok", `{"digest":"sha256:x","repository":"registry:5000/ch/records","variant":""}`); code != 400 {
		t.Fatalf("bad digest: %d %v", code, out)
	}
	// The record is saved before the answer: no wait.
	if code, out := call(t, srv, "POST", "/v1/services/records/images", "tok", body("registry:5000/ch/records", "")); code != 200 || out["state"] != OpSucceeded {
		t.Fatalf("own image: %d %v", code, out)
	}
	if code, _ := call(t, srv, "POST", "/v1/services/records/images", "tok", body("registry:5000/ch/records-drillbad", "drillbad")); code != 200 {
		t.Fatalf("drill image: %d", code)
	}
	if svc, _ := e.store.Load("records"); svc == nil || len(svc.Images) != 2 {
		t.Fatalf("recorded images: %+v", svc)
	}
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestWriteGateNeedsAServingRelease(t *testing.T) {
	srv, _, _ := newTestAPI(t)
	if code, out := call(t, srv, "POST", "/v1/services/records/write-gate", "tok", `{"open":false}`); code != 409 || out["error"] != "not_serving" {
		t.Fatalf("write gate without a serving release: %d %v", code, out)
	}
	if code, _ := call(t, srv, "POST", "/v1/services/records/write-gate", "tok", `{"open":"no"}`); code != 400 {
		t.Fatalf("bad body: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/v1/services/records/inflight", "", ""); code != 401 {
		t.Fatalf("inflight without the token: %d", code)
	}
}

// ID87: a manifest that sets the database endpoint is refused by the node,
// whatever the CLI did, and leaves no state.
func TestNodeRefusesADatabaseEndpointInTheManifest(t *testing.T) {
	srv, e, _ := newTestAPI(t)
	for _, name := range []string{"DATABASE_HOST", "DATABASE_PORT", "DATABASE_NAME"} {
		m := strings.Replace(goodManifest, "secretRefs:\n", "env:\n  "+name+": postgres\nsecretRefs:\n", 1)
		code, out := call(t, srv, "POST", "/v1/services/records/deploy", "tok", deployBodyOf(m))
		if code != 400 || out["error"] != "invalid_manifest" || !strings.Contains(jsonString(out), "reserved_env_name") {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	e.Wait()
	if svc, _ := e.store.Load("records"); svc != nil {
		t.Fatal("a refused deploy left state")
	}
}
