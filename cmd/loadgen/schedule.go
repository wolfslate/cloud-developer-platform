package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ch.local/cloud-developer-platform/internal/safejson"
)

// Config is the fixed load of KTD11: open loop, two valid attempts per
// second whatever the latency, at most 8 in flight, a 2 s timeout, no
// retries, and one deliberately invalid request every 30 s.
type Config struct {
	Target       string        // base URL of the service, e.g. http://node:8080
	Interval     time.Duration // between valid attempts (500 ms)
	Timeout      time.Duration // per attempt (2 s)
	Concurrency  int           // attempts in flight at most (8)
	InvalidEvery time.Duration // between invalid requests (30 s)
}

// DefaultConfig is KTD11's load against target.
func DefaultConfig(target string) Config {
	return Config{Target: target, Interval: 500 * time.Millisecond, Timeout: 2 * time.Second, Concurrency: 8, InvalidEvery: 30 * time.Second}
}

// Run is one load run: a schedule, its attempt log and its state.
type Run struct {
	ID  string
	cfg Config
	log *AttemptLog
	met *Metrics

	client *http.Client
	sem    chan struct{}
	rng    *rand.Rand // seeded from the run ID: the same run ID reads the same IDs

	mu     sync.Mutex
	acked  []int64 // record IDs created and acknowledged in this run, sorted
	paused bool
	phase  string

	seq        atomic.Int64 // last valid sequence number started
	invalidSeq atomic.Int64
	counts     sync.Map // outcome -> *atomic.Int64

	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	inflight sync.WaitGroup
}

// StartRun opens the run's log and starts its schedule.
func StartRun(runsDir, id string, cfg Config, met *Metrics) (*Run, error) {
	log, err := OpenAttemptLog(runsDir, id)
	if err != nil {
		return nil, err
	}
	h := fnv.New64a()
	_, _ = io.WriteString(h, id)
	r := &Run{
		ID: id, cfg: cfg, log: log, met: met,
		// One connection per attempt: no keep-alive can hide a broken
		// backend or carry a stale connection across a release switch.
		client: &http.Client{Timeout: cfg.Timeout, Transport: &http.Transport{DisableKeepAlives: true}},
		sem:    make(chan struct{}, cfg.Concurrency),
		rng:    rand.New(rand.NewPCG(h.Sum64(), 0)),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	for _, o := range Outcomes {
		r.counts.Store(o, new(atomic.Int64))
	}
	if err := r.event("start", ""); err != nil {
		_ = log.Close()
		return nil, err
	}
	go r.loop()
	return r, nil
}

func (r *Run) event(name, phase string) error {
	return r.log.Write(Event{Type: "event", RunID: r.ID, Event: name, TS: Stamp(time.Now()), Phase: phase, Seq: r.seq.Load()})
}

// loop ticks the schedule until Stop.
func (r *Run) loop() {
	defer close(r.done)
	tick := time.NewTicker(r.cfg.Interval)
	defer tick.Stop()
	invalid := time.NewTicker(r.cfg.InvalidEvery)
	defer invalid.Stop()
	for {
		select {
		case <-r.stop:
			r.inflight.Wait()
			return
		case <-tick.C:
			if seq, ok := r.next(&r.seq); ok {
				r.launch(seq, OutcomeConnError, func() Attempt { return r.valid(seq) })
			}
		case <-invalid.C:
			if seq, ok := r.next(&r.invalidSeq); ok {
				r.launch(seq, OutcomeInvalid, func() Attempt { return r.invalidAttempt(seq) })
			}
		}
	}
}

// next takes the next sequence number unless the run is paused. The check
// and the increment hold the run's lock, which Pause also takes, so no
// attempt starts once Pause has returned.
func (r *Run) next(counter *atomic.Int64) (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.paused {
		return 0, false
	}
	return counter.Add(1), true
}

// launch runs an attempt without waiting for it (open loop). When the
// concurrency cap is reached the attempt is not sent: it is recorded with
// op "unsent", detail concurrency_cap and outcome capOutcome (a failed valid
// attempt, or invalid), so the schedule never waits and nothing is lost.
func (r *Run) launch(seq int64, capOutcome string, attempt func() Attempt) {
	r.inflight.Add(1)
	go func() {
		defer r.inflight.Done()
		select {
		case r.sem <- struct{}{}:
			a := attempt()
			<-r.sem
			r.record(a)
		default:
			now := Stamp(time.Now())
			r.record(Attempt{Type: "attempt", RunID: r.ID, Seq: seq, Op: "unsent", StartTS: now, EndTS: now, Outcome: capOutcome, Detail: "concurrency_cap"})
		}
	}()
}

func (r *Run) record(a Attempt) {
	if c, ok := r.counts.Load(a.Outcome); ok {
		c.(*atomic.Int64).Add(1)
	}
	if r.met != nil {
		r.met.observe(a)
	}
	if err := r.log.Write(a); err != nil {
		fmt.Fprintf(os.Stderr, "loadgen: writing an attempt: %v\n", err)
	}
}

// valid builds and sends valid attempt seq: odd sequence numbers create a
// record with key <run-id>-<seq>; even ones read a random acknowledged ID,
// or create when none exists yet.
func (r *Run) valid(seq int64) Attempt {
	if seq%2 == 0 {
		if id, ok := r.pick(); ok {
			a := r.send(seq, "read", "", http.MethodGet, "/v1/records/"+strconv.FormatInt(id, 10), nil, "")
			if a.Outcome == OutcomeOK {
				a.RecordID = id
			}
			return a
		}
	}
	key := r.ID + "-" + strconv.FormatInt(seq, 10)
	body := fmt.Sprintf(`{"run":%q,"seq":%d}`, r.ID, seq)
	return r.send(seq, "create", key, http.MethodPost, "/v1/records", strings.NewReader(body), key)
}

// invalidAttempt sends a create without an idempotency key, which the
// service must refuse; it is counted as invalid whatever the answer.
func (r *Run) invalidAttempt(seq int64) Attempt {
	a := r.send(seq, "invalid", "", http.MethodPost, "/v1/records", strings.NewReader(`{"invalid":true}`), "")
	a.Outcome, a.RecordID = OutcomeInvalid, 0
	return a
}

func (r *Run) pick() (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.acked) == 0 {
		return 0, false
	}
	return r.acked[r.rng.IntN(len(r.acked))], true
}

