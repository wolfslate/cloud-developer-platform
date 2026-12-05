package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// Failure reasons recorded on a release or an operation (KTD2, KTD4).
const (
	ReasonImagePull         = "image_pull"
	ReasonSecretMissing     = "secret_missing"
	ReasonStartExit         = "start_exit"
	ReasonReadinessTimeout  = "readiness_timeout"
	ReasonNodeRestart       = "node_restart"
	ReasonNoPreviousRelease = "no_previous_release"
	ReasonUnknownService    = "unknown_service"
	ReasonDestroyIncomplete = "destroy_incomplete"
	ReasonServiceDestroying = "service_destroying"
)

// ErrSecretMissing is wrapped by a Runtime when a secret reference does not
// exist.
var ErrSecretMissing = errors.New("secret missing")

// ExitError reports a release process that exited before it served.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("process exited with code %d", e.Code) }

// BusyError is returned when another operation holds the service (KTD3).
type BusyError struct{ Holder string }

func (e *BusyError) Error() string { return "operation in progress: " + e.Holder }

// Runtime does the work behind each phase. The real one pulls from the
// registry, extracts, supervises processes and flips the proxy; tests use a
// fake.
type Runtime interface {
	// SecretVersions returns the current version of each named secret, or
	// an error wrapping ErrSecretMissing.
	SecretVersions(ctx context.Context, names []string) (map[string]int, error)
	// Pull fetches and extracts the release's image.
	Pull(ctx context.Context, rel *Release) error
	// Start runs migrations and starts the release in its slot. A process
	// that exits is reported as *ExitError.
	Start(ctx context.Context, rel *Release) error
	// Probe waits for readiness; a process that exits meanwhile is
	// reported as *ExitError.
	Probe(ctx context.Context, rel *Release, timeout time.Duration) error
	// Switch sends the service's traffic to rel.
	Switch(service string, rel *Release)
	// Stop stops rel's process; drain waits before signalling.
	Stop(ctx context.Context, rel *Release, drain bool) error
	// Destroy removes one resource of a service being destroyed. It may set
	// step.State to StepKept, with the reason in step.Detail, for what it
	// left in place on purpose.
	Destroy(ctx context.Context, svc *Service, step *DestroyStep) error
	// Alive reports whether rel's process is running.
	Alive(rel *Release) bool
}

// DeployRequest is a validated manifest to deploy. Kind is "deploy" or
// "rotation"; DBUser overrides the login role (rotation only).
type DeployRequest struct {
	Manifest         *contracts.Manifest
	RenderedHash     string
	ReadinessTimeout time.Duration
	Kind             string
	DBUser           string
	RunID            string
}

// Engine runs operations, one at a time per service.
type Engine struct {
	store            *Store
	rt               Runtime
	readinessTimeout time.Duration
	now              func() time.Time

	mu   sync.Mutex
	busy map[string]*Operation
	ops  map[string]*Operation
	wg   sync.WaitGroup

	// OnFinish, when set, is called with each operation's final state.
	OnFinish func(Operation)

	relaunchAttempts int
	relaunchBackoff  time.Duration
}

// NewEngine returns an engine. readinessTimeout is the default for deploys
// that do not set one.
func NewEngine(store *Store, rt Runtime, readinessTimeout time.Duration) *Engine {
	return &Engine{store: store, rt: rt, readinessTimeout: readinessTimeout, now: time.Now,
		busy: map[string]*Operation{}, ops: map[string]*Operation{}, relaunchAttempts: 3, relaunchBackoff: 5 * time.Second}
}

