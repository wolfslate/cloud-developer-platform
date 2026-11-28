// Package drill is the harness the drills share (plan KTD5, KTD13): one
// driver process in `dev` holds the node's run lease and every timed clock,
// calls the node, the load client and Prometheus, runs the same `platform`
// commands a person would, and asks the host for the steps only the host can
// do through request files.
package drill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
	"ch.local/cloud-developer-platform/internal/report"
	"ch.local/cloud-developer-platform/internal/safejson"
)

// Env is one drill run.
type Env struct {
	Kind  string
	RunID string
	Out   string // runs/<run-id>, under the repo
	Root  string // the repo (/workspace)

	NodeURL, LoadgenURL, PromURL string
	TokenFile                    string
	HostTimeout                  time.Duration

	client  *http.Client
	token   string // the node admin token, read once
	lgToken string // the load client's control token, read once
	logMu   sync.Mutex
	log     *os.File
	hostSeq int
}

// NewEnv opens the run's directory and driver log.
func NewEnv(kind, runID, root string) (*Env, error) {
	out := filepath.Join(root, "runs", runID)
	if err := os.MkdirAll(filepath.Join(out, "host"), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(out, "driver.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	e := &Env{Kind: kind, RunID: runID, Out: out, Root: root,
		NodeURL: env("DRILL_NODE_URL", "http://node:7070"), LoadgenURL: env("DRILL_LOADGEN_URL", "http://loadgen:7071"),
		PromURL: env("DRILL_PROM_URL", "http://prometheus:9090"), TokenFile: "/secrets/ops/node-admin-token",
		HostTimeout: 5 * time.Minute,
		client:      &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}, log: f}
	tok, err := os.ReadFile(e.TokenFile)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	e.token = strings.TrimSpace(string(tok))
	lg, err := os.ReadFile("/secrets/ops/loadgen-control-token")
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	e.lgToken = strings.TrimSpace(string(lg))
	return e, nil
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// Close closes the driver log.
func (e *Env) Close() error { return e.log.Close() }

// Logf writes a timestamped line to the driver log and stdout.
func (e *Env) Logf(format string, args ...any) {
	line := fmt.Sprintf("%s %s: %s\n", Stamp(time.Now()), e.Kind, fmt.Sprintf(format, args...))
	e.logMu.Lock()
	defer e.logMu.Unlock()
	_, _ = e.log.WriteString(line)
	_, _ = os.Stdout.WriteString(line)
}

// Stamp formats a time as RFC 3339 UTC with milliseconds.
func Stamp(t time.Time) string { return t.UTC().Format(report.TimeLayout) }

// Sleep waits d or until ctx ends.
func Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// CreatedMarker is the file `platform create` writes into services/<svc>/:
// "<svc> run=<run-id>", the run that made the copy (MarkerFor).
const CreatedMarker = ".platform-created"

// MarkerFor is the marker content a run's `platform create` writes.
func MarkerFor(svc, runID string) string { return svc + " run=" + runID + "\n" }

// Session is a drill's hold on the stack: the node's lease and, once its
// create step succeeded, the services/<svc> copy this run made. Begin is the
// one place drills refuse, take the lease and create; Close is the one
// place they undo it (ID86).
type Session struct {
	e       *Env
	lease   *Lease
	svc     string
	created bool // this run's `platform create` succeeded
}

// Begin refuses unless every service in owned is unknown to the node (before
// and under the lease) and services/<svc> does not exist, then takes the
// lease and runs `platform create svc`. On a refusal nothing of the
// workspace is touched and the lease, if taken, is given back.
func (e *Env) Begin(svc string, owned ...string) (*Session, error) {
	owned = append([]string{svc}, owned...)
	for _, o := range owned {
		if err := e.RequireUnknown(o, "before the lease"); err != nil {
			return nil, err
		}
	}
	lease, err := e.AcquireLease()
	if err != nil {
		return nil, err
	}
	s := &Session{e: e, lease: lease, svc: svc}
	refuse := func(err error) (*Session, error) {
		e.ReleaseLease(lease)
		return nil, err
	}
	for _, o := range owned {
		if err := e.RequireUnknown(o, "under the lease"); err != nil {
			return refuse(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(e.Root, "services", svc)); err == nil {
		return refuse(e.Fail("services/%s exists; this drill only works on a copy it creates", svc))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return refuse(e.Fail("services/%s: %v", svc, err))
	}
	if _, err := e.MustStep(0, "create", "platform", "create", svc); err != nil {
		return refuse(err)
	}
	s.created = true
	return s, nil
}

// Close removes services/<svc> when this run's create step made it and its
// marker still names this run, then gives the lease back. A removal that is
// refused or fails is an error, never skipped silently.
func (s *Session) Close() error {
	var err error
	if s.created {
		dir := filepath.Join(s.e.Root, "services", s.svc)
		b, rerr := os.ReadFile(filepath.Join(dir, CreatedMarker))
		switch {
		case rerr != nil:
			err = s.e.Fail("not removing services/%s: its marker cannot be read: %v", s.svc, rerr)
		case string(b) != MarkerFor(s.svc, s.e.RunID):
			err = s.e.Fail("not removing services/%s: its marker does not name run %s", s.svc, s.e.RunID)
		default:
			if rerr := os.RemoveAll(dir); rerr != nil {
				err = s.e.Fail("removing services/%s: %v", s.svc, rerr)
			}
		}
	}
	s.e.ReleaseLease(s.lease)
	return err
}

// DestroyOwn destroys svc through the node after checking that every
// release carries this run's ID (ID60), checks the node has forgotten it,
// and records the inventory. suffix distinguishes the step files when a
// drill destroys more than one service.
func (e *Env) DestroyOwn(svc, suffix string) error {
	if err := e.RequireOwnReleases(svc); err != nil {
		return err
	}
	if _, err := e.MustStep(0, "destroy"+suffix, "platform", "destroy", svc); err != nil {
		return err
	}
	if st, err := e.Status(svc); err != nil || st != nil {
		return e.Fail("%s still known to the node after destroy (%v)", svc, err)
	}
	_, err := e.MustStep(0, "inventory"+suffix, "platform", "inventory")
	return err
}

// DestroyIfKnown destroys svc when the node holds state for it (a failed
// deploy leaves a failed release behind, which must go too).
func (e *Env) DestroyIfKnown(svc, suffix string) error {
	st, err := e.Status(svc)
	if err != nil {
		return e.Fail("status of %s before destroy: %v", svc, err)
	}
	if st == nil {
		return nil
	}
	return e.DestroyOwn(svc, suffix)
}

// Services lists the node services a drill kind owns.
func Services(kind string) []string {
	if kind == "restore" {
		return []string{"records", "records-restore"}
	}
	return []string{"records"}
}

// Leftovers checks, after a drill ended however it ended, that it left
// nothing behind on the stack: the node knows none of its services, the
// node's lease is not held by the run, the load client's run (if it exists)
// has stopped, and no destroy of its services since the run started kept
// its database step (a destroy while postgres was down leaves the database
// and its roles; ID96). It returns one line per leftover.
func (e *Env) Leftovers() ([]string, error) {
	var out []string
	for _, svc := range Services(e.Kind) {
		st, err := e.Status(svc)
		if err != nil {
			return nil, err
		}
		if st != nil {
			out = append(out, fmt.Sprintf("the node still holds state for %s (serving %q)", svc, st.Service.Serving))
		}
	}
	var inv struct {
		Lease *struct {
			RunID string `json:"runId"`
		} `json:"lease"`
		Destroyed []struct {
			Service  string `json:"service"`
			Finished string `json:"finished"`
			Steps    []struct {
				Kind  string `json:"kind"`
				Name  string `json:"name"`
				State string `json:"state"`
			} `json:"steps"`
		} `json:"destroyed"`
	}
	if err := e.Node(http.MethodGet, "/v1/inventory", nil, &inv); err != nil {
		return nil, err
	}
	if inv.Lease != nil && inv.Lease.RunID == e.RunID {
		out = append(out, "the node's lease is still held by run "+e.RunID)
	}
	// The run's own destroys are those finished since its start (one run at a
	// time holds the lease). A run ID without a start time counts every one.
	start, startErr := RunStart(e.RunID)
	for _, d := range inv.Destroyed {
		if !slices.Contains(Services(e.Kind), d.Service) {
			continue
		}
		if startErr == nil {
			fin, err := time.Parse(time.RFC3339Nano, d.Finished)
			if err == nil && fin.Before(start) {
				continue
			}
		}
		for _, st := range d.Steps {
			if st.Kind == "database" && st.State != "removed" {
				out = append(out, fmt.Sprintf("the destroy of %s kept its database step %s (%s): the database and its roles are still there", d.Service, st.Name, st.State))
			}
		}
	}
	var st LoadStatus
	err := e.Loadgen(http.MethodGet, "/runs/"+e.RunID, nil, &st)
	switch {
	case err != nil && strings.Contains(err.Error(), "answered 404"):
		// the run never started on the client
	case err != nil:
		return nil, err
	case !st.Ended:
		out = append(out, "the load client's run "+e.RunID+" is still sending")
	}
	if _, err := os.Stat(filepath.Join(e.Root, "services", "records", CreatedMarker)); err == nil {
		if b, _ := os.ReadFile(filepath.Join(e.Root, "services", "records", CreatedMarker)); string(b) == MarkerFor("records", e.RunID) {
			out = append(out, "services/records made by this run is still there")
		}
	}
	return out, nil
}

// RunStart is the start time a run ID carries (<kind>-<yyyymmdd>t<hhmmss>z-<pid>),
// to the second.
func RunStart(runID string) (time.Time, error) {
	m := runStartPattern.FindStringSubmatch(runID)
	if m == nil {
		return time.Time{}, fmt.Errorf("run ID %q carries no start time", runID)
	}
	return time.Parse("20060102t150405z", m[1])
}

var runStartPattern = regexp.MustCompile(`-([0-9]{8}t[0-9]{6}z)-[0-9]+$`)

// RunBounds is the load's start and stop events; a JSONL without either is
// refused, so no report is built from a partial file.
func RunBounds(events []report.Event) (time.Time, time.Time, error) {
	var start, end time.Time
	for _, ev := range events {
		switch ev.Name {
		case "start":
			start = ev.TS
		case "stop":
			end = ev.TS
		}
	}
	if start.IsZero() || end.IsZero() {
		return start, end, errors.New("the JSONL lacks the run's start or stop event")
	}
	return start, end, nil
}

// WriteJSON writes v as indented JSON to <out>/<name>.
func (e *Env) WriteJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(e.Out, name), append(b, '\n'), 0o644)
}

// Step runs a command with its output in <out>/<name>.txt and records
// "<kind>: <name> -> exit status N" in <out>/steps.txt. The `platform` CLI
// gets the run ID, so the node accepts it under the lease.
func (e *Env) Step(name string, args ...string) (int, string) {
	return e.StepEnv(name, nil, args...)
}

// StepEnv is Step with extra environment entries.
func (e *Env) StepEnv(name string, extra []string, args ...string) (int, string) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = e.Root
	cmd.Env = append(append(os.Environ(), "PLATFORM_RUN_ID="+e.RunID), extra...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		code = 127
		out = append(out, []byte("\n"+err.Error())...)
	}
	_ = os.WriteFile(filepath.Join(e.Out, name+".txt"), out, 0o644)
	e.record(fmt.Sprintf("%s: %s -> exit status %d", e.Kind, name, code))
	return code, string(out)
}

