package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
)

func destroyOp(t *testing.T, e *Engine) *Operation {
	t.Helper()
	return run(t, e, func() (*Operation, error) { return e.Destroy("records", "") })
}

// record registers an image as platform build does.
func record(t *testing.T, e *Engine, digest string) {
	t.Helper()
	if op := run(t, e, func() (*Operation, error) { return e.RecordImage("records", "registry:5000/ch/records@"+digest, "") }); op.State != OpSucceeded {
		t.Fatalf("record image: %+v", op)
	}
}

func TestDestroyRemovesEverythingOnceAndRerunIsANoOp(t *testing.T) {
	e, rt, store := newTestEngine(t)
	record(t, e, goodDigest)
	record(t, e, good2Digest)
	deploy(t, e, manifest(goodDigest, "info"))
	deploy(t, e, manifest(good2Digest, "info"))
	rt.calls = nil
	op := destroyOp(t, e)
	if op.State != OpSucceeded {
		t.Fatalf("destroy: %+v", op)
	}
	if svc, _ := store.Load("records"); svc != nil {
		t.Fatalf("state survives destroy: %s", phases(svc))
	}
	inv, err := e.LoadInventory("records")
	if err != nil || inv == nil {
		t.Fatalf("inventory %v %v", inv, err)
	}
	seen := map[string]bool{}
	var got []string
	for _, s := range inv.Steps {
		key := s.Kind + " " + s.Name
		if seen[key] || s.State != StepDone {
			t.Fatalf("inventory entry %+v (seen before: %v)", s, seen[key])
		}
		seen[key] = true
		got = append(got, key)
	}
	want := "process records/a,process records/b,rootfs records/r1,rootfs records/r2," +
		"registry-manifest registry:5000/ch/records@" + goodDigest + ",registry-manifest registry:5000/ch/records@" + good2Digest + ",database records"
	if strings.Join(got, ",") != want {
		t.Fatalf("inventory %v\nwant %s", got, want)
	}
	rt.calls = nil
	if op := destroyOp(t, e); op.State != OpSucceeded || len(rt.calls) != 0 {
		t.Fatalf("rerun of a completed destroy: %+v, calls %v", op, rt.calls)
	}
}

// Covers AE6: an interrupted destroy completes on rerun, repeating no step
// that finished, and the inventory lists every object once.
func TestInterruptedDestroyCompletesOnRerun(t *testing.T) {
	e, rt, store := newTestEngine(t)
	record(t, e, goodDigest)
	deploy(t, e, manifest(goodDigest, "info"))
	rt.failOnce["rootfs records/r1"] = true
	rt.calls = nil
	op := destroyOp(t, e)
	svc, _ := store.Load("records")
	if op.State != OpFailed || op.ErrorCode != ReasonDestroyIncomplete || svc == nil || svc.Destroy == nil {
		t.Fatalf("interrupted destroy: %+v; state %+v", op, svc)
	}
	var states []string
	for _, s := range svc.Destroy.Steps {
		states = append(states, s.Kind+":"+s.State)
	}
	if !strings.Contains(strings.Join(states, " "), "rootfs:"+StepFailed) {
		t.Fatalf("step states %v", states)
	}
	if op := deploy(t, e, manifest(goodDigest, "info")); op.ErrorCode != ReasonServiceDestroying {
		t.Fatalf("deploy during a destroy: %+v", op)
	}

	rt2 := newFakeRuntime()
	e2 := NewEngine(store, rt2, time.Second)
	if err := e2.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	e2.Wait()
	if len(rt2.calls) != 0 {
		t.Fatalf("reconcile relaunched a service being destroyed: %v", rt2.calls)
	}
	op = destroyOp(t, e2)
	if op.State != OpSucceeded {
		t.Fatalf("rerun: %+v", op)
	}
	for _, c := range rt2.calls {
		if strings.HasPrefix(c, "destroy process") {
			t.Fatalf("rerun repeated a finished step: %v", rt2.calls)
		}
	}
	inv, _ := e2.LoadInventory("records")
	if inv == nil || len(inv.Steps) != 5 {
		t.Fatalf("inventory %+v", inv)
	}
	for _, s := range inv.Steps {
		if s.State != StepDone {
			t.Fatalf("inventory step %+v", s)
		}
	}
}