func (e *Engine) stamp() string { return e.now().UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// Wait blocks until every running operation and relaunch has ended.
func (e *Engine) Wait() { e.wg.Wait() }

// Operation returns an operation by ID, from this boot or a service's
// last recorded operation.
func (e *Engine) Operation(id string) (*Operation, bool) {
	e.mu.Lock()
	if op, ok := e.ops[id]; ok {
		cp := *op
		e.mu.Unlock()
		return &cp, true
	}
	e.mu.Unlock()
	ids, _ := e.store.List()
	for _, sid := range ids {
		if svc, _ := e.store.Load(sid); svc != nil && svc.Op != nil && svc.Op.ID == id {
			return svc.Op, true
		}
	}
	return nil, false
}

// Status returns the stored state of a service with its running operation,
// if any, or nil when the node knows nothing of it. It never waits for the
// operation (KTD3).
func (e *Engine) Status(id string) *Service {
	svc, err := e.store.Load(id)
	if err != nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if op, ok := e.busy[id]; ok {
		if svc == nil {
			svc = &Service{ID: id}
		}
		cp := *op
		svc.Op = &cp
	}
	return svc
}

// begin claims the service for a new operation.
func (e *Engine) begin(service, kind, runID string) (*Operation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if holder, ok := e.busy[service]; ok {
		return nil, &BusyError{Holder: holder.ID}
	}
	id, err := e.store.NextOpID()
	if err != nil {
		return nil, err
	}
	op := &Operation{ID: id, Kind: kind, Service: service, State: OpRunning, RunID: runID, Started: e.stamp()}
	e.busy[service] = op
	e.ops[id] = op
	return op, nil
}

// launch runs fn for op in the background and releases the service after.
func (e *Engine) launch(op *Operation, fn func(ctx context.Context, op *Operation) error) {
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.complete(op, fn(context.Background(), op))
	}()
}

// complete records op's outcome, releases the service, and relaunches the
// serving release if its process exited while op held the service.
func (e *Engine) complete(op *Operation, err error) {
	e.mu.Lock()
	if err != nil {
		op.State = OpFailed
		if op.ErrorCode == "" {
			op.ErrorCode = "internal"
		}
		op.Error = err.Error()
	} else {
		op.State = OpSucceeded
	}
	op.Finished = e.stamp()
	final := *op
	delete(e.busy, op.Service)
	e.mu.Unlock()
	if err != nil {
		slog.Warn("operation failed", "op", op.ID, "kind", op.Kind, "service", op.Service, "code", final.ErrorCode, "error", final.Error)
	}
	if e.OnFinish != nil {
		e.OnFinish(final)
	}
	// Record the outcome on the service, if it still has state.
	if svc, lerr := e.store.Load(op.Service); lerr == nil && svc != nil {
		svc.Op = &final
		if serr := e.store.Save(svc); serr != nil {
			slog.Error("saving operation outcome", "op", op.ID, "error", serr)
		}
		// A serving process that exited while this operation held
		// the service is brought back now that it is free.
		if rel := svc.serving(); rel != nil && svc.Destroy == nil && op.Kind != "relaunch" && !e.rt.Alive(rel) {
			if _, rerr := e.Relaunch(op.Service); rerr != nil {
				slog.Warn("relaunch not started", "release", rel.ReleaseID, "error", rerr)
			}
		}
	}
}

// snapshot copies op under the engine lock, for storing in a service.
func (e *Engine) snapshot(op *Operation) *Operation {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *op
	return &cp
}

// fail records code on op and returns an error for launch. Operation
// fields change only under the engine lock, since Status copies them.
func (e *Engine) fail(op *Operation, code string, err error) error {
	e.mu.Lock()
	op.ErrorCode = code
	e.mu.Unlock()
	return fmt.Errorf("%s: %w", code, err)
}

func (e *Engine) setRelease(op *Operation, id string) {
	e.mu.Lock()
	op.ReleaseID = id
	e.mu.Unlock()
}

// Deploy starts a deploy (or rotation) and returns its operation at once.
func (e *Engine) Deploy(service string, req DeployRequest) (*Operation, error) {
	if req.Kind == "" {
		req.Kind = "deploy"
	}
	op, err := e.begin(service, req.Kind, req.RunID)
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error { return e.deploy(ctx, op, service, req) })
	return &snapshot, nil
}

