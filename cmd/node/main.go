// Command node is the local node (plan KTD1-KTD5): it runs service releases
// as child processes, gates traffic on readiness, and serves the admin API.
//
//	node              run (the image's default)
//	node healthcheck  exit 0 when the admin API answers /healthz
//
// Configuration (environment): NODE_STATE_DIR, NODE_SECRETS_DIR,
// NODE_BOOTSTRAP_DIR, NODE_TOKEN_FILE, NODE_ADMIN_ADDR, NODE_SERVICES
// ("records=8080,records-restore=8081": each service and its proxy port),
// NODE_SLOT_BASE, NODE_READINESS_TIMEOUT, PGHOST.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"ch.local/cloud-developer-platform/internal/contracts"
	"ch.local/cloud-developer-platform/internal/node"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		slog.Error("node failed", "error", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func healthcheck() int {
	addr := env("NODE_ADMIN_ADDR", ":7070")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

type servicePort struct {
	name string
	port int
}

func parseServices(spec string) ([]servicePort, error) {
	var out []servicePort
	for _, item := range strings.Split(spec, ",") {
		name, port, ok := strings.Cut(strings.TrimSpace(item), "=")
		p, err := strconv.Atoi(port)
		if !ok || err != nil || name == "" || p < 1024 || p > 65535 {
			return nil, fmt.Errorf("NODE_SERVICES entry %q is not name=port", item)
		}
		if !contracts.ValidServiceID(name) {
			return nil, fmt.Errorf("NODE_SERVICES entry %q is not a service ID (a lower-case DNS label of at most 40 characters)", item)
		}
		if contracts.ReservedServiceID(name) {
			return nil, fmt.Errorf("NODE_SERVICES entry %q uses a reserved service ID", item)
		}
		for _, o := range out {
			if collides(name, o.name) || collides(o.name, name) {
				return nil, fmt.Errorf("NODE_SERVICES entry %q collides with %q", item, o.name)
			}
		}
		out = append(out, servicePort{name, p})
	}
	return out, nil
}

// parseDBTargets reads NODE_DB_TARGETS: comma-separated
// <service>=<host>:<identity>:<superuser password file>, a service whose
// database is on another server under another service's identity (the
// restore instance, KTD14). Both services must be configured.
func parseDBTargets(spec string, services []string) (map[string]node.DBTarget, error) {
	out := map[string]node.DBTarget{}
	if spec == "" {
		return out, nil
	}
	known := map[string]bool{}
	for _, s := range services {
		known[s] = true
	}
	for _, item := range strings.Split(spec, ",") {
		svc, rest, ok := strings.Cut(strings.TrimSpace(item), "=")
		parts := strings.Split(rest, ":")
		if !ok || len(parts) != 3 || !known[svc] || !known[parts[1]] || svc == parts[1] || parts[0] == "" || !strings.HasPrefix(parts[2], "/") {
			return nil, fmt.Errorf("NODE_DB_TARGETS entry %q is not <service>=<host>:<identity service>:<absolute superuser file> with both services configured", item)
		}
		out[svc] = node.DBTarget{Host: parts[0], Identity: parts[1], SuperuserFile: parts[2]}
	}
	return out, nil
}

// collides reports whether service a takes something of service b: the same
// ID, b's drill repository (<b>-drillbad), or b's database secrets by prefix
// (<b>-db would own <b>-db-app under longest-prefix ownership; so would
// <b>-db-app own <b>-db-app-<x>).
func collides(a, b string) bool {
	return a == b || a == b+"-drillbad" || a == b+"-db" || a == b+"-db-app"
}

func run() error {
	stateDir := env("NODE_STATE_DIR", "/var/lib/node")
	services, err := parseServices(env("NODE_SERVICES", "records=8080,records-restore=8081"))
	if err != nil {
		return err
	}
	slotBase, err := strconv.Atoi(env("NODE_SLOT_BASE", "20000"))
	if err != nil {
		return err
	}
	readiness, err := time.ParseDuration(env("NODE_READINESS_TIMEOUT", "60s"))
	if err != nil {
		return err
	}
	var names []string
	for _, s := range services {
		names = append(names, s.name)
	}
	tokenFile := env("NODE_TOKEN_FILE", "/secrets/ops/node-admin-token")
	secrets := node.NewSecrets(env("NODE_SECRETS_DIR", "/secrets/node"), env("NODE_BOOTSTRAP_DIR", "/secrets/bootstrap"), stateDir, env("PGHOST", "postgres"))
	targets, err := parseDBTargets(os.Getenv("NODE_DB_TARGETS"), names)
	if err != nil {
		return err
	}
	for svc, t := range targets {
		secrets.SetTarget(svc, t)
	}
	rt := node.NewRealRuntime(node.Config{StateDir: stateDir, Services: names, SlotBase: slotBase,
		Limits: node.ExtractLimits{MaxBytes: 512 << 20, MaxFiles: 20000}}, secrets)
	engine := node.NewEngine(node.NewStore(stateDir), rt, readiness)
	rt.OnExit = engine.ProcessExited
	if err := node.CleanOwnerFiles(filepath.Join(stateDir, "tmp")); err != nil {
		return fmt.Errorf("removing owner files left by an earlier run: %w", err)
	}

	reg := prometheus.NewRegistry()
	ops := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "node_operations_total", Help: "Finished operations by kind and state."}, []string{"kind", "state", "code"})
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), ops, servingCollector{engine, names})
	engine.OnFinish = func(op node.Operation) { ops.WithLabelValues(op.Kind, op.State, op.ErrorCode).Inc() }

	if err := engine.Reconcile(context.Background()); err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}
	api := &node.API{Engine: engine, Leases: node.NewLeases(stateDir, 60*time.Second), Secrets: secrets, Runtime: rt,
		Services: names, Registry: reg, Token: func() (string, error) {
			b, err := os.ReadFile(tokenFile)
			return strings.TrimSpace(string(b)), err
		}}

	servers := []*http.Server{{Addr: env("NODE_ADMIN_ADDR", ":7070"), Handler: api.Handler()}}
	for _, s := range services {
		servers = append(servers, &http.Server{Addr: fmt.Sprintf(":%d", s.port), Handler: rt.Proxy(s.name)})
	}
	errs := make(chan error, len(servers))
	for _, srv := range servers {
		srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout = 5*time.Second, 30*time.Second, 60*time.Second, 60*time.Second
		go func() {
			slog.Info("listening", "addr", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errs <- err
			}
		}()
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errs:
		return err
	case sig := <-stop:
		slog.Info("shutting down", "signal", sig.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(ctx)
	}
	rt.StopAll()
	return nil
}

// servingCollector exports which release serves each service.
type servingCollector struct {
	engine   *node.Engine
	services []string
}

var servingDesc = prometheus.NewDesc("node_serving_release", "1 for the release serving each service.", []string{"service", "release"}, nil)

func (servingCollector) Describe(ch chan<- *prometheus.Desc) { ch <- servingDesc }

func (c servingCollector) Collect(ch chan<- prometheus.Metric) {
	for _, s := range c.services {
		if svc := c.engine.Status(s); svc != nil && svc.Serving != "" {
			ch <- prometheus.MustNewConstMetric(servingDesc, prometheus.GaugeValue, 1, s, svc.Serving)
		}
	}
}
