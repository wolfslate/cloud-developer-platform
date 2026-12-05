package node

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"ch.local/cloud-developer-platform/internal/contracts"
	"ch.local/cloud-developer-platform/internal/safejson"
)

// API is the node's admin API (KTD1, ID24). Every call except /healthz and
// /metrics needs the admin token from ops-secrets. Mutating calls carry the
// run ID in X-Run-ID and are refused while another run holds the lease.
type API struct {
	Engine   *Engine
	Leases   *Leases
	Secrets  *Secrets
	Runtime  *RealRuntime // nil in tests that need no proxies
	Services []string
	Token    func() (string, error)
	Registry *prometheus.Registry
}

// MaxDeployBody caps a deploy request.
const MaxDeployBody = 128 << 10

// Handler returns the API's routes.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	if a.Registry != nil {
		mux.Handle("GET /metrics", promhttp.HandlerFor(a.Registry, promhttp.HandlerOpts{}))
	}
	auth := func(h http.HandlerFunc) http.Handler { return a.authorize(h) }
	mux.Handle("POST /v1/services/{id}/deploy", auth(a.deploy))
	mux.Handle("POST /v1/services/{id}/rollback", auth(a.mutate("rollback")))
	mux.Handle("POST /v1/services/{id}/destroy", auth(a.mutate("destroy")))
	mux.Handle("POST /v1/services/{id}/rotate/{secret}", auth(a.mutate("rotate")))
	mux.Handle("POST /v1/services/{id}/images", auth(a.recordImage))
	mux.Handle("POST /v1/services/{id}/database", auth(a.mutate("database")))
	mux.Handle("POST /v1/services/{id}/write-gate", auth(a.writeGate))
	mux.Handle("GET /v1/services/{id}/inflight", auth(a.inflight))
	mux.Handle("GET /v1/services/{id}", auth(a.status))
	mux.Handle("GET /v1/operations/{id}", auth(a.operation))
	mux.Handle("GET /v1/secrets/{name}", auth(a.secret))
	mux.Handle("GET /v1/inventory", auth(a.inventory))
	mux.Handle("POST /v1/lease", auth(a.lease))
	mux.Handle("POST /v1/lease/heartbeat", auth(a.lease))
	mux.Handle("DELETE /v1/lease", auth(a.lease))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, 404, "not_found", "no such endpoint") })
	return mux
}

func (a *API) authorize(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want, err := a.Token()
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if err != nil || want == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "send Authorization: Bearer <node admin token>")
			return
		}
		next(w, r)
	})
}

func (a *API) known(service string) bool {
	for _, s := range a.Services {
		if s == service {
			return true
		}
	}
	return false
}

type deployBody struct {
	Manifest                string `json:"manifest"`
	RenderedHash            string `json:"renderedHash"`
	ReadinessTimeoutSeconds int    `json:"readinessTimeoutSeconds"`
}

// deploy re-validates the manifest on the node, never trusting the CLI
// (KTD1): schema and policy here; the image and secrets are part of the
// deploy, where a missing one becomes a failed release.
func (a *API) deploy(w http.ResponseWriter, r *http.Request) {
	service := r.PathValue("id")
	if !a.known(service) {
		writeError(w, http.StatusBadRequest, "unknown_service", "this node has no proxy port for the service")
		return
	}
	var body deployBody
	if err := readBody(r, MaxDeployBody, &body); err != nil || body.Manifest == "" || body.ReadinessTimeoutSeconds < 0 || body.ReadinessTimeoutSeconds > 600 {
		writeError(w, http.StatusBadRequest, "invalid_request", `send {"manifest": "<yaml>", "renderedHash": "...", "readinessTimeoutSeconds": 0-600}`)
		return
	}
	m, problems := contracts.Check([]byte(body.Manifest))
	if len(problems) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_manifest", "message": "the manifest failed validation on the node", "problems": problemList(problems)})
		return
	}
	if m.ServiceID != service {
		writeError(w, http.StatusBadRequest, "service_mismatch", "the manifest's serviceId differs from the URL")
		return
	}
	for _, name := range secretNames(m) {
		if contracts.OwnerOf(a.Services, name) != service {
			writeError(w, http.StatusBadRequest, "secret_not_allowed", "a secret reference names a secret of another service")
			return
		}
	}
	if !a.checkLease(w, r) {
		return
	}
	op, err := a.Engine.Deploy(service, DeployRequest{Manifest: m, RenderedHash: body.RenderedHash,
		ReadinessTimeout: time.Duration(body.ReadinessTimeoutSeconds) * time.Second, RunID: r.Header.Get("X-Run-ID")})
	a.accepted(w, op, err)
}