func (e *Engine) deploy(ctx context.Context, op *Operation, service string, req DeployRequest) error {
	svc, err := e.loadOrNew(service)
	if err != nil {
		return err
	}
	if svc.Destroy != nil {
		return e.fail(op, ReasonServiceDestroying, errors.New("the service is being destroyed; finish the destroy first"))
	}
	m := req.Manifest
	names := secretNames(m)
	versions, verr := e.rt.SecretVersions(ctx, names)
	manifestHash := hashJSON(m)
	digest := imageDigest(m.Image)
	// The same content is a no-op only while its process really runs;
	// otherwise the deploy starts it again as a new release.
	if cur := svc.serving(); verr == nil && req.Kind == "deploy" && cur != nil &&
		cur.ManifestHash == manifestHash && cur.ImageDigest == digest && sameVersions(cur.SecretVersions, versions) && e.rt.Alive(cur) {
		e.setRelease(op, cur.ReleaseID)
		return nil
	}
	content := &Release{Manifest: m}
	content.ManifestHash, content.ImageDigest, content.RenderedHash, content.ConfigRevision = manifestHash, digest, req.RenderedHash, configRevision(m)
	return e.startRelease(ctx, op, svc, req.Kind, "", content, versions, verr, req.DBUser, req.ReadinessTimeout, contracts.PhaseSuperseded)
}

// startRelease records a new release of svc with content's image and
// configuration and takes it through the readiness gate; leftPhase is what
// the release it replaces becomes. Deploy, rollback and rotation all start
// releases this way.
func (e *Engine) startRelease(ctx context.Context, op *Operation, svc *Service, kind, source string, content *Release,
	versions map[string]int, verr error, dbUser string, timeout time.Duration, leftPhase string) error {
	rel := e.newRelease(svc, kind, source)
	rel.copyContent(content)
	rel.SecretVersions, rel.DBUser, rel.RunID = versions, dbUser, op.RunID
	e.setRelease(op, rel.ReleaseID)
	svc.Op = e.snapshot(op)
	if err := e.store.Save(svc); err != nil {
		return err
	}
	if verr != nil {
		return e.failRelease(op, svc, rel, ReasonSecretMissing, verr)
	}
	return e.run(ctx, op, svc, rel, timeout, leftPhase)
}

// Rollback starts a rollback to the newest eligible release (KTD4).
func (e *Engine) Rollback(service, runID string) (*Operation, error) {
	op, err := e.begin(service, "rollback", runID)
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error {
		svc, err := e.store.Load(service)
		if err != nil {
			return err
		}
		if svc == nil || svc.serving() == nil {
			return e.fail(op, ReasonNoPreviousRelease, errors.New("nothing is serving"))
		}
		if svc.Destroy != nil {
			return e.fail(op, ReasonServiceDestroying, errors.New("the service is being destroyed"))
		}
		target := rollbackTarget(svc)
		if target == nil {
			return e.fail(op, ReasonNoPreviousRelease, errors.New("no earlier release is eligible"))
		}
		versions, verr := e.rt.SecretVersions(ctx, secretNames(target.Manifest))
		return e.startRelease(ctx, op, svc, "rollback", target.ReleaseID, target, versions, verr, "", 0, contracts.PhaseRolledBack)
	})
	return &snapshot, nil
}

// Rotator is implemented by runtimes that can rotate a database credential
// pair (KTD9 step 6).
type Rotator interface {
	BeginRotation(ctx context.Context, service string) (string, error)
	FinishRotation(ctx context.Context, service, member string, ok bool) error
	// Alias reports a service that uses another service's credentials (a
	// restore instance); it cannot rotate them.
	Alias(service string) bool
}

// DatabasePreparer sets up a service's roles and database without starting
// a release (the restore drill restores into them first, KTD14 step 6).
type DatabasePreparer interface {
	PrepareDatabase(ctx context.Context, service string) error
}

