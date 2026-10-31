package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeNode answers the admin API and counts calls.
type fakeNode struct {
	calls  atomic.Int32
	deploy func(w http.ResponseWriter, r *http.Request)
}

func newFakeNode(t *testing.T, f *fakeNode) *nodeClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/deploy") && f.deploy != nil:
			f.deploy(w, r)
		case strings.HasPrefix(r.URL.Path, "/v1/services/records"):
			_, _ = w.Write([]byte(statusJSON))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newNodeClient()
	c.url, c.tokenFile = srv.URL, tok
	return c
}

const statusJSON = `{"service":{"id":"records","serving":"records/r2","releases":[
 {"releaseId":"records/r1","kind":"deploy","phase":"superseded","imageDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaa","manifestHash":"sha256:m1","renderedHash":"sha256:h1","slot":"a","timestamps":{}},
 {"releaseId":"records/r2","kind":"deploy","phase":"serving","imageDigest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbb","manifestHash":"sha256:m2","renderedHash":"sha256:h2","configRevision":"sha256:c2","slot":"b","timestamps":{},
  "manifest":{"resources":{"requests":{"cpu":"100m","memory":"64Mi"},"limits":{"cpu":"250m","memory":"128Mi"}}}},
 {"releaseId":"records/r3","kind":"deploy","phase":"running","timestamps":{}}],
 "op":{"id":"op-9","kind":"deploy","state":"running","releaseId":"records/r3"}},
 "proxyTarget":"http://127.0.0.1:20002","notes":{"resources":"declared, not enforced (local node)","credentials":"not isolated (local node)"}}`

func testApp(t *testing.T, node *nodeClient) app {
	t.Helper()
	return app{resolver: &stubResolver{}, node: node,
		chartDir:  filepath.Join("..", "..", "deploy", "helm", "records-service"),
		schemaDir: filepath.Join("..", "..", "deploy", "helm", "schemas"), root: filepath.Join("..", "..")}
}

func runApp(a app, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := a.run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// An invalid manifest, or one whose chart fails to render or validate,
// exits 2 and the node receives nothing.
func TestDeployRefusesBeforeTheNode(t *testing.T) {
	f := &fakeNode{}
	a := testApp(t, newFakeNode(t, f))
	if code, _, errOut := runApp(a, "deploy", manifestFixture("policy", "inline_secret--env-password.yaml")); code != exitInvalidInput || !strings.Contains(errOut, "inline_secret") {
		t.Fatalf("invalid manifest: %d %s", code, errOut)
	}
	brokenChart := t.TempDir()
	copyDir(t, a.chartDir, brokenChart)
	p := filepath.Join(brokenChart, "templates", "deployment.yaml")
	b, _ := os.ReadFile(p)
	_ = os.WriteFile(p, []byte(strings.Replace(string(b), "replicas: 1", "replicas: {{ .Values.nope.missing }}", 1)), 0o644)
	a.chartDir = brokenChart
	if code, _, errOut := runApp(a, "deploy", manifestFixture("valid", "full.yaml")); code != exitInvalidInput || !strings.Contains(errOut, "helm render failed") {
		t.Fatalf("render failure: %d %s", code, errOut)
	}
	if n := f.calls.Load(); n != 0 {
		t.Fatalf("the node received %d requests", n)
	}
}

func TestDeployWhileBusyExits4AndNamesTheHolder(t *testing.T) {
	f := &fakeNode{deploy: func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "operation_in_progress", "message": "busy", "holder": "op-7"})
	}}
	a := testApp(t, newFakeNode(t, f))
	code, _, errOut := runApp(a, "deploy", manifestFixture("valid", "full.yaml"))
	if code != exitLocked || !strings.Contains(errOut, "op-7") {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
}