func (a *API) mutate(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		service := r.PathValue("id")
		if !a.known(service) {
			writeError(w, http.StatusBadRequest, "unknown_service", "this node has no proxy port for the service")
			return
		}
		if !a.checkLease(w, r) {
			return
		}
		run := r.Header.Get("X-Run-ID")
		var op *Operation
		var err error
		switch kind {
		case "rollback":
			op, err = a.Engine.Rollback(service, run)
		case "destroy":
			op, err = a.Engine.Destroy(service, run)
		case "rotate":
			op, err = a.Engine.Rotate(service, r.PathValue("secret"), run)
		case "database":
			op, err = a.Engine.PrepareDatabase(service, run)
		}
		a.accepted(w, op, err)
	}
}

func (a *API) checkLease(w http.ResponseWriter, r *http.Request) bool {
	err := a.Leases.Check(r.Header.Get("X-Run-ID"))
	var held *HeldError
	switch {
	case errors.As(err, &held):
		writeJSON(w, http.StatusLocked, map[string]any{"error": "locked", "message": "another run holds the node's lease", "holder": held.Holder})
		return false
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "could not read the lease")
		return false
	}
	return true
}

func (a *API) accepted(w http.ResponseWriter, op *Operation, err error) {
	var busy *BusyError
	switch {
	case errors.As(err, &busy):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "operation_in_progress", "message": "another operation holds the service", "holder": busy.Holder})
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, op)
	}
}

// ServiceStatus is GET /v1/services/{id}.
type ServiceStatus struct {
	Service     *Service          `json:"service"`
	ProxyTarget string            `json:"proxyTarget"`
	Notes       map[string]string `json:"notes"`
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	service := r.PathValue("id")
	svc := a.Engine.Status(service)
	if svc == nil {
		writeError(w, http.StatusNotFound, "unknown_service", "the node has no state for this service")
		return
	}
	st := ServiceStatus{Service: svc, Notes: map[string]string{
		"resources":   "declared, not enforced (local node); GOMEMLIMIT and GOMAXPROCS are set from the limits",
		"credentials": "not isolated (local node): release processes share the node's user",
	}}
	if a.Runtime != nil {
		if p := a.Runtime.Proxy(service); p != nil && p.Target() != nil {
			st.ProxyTarget = p.Target().String()
		}
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *API) operation(w http.ResponseWriter, r *http.Request) {
	op, ok := a.Engine.Operation(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown_operation", "no such operation")
		return
	}
	writeJSON(w, http.StatusOK, op)
}

// secret answers existence and version, never the value (ID24). It answers
// only for names a release may reference, so it never confirms that an
// owner credential or one member of a pair exists.
func (a *API) secret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if contracts.OwnerOf(a.Services, name) == "" {
		writeError(w, http.StatusNotFound, "secret_not_found", "the node has no such secret")
		return
	}
	v, err := a.Secrets.Version(name)
	if err != nil {
		writeError(w, http.StatusNotFound, "secret_not_found", "the node has no such secret")
		return
	}
	out := map[string]any{"name": name, "version": v}
	if svc, ok := strings.CutSuffix(name, "-db-app"); ok {
		if m, err := a.Secrets.ActiveMember(svc); err == nil {
			out["activeMember"] = m // a role name, never a value
		}
	}
	if c, ok := a.Secrets.RetiredLogin(name); ok {
		out["retiredLogin"] = c
	}
	writeJSON(w, http.StatusOK, out)
}

// AdminCaller reaches a release's admin listener (RealRuntime).
type AdminCaller interface {
	AdminCall(ctx context.Context, rel *Release, method, path string, body []byte) (int, []byte, error)
}

// servingAdmin answers through the serving release's admin listener, which
// only the node can reach (the restore drill's write gate and in-flight
// count, KTD14 step 2).
func (a *API) servingAdmin(w http.ResponseWriter, r *http.Request, method, path string, body []byte) {
	service := r.PathValue("id")
	var caller AdminCaller
	if a.Runtime != nil {
		caller = a.Runtime
	}
	svc := a.Engine.Status(service)
	if caller == nil || svc == nil || svc.serving() == nil {
		writeError(w, http.StatusConflict, "not_serving", "no release of the service is serving")
		return
	}
	code, b, err := caller.AdminCall(r.Context(), svc.serving(), method, path, body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "admin_unreachable", "the serving release's admin listener did not answer")
		return
	}
	var v any
	if code != http.StatusOK || safejson.DecodeLoose(b, &v) != nil {
		writeError(w, http.StatusBadGateway, "admin_error", "the serving release's admin listener answered "+http.StatusText(code))
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) writeGate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Open *bool `json:"open"`
	}
	if err := readBody(r, 1024, &body); err != nil || body.Open == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", `send {"open": true} or {"open": false}`)
		return
	}
	if !a.checkLease(w, r) {
		return
	}
	b, _ := json.Marshal(map[string]bool{"open": *body.Open})
	a.servingAdmin(w, r, http.MethodPost, "/admin/write-gate", b)
}

func (a *API) inflight(w http.ResponseWriter, r *http.Request) {
	a.servingAdmin(w, r, http.MethodGet, "/admin/inflight", nil)
}

