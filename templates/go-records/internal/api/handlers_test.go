package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"ch.local/cloud-developer-platform/templates/go-records/internal/api"
	"ch.local/cloud-developer-platform/templates/go-records/internal/store"
)

// fakeStore records every call. Create renders and keeps one receipt per key
// the way the real store does; block, when set, holds Create until closed.
type fakeStore struct {
	mu        sync.Mutex
	creates   []store.CreateRequest
	receipts  map[string]receipt
	nextID    int64
	readyErr  error
	createErr error
	block     chan struct{}
	entered   chan struct{}
}

type receipt struct {
	hash     string
	response []byte
}

func newFakeStore() *fakeStore { return &fakeStore{receipts: map[string]receipt{}} }

func (f *fakeStore) Create(_ context.Context, req store.CreateRequest) (store.CreateResult, error) {
	f.mu.Lock()
	f.creates = append(f.creates, req)
	block, entered, createErr := f.block, f.entered, f.createErr
	f.mu.Unlock()
	if createErr != nil {
		return store.CreateResult{}, createErr
	}
	if entered != nil {
		entered <- struct{}{}
	}
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.receipts[req.Key]; ok {
		if r.hash != req.Hash {
			return store.CreateResult{}, store.ErrConflict
		}
		return store.CreateResult{Replayed: true, Response: r.response}, nil
	}
	f.nextID++
	resp, err := req.Render(store.Record{ID: f.nextID, Payload: req.Payload, SchemaVersion: store.SchemaVersion, CreatedAt: time.Date(2026, 10, 12, 6, 0, 0, 0, time.UTC)})
	if err != nil {
		return store.CreateResult{}, err
	}
	f.receipts[req.Key] = receipt{req.Hash, resp}
	return store.CreateResult{Response: resp}, nil
}

func (f *fakeStore) Get(_ context.Context, id int64) (store.Record, error) {
	if id == 42 {
		return store.Record{ID: 42, Payload: []byte(`{"n":1}`), SchemaVersion: store.SchemaVersion, CreatedAt: time.Date(2026, 10, 12, 6, 0, 0, 0, time.UTC)}, nil
	}
	return store.Record{}, store.ErrNotFound
}

func (f *fakeStore) Ready(context.Context) error { return f.readyErr }

func (f *fakeStore) createCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.creates)
}

type harness struct {
	t      *testing.T
	store  *fakeStore
	public http.Handler
	admin  http.Handler
	reg    *prometheus.Registry
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	fs := newFakeStore()
	reg := prometheus.NewRegistry()
	srv := api.New(fs, reg)
	return &harness{t: t, store: fs, public: srv.Handler(), admin: srv.AdminHandler(), reg: reg}
}

