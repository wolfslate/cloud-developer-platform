package node

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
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
		others, err := e.imagesOfOtherServices(service)
		if err != nil {
			return err
		}
		svc.Destroy = &DestroyState{Started: e.stamp(), Steps: planDestroy(svc, others)}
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
		stepCtx, cancel := context.WithTimeout(ctx, destroyStepTimeout)
		err := e.rt.Destroy(stepCtx, svc, step)
		cancel()
		if err != nil {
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

// destroyStepTimeout bounds each destroy step.
const destroyStepTimeout = 2 * time.Minute

// imagesOfOtherServices maps each image another stored service references,
// in a release or in its build record, to that service.
func (e *Engine) imagesOfOtherServices(service string) (map[string]string, error) {
	ids, err := e.store.List()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, id := range ids {
		if id == service {
			continue
		}
		other, err := e.store.Load(id)
		if err != nil {
			return nil, err
		}
		for _, img := range other.Images {
			out[img] = id + " (build record)"
		}
		for _, r := range other.Releases {
			if r.Manifest != nil {
				out[r.Manifest.Image] = id + " (release " + r.ReleaseID + ")"
			}
		}
	}
	return out, nil
}

// planDestroy lists every resource of the service, each once: processes
// first, so nothing is running from a directory that is being removed. An
// image manifest is deleted only when platform build recorded it for this
// service, it is in the service's own repository on the platform's registry,
// and no other service's release uses it (ownership by record, not by name);
// any other image a release referenced is listed as retained with the reason.
func planDestroy(svc *Service, others map[string]string) []*DestroyStep {
	var steps []*DestroyStep
	for _, slot := range []string{"a", "b"} {
		steps = append(steps, &DestroyStep{Kind: "process", Name: svc.ID + "/" + slot, State: StepPending})
	}
	images := map[string]bool{}
	for _, img := range svc.Images {
		images[img] = true
	}
	for _, r := range svc.Releases {
		steps = append(steps, &DestroyStep{Kind: "rootfs", Name: r.ReleaseID, State: StepPending})
		if r.Manifest != nil && r.ImageDigest != "" {
			images[r.Manifest.Image] = true
		}
	}
	recorded := map[string]bool{}
	for _, img := range svc.Images {
		recorded[img] = true
	}
	var names []string
	for img := range images {
		names = append(names, img)
	}
	sort.Strings(names)
	for _, img := range names {
		step := &DestroyStep{Kind: "registry-manifest", Name: img, State: StepPending}
		switch {
		case !recorded[img] || !ownRepository(svc.ID, img):
			step.State, step.Detail = StepKept, "not built by platform build for this service; left in place"
		case others[img] != "":
			step.State, step.Detail = StepKept, "still referenced by "+others[img]+"; left in place"
		}
		steps = append(steps, step)
	}
	steps = append(steps, &DestroyStep{Kind: "database", Name: svc.ID, State: StepPending})
	return steps
}

// ownRepository reports whether image is in ch/<service> or
// ch/<service>-drillbad on the platform's registry, the repositories
// platform build pushes the service's images to.
func ownRepository(service, image string) bool {
	repo, _, _ := strings.Cut(image, "@")
	return repo == contracts.Registry+"/ch/"+service || repo == contracts.Registry+"/ch/"+service+"-drillbad"
}

// RecordImage records an image platform build pushed for the service, so a
// later destroy may delete it. It holds the service like any operation (so
// it never races a deploy's state writes) but runs before it returns: the
// record is saved before the caller is answered.
func (e *Engine) RecordImage(service, image, runID string) (*Operation, error) {
	if !ownRepository(service, image) || !digestRef.MatchString(image) {
		return nil, fmt.Errorf("%w: the image is not <%s/ch/%s[-drillbad]>@sha256:<64 hex>", ErrNotOwnImage, contracts.Registry, service)
	}
	op, err := e.begin(service, "record-image", runID)
	if err != nil {
		return nil, err
	}
	e.complete(op, e.recordImage(op, service, image))
	return e.snapshot(op), nil
}

func (e *Engine) recordImage(op *Operation, service, image string) error {
	svc, err := e.loadOrNew(service)
	if err != nil {
		return err
	}
	if svc.Destroy != nil {
		return e.fail(op, ReasonServiceDestroying, errors.New("the service is being destroyed"))
	}
	for _, img := range svc.Images {
		if img == image {
			return nil
		}
	}
	svc.Images = append(svc.Images, image)
	return e.store.Save(svc)
}

// ErrNotOwnImage: an image outside the service's own repositories.
var ErrNotOwnImage = errors.New("not the service's image")

var digestRef = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// LoadInventory returns the inventory of a completed destroy, or nil.
func (e *Engine) LoadInventory(service string) (*Inventory, error) {
	var inv Inventory
	err := readJSONFile(filepath.Join(e.store.dir, "inventory", service+".json"), &inv)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return &inv, err
}
