package node

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// fakeRuntime scripts what each step does and records the order of calls.
type fakeRuntime struct {
	mu        sync.Mutex
	calls     []string
	missing   map[string]bool // secret refs that do not exist
	badImages map[string]bool // images that cannot be pulled
	exitOn    map[string]int  // image -> exit code during starting
	notReady  map[string]bool // image -> readiness never passes
	block     chan struct{}   // when set, Pull waits on it
	startGate chan struct{}   // when set, Start waits on it
	startFail int             // the next startFail Start calls fail
	serving   map[string]string
	running   map[string]bool // release ID -> process running
	failOnce  map[string]bool // destroy steps ("kind name") that fail the first time
	saved     func() *Service // reads the stored state at the moment of Switch
	atSwitch  []string        // serving release in the stored state at each Switch
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{failOnce: map[string]bool{}, missing: map[string]bool{}, badImages: map[string]bool{}, exitOn: map[string]int{}, notReady: map[string]bool{}, serving: map[string]string{}, running: map[string]bool{}}
}

func (f *fakeRuntime) log(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeRuntime) SecretVersions(_ context.Context, names []string) (map[string]int, error) {
	f.log("secrets %s", strings.Join(names, ","))
	out := map[string]int{}
	for _, n := range names {
		if f.missing[n] {
			return nil, fmt.Errorf("secret %s: %w", n, ErrSecretMissing)
		}
		out[n] = 1
	}
	return out, nil
}

func (f *fakeRuntime) Pull(_ context.Context, rel *Release) error {
	if f.block != nil {
		<-f.block
	}
	f.log("pull %s", rel.ReleaseID)
	if f.badImages[rel.ImageDigest] {
		return errors.New("manifest unknown")
	}
	return nil
}

func (f *fakeRuntime) Start(_ context.Context, rel *Release) error {
	if f.startGate != nil {
		<-f.startGate
	}
	f.log("start %s slot %s", rel.ReleaseID, rel.Slot)
	if code, ok := f.exitOn[rel.ImageDigest]; ok {
		return &ExitError{Code: code}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startFail > 0 {
		f.startFail--
		return &ExitError{Code: 1}
	}
	f.running[rel.ReleaseID] = true
	return nil
}

func (f *fakeRuntime) Probe(_ context.Context, rel *Release, _ time.Duration) error {
	f.log("probe %s", rel.ReleaseID)
	if f.notReady[rel.ImageDigest] {
		return errors.New("readiness did not pass")
	}
	return nil
}

func (f *fakeRuntime) Switch(service string, rel *Release) {
	f.log("switch %s -> %s", service, rel.ReleaseID)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.serving[service] = rel.ReleaseID
	if f.saved != nil {
		if svc := f.saved(); svc != nil {
			f.atSwitch = append(f.atSwitch, svc.Serving)
		}
	}
}

func (f *fakeRuntime) Stop(_ context.Context, rel *Release, drain bool) error {
	f.log("stop %s drain=%v", rel.ReleaseID, drain)
	f.mu.Lock()
	delete(f.running, rel.ReleaseID)
	f.mu.Unlock()
	return nil
}

func (f *fakeRuntime) Alive(rel *Release) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[rel.ReleaseID]
}

func (f *fakeRuntime) Destroy(_ context.Context, svc *Service, step *DestroyStep) error {
	f.log("destroy %s %s", step.Kind, step.Name)
	key := step.Kind + " " + step.Name
	if f.failOnce[key] {
		delete(f.failOnce, key)
		return errors.New("interrupted")
	}
	return nil
}

func (f *fakeRuntime) servingOf(service string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.serving[service]
}

const (
	goodDigest  = "sha256:" + "1111111111111111111111111111111111111111111111111111111111111111"
	good2Digest = "sha256:" + "2222222222222222222222222222222222222222222222222222222222222222"
	badDigest   = "sha256:" + "3333333333333333333333333333333333333333333333333333333333333333"
)