// NodeInventory is the node's view of what it holds (KTD15).
type NodeInventory struct {
	Services    []*Service   `json:"services"`
	Destroyed   []*Inventory `json:"destroyed"`
	ReleaseDirs []string     `json:"releaseDirs"`
	Lease       *Lease       `json:"lease,omitempty"`
}

func (a *API) inventory(w http.ResponseWriter, _ *http.Request) {
	inv := NodeInventory{Services: []*Service{}, Destroyed: []*Inventory{}, ReleaseDirs: []string{}, Lease: a.Leases.Current()}
	ids, err := a.Engine.store.List()
	if err != nil {
		writeError(w, 500, "internal", "could not list services")
		return
	}
	for _, id := range ids {
		if svc := a.Engine.Status(id); svc != nil {
			inv.Services = append(inv.Services, svc)
		}
	}
	dir := a.Engine.store.dir
	if entries, err := os.ReadDir(filepath.Join(dir, "inventory")); err == nil {
		for _, e := range entries {
			if d, ok := strings.CutSuffix(e.Name(), ".json"); ok {
				if di, err := a.Engine.LoadInventory(d); err == nil && di != nil {
					inv.Destroyed = append(inv.Destroyed, di)
				}
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "releases", "*", "*"))
	for _, m := range matches {
		rel, _ := filepath.Rel(dir, m)
		inv.ReleaseDirs = append(inv.ReleaseDirs, rel)
	}
	sort.Strings(inv.ReleaseDirs)
	writeJSON(w, http.StatusOK, inv)
}

// imageBody names an image platform build pushed: repository is
// registry:5000/ch/<service>, or .../ch/<service>-drillbad with variant
// "drillbad".
type imageBody struct {
	Digest     string `json:"digest"`
	Repository string `json:"repository"`
	Variant    string `json:"variant"`
}

// recordImage records an image platform build pushed for the service, the
// only images a destroy of the service may delete. The record is saved
// before the answer.
func (a *API) recordImage(w http.ResponseWriter, r *http.Request) {
	service := r.PathValue("id")
	if !a.known(service) {
		writeError(w, http.StatusBadRequest, "unknown_service", "this node has no proxy port for the service")
		return
	}
	var body imageBody
	var want string
	err := readBody(r, 4096, &body)
	if err == nil {
		want = contracts.Registry + "/ch/" + service
		switch body.Variant {
		case "":
		case "drillbad":
			want += "-drillbad"
		default:
			err = errors.New("unknown variant")
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", `send {"digest": "sha256:<64 hex>", "repository": "registry:5000/ch/<service>", "variant": "" or "drillbad"}`)
		return
	}
	if body.Repository != want {
		writeError(w, http.StatusBadRequest, "image_not_allowed", "the repository is not the service's own on "+contracts.Registry)
		return
	}
	if !a.checkLease(w, r) {
		return
	}
	op, err := a.Engine.RecordImage(service, body.Repository+"@"+body.Digest, r.Header.Get("X-Run-ID"))
	var busy *BusyError
	switch {
	case errors.Is(err, ErrNotOwnImage):
		writeError(w, http.StatusBadRequest, "image_not_allowed", "the digest is not sha256:<64 hex>")
	case errors.As(err, &busy) || err != nil:
		a.accepted(w, op, err)
	case op.State != OpSucceeded:
		writeJSON(w, http.StatusConflict, op)
	default:
		writeJSON(w, http.StatusOK, op)
	}
}

// readBody decodes a request body of at most max bytes strictly: valid
// UTF-8, no duplicate keys, no unknown fields, nothing after the value.
func readBody(r *http.Request, max int64, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > max {
		return errors.New("request body too large")
	}
	return safejson.Decode(b, v)
}

type leaseBody struct {
	RunID string `json:"runId"`
	Owner string `json:"owner"`
}

func (a *API) lease(w http.ResponseWriter, r *http.Request) {
	var body leaseBody
	if err := readBody(r, 4096, &body); err != nil || body.RunID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", `send {"runId": "...", "owner": "..."}`)
		return
	}
	var err error
	var lease *Lease
	switch {
	case r.Method == http.MethodDelete:
		err = a.Leases.Release(body.RunID)
	case strings.HasSuffix(r.URL.Path, "/heartbeat"):
		err = a.Leases.Heartbeat(body.RunID)
	default:
		lease, err = a.Leases.Acquire(body.RunID, body.Owner)
	}
	var held *HeldError
	switch {
	case errors.As(err, &held):
		writeJSON(w, http.StatusLocked, map[string]any{"error": "locked", "message": "another run holds the node's lease", "holder": held.Holder})
	case err != nil:
		writeError(w, http.StatusConflict, "lease_error", err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"lease": lease})
	}
}

// ProblemJSON is a validation problem in an API answer.
type ProblemJSON struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func problemList(ps contracts.Problems) []ProblemJSON {
	out := make([]ProblemJSON, len(ps))
	for i, p := range ps {
		out[i] = ProblemJSON{p.Code, p.Path, p.Line, p.Message, p.Hint}
	}
	return out
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
