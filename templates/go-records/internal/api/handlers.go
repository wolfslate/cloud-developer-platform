// Package api serves the record service's HTTP endpoints.
//
// Public listener (LISTEN_ADDR): POST /v1/records, GET /v1/records/{id},
// GET /healthz, GET /readyz, GET /metrics. Admin listener (ADMIN_ADDR, bound
// to loopback; only the local node reaches it): POST /admin/write-gate and
// GET /admin/inflight, which the restore drill uses to drain writes.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"ch.local/cloud-developer-platform/templates/go-records/internal/canonjson"
	"ch.local/cloud-developer-platform/templates/go-records/internal/faults"
	"ch.local/cloud-developer-platform/templates/go-records/internal/store"
)

// MaxBodyBytes caps a write's body.
const MaxBodyBytes = 64 << 10

// Deadlines for the store, so a stuck lock or database cannot pin a request,
// its in-flight count and a pool connection indefinitely.
const (
	createTimeout = 5 * time.Second
	readTimeout   = 2 * time.Second
)

const createPath = "/v1/records"

var idempotencyKey = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// Store is what the handlers need from storage.
type Store interface {
	Create(ctx context.Context, req store.CreateRequest) (store.CreateResult, error)
	Get(ctx context.Context, id int64) (store.Record, error)
	Ready(ctx context.Context) error
}

// Server holds the handlers' shared state.
type Server struct {
	store    Store
	faults   *faults.Injector
	gateOpen atomic.Bool
	inflight atomic.Int64

	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	registry prometheus.Gatherer
}

// New returns a server with the write gate open, registering its metrics in
// reg.
func New(s Store, reg *prometheus.Registry) *Server {
	srv := &Server{
		store:  s,
		faults: faults.New(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "records_http_requests_total", Help: "HTTP requests by route and status code.",
		}, []string{"route", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "records_http_request_duration_seconds",
			Help:    "HTTP request latency by route.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
		}, []string{"route"}),
		registry: reg,
	}
	srv.gateOpen.Store(true)
	reg.MustRegister(srv.requests, srv.duration,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "records_inflight_writes", Help: "Writes accepted and not yet answered."},
			func() float64 { return float64(srv.inflight.Load()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "records_write_gate_open", Help: "1 when writes are accepted."},
			func() float64 {
				if srv.gateOpen.Load() {
					return 1
				}
				return 0
			}),
	)
	return srv
}

// Handler is the public listener's handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+createPath, s.create)
	mux.HandleFunc("GET /v1/records/{id}", s.get)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) })
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{}))
	return s.instrument(jsonRouting(mux))
}

// AdminHandler is the admin listener's handler.
func (s *Server) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /admin/write-gate", s.setWriteGate)
	mux.HandleFunc("GET /admin/inflight", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"inflight": s.inflight.Load(), "writeGateOpen": s.gateOpen.Load()})
	})
	return jsonRouting(mux)
}

// jsonRouting answers unknown paths (404) and wrong methods (405, with the
// mux's Allow header) in the same JSON error shape as every handler.
func jsonRouting(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		probe := &routeProbe{header: http.Header{}, status: http.StatusNotFound}
		h.ServeHTTP(probe, r)
		if probe.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", probe.header.Get("Allow"))
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "this path does not accept "+r.Method)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
}

// routeProbe captures what the mux's own 404/405 handler would send.
type routeProbe struct {
	header http.Header
	status int
}

func (p *routeProbe) Header() http.Header         { return p.header }
func (p *routeProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *routeProbe) WriteHeader(code int)        { p.status = code }