func manifest(digest, logLevel string) *contracts.Manifest {
	return &contracts.Manifest{
		ContractVersion: contracts.ContractVersion, ServiceID: "records",
		Image: "registry:5000/ch/records@" + digest, Port: 8080, ReadinessPath: "/readyz",
		Resources: contracts.Resources{
			Requests: contracts.ResourceList{CPU: "100m", Memory: "64Mi"},
			Limits:   contracts.ResourceList{CPU: "250m", Memory: "128Mi"},
		},
		Env:        map[string]string{"LOG_LEVEL": logLevel},
		SecretRefs: map[string]string{"DATABASE_PASSWORD_FILE": "secret://records-db-app"},
		Telemetry:  contracts.Telemetry{MetricsPath: "/metrics"},
	}
}

func newTestEngine(t *testing.T) (*Engine, *fakeRuntime, *Store) {
	t.Helper()
	store := NewStore(t.TempDir())
	rt := newFakeRuntime()
	rt.saved = func() *Service { s, _ := store.Load("records"); return s }
	return NewEngine(store, rt, time.Second), rt, store
}

// run starts an operation and waits for it to end.
func run(t *testing.T, e *Engine, start func() (*Operation, error)) *Operation {
	t.Helper()
	op, err := start()
	if err != nil {
		t.Fatal(err)
	}
	e.Wait()
	got, ok := e.Operation(op.ID)
	if !ok {
		t.Fatalf("operation %s vanished", op.ID)
	}
	return got
}

func deploy(t *testing.T, e *Engine, m *contracts.Manifest) *Operation {
	t.Helper()
	return run(t, e, func() (*Operation, error) { return e.Deploy("records", DeployRequest{Manifest: m}) })
}

func phases(svc *Service) string {
	var out []string
	for _, r := range svc.Releases {
		p := r.Phase
		if r.FailureReason != "" {
			p += "(" + r.FailureReason + ")"
		}
		out = append(out, r.ReleaseID+":"+p)
	}
	return strings.Join(out, " ")
}

func TestDeployWalksThePhasesAndRecordsBeforeSwitching(t *testing.T) {
	e, rt, store := newTestEngine(t)
	op := deploy(t, e, manifest(goodDigest, "info"))
	if op.State != OpSucceeded || op.ReleaseID != "records/r1" {
		t.Fatalf("op %+v", op)
	}
	svc, _ := store.Load("records")
	r := svc.Releases[0]
	for _, p := range []string{contracts.PhasePending, contracts.PhasePulling, contracts.PhaseStarting, contracts.PhaseProbing, contracts.PhaseSwitching, contracts.PhaseServing} {
		if r.Timestamps[p] == "" {
			t.Errorf("no timestamp for %s: %v", p, r.Timestamps)
		}
	}
	if svc.Serving != "records/r1" || r.Phase != contracts.PhaseServing || r.Environment != "local" || r.ImageDigest != goodDigest || r.Slot != "a" {
		t.Fatalf("state %+v release %+v", svc, r)
	}
	if rt.atSwitch[0] != "records/r1" {
		t.Fatalf("the record said %q when the proxy switched; it must be written first", rt.atSwitch[0])
	}
	want := []string{"secrets records-db-app", "pull records/r1", "start records/r1 slot a", "probe records/r1", "switch records -> records/r1"}
	if strings.Join(rt.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %v, want %v", rt.calls, want)
	}
}