// ReasonDatabaseSetup: the roles or database could not be set up.
const ReasonDatabaseSetup = "database_setup"

// PrepareDatabase runs the role and database setup for service as an
// operation of kind "database".
func (e *Engine) PrepareDatabase(service, runID string) (*Operation, error) {
	op, err := e.begin(service, "database", runID)
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error {
		p, ok := e.rt.(DatabasePreparer)
		if !ok {
			return e.fail(op, ReasonDatabaseSetup, errors.New("this runtime cannot set up databases"))
		}
		svc, err := e.store.Load(service)
		if err != nil {
			return err
		}
		if svc != nil && svc.Destroy != nil {
			return e.fail(op, ReasonServiceDestroying, errors.New("the service is being destroyed"))
		}
		if err := p.PrepareDatabase(ctx, service); err != nil {
			return e.fail(op, ReasonDatabaseSetup, err)
		}
		return nil
	})
	return &snapshot, nil
}

// Rotate starts a credential rotation: a new password on the inactive login
// member, then a "rotation" release of the serving content connecting as
// that member through the readiness gate. Only when it serves is the old
// member retired; if it fails, the active member is unchanged.
func (e *Engine) Rotate(service, secret, runID string) (*Operation, error) {
	op, err := e.begin(service, "rotation", runID)
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error {
		svc, err := e.store.Load(service)
		if err != nil {
			return err
		}
		if svc == nil || svc.serving() == nil {
			return e.fail(op, ReasonNoPreviousRelease, errors.New("nothing is serving"))
		}
		if secret != service+"-db-app" {
			return e.fail(op, "unsupported_secret", fmt.Errorf("only %s-db-app rotates", service))
		}
		rot, ok := e.rt.(Rotator)
		if !ok {
			return e.fail(op, "unsupported_secret", errors.New("this runtime cannot rotate"))
		}
		if rot.Alias(service) {
			return e.fail(op, "unsupported_secret", errors.New("this service uses another service's credentials; rotate them there"))
		}
		cur := svc.serving()
		versions, err := e.rt.SecretVersions(ctx, secretNames(cur.Manifest))
		if err != nil {
			return e.fail(op, ReasonSecretMissing, err)
		}
		member, err := rot.BeginRotation(ctx, service)
		if err != nil {
			return e.fail(op, "rotation_failed", err)
		}
		versions[secret]++
		runErr := e.startRelease(ctx, op, svc, "rotation", cur.ReleaseID, cur, versions, nil, member, 0, contracts.PhaseSuperseded)
		if ferr := rot.FinishRotation(ctx, service, member, runErr == nil); ferr != nil && runErr == nil {
			return e.fail(op, "rotation_failed", ferr)
		}
		return runErr
	})
	return &snapshot, nil
}

// rollbackTarget is the newest release that has served, is not the serving
// content, and whose content was never rolled back from.
func rollbackTarget(svc *Service) *Release {
	cur := svc.serving()
	rolledBack := map[string]bool{}
	for _, r := range svc.Releases {
		if r.Phase == contracts.PhaseRolledBack {
			rolledBack[r.content()] = true
		}
	}
	for i := len(svc.Releases) - 1; i >= 0; i-- {
		r := svc.Releases[i]
		if r.reachedServing() && r.ReleaseID != cur.ReleaseID && r.content() != cur.content() && !rolledBack[r.content()] {
			return r
		}
	}
	return nil
}

func (e *Engine) loadOrNew(service string) (*Service, error) {
	svc, err := e.store.Load(service)
	if err != nil || svc != nil {
		return svc, err
	}
	return &Service{ID: service, Next: 1}, nil
}

func (e *Engine) newRelease(svc *Service, kind, source string) *Release {
	rel := &Release{ReleaseRecord: contracts.ReleaseRecord{
		Environment: "local", ServiceID: svc.ID, ReleaseID: fmt.Sprintf("%s/r%d", svc.ID, svc.Next),
		PreviousRelease: svc.Serving, Kind: kind, Source: source,
	}}
	svc.Next++
	rel.Slot = "a"
	if cur := svc.serving(); cur != nil && cur.Slot == "a" {
		rel.Slot = "b"
	}
	rel.setPhase(contracts.PhasePending, e.stamp())
	svc.Releases = append(svc.Releases, rel)
	return rel
}