func (h *harness) do(handler http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func (h *harness) post(key, body string) *httptest.ResponseRecorder {
	return h.do(h.public, http.MethodPost, "/v1/records", key, body)
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

func TestCreateReturnsReceiptAndCanonicalHash(t *testing.T) {
	h := newHarness(t)
	rec := h.post("run1-1", `{ "b": 2, "a": 1 }`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	sum := sha256.Sum256([]byte("POST\n/v1/records\n" + `{"a":1,"b":2}`))
	req := h.store.creates[0]
	if req.Hash != hex.EncodeToString(sum[:]) || string(req.Payload) != `{"a":1,"b":2}` || req.Key != "run1-1" {
		t.Fatalf("store got key %q hash %s payload %s", req.Key, req.Hash, req.Payload)
	}
	var body struct {
		ID             int64  `json:"id"`
		SchemaVersion  int    `json:"schemaVersion"`
		CreatedAt      string `json:"createdAt"`
		IdempotencyKey string `json:"idempotencyKey"`
		RequestHash    string `json:"requestHash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ID != 1 || body.SchemaVersion != store.SchemaVersion || body.IdempotencyKey != "run1-1" || body.RequestHash != req.Hash || body.CreatedAt == "" {
		t.Fatalf("receipt %+v", body)
	}
	if rec.Header().Get("Idempotent-Replay") != "" {
		t.Fatal("first write marked as a replay")
	}
}

func TestReplayAndConflict(t *testing.T) {
	h := newHarness(t)
	first := h.post("k", `{"a":1}`)
	again := h.post("k", `{"a" : 1}`)
	if again.Code != http.StatusCreated || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("replay: status %d, body %s, header %q; first body %s", again.Code, again.Body, again.Header().Get("Idempotent-Replay"), first.Body)
	}
	conflict := h.post("k", `{"a":2}`)
	if conflict.Code != http.StatusConflict || errorCode(t, conflict) != "idempotency_conflict" {
		t.Fatalf("conflict: status %d, body %s", conflict.Code, conflict.Body)
	}
}

// Requests that fail validation never reach the store.
func TestInvalidWritesCreateNothing(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		key, body, code string
		status          int
	}{
		{"", `{"a":1}`, "missing_idempotency_key", 400},
		{"has space", `{"a":1}`, "invalid_idempotency_key", 400},
		{strings.Repeat("k", 129), `{"a":1}`, "invalid_idempotency_key", 400},
		{"k1", `{"a":1.5}`, "invalid_json", 400},
		{"k2", "{\"a\":\"\xff\"}", "invalid_json", 400},
		{"k3", `[1,2]`, "invalid_payload", 400},
		{"k4", `{"a":"` + strings.Repeat("x", api.MaxBodyBytes) + `"}`, "body_too_large", 413},
	}
	for _, c := range cases {
		rec := h.post(c.key, c.body)
		if rec.Code != c.status || errorCode(t, rec) != c.code {
			t.Errorf("key %q: status %d body %s, want %d %s", c.key, rec.Code, rec.Body, c.status, c.code)
		}
	}
	if n := h.store.createCount(); n != 0 {
		t.Fatalf("store.Create called %d times", n)
	}
}

func TestGet(t *testing.T) {
	h := newHarness(t)
	if rec := h.do(h.public, http.MethodGet, "/v1/records/42", "", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"payload":{"n":1}`) {
		t.Fatalf("GET 42: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do(h.public, http.MethodGet, "/v1/records/7", "", ""); rec.Code != 404 || errorCode(t, rec) != "not_found" {
		t.Fatalf("GET 7: %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{"abc", "0", "-1", "99999999999999999999"} {
		if rec := h.do(h.public, http.MethodGet, "/v1/records/"+id, "", ""); rec.Code != 400 || errorCode(t, rec) != "invalid_id" {
			t.Errorf("GET %s: %d %s", id, rec.Code, rec.Body)
		}
	}
}

// A closed write gate refuses writes with 503 and Retry-After; reads go on.
func TestWriteGate(t *testing.T) {
	h := newHarness(t)
	if rec := h.do(h.admin, http.MethodPost, "/admin/write-gate", "", `{"open":false}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"open":false`) {
		t.Fatalf("close gate: %d %s", rec.Code, rec.Body)
	}
	rec := h.post("k", `{"a":1}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" || errorCode(t, rec) != "write_gate_closed" {
		t.Fatalf("write with gate closed: %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	if rec := h.do(h.public, http.MethodGet, "/v1/records/42", "", ""); rec.Code != 200 {
		t.Fatalf("read with gate closed: %d", rec.Code)
	}
	if h.store.createCount() != 0 {
		t.Fatal("a write reached the store with the gate closed")
	}
	if rec := h.do(h.admin, http.MethodPost, "/admin/write-gate", "", `{"open":true}`); rec.Code != 200 {
		t.Fatalf("open gate: %d", rec.Code)
	}
	if rec := h.post("k", `{"a":1}`); rec.Code != 201 {
		t.Fatalf("write with gate open: %d", rec.Code)
	}
	for _, body := range []string{``, `{}`, `{"open":"no"}`, `{"open":true,"x":1}`} {
		if rec := h.do(h.admin, http.MethodPost, "/admin/write-gate", "", body); rec.Code != 400 {
			t.Errorf("gate body %q: %d", body, rec.Code)
		}
	}
}

// A write counts as in flight from before the gate check until it finishes,
// so closing the gate and waiting for zero drains every accepted write.
func TestInflightCountsAcceptedWrites(t *testing.T) {
	h := newHarness(t)
	h.store.block = make(chan struct{})
	h.store.entered = make(chan struct{}, 1)
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- h.post("k", `{"a":1}`) }()
	<-h.store.entered
	inflight := func() string {
		return h.do(h.admin, http.MethodGet, "/admin/inflight", "", "").Body.String()
	}
	if got := inflight(); !strings.Contains(got, `"inflight":1`) {
		t.Fatalf("during a write: %s", got)
	}
	h.do(h.admin, http.MethodPost, "/admin/write-gate", "", `{"open":false}`)
	if rec := h.post("k2", `{"a":2}`); rec.Code != 503 {
		t.Fatalf("second write with gate closed: %d", rec.Code)
	}
	if got := inflight(); !strings.Contains(got, `"inflight":1`) {
		t.Fatalf("a refused write changed the count: %s", got)
	}
	close(h.store.block)
	if rec := <-done; rec.Code != 201 {
		t.Fatalf("held write: %d %s", rec.Code, rec.Body)
	}
	if got := inflight(); !strings.Contains(got, `"inflight":0`) || !strings.Contains(got, `"writeGateOpen":false`) {
		t.Fatalf("after the write: %s", got)
	}
}

func TestReadiness(t *testing.T) {
	h := newHarness(t)
	if rec := h.do(h.public, http.MethodGet, "/readyz", "", ""); rec.Code != 200 {
		t.Fatalf("ready store: %d %s", rec.Code, rec.Body)
	}
	for err, reason := range map[error]string{
		fmt.Errorf("dial: %w", store.ErrUnavailable):         "database_unreachable",
		fmt.Errorf("version 0: %w", store.ErrSchemaMismatch): "schema_mismatch",
	} {
		h.store.readyErr = err
		rec := h.do(h.public, http.MethodGet, "/readyz", "", "")
		if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"reason":"`+reason+`"`) {
			t.Errorf("%v: %d %s", err, rec.Code, rec.Body)
		}
	}
	if rec := h.do(h.public, http.MethodGet, "/healthz", "", ""); rec.Code != 200 {
		t.Fatalf("healthz: %d", rec.Code)
	}
}

// A database that cannot be reached is a 503 the client may retry; any
// other store failure is a 500. Neither leaks the error text.
func TestStoreErrorsMapToStatus(t *testing.T) {
	for err, want := range map[error]struct {
		status int
		code   string
	}{
		fmt.Errorf("acquire: connection refused: %w", store.ErrUnavailable): {503, "database_unavailable"},
		fmt.Errorf("unexpected: secret detail"):                             {500, "internal_error"},
	} {
		h := newHarness(t)
		h.store.createErr = err
		rec := h.post("k", `{"a":1}`)
		if rec.Code != want.status || errorCode(t, rec) != want.code || strings.Contains(rec.Body.String(), "detail") || strings.Contains(rec.Body.String(), "refused") {
			t.Errorf("%v: %d %s, want %d %s", err, rec.Code, rec.Body, want.status, want.code)
		}
	}
}

func TestMetrics(t *testing.T) {
	h := newHarness(t)
	h.post("m1", `{"a":1}`)
	h.post("", `{"a":1}`)
	h.do(h.public, http.MethodGet, "/v1/records/42", "", "")
	rec := h.do(h.public, http.MethodGet, "/metrics", "", "")
	body, _ := io.ReadAll(rec.Body)
	for _, want := range []string{
		`records_http_requests_total{code="201",route="POST /v1/records"} 1`,
		`records_http_requests_total{code="400",route="POST /v1/records"} 1`,
		`records_http_requests_total{code="200",route="GET /v1/records/{id}"} 1`,
		`records_http_request_duration_seconds_bucket{route="POST /v1/records",le="0.25"}`,
		`records_inflight_writes 0`,
		`records_write_gate_open 1`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
}

// Unknown paths and wrong methods answer in the same JSON shape as every
// other error, on both listeners.
func TestRoutingErrorsAreJSON(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct {
		handler      http.Handler
		method, path string
		status       int
		code, allow  string
	}{
		{h.public, http.MethodGet, "/nope", 404, "not_found", ""},
		{h.public, http.MethodDelete, "/v1/records", 405, "method_not_allowed", "POST"},
		{h.public, http.MethodPost, "/readyz", 405, "method_not_allowed", "GET, HEAD"},
		{h.admin, http.MethodGet, "/admin/write-gate", 405, "method_not_allowed", "POST"},
		{h.admin, http.MethodGet, "/v1/records/42", 404, "not_found", ""},
	} {
		rec := h.do(c.handler, c.method, c.path, "", "")
		if rec.Code != c.status || rec.Header().Get("Content-Type") != "application/json" || errorCode(t, rec) != c.code || rec.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s: %d %q Allow=%q %s", c.method, c.path, rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Allow"), rec.Body)
		}
	}
}
