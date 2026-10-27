package node

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
)

// Destroy step states.
const (
	StepPending = "pending"
	StepDone    = "removed"
	StepFailed  = "failed-to-delete"
	StepKept    = "retained"
)

// DestroyStep is one resource a destroy removes, with its outcome. Kinds:
// process (a slot's running release), rootfs (an extracted release
// directory the node created), registry-manifest (an image digest the
// service deployed), database (the service's database and roles).
type DestroyStep struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// DestroyState is a destroy in progress. It is planned once and saved after
// every step, so a rerun continues where an interrupted one stopped (KTD15).
type DestroyState struct {
	Started string         `json:"started"`
	Steps   []*DestroyStep `json:"steps"`
}

// Inventory is what a destroy removed, kept and failed to remove. It is
// written when the destroy completes, after the service's state is gone.
type Inventory struct {
	Service  string         `json:"service"`
	Finished string         `json:"finished"`
	Steps    []*DestroyStep `json:"steps"`
}

// Destroy starts or resumes the destroy of a service.
func (e *Engine) Destroy(service, runID string) (*Operation, error) {
	op, err := e.begin(service, "destroy", runID)
	if err != nil {
		return nil, err
	}
	snapshot := *op
	e.launch(op, func(ctx context.Context, op *Operation) error { return e.destroy(ctx, op, service) })
	return &snapshot, nil
}

func (e *Engine) destroy(ctx context.Context, op *Operation, service string) error {
	svc, err := e.store.Load(service)
	if err != nil {
		return err
	}
	if svc == nil {
		return nil // nothing left: a rerun of a completed destroy is a no-op
	}
	if svc.Destroy == nil {
		svc.Destroy = &DestroyState{Started: e.stamp(), Steps: planDestroy(svc)}
	}
	svc.Op = e.snapshot(op)
	if err := e.store.Save(svc); err != nil {
		return err
	}
	var failed []string
	for _, step := range svc.Destroy.Steps {
		if step.State == StepDone || step.State == StepKept {
			continue
		}
		if err := e.rt.Destroy(ctx, svc, step); err != nil {
			step.State, step.Detail = StepFailed, err.Error()
			failed = append(failed, step.Kind+" "+step.Name)
		} else if step.State != StepKept {
			step.State, step.Detail = StepDone, ""
		}
		if err := e.store.Save(svc); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if len(failed) > 0 {
		return e.fail(op, ReasonDestroyIncomplete, fmt.Errorf("could not remove %v; rerun destroy", failed))
	}
	inv := Inventory{Service: service, Finished: e.stamp(), Steps: svc.Destroy.Steps}
	if err := writeJSONFile(filepath.Join(e.store.dir, "inventory", service+".json"), inv); err != nil {
		return err
	}
	if err := e.store.Remove(service); err != nil {
		return err
	}
	slog.Info("service destroyed", "service", service, "steps", len(inv.Steps))
	return nil
}

// planDestroy lists every resource the node created for the service, each
// once: processes first, so nothing is running from a directory that is
// being removed.
func planDestroy(svc *Service) []*DestroyStep {
	var steps []*DestroyStep
	for _, slot := range []string{"a", "b"} {
		steps = append(steps, &DestroyStep{Kind: "process", Name: svc.ID + "/" + slot, State: StepPending})
	}
	digests := map[string]bool{}
	for _, r := range svc.Releases {
		steps = append(steps, &DestroyStep{Kind: "rootfs", Name: r.ReleaseID, State: StepPending})
		if r.ImageDigest != "" {
			digests[r.Manifest.Image] = true
		}
	}
	var images []string
	for img := range digests {
		images = append(images, img)
	}
	sort.Strings(images)
	for _, img := range images {
		step := &DestroyStep{Kind: "registry-manifest", Name: img, State: StepPending}
		if !ownRepository(svc.ID, img) {
			// Only the service's own repositories are provably its images;
			// anything else (a deploy that named the shared base image) stays.
			step.State, step.Detail = StepKept, "the image is not in the service's repository; left in place"
		}
		steps = append(steps, step)
	}
	steps = append(steps, &DestroyStep{Kind: "database", Name: svc.ID, State: StepPending})
	return steps
}

// ownRepository reports whether image is in ch/<service> or
// ch/<service>-drillbad, the repositories platform build pushes the
// service's images to.
func ownRepository(service, image string) bool {
	repo, _, _ := strings.Cut(image, "@")
	path := repo[strings.Index(repo, "/")+1:]
	return path == "ch/"+service || path == "ch/"+service+"-drillbad"
}

// LoadInventory returns the inventory of a completed destroy, or nil.
func (e *Engine) LoadInventory(service string) (*Inventory, error) {
	var inv Inventory
	err := readJSONFile(filepath.Join(e.store.dir, "inventory", service+".json"), &inv)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return &inv, err
}