// run takes a recorded pending release through pull, start, probe and
// switch. The release it replaces becomes leftPhase (superseded, or
// rolled-back for a rollback).
func (e *Engine) run(ctx context.Context, op *Operation, svc *Service, rel *Release, timeout time.Duration, leftPhase string) error {
	if timeout <= 0 {
		timeout = e.readinessTimeout
	}
	if err := e.advance(svc, rel, contracts.PhasePulling); err != nil {
		return err
	}
	if err := e.rt.Pull(ctx, rel); err != nil {
		return e.failRelease(op, svc, rel, ReasonImagePull, err)
	}
	if err := e.advance(svc, rel, contracts.PhaseStarting); err != nil {
		return err
	}
	if err := e.rt.Start(ctx, rel); err != nil {
		return e.failStarted(ctx, op, svc, rel, err)
	}
	if err := e.advance(svc, rel, contracts.PhaseProbing); err != nil {
		return err
	}
	if err := e.rt.Probe(ctx, rel, timeout); err != nil {
		return e.failStarted(ctx, op, svc, rel, err)
	}

	// Record first, then move traffic (KTD2).
	now := e.stamp()
	rel.setPhase(contracts.PhaseSwitching, now)
	prev := svc.serving()
	if prev != nil {
		prev.setPhase(leftPhase, now)
	}
	rel.setPhase(contracts.PhaseServing, now)
	svc.Serving = rel.ReleaseID
	if err := e.store.Save(svc); err != nil {
		return err
	}
	e.rt.Switch(svc.ID, rel)
	if prev != nil {
		if err := e.rt.Stop(ctx, prev, true); err != nil {
			slog.Warn("stopping the previous release", "release", prev.ReleaseID, "error", err)
		}
	}
	return nil
}

func (e *Engine) advance(svc *Service, rel *Release, phase string) error {
	rel.setPhase(phase, e.stamp())
	return e.store.Save(svc)
}

// failStarted stops a started release and records why it failed.
func (e *Engine) failStarted(ctx context.Context, op *Operation, svc *Service, rel *Release, err error) error {
	reason := ReasonReadinessTimeout
	var exit *ExitError
	if errors.As(err, &exit) {
		reason = ReasonStartExit
		code := exit.Code
		rel.ExitCode = &code
	} else if rel.Phase == contracts.PhaseStarting {
		reason = ReasonStartExit
	}
	if serr := e.rt.Stop(ctx, rel, false); serr != nil {
		slog.Warn("stopping a failed release", "release", rel.ReleaseID, "error", serr)
	}
	return e.failRelease(op, svc, rel, reason, err)
}

func (e *Engine) failRelease(op *Operation, svc *Service, rel *Release, reason string, cause error) error {
	rel.setPhase(contracts.PhaseFailed, e.stamp())
	rel.FailureReason = reason
	if err := e.store.Save(svc); err != nil {
		return err
	}
	return e.fail(op, reason, cause)
}

// Reconcile runs once at boot. It trusts only the stored record: any
// operation that was running and any release short of a terminal phase
// failed with node_restart, and each serving release is started again and
// receives traffic only after it passes readiness (KTD2).
func (e *Engine) Reconcile(ctx context.Context) error {
	ids, err := e.store.List()
	if err != nil {
		return err
	}
	for _, id := range ids {
		svc, err := e.store.Load(id)
		if err != nil {
			return err
		}
		now := e.stamp()
		if svc.Op != nil && svc.Op.State == OpRunning {
			svc.Op.State, svc.Op.ErrorCode, svc.Op.Error, svc.Op.Finished = OpFailed, ReasonNodeRestart, "the node restarted during the operation", now
		}
		for _, r := range svc.Releases {
			switch r.Phase {
			case contracts.PhasePending, contracts.PhasePulling, contracts.PhaseStarting, contracts.PhaseProbing, contracts.PhaseSwitching:
				r.setPhase(contracts.PhaseFailed, now)
				r.FailureReason = ReasonNodeRestart
			}
		}
		if err := e.store.Save(svc); err != nil {
			return err
		}
		if svc.serving() == nil || svc.Destroy != nil {
			continue
		}
		if _, err := e.Relaunch(svc.ID); err != nil {
			return err
		}
	}
	return nil
}