// Covers AE3: each failed deploy keeps the previous release serving.
func TestFailedDeploysKeepThePreviousReleaseServing(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		setup        func(rt *fakeRuntime, m *contracts.Manifest)
		started      bool
	}{
		{"bad image", ReasonImagePull, func(rt *fakeRuntime, m *contracts.Manifest) { rt.badImages[badDigest] = true }, false},
		{"missing secret", ReasonSecretMissing, func(rt *fakeRuntime, m *contracts.Manifest) {
			m.SecretRefs["OTHER_FILE"] = "secret://missing"
			rt.missing["missing"] = true
		}, false},
		{"process exits", ReasonStartExit, func(rt *fakeRuntime, m *contracts.Manifest) { rt.exitOn[badDigest] = 3 }, true},
		{"readiness never passes", ReasonReadinessTimeout, func(rt *fakeRuntime, m *contracts.Manifest) { rt.notReady[badDigest] = true }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, rt, store := newTestEngine(t)
			deploy(t, e, manifest(goodDigest, "info"))
			m := manifest(badDigest, "info")
			c.setup(rt, m)
			rt.calls = nil
			op := deploy(t, e, m)
			svc, _ := store.Load("records")
			bad := svc.Releases[1]
			if op.State != OpFailed || op.ErrorCode != c.reason || bad.Phase != contracts.PhaseFailed || bad.FailureReason != c.reason {
				t.Fatalf("op %+v; releases %s", op, phases(svc))
			}
			if svc.Serving != "records/r1" || svc.Releases[0].Phase != contracts.PhaseServing || rt.servingOf("records") != "records/r1" {
				t.Fatalf("previous release no longer serving: %s; proxy %s", phases(svc), rt.servingOf("records"))
			}
			startedBad := false
			for _, call := range rt.calls {
				startedBad = startedBad || strings.HasPrefix(call, "start records/r2")
				if strings.HasPrefix(call, "switch") || strings.HasPrefix(call, "stop records/r1") {
					t.Fatalf("a failed deploy touched the serving release: %v", rt.calls)
				}
			}
			if startedBad != c.started {
				t.Fatalf("process started=%v, want %v: %v", startedBad, c.started, rt.calls)
			}
			if c.reason == ReasonStartExit && (bad.ExitCode == nil || *bad.ExitCode != 3) {
				t.Fatalf("exit code not recorded: %+v", bad)
			}
			if rt.running["records/r2"] {
				t.Fatal("the failed release is still running")
			}
		})
	}
}

func TestRedeployingTheServingReleaseIsANoOp(t *testing.T) {
	e, rt, store := newTestEngine(t)
	deploy(t, e, manifest(goodDigest, "info"))
	rt.calls = nil
	op := deploy(t, e, manifest(goodDigest, "info"))
	svc, _ := store.Load("records")
	if op.State != OpSucceeded || op.ReleaseID != "records/r1" || len(svc.Releases) != 1 {
		t.Fatalf("op %+v releases %s", op, phases(svc))
	}
	for _, c := range rt.calls {
		if !strings.HasPrefix(c, "secrets") {
			t.Fatalf("no-op deploy did work: %v", rt.calls)
		}
	}
}