// instrument counts requests and latency per route pattern.
func (s *Server) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		s.requests.WithLabelValues(route, strconv.Itoa(rec.status)).Inc()
		s.duration.WithLabelValues(route).Observe(time.Since(start).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// create handles POST /v1/records. A write counts as in flight before the
// gate is checked, so once the gate is closed and the count reaches zero, no
// accepted write is still running.
func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	s.inflight.Add(1)
	defer s.inflight.Add(-1)
	if !s.gateOpen.Load() {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "write_gate_closed", "writes are paused")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	switch {
	case key == "":
		writeError(w, http.StatusBadRequest, "missing_idempotency_key", "send an Idempotency-Key header")
		return
	case !idempotencyKey.MatchString(key):
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key must be 1-128 characters of A-Z a-z 0-9 . _ : -")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the body is over 64 KiB")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_body", "could not read the body")
		return
	}
	payload, err := canonjson.Canonical(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if payload[0] != '{' {
		writeError(w, http.StatusBadRequest, "invalid_payload", "the body must be a JSON object")
		return
	}
	if s.faults.Fail() {
		writeError(w, http.StatusInternalServerError, "injected_fault", "drill fault")
		return
	}

	hash := requestHash(r.Method, createPath, payload)
	ctx, cancel := context.WithTimeout(r.Context(), createTimeout)
	defer cancel()
	result, err := s.store.Create(ctx, store.CreateRequest{
		Key: key, Hash: hash, Payload: payload,
		Render: func(rec store.Record) ([]byte, error) {
			return json.Marshal(receiptBody{
				ID: rec.ID, SchemaVersion: rec.SchemaVersion, CreatedAt: rec.CreatedAt.UTC().Format(time.RFC3339Nano),
				IdempotencyKey: key, RequestHash: hash,
			})
		},
	})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "this Idempotency-Key was used with a different request")
		return
	case errors.Is(err, store.ErrTimeout):
		// Typically another request with the same key still holds it; the
		// client should retry, and will get that request's receipt.
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "write_timeout", "the write did not finish in time; retry with the same Idempotency-Key")
		return
	case err != nil:
		storeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if result.Replayed {
		w.Header().Set("Idempotent-Replay", "true")
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(result.Response)
}

// requestHash is SHA-256 over method, path and canonical body (KTD10).
func requestHash(method, path string, canonicalBody []byte) string {
	h := sha256.New()
	h.Write([]byte(method + "\n" + path + "\n"))
	h.Write(canonicalBody)
	return hex.EncodeToString(h.Sum(nil))
}

type receiptBody struct {
	ID             int64  `json:"id"`
	SchemaVersion  int    `json:"schemaVersion"`
	CreatedAt      string `json:"createdAt"`
	IdempotencyKey string `json:"idempotencyKey"`
	RequestHash    string `json:"requestHash"`
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid_id", "the record ID is a positive integer")
		return
	}
	if s.faults.Fail() {
		writeError(w, http.StatusInternalServerError, "injected_fault", "drill fault")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	rec, err := s.store.Get(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no record with this ID")
		return
	case err != nil:
		storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ID            int64           `json:"id"`
		Payload       json.RawMessage `json:"payload"`
		SchemaVersion int             `json:"schemaVersion"`
		CreatedAt     string          `json:"createdAt"`
	}{rec.ID, rec.Payload, rec.SchemaVersion, rec.CreatedAt.UTC().Format(time.RFC3339Nano)})
}

// ready answers 200 only when the database answers within one second and is
// at the binary's schema version (KTD10).
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	err := s.store.Ready(ctx)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ready": true, "schemaVersion": store.SchemaVersion})
	case errors.Is(err, store.ErrSchemaMismatch):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false, "reason": "schema_mismatch"})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false, "reason": "database_unreachable"})
	}
}

func (s *Server) setWriteGate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Open *bool `json:"open"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Open == nil {
		writeError(w, http.StatusBadRequest, "invalid_body", `send {"open": true} or {"open": false}`)
		return
	}
	s.gateOpen.Store(*req.Open)
	slog.Info("write gate changed", "open", *req.Open)
	writeJSON(w, http.StatusOK, map[string]bool{"open": *req.Open})
}

// storeError answers a store failure without exposing its text: 503 when the
// database could not be reached, 500 otherwise.
func storeError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("store error", "route", r.Pattern, "error", err)
	if errors.Is(err, store.ErrUnavailable) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "the database is unavailable")
		return
	}
	writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		status, buf = http.StatusInternalServerError, *bytes.NewBufferString(`{"error":"internal_error"}` + "\n")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