// status shows the serving release's digest, manifest hash, Helm hash and
// phase, and a running operation, without waiting for it.
func TestStatusOutput(t *testing.T) {
	a := testApp(t, newFakeNode(t, &fakeNode{}))
	code, out, errOut := runApp(a, "status", "records")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	for _, want := range []string{"serving: records/r2 phase serving", "digest sha256:bbbbbbbbbbbbbbbbbbbbbbbb", "manifest sha256:m2", "helm sha256:h2",
		"operation op-9 deploy running release records/r3", "not enforced (local node)", "not isolated (local node)"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestCreateCopiesAndRewritesWithoutOverwriting(t *testing.T) {
	root := t.TempDir()
	copyDir(t, filepath.Join("..", "..", templateDir), filepath.Join(root, templateDir))
	a := app{root: root}
	if code, _, errOut := runApp(a, "create", "billing"); code != 0 {
		t.Fatalf("create: %d %s", code, errOut)
	}
	dst := filepath.Join(root, "services", "billing")
	err := filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "templates/go-records") {
			t.Errorf("%s still imports the template", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := os.ReadFile(filepath.Join(dst, "service.yaml"))
	for _, want := range []string{"serviceId: billing\n", "DATABASE_NAME: billing\n", "secret://billing-db-app", "registry:5000/ch/billing@sha256:0000"} {
		if !strings.Contains(string(m), want) {
			t.Errorf("manifest lacks %q", want)
		}
	}
	if code, _, errOut := runApp(a, "create", "billing"); code != exitInvalidInput || !strings.Contains(errOut, "not overwriting") {
		t.Fatalf("second create: %d %s", code, errOut)
	}
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Node text reaches the terminal escaped: a hostile or broken node cannot
// put a bidi override or an escape sequence on the operator's screen.
func TestNodeTextIsEscaped(t *testing.T) {
	bidi := string(rune(0x202e))
	f := &fakeNode{deploy: func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "operation_in_progress", "message": "busy\x1b[2J" + bidi, "holder": "op-7" + bidi})
	}}
	a := testApp(t, newFakeNode(t, f))
	_, _, errOut := runApp(a, "deploy", manifestFixture("valid", "full.yaml"))
	if strings.ContainsAny(errOut, "\x1b"+bidi) || !strings.Contains(errOut, `busy\u{001B}[2J\u{202E}`) {
		t.Fatalf("stderr %q", errOut)
	}
	var out strings.Builder
	printJSON(&out, map[string]string{"name": "x" + bidi})
	if strings.Contains(out.String(), bidi) || !strings.Contains(out.String(), "x"+`\`+"u202e") {
		t.Fatalf("printJSON %q", out.String())
	}
}

func TestStatusShowsTheRunOfEachRelease(t *testing.T) {
	a := testApp(t, newFakeNode(t, &fakeNode{}))
	statusWithRun := strings.Replace(statusJSON, `"releaseId":"records/r1",`, `"releaseId":"records/r1","runId":"demo-1",`, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(statusWithRun)) }))
	t.Cleanup(srv.Close)
	a.node.url = srv.URL
	if _, out, _ := runApp(a, "status", "records"); !strings.Contains(out, "records/r1 deploy superseded run demo-1") {
		t.Fatalf("status:\n%s", out)
	}
}

func TestInventoryMergeGivesRetainedEntriesARemovalCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	node := write("node.json", `{"services":[],"destroyed":[{"service":"records","steps":[
		{"kind":"registry-manifest","name":"registry:5000/ch/base@sha256:x","state":"retained","detail":"not in the service's repository"},
		{"kind":"database","name":"records","state":"retained","detail":"the node did not create role:records_owner"}]}],"releaseDirs":[]}`)
	long := `{"kind":"volume","name":"` + strings.Repeat("v", 70000) + `"}`
	before := write("before.jsonl", long+"\n")
	after := write("after.jsonl", "")
	entries, err := mergeInventory(node, before, after, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries[:2] {
		if e.Status != "retained" || e.Removal == "" {
			t.Fatalf("entry %+v", e)
		}
	}
	if len(entries) != 3 || entries[2].Status != "owned-removed" {
		t.Fatalf("entries %+v", entries)
	}
	if _, err := mergeInventory(node, write("dup.jsonl", `{"kind":"a","kind":"b","name":"c"}`+"\n"), after, ""); err == nil {
		t.Fatal("accepted a duplicate key")
	}
}