func TestSecondOperationIsRefusedWithTheHolder(t *testing.T) {
	e, rt, _ := newTestEngine(t)
	rt.block = make(chan struct{})
	first, err := e.Deploy("records", DeployRequest{Manifest: manifest(goodDigest, "info")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Deploy("records", DeployRequest{Manifest: manifest(good2Digest, "info")})
	var busy *BusyError
	if !errors.As(err, &busy) || busy.Holder != first.ID {
		t.Fatalf("second deploy: %v, want BusyError naming %s", err, first.ID)
	}
	if _, err := e.Rollback("records", ""); !errors.As(err, &busy) {
		t.Fatalf("rollback during deploy: %v", err)
	}
	if svc := e.Status("records"); svc == nil || svc.Op == nil || svc.Op.ID != first.ID {
		t.Fatalf("status during the deploy: %+v", svc)
	}
	close(rt.block)
	e.Wait()
}

// Covers AE3: rollback restores the previous digest and configuration and
// never returns to a rolled-back release.
func TestRollbackRules(t *testing.T) {
	e, rt, store := newTestEngine(t)
	if op := run(t, e, func() (*Operation, error) { return e.Rollback("records", "") }); op.ErrorCode != ReasonNoPreviousRelease {
		t.Fatalf("rollback with nothing deployed: %+v", op)
	}
	deploy(t, e, manifest(goodDigest, "info"))  // r1
	deploy(t, e, manifest(good2Digest, "info")) // r2
	deploy(t, e, manifest(badDigest, "debug"))  // r3: passes readiness, then found bad

	op := run(t, e, func() (*Operation, error) { return e.Rollback("records", "") })
	svc, _ := store.Load("records")
	r4 := svc.Releases[3]
	if op.State != OpSucceeded || svc.Serving != "records/r4" || r4.Kind != "rollback" || r4.Source != "records/r2" ||
		r4.ImageDigest != good2Digest || r4.ConfigRevision != svc.Releases[1].ConfigRevision || svc.Releases[2].Phase != contracts.PhaseRolledBack {
		t.Fatalf("first rollback: op %+v; %s; r4 %+v", op, phases(svc), r4)
	}

	op = run(t, e, func() (*Operation, error) { return e.Rollback("records", "") })
	svc, _ = store.Load("records")
	r5 := svc.Releases[4]
	if op.State != OpSucceeded || r5.Source != "records/r1" || r5.ImageDigest != goodDigest || svc.Releases[3].Phase != contracts.PhaseRolledBack {
		t.Fatalf("second rollback did not go one step further back: %s; r5 %+v", phases(svc), r5)
	}
	if rt.servingOf("records") != "records/r5" {
		t.Fatalf("proxy serves %s", rt.servingOf("records"))
	}

	op = run(t, e, func() (*Operation, error) { return e.Rollback("records", "") })
	if op.State != OpFailed || op.ErrorCode != ReasonNoPreviousRelease {
		t.Fatalf("third rollback: %+v (%s)", op, phases(svc))
	}
}

// A node restart in the middle of a deploy fails that release and brings the
// serving release back, without trusting anything but the record.
func TestReconcileAfterRestart(t *testing.T) {
	e, rt, store := newTestEngine(t)
	deploy(t, e, manifest(goodDigest, "info"))
	svc, _ := store.Load("records")
	svc.Releases = append(svc.Releases, &Release{ReleaseRecord: contracts.ReleaseRecord{ReleaseID: "records/r2", Phase: contracts.PhaseProbing, Timestamps: map[string]string{}}, Slot: "b"})
	svc.Next = 3
	svc.Op = &Operation{ID: "op-records-2", Kind: "deploy", Service: "records", State: OpRunning, ReleaseID: "records/r2"}
	if err := store.Save(svc); err != nil {
		t.Fatal(err)
	}

	rt2 := newFakeRuntime()
	e2 := NewEngine(store, rt2, time.Second)
	if err := e2.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	e2.Wait()
	svc, _ = store.Load("records")
	if svc.Releases[1].Phase != contracts.PhaseFailed || svc.Releases[1].FailureReason != ReasonNodeRestart || svc.Op.Kind != "relaunch" || svc.Op.State != OpSucceeded {
		t.Fatalf("after restart: %s; op %+v", phases(svc), svc.Op)
	}
	if svc.Serving != "records/r1" || rt2.servingOf("records") != "records/r1" {
		t.Fatalf("serving release not relaunched: %s, proxy %q", phases(svc), rt2.servingOf("records"))
	}
	want := []string{"stop records/r1 drain=false", "start records/r1 slot a", "probe records/r1", "switch records -> records/r1"}
	if strings.Join(rt2.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("reconcile calls %v, want %v (the proxy only after readiness)", rt2.calls, want)
	}
	_ = rt
}

// A crash after the record write but before the proxy flip: on boot the
// proxy follows the record.
func TestReconcileFollowsTheRecordAfterACrashAtSwitch(t *testing.T) {
	e, _, store := newTestEngine(t)
	deploy(t, e, manifest(goodDigest, "info"))
	deploy(t, e, manifest(good2Digest, "info"))
	svc, _ := store.Load("records")
	if svc.Serving != "records/r2" {
		t.Fatal(phases(svc))
	}
	rt2 := newFakeRuntime()
	e2 := NewEngine(store, rt2, time.Second)
	if err := e2.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	e2.Wait()
	if rt2.servingOf("records") != "records/r2" {
		t.Fatalf("proxy serves %q after reboot, record says records/r2", rt2.servingOf("records"))
	}
}

func TestReleaseIDsAreMonotonicPerService(t *testing.T) {
	e, rt, store := newTestEngine(t)
	rt.badImages[badDigest] = true
	deploy(t, e, manifest(goodDigest, "info"))
	deploy(t, e, manifest(badDigest, "info"))
	deploy(t, e, manifest(good2Digest, "info"))
	svc, _ := store.Load("records")
	var ids []string
	for _, r := range svc.Releases {
		ids = append(ids, r.ReleaseID)
	}
	if !sort.StringsAreSorted(ids) || strings.Join(ids, ",") != "records/r1,records/r2,records/r3" {
		t.Fatalf("release IDs %v", ids)
	}
}

// exit simulates the serving release's process exiting on its own.
func (f *fakeRuntime) exit(e *Engine, store *Store, releaseID string) {
	f.mu.Lock()
	delete(f.running, releaseID)
	f.mu.Unlock()
	svc, _ := store.Load("records")
	for _, r := range svc.Releases {
		if r.ReleaseID == releaseID {
			e.ProcessExited(r)
		}
	}
}

func count(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// A serving process that exits is relaunched by an operation of kind
// relaunch, which holds the service until it ends and retries a failed start.
func TestServingExitIsRelaunchedUnderTheServiceLock(t *testing.T) {
	e, rt, store := newTestEngine(t)
	e.relaunchBackoff = 0
	deploy(t, e, manifest(goodDigest, "info"))
	rt.calls = nil
	rt.startGate = make(chan struct{})
	rt.startFail = 1
	rt.exit(e, store, "records/r1")
	_, err := e.Deploy("records", DeployRequest{Manifest: manifest(good2Digest, "info")})
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("deploy during the relaunch: %v, want BusyError", err)
	}
	if svc := e.Status("records"); svc.Op == nil || svc.Op.Kind != "relaunch" || svc.Op.ID != busy.Holder {
		t.Fatalf("status during the relaunch: %+v", svc.Op)
	}
	close(rt.startGate)
	e.Wait()
	svc, _ := store.Load("records")
	if svc.Op.Kind != "relaunch" || svc.Op.State != OpSucceeded || svc.Serving != "records/r1" || !rt.Alive(svc.serving()) {
		t.Fatalf("after the relaunch: %+v; %s", svc.Op, phases(svc))
	}
	if n := count(rt.calls, "start records/r1"); n != 2 {
		t.Fatalf("start attempts %d, want 2 (one failure, one retry): %v", n, rt.calls)
	}
}

func TestRelaunchGivesUpAfterItsAttempts(t *testing.T) {
	e, rt, store := newTestEngine(t)
	e.relaunchBackoff = 0
	deploy(t, e, manifest(goodDigest, "info"))
	rt.calls = nil
	rt.startFail = 3
	rt.exit(e, store, "records/r1")
	e.Wait()
	svc, _ := store.Load("records")
	if svc.Op.Kind != "relaunch" || svc.Op.State != OpFailed || svc.Op.ErrorCode != ReasonRelaunchFailed {
		t.Fatalf("relaunch outcome: %+v", svc.Op)
	}
	if n := count(rt.calls, "start records/r1"); n != 3 || rt.calls[len(rt.calls)-1] != "stop records/r1 drain=false" {
		t.Fatalf("calls %v", rt.calls)
	}
}

// An exit while another operation holds the service is relaunched when
// that operation ends.
func TestExitDuringAnOperationIsRelaunchedAfterIt(t *testing.T) {
	e, rt, store := newTestEngine(t)
	e.relaunchBackoff = 0
	deploy(t, e, manifest(goodDigest, "info"))
	rt.badImages[badDigest] = true
	rt.block = make(chan struct{})
	if _, err := e.Deploy("records", DeployRequest{Manifest: manifest(badDigest, "info")}); err != nil {
		t.Fatal(err)
	}
	rt.exit(e, store, "records/r1")
	close(rt.block)
	e.Wait()
	svc, _ := store.Load("records")
	if svc.Op.Kind != "relaunch" || svc.Op.State != OpSucceeded || svc.Serving != "records/r1" || !rt.Alive(svc.serving()) {
		t.Fatalf("after the failed deploy: %+v; %s", svc.Op, phases(svc))
	}
}

// Redeploying the serving release is a no-op only while its process runs.
func TestRedeployOfADeadServingReleaseStartsANewOne(t *testing.T) {
	e, rt, store := newTestEngine(t)
	deploy(t, e, manifest(goodDigest, "info"))
	rt.mu.Lock()
	delete(rt.running, "records/r1")
	rt.mu.Unlock()
	op := deploy(t, e, manifest(goodDigest, "info"))
	svc, _ := store.Load("records")
	if op.State != OpSucceeded || op.ReleaseID != "records/r2" || svc.Serving != "records/r2" {
		t.Fatalf("op %+v; %s", op, phases(svc))
	}
}

// rotatingRuntime adds rotation and database setup to the fake.
type rotatingRuntime struct {
	*fakeRuntime
	alias    map[string]bool
	prepared []string
	prepErr  error
}

func (r *rotatingRuntime) BeginRotation(_ context.Context, service string) (string, error) {
	r.log("begin rotation %s", service)
	return "records_app_b", nil
}

func (r *rotatingRuntime) FinishRotation(_ context.Context, service, member string, ok bool) error {
	r.log("finish rotation %s %s %v", service, member, ok)
	return nil
}

func (r *rotatingRuntime) Alias(service string) bool { return r.alias[service] }

func (r *rotatingRuntime) PrepareDatabase(_ context.Context, service string) error {
	r.prepared = append(r.prepared, service)
	return r.prepErr
}

func TestRestoreInstanceCannotRotateItsIdentitysCredentials(t *testing.T) {
	store := NewStore(t.TempDir())
	rt := &rotatingRuntime{fakeRuntime: newFakeRuntime(), alias: map[string]bool{"records": true}}
	e := NewEngine(store, rt, time.Second)
	deploy(t, e, manifest(goodDigest, "info"))
	op := run(t, e, func() (*Operation, error) { return e.Rotate("records", "records-db-app", "") })
	if op.State != OpFailed || op.ErrorCode != "unsupported_secret" {
		t.Fatalf("rotation of an alias: %+v", op)
	}
	for _, c := range rt.calls {
		if strings.HasPrefix(c, "begin rotation") {
			t.Fatalf("rotation began: %v", rt.calls)
		}
	}
	rt.alias = nil
	if op := run(t, e, func() (*Operation, error) { return e.Rotate("records", "records-db-app", "") }); op.State != OpSucceeded {
		t.Fatalf("rotation of its own credentials: %+v", op)
	}
}

func TestPrepareDatabaseIsAnOperation(t *testing.T) {
	store := NewStore(t.TempDir())
	rt := &rotatingRuntime{fakeRuntime: newFakeRuntime()}
	e := NewEngine(store, rt, time.Second)
	if op := run(t, e, func() (*Operation, error) { return e.PrepareDatabase("records", "") }); op.State != OpSucceeded || op.Kind != "database" {
		t.Fatalf("prepare: %+v", op)
	}
	rt.prepErr = errors.New("boom")
	if op := run(t, e, func() (*Operation, error) { return e.PrepareDatabase("records", "") }); op.State != OpFailed || op.ErrorCode != ReasonDatabaseSetup {
		t.Fatalf("failed prepare: %+v", op)
	}
	if strings.Join(rt.prepared, ",") != "records,records" {
		t.Fatalf("prepared %v", rt.prepared)
	}
}