// ReasonRelaunchFailed: the serving release could not be started again.
const ReasonRelaunchFailed = "relaunch_failed"

// Relaunch starts the serving release again (after a node restart, or when
// its process exited on its own) as an operation of kind "relaunch", which
// holds the service like any other operation. It retries a failed start;
// the proxy opens only after readiness passes.
func (e *Engine) Relaunch(service string) (*Operation, error) {
	op, err := e.begin(service, "relaunch", "")
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error {
		var last error
		for attempt := 1; attempt <= e.relaunchAttempts; attempt++ {
			svc, err := e.store.Load(service)
			if err != nil {
				return err
			}
			rel := svc.serving()
			if rel == nil || svc.Destroy != nil {
				return nil // nothing to bring back
			}
			e.setRelease(op, rel.ReleaseID)
			_ = e.rt.Stop(ctx, rel, false) // a process left by the last attempt
			if last = e.rt.Start(ctx, rel); last == nil {
				if last = e.rt.Probe(ctx, rel, e.readinessTimeout); last == nil {
					e.rt.Switch(service, rel)
					return nil
				}
			}
			slog.Warn("relaunch attempt failed", "release", rel.ReleaseID, "attempt", attempt, "error", last)
			if attempt < e.relaunchAttempts {
				time.Sleep(e.relaunchBackoff)
			}
		}
		_ = e.stopServing(ctx, service)
		return e.fail(op, ReasonRelaunchFailed, last)
	})
	return &snapshot, nil
}

func (e *Engine) stopServing(ctx context.Context, service string) error {
	svc, err := e.store.Load(service)
	if err != nil || svc == nil || svc.serving() == nil {
		return err
	}
	return e.rt.Stop(ctx, svc.serving(), false)
}

// ProcessExited is called by the runtime when a release process exits on
// its own. If it was the serving release, it is relaunched (the runtime has
// already closed the proxy); if another operation holds the service, that
// operation decides what serves next.
func (e *Engine) ProcessExited(rel *Release) {
	svc, err := e.store.Load(rel.ServiceID)
	if err != nil || svc == nil || svc.Serving != rel.ReleaseID {
		return
	}
	slog.Warn("the serving release exited", "release", rel.ReleaseID)
	if _, err := e.Relaunch(rel.ServiceID); err != nil {
		slog.Warn("relaunch not started", "release", rel.ReleaseID, "error", err)
	}
}

// secretNames lists the secret references of a manifest, sorted.
func secretNames(m *contracts.Manifest) []string {
	var names []string
	for _, ref := range m.SecretRefs {
		names = append(names, strings.TrimPrefix(ref, "secret://"))
	}
	sort.Strings(names)
	return names
}

func sameVersions(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func imageDigest(image string) string {
	_, digest, _ := strings.Cut(image, "@")
	return digest
}

// hashJSON is SHA-256 over the JSON encoding of v; encoding/json sorts map
// keys, so equal manifests hash equally whatever their YAML formatting.
func hashJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // a manifest always encodes
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// configRevision covers the non-secret configuration and the secret
// references, never secret values (KTD4).
func configRevision(m *contracts.Manifest) string {
	return hashJSON(struct {
		Env        map[string]string `json:"env"`
		SecretRefs map[string]string `json:"secretRefs"`
	}{m.Env, m.SecretRefs})
}
