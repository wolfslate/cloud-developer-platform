package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"ch.local/cloud-developer-platform/internal/safejson"
)

// Metrics are the client's series (KTD11), all created at zero when the
// process starts, before the first attempt.
type Metrics struct {
	attempts    *prometheus.CounterVec
	latency     prometheus.Histogram
	lastAttempt prometheus.Gauge
	registry    *prometheus.Registry
}

// NewMetrics registers the client's series with every outcome at zero.
func NewMetrics() *Metrics {
	m := &Metrics{
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "loadgen_attempts_total", Help: "Attempts by outcome class; every class but invalid is a valid attempt.",
		}, []string{"outcome"}),
		latency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "loadgen_attempt_duration_seconds", Help: "Latency of valid attempts.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 2.5},
		}),
		lastAttempt: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "loadgen_last_attempt_timestamp_seconds", Help: "Unix time the last attempt ended; 0 before the first.",
		}),
		registry: prometheus.NewRegistry(),
	}
	for _, o := range Outcomes {
		m.attempts.WithLabelValues(o)
	}
	m.registry.MustRegister(m.attempts, m.latency, m.lastAttempt)
	return m
}

func (m *Metrics) observe(a Attempt) {
	m.attempts.WithLabelValues(a.Outcome).Inc()
	if Valid(a.Outcome) {
		m.latency.Observe(float64(a.LatencyMS) / 1000)
	}
	m.lastAttempt.Set(float64(time.Now().UnixMilli()) / 1000)
}

// Control is the client's control API (KTD11, loadgen:7071). It holds at
// most one active run.
type Control struct {
	RunsDir string
	Target  string
	Config  func(target string) Config
	Metrics *Metrics
	Token   string // the control token; required on every control call

	mu   sync.Mutex
	runs map[string]*Run
}

var runIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// Handler returns the routes.
func (c *Control) Handler() http.Handler {
	if c.runs == nil {
		c.runs = map[string]*Run{}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(c.Metrics.registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	auth := c.authorize
	mux.HandleFunc("POST /runs", auth(c.start))
	mux.HandleFunc("GET /runs/{id}", auth(c.withRun(func(w http.ResponseWriter, _ *http.Request, r *Run) { writeJSON(w, 200, r.Status()) })))
	mux.HandleFunc("POST /runs/{id}/pause", auth(c.withRun(func(w http.ResponseWriter, _ *http.Request, r *Run) { c.answer(w, r, r.Pause()) })))
	mux.HandleFunc("POST /runs/{id}/resume", auth(c.withRun(func(w http.ResponseWriter, _ *http.Request, r *Run) { c.answer(w, r, r.Resume()) })))
	mux.HandleFunc("POST /runs/{id}/phase", auth(c.withRun(c.phase)))
	mux.HandleFunc("POST /runs/{id}/stop", auth(c.withRun(func(w http.ResponseWriter, _ *http.Request, r *Run) { c.answer(w, r, r.Stop()) })))
	mux.HandleFunc("GET /runs/{id}/attempts.jsonl", auth(c.attempts))
	return mux
}

// authorize requires "Authorization: Bearer <token>" (constant-time); with
// no token configured every control call is refused.
func (c *Control) authorize(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if c.Token == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(c.Token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "send Authorization: Bearer <loadgen control token>")
			return
		}
		h(w, r)
	}
}

type startBody struct {
	RunID string `json:"runId"`
}

func (c *Control) start(w http.ResponseWriter, req *http.Request) {
	var body startBody
	b, err := io.ReadAll(io.LimitReader(req.Body, 4096))
	if err == nil {
		err = safejson.Decode(b, &body)
	}
	if err != nil || !runIDPattern.MatchString(body.RunID) {
		writeError(w, 400, "invalid_request", `send {"runId": "<lower-case letters, digits, dashes>"}`)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, r := range c.runs {
		if !r.Status().Ended {
			writeError(w, 409, "run_active", "run "+id+" is active; stop it first")
			return
		}
	}
	r, err := StartRun(c.RunsDir, body.RunID, c.Config(c.Target), c.Metrics)
	if errors.Is(err, os.ErrExist) {
		writeError(w, 409, "run_exists", "a run with this ID already has a directory")
		return
	}
	if err != nil {
		writeError(w, 500, "internal", "could not start the run")
		return
	}
	c.runs[body.RunID] = r
	writeJSON(w, 201, r.Status())
}

func (c *Control) withRun(h func(http.ResponseWriter, *http.Request, *Run)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		c.mu.Lock()
		r := c.runs[req.PathValue("id")]
		c.mu.Unlock()
		if r == nil {
			writeError(w, 404, "unknown_run", "no such run in this process")
			return
		}
		h(w, req, r)
	}
}

func (c *Control) answer(w http.ResponseWriter, r *Run, err error) {
	if err != nil {
		writeError(w, 500, "internal", "could not write the run's log")
		return
	}
	writeJSON(w, 200, r.Status())
}

var phasePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func (c *Control) phase(w http.ResponseWriter, req *http.Request, r *Run) {
	var body struct {
		Phase string `json:"phase"`
	}
	b, err := io.ReadAll(io.LimitReader(req.Body, 4096))
	if err == nil {
		err = safejson.Decode(b, &body)
	}
	if err != nil || !phasePattern.MatchString(body.Phase) {
		writeError(w, 400, "invalid_request", `send {"phase": "<lower-case letters, digits, dashes>"}`)
		return
	}
	c.answer(w, r, r.Phase(body.Phase))
}

// attempts serves a run's JSONL file, also after the process restarted.
func (c *Control) attempts(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	if !runIDPattern.MatchString(id) {
		writeError(w, 404, "unknown_run", "no such run")
		return
	}
	f, err := os.Open(filepath.Join(c.RunsDir, id, "attempts.jsonl"))
	if err != nil {
		writeError(w, 404, "unknown_run", "no such run")
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/x-ndjson")
	_, _ = io.Copy(w, f)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}