// send makes one request and classifies it.
func (r *Run) send(seq int64, op, key, method, path string, body io.Reader, idemKey string) Attempt {
	a := Attempt{Type: "attempt", RunID: r.ID, Seq: seq, Op: op, Key: key}
	ctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout)
	defer cancel()
	start := time.Now()
	a.StartTS = Stamp(start)
	req, err := http.NewRequestWithContext(ctx, method, r.cfg.Target+path, body)
	if err != nil {
		a.Outcome, a.Detail = OutcomeConnError, "bad_request"
		a.EndTS = Stamp(time.Now())
		return a
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.client.Do(req)
	var b []byte
	if err == nil {
		b, err = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		a.Status = resp.StatusCode
	}
	end := time.Now()
	a.EndTS, a.LatencyMS = Stamp(end), end.Sub(start).Milliseconds()
	switch {
	case err != nil && (errors.Is(err, context.DeadlineExceeded) || isTimeout(err)):
		a.Outcome, a.Detail = OutcomeTimeout, "timeout"
	case err != nil:
		a.Outcome, a.Detail = OutcomeConnError, "connection"
	case a.Status < 200 || a.Status > 299:
		a.Outcome = OutcomeHTTPError
	default:
		a.Outcome = OutcomeOK
		if op == "create" {
			var created struct {
				ID int64 `json:"id"`
			}
			if safejson.DecodeLoose(b, &created) != nil || created.ID <= 0 {
				a.Outcome, a.Detail = OutcomeHTTPError, "no_record_id"
				return a
			}
			a.RecordID = created.ID
			// Kept in ID order, so a read's choice does not depend on
			// which of two concurrent creates finished first.
			r.mu.Lock()
			i, _ := slices.BinarySearch(r.acked, created.ID)
			r.acked = slices.Insert(r.acked, i, created.ID)
			r.mu.Unlock()
		}
	}
	return a
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Pause stops new attempts from the next tick on.
func (r *Run) Pause() error {
	r.mu.Lock()
	already := r.paused
	r.paused = true
	r.mu.Unlock()
	if already {
		return nil
	}
	return r.event("pause", "")
}

// Resume continues the schedule with the next sequence number.
func (r *Run) Resume() error {
	r.mu.Lock()
	was := r.paused
	r.paused = false
	r.mu.Unlock()
	if !was {
		return nil
	}
	return r.event("resume", "")
}

// Phase writes a phase marker (a drill's own labels: warmup, fault, ...).
func (r *Run) Phase(name string) error {
	r.mu.Lock()
	r.phase = name
	r.mu.Unlock()
	return r.event("phase", name)
}

// Stop ends the schedule, waits for attempts in flight (each ends within
// the timeout) and closes the log.
func (r *Run) Stop() error {
	var err error
	r.stopOnce.Do(func() {
		close(r.stop)
		<-r.done
		if e := r.event("stop", ""); e != nil {
			err = e
		}
		if e := r.log.Close(); e != nil && err == nil {
			err = e
		}
	})
	return err
}

// Status is a run's counters.
type Status struct {
	RunID  string           `json:"runId"`
	Seq    int64            `json:"seq"`
	Paused bool             `json:"paused"`
	Phase  string           `json:"phase"`
	Counts map[string]int64 `json:"counts"`
	Ended  bool             `json:"ended"`
}

// Status returns the run's counters so far.
func (r *Run) Status() Status {
	st := Status{RunID: r.ID, Seq: r.seq.Load(), Counts: map[string]int64{}}
	r.mu.Lock()
	st.Paused, st.Phase = r.paused, r.phase
	r.mu.Unlock()
	for _, o := range Outcomes {
		c, _ := r.counts.Load(o)
		st.Counts[o] = c.(*atomic.Int64).Load()
	}
	select {
	case <-r.done:
		st.Ended = true
	default:
	}
	return st
}
