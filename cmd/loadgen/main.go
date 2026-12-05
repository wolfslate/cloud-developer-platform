// Command loadgen is the deterministic synthetic client of plan KTD11: an
// open-loop load of two valid attempts per second against the record
// service, every attempt one JSONL line in /runs/<run-id>/attempts.jsonl,
// controlled over HTTP on :7071 (start, pause, resume, phase, stop), with
// Prometheus metrics on the same port.
//
// Environment: LOADGEN_ADDR (":7071"), LOADGEN_RUNS_DIR ("/runs"),
// LOADGEN_TARGET ("http://node:8080"), LOADGEN_TOKEN_FILE (the control
// token; every control call but /healthz and /metrics needs it).
package main

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(env("LOADGEN_ADDR", ":7071")))
	}
	tok, err := os.ReadFile(env("LOADGEN_TOKEN_FILE", "/secrets/loadgen-control-token"))
	if err != nil || len(strings.TrimSpace(string(tok))) == 0 {
		slog.Error("the control token file is missing or empty")
		os.Exit(1)
	}
	ctl := &Control{RunsDir: env("LOADGEN_RUNS_DIR", "/runs"), Target: env("LOADGEN_TARGET", "http://node:8080"),
		Config: DefaultConfig, Metrics: NewMetrics(), Token: strings.TrimSpace(string(tok))}
	srv := &http.Server{Addr: env("LOADGEN_ADDR", ":7071"), Handler: ctl.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	errs := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errs <- err
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errs:
		slog.Error("server", "error", err)
		os.Exit(1)
	case <-stop:
	}
	_ = srv.Close()
	ctl.mu.Lock()
	for _, r := range ctl.runs {
		_ = r.Stop()
	}
	ctl.mu.Unlock()
}

func healthcheck(addr string) int {
	c := &http.Client{Timeout: 2 * time.Second}
	host := addr
	if host != "" && host[0] == ':' {
		host = "127.0.0.1" + host
	}
	resp, err := c.Get("http://" + host + "/healthz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