// A release can reference an image outside the service's own repositories
// (a failed deploy of the shared base image). Destroy keeps it: the node can
// prove only ch/<service> and ch/<service>-drillbad belong to the service.
func TestDestroyKeepsImagesOutsideTheServiceRepositories(t *testing.T) {
	e, rt, _ := newTestEngine(t)
	deploy(t, e, manifest(goodDigest, "info"))
	foreign := manifest(badDigest, "info")
	foreign.Image = "registry:5000/ch/base@" + badDigest
	rt.badImages[badDigest] = true
	deploy(t, e, foreign)
	rt.calls = nil
	if op := destroyOp(t, e); op.State != OpSucceeded {
		t.Fatalf("destroy: %+v", op)
	}
	for _, c := range rt.calls {
		if strings.Contains(c, "ch/base@") {
			t.Fatalf("destroy touched the shared base image: %v", rt.calls)
		}
	}
	inv, _ := e.LoadInventory("records")
	found := false
	for _, s := range inv.Steps {
		if s.Kind == "registry-manifest" && strings.Contains(s.Name, "ch/base@") {
			found = s.State == StepKept && strings.Contains(s.Detail, "not built by platform build for this service")
		}
	}
	if !found {
		t.Fatalf("the base image is not listed as retained: %+v", inv.Steps)
	}
}

// Ownership by record: destroy deletes an image only when platform build
// recorded it for the service and no other stored service references it.
// Three referenced images are retained: one ko-build.sh pushed under
// ch/records (never recorded), the shared base, and a recorded digest that
// records-restore also uses. Only the recorded build is deleted.
func TestDestroyDeletesOnlyRecordedImagesNoOtherServiceUses(t *testing.T) {
	e, rt, store := newTestEngine(t)
	const shared = "sha256:" + "4444444444444444444444444444444444444444444444444444444444444444"
	record(t, e, goodDigest)
	record(t, e, shared)
	deploy(t, e, manifest(goodDigest, "info"))
	deploy(t, e, manifest(good2Digest, "info")) // pushed by ko-build.sh, never recorded
	rt.badImages[badDigest] = true
	base := manifest(badDigest, "info")
	base.Image = "registry:5000/ch/base@" + badDigest
	deploy(t, e, base)
	deploy(t, e, manifest(shared, "info"))
	other := &Service{ID: "records-restore", Next: 2, Releases: []*Release{{ReleaseRecord: contracts.ReleaseRecord{ReleaseID: "records-restore/r1", Phase: contracts.PhaseServing}, Manifest: manifest(shared, "info")}}}
	if err := store.Save(other); err != nil {
		t.Fatal(err)
	}
	rt.calls = nil
	if op := destroyOp(t, e); op.State != OpSucceeded {
		t.Fatalf("destroy: %+v", op)
	}
	inv, _ := e.LoadInventory("records")
	got := map[string]string{}
	for _, s := range inv.Steps {
		if s.Kind == "registry-manifest" {
			got[s.Name] = s.State + ": " + s.Detail
		}
	}
	want := map[string]string{
		"registry:5000/ch/records@" + goodDigest:  StepDone + ": ",
		"registry:5000/ch/records@" + good2Digest: StepKept + ": not built by platform build for this service; left in place",
		"registry:5000/ch/base@" + badDigest:      StepKept + ": not built by platform build for this service; left in place",
		"registry:5000/ch/records@" + shared:      StepKept + ": still referenced by records-restore (release records-restore/r1); left in place",
	}
	if len(got) != len(want) {
		t.Fatalf("image steps %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if count(rt.calls, "destroy registry-manifest") != 1 {
		t.Fatalf("calls %v", rt.calls)
	}
}

func TestRecordImageTakesOnlyTheServiceRepositories(t *testing.T) {
	e, _, store := newTestEngine(t)
	for _, img := range []string{
		"registry:5000/ch/base@" + goodDigest,
		"registry:5000/ch/records-restore@" + goodDigest,
		"elsewhere:5000/ch/records@" + goodDigest,
		"registry:5000/ch/records:latest",
	} {
		if _, err := e.RecordImage("records", img, ""); !errors.Is(err, ErrNotOwnImage) {
			t.Fatalf("%s: %v", img, err)
		}
	}
	if op := run(t, e, func() (*Operation, error) {
		return e.RecordImage("records", "registry:5000/ch/records-drillbad@"+goodDigest, "")
	}); op.State != OpSucceeded {
		t.Fatalf("drill image: %+v", op)
	}
	svc, _ := store.Load("records")
	if len(svc.Images) != 1 {
		t.Fatalf("images %v", svc.Images)
	}
}