// MustStep runs Step and fails unless the command exits want.
func (e *Env) MustStep(want int, name string, args ...string) (string, error) {
	code, out := e.Step(name, args...)
	if code != want {
		return out, fmt.Errorf("%s exited %d, want %d (see %s.txt)", name, code, want, name)
	}
	return out, nil
}

func (e *Env) record(line string) {
	e.Logf("%s", line)
	f, err := os.OpenFile(filepath.Join(e.Out, "steps.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

// Fail records a failed check and returns it as an error.
func (e *Env) Fail(format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	e.record(fmt.Sprintf("%s: FAIL %v", e.Kind, err))
	return err
}

// ReadTimeline decodes a run's timeline.json strictly (unknown fields
// refused, nothing after the value). It is the driver's own output and holds
// float readings such as Prometheus start times, so it uses encoding/json.
func ReadTimeline(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if dec.More() {
		return fmt.Errorf("%s: data after the timeline", path)
	}
	return nil
}

// --- node -----------------------------------------------------------------

// NodeError is a non-2xx node answer.
type NodeError struct {
	Status int
	Code   string
}

func (n *NodeError) Error() string { return fmt.Sprintf("node answered %d %s", n.Status, n.Code) }

// Node calls the node's admin API with the admin token and the run ID.
func (e *Env) Node(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.NodeURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("X-Run-ID", e.RunID)
	req.Header.Set("Content-Type", "application/json")
	return e.do(req, out, func(status int, b []byte) error {
		var ne struct {
			Error string `json:"error"`
		}
		_ = safejson.DecodeLoose(b, &ne)
		return &NodeError{Status: status, Code: ne.Error}
	})
}

func (e *Env) do(req *http.Request, out any, onError func(int, []byte) error) error {
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return onError(resp.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = b
		return nil
	}
	return safejson.DecodeLoose(b, out)
}

// Release is the part of a release record a drill reads.
type Release struct {
	contracts.ReleaseRecord
	RunID string `json:"runId"`
	Slot  string `json:"slot"`
}

// Service is GET /v1/services/{id}.
type Service struct {
	Service struct {
		ID       string    `json:"id"`
		Serving  string    `json:"serving"`
		Releases []Release `json:"releases"`
		Op       *struct {
			ID, Kind, State, ErrorCode string
		} `json:"op"`
	} `json:"service"`
	ProxyTarget string `json:"proxyTarget"`
}

// Status reads a service from the node; nil when the node has no state for
// it (404 unknown_service).
func (e *Env) Status(service string) (*Service, error) {
	var s Service
	err := e.Node(http.MethodGet, "/v1/services/"+service, nil, &s)
	var ne *NodeError
	if errors.As(err, &ne) && ne.Status == 404 && ne.Code == "unknown_service" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// Release returns a release by ID.
func (s *Service) Release(id string) (Release, bool) {
	for _, r := range s.Service.Releases {
		if r.ReleaseID == id {
			return r, true
		}
	}
	return Release{}, false
}

// Switched is the release's switching timestamp (KTD13's clock for fault
// and recovery action).
func (r Release) Switched() (time.Time, error) {
	return time.Parse(time.RFC3339Nano, r.Timestamps["switching"])
}

// RequireUnknown stops unless the node has no state for service: a drill
// works only on a service it creates (ID60).
func (e *Env) RequireUnknown(service, when string) error {
	s, err := e.Status(service)
	if err != nil {
		return e.Fail("status of %s %s: %v", service, when, err)
	}
	if s != nil {
		return e.Fail("the node already has state for %s (%s); this drill only works on a service it creates", service, when)
	}
	e.record(fmt.Sprintf("%s: %s unknown to the node %s -> ok", e.Kind, service, when))
	return nil
}

// RequireOwnReleases stops unless every release of service carries this
// run's ID; it runs right before a destroy (ID60).
func (e *Env) RequireOwnReleases(service string) error {
	s, err := e.Status(service)
	if err != nil || s == nil {
		return e.Fail("status of %s before destroy: %v", service, err)
	}
	if len(s.Service.Releases) == 0 {
		return e.Fail("%s has no releases", service)
	}
	for _, r := range s.Service.Releases {
		if r.RunID != e.RunID {
			return e.Fail("release %s carries run %q, not %s; not destroying a service this run did not make", r.ReleaseID, r.RunID, e.RunID)
		}
	}
	e.record(fmt.Sprintf("%s: every release of %s carries run %s -> ok", e.Kind, service, e.RunID))
	return nil
}

// AwaitOp polls an operation until it ends.
func (e *Env) AwaitOp(id string, timeout time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(timeout)
	for {
		var op map[string]any
		if err := e.Node(http.MethodGet, "/v1/operations/"+id, nil, &op); err != nil {
			return nil, err
		}
		if op["state"] != "running" {
			return op, nil
		}
		if time.Now().After(deadline) {
			return op, fmt.Errorf("operation %s still running after %s", id, timeout)
		}
		time.Sleep(time.Second)
	}
}

// --- lease ------------------------------------------------------------------

// Lease holds the node's run lease, heartbeating every 15 s until Release.
type Lease struct {
	stop chan struct{}
	done chan struct{}
}

// AcquireLease takes the lease for the run.
func (e *Env) AcquireLease() (*Lease, error) {
	if _, err := e.MustStep(0, "lease-acquire", "platform", "lease", "acquire", e.RunID, e.Kind); err != nil {
		return nil, err
	}
	l := &Lease{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-t.C:
				if err := e.Node(http.MethodPost, "/v1/lease/heartbeat", map[string]string{"runId": e.RunID}, nil); err != nil {
					e.Logf("lease heartbeat failed: %v", err)
				}
			}
		}
	}()
	return l, nil
}

// ReleaseLease stops the heartbeat and gives the lease back.
func (e *Env) ReleaseLease(l *Lease) {
	if l == nil {
		return
	}
	close(l.stop)
	<-l.done
	_, _ = e.MustStep(0, "lease-release", "platform", "lease", "release", e.RunID)
}

// --- load client ------------------------------------------------------------

// Loadgen calls the load client's control API.
func (e *Env) Loadgen(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.LoadgenURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+e.lgToken)
	req.Header.Set("Content-Type", "application/json")
	return e.do(req, out, func(status int, b []byte) error { return fmt.Errorf("loadgen answered %d", status) })
}

// LoadStatus is a run's counters on the load client.
type LoadStatus struct {
	RunID  string           `json:"runId"`
	Seq    int64            `json:"seq"`
	Paused bool             `json:"paused"`
	Counts map[string]int64 `json:"counts"`
	Ended  bool             `json:"ended"`
}

// StartLoad starts the client's run under the drill's run ID.
func (e *Env) StartLoad() error {
	return e.Loadgen(http.MethodPost, "/runs", map[string]string{"runId": e.RunID}, nil)
}

// LoadPhase marks a phase in the JSONL.
func (e *Env) LoadPhase(phase string) error {
	e.Logf("phase %s", phase)
	return e.Loadgen(http.MethodPost, "/runs/"+e.RunID+"/phase", map[string]string{"phase": phase}, nil)
}

// LoadCall pauses, resumes or stops the run.
func (e *Env) LoadCall(action string) (LoadStatus, error) {
	var st LoadStatus
	err := e.Loadgen(http.MethodPost, "/runs/"+e.RunID+"/"+action, nil, &st)
	e.Logf("load %s: %v", action, err)
	return st, err
}

// DownloadAttempts saves the run's JSONL to <out>/attempts.jsonl and returns
// its bytes.
func (e *Env) DownloadAttempts() ([]byte, error) {
	var b []byte
	if err := e.Loadgen(http.MethodGet, "/runs/"+e.RunID+"/attempts.jsonl", nil, &b); err != nil {
		return nil, err
	}
	return b, os.WriteFile(filepath.Join(e.Out, "attempts.jsonl"), b, 0o644)
}

// --- Prometheus -------------------------------------------------------------

// Sample is one instant-vector element.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Query runs an instant query now.
func (e *Env) Query(expr string) ([]Sample, error) {
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []any             `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	req, err := http.NewRequest(http.MethodGet, e.PromURL+"/api/v1/query?query="+url.QueryEscape(expr), nil)
	if err != nil {
		return nil, err
	}
	if err := e.prom(req, &resp); err != nil {
		return nil, err
	}
	var out []Sample
	for _, r := range resp.Data.Result {
		if len(r.Value) != 2 {
			continue
		}
		s, _ := r.Value[1].(string) // Prometheus sends the value as a string ("NaN" included)
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("value %q", s)
		}
		out = append(out, Sample{Labels: r.Metric, Value: v})
	}
	return out, nil
}

// prom decodes a Prometheus API answer. Its sample timestamps are JSON
// floats, which safejson refuses by design; Prometheus is the stack's own
// service, so its answers are decoded with encoding/json (numbers kept
// exact) after the same size cap.
func (e *Env) prom(req *http.Request, out any) error {
	var raw []byte
	if err := e.do(req, &raw, func(status int, _ []byte) error { return fmt.Errorf("prometheus answered %d", status) }); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(out)
}

// PromStart is Prometheus's process_start_time_seconds (KTD12: a change
// during a run invalidates it).
func (e *Env) PromStart() (float64, error) {
	s, err := e.Query(`process_start_time_seconds{job="prometheus"}`)
	if err != nil || len(s) != 1 {
		return 0, fmt.Errorf("process_start_time_seconds: %d series, %v", len(s), err)
	}
	return s[0].Value, nil
}

// LoadCounters reads loadgen_attempts_total by outcome.
func (e *Env) LoadCounters() (map[string]float64, error) {
	s, err := e.Query(`loadgen_attempts_total`)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for _, x := range s {
		out[x.Labels["outcome"]] = x.Value
	}
	if len(out) != 5 {
		return nil, fmt.Errorf("loadgen_attempts_total has %d outcomes, want 5", len(out))
	}
	return out, nil
}

// Alert is one alert from /api/v1/alerts.
type Alert struct {
	Name     string    `json:"name"`
	State    string    `json:"state"`
	ActiveAt time.Time `json:"activeAt"`
}

// Alerts returns the active alerts (pending or firing).
func (e *Env) Alerts() ([]Alert, error) {
	var resp struct {
		Data struct {
			Alerts []struct {
				Labels   map[string]string `json:"labels"`
				State    string            `json:"state"`
				ActiveAt time.Time         `json:"activeAt"`
			} `json:"alerts"`
		} `json:"data"`
	}
	req, err := http.NewRequest(http.MethodGet, e.PromURL+"/api/v1/alerts", nil)
	if err != nil {
		return nil, err
	}
	if err := e.prom(req, &resp); err != nil {
		return nil, err
	}
	var out []Alert
	for _, a := range resp.Data.Alerts {
		out = append(out, Alert{Name: a.Labels["alertname"], State: a.State, ActiveAt: a.ActiveAt})
	}
	return out, nil
}

// RequireRules stops unless Prometheus has loaded every named alert rule and
// reports it healthy: without them the drill cannot observe anything.
func (e *Env) RequireRules(names ...string) error {
	var resp struct {
		Data struct {
			Groups []struct {
				Rules []struct {
					Name   string `json:"name"`
					Type   string `json:"type"`
					Health string `json:"health"`
				} `json:"rules"`
			} `json:"groups"`
		} `json:"data"`
	}
	req, err := http.NewRequest(http.MethodGet, e.PromURL+"/api/v1/rules", nil)
	if err != nil {
		return err
	}
	if err := e.prom(req, &resp); err != nil {
		return e.Fail("reading Prometheus rules: %v", err)
	}
	health := map[string]string{}
	for _, g := range resp.Data.Groups {
		for _, r := range g.Rules {
			if r.Type == "alerting" {
				health[r.Name] = r.Health
			}
		}
	}
	for _, n := range names {
		if health[n] != "ok" {
			return e.Fail("Prometheus alert rule %s is %q, want loaded and ok", n, health[n])
		}
	}
	e.record(fmt.Sprintf("%s: Prometheus alert rules %s loaded and ok -> ok", e.Kind, strings.Join(names, ", ")))
	return nil
}

// WaitIdleCounters waits two scrapes after the client stopped and reads the
// counters, so the reading includes every attempt of the run.
func (e *Env) WaitIdleCounters() (map[string]float64, error) {
	time.Sleep(12 * time.Second)
	return e.LoadCounters()
}

// --- host steps -------------------------------------------------------------

// HostStep asks the host to do one allowlisted action (scripts/drill.sh)
// and waits for its done file, which holds its exit status and UTC time.
func (e *Env) HostStep(ctx context.Context, action string) (time.Time, error) {
	e.hostSeq++
	base := filepath.Join(e.Out, "host", fmt.Sprintf("%02d-%s", e.hostSeq, action))
	requested := time.Now()
	if err := os.WriteFile(base+".request", []byte(action+"\n"), 0o644); err != nil {
		return time.Time{}, err
	}
	e.Logf("host step %s requested", action)
	deadline := time.Now().Add(e.HostTimeout)
	for {
		b, err := os.ReadFile(base + ".done")
		if err == nil && bytes.HasSuffix(b, []byte("\n")) {
			fields := map[string]string{}
			for _, f := range strings.Fields(string(b)) {
				k, v, _ := strings.Cut(f, "=")
				fields[k] = v
			}
			at, terr := time.Parse(time.RFC3339Nano, fields["at"])
			e.record(fmt.Sprintf("%s: host %s -> exit status %s (requested %s, done %s)", e.Kind, action, fields["status"], Stamp(requested), fields["at"]))
			if fields["status"] != "0" || terr != nil {
				return at, fmt.Errorf("host step %s exited %s", action, fields["status"])
			}
			return at, nil
		}
		if time.Now().After(deadline) {
			return time.Time{}, e.Fail("host step %s not done within %s", action, e.HostTimeout)
		}
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Conditions records what R27 asks of every report, as far as the driver
// can see them from inside the run; the host adds Docker's own facts.
func (e *Env) Conditions(extra map[string]string) map[string]string {
	m := map[string]string{"run": e.RunID, "kind": e.Kind, "scope": "local (no Kubernetes, AWS or hosted CI)"}
	run := func(name string, args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = e.Root
		if out, err := cmd.Output(); err == nil {
			m[name] = strings.TrimSpace(string(out))
		} else {
			m[name] = "unavailable: " + err.Error()
		}
	}
	run("commit", "git", "rev-parse", "HEAD")
	if out, err := exec.Command("git", "-C", e.Root, "status", "--porcelain").Output(); err == nil {
		n := 0
		for _, l := range strings.Split(string(out), "\n") {
			if l != "" {
				n++
			}
		}
		m["tree changes (git status --porcelain lines)"] = strconv.Itoa(n)
	} else {
		m["tree changes (git status --porcelain lines)"] = "unavailable: " + err.Error()
	}
	run("go", "go", "version")
	run("cpus (nproc)", "nproc")
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(l, "MemTotal:"); ok {
				m["memory (MemTotal)"] = strings.TrimSpace(rest)
			}
		}
	}
	run("kernel", "uname", "-srm")
	for k, v := range extra {
		m[k] = v
	}
	return m
}
