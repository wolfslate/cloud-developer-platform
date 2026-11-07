// Package fault is `make fault-drill` (plan U14, R21): a PostgreSQL outage
// and a credential rotation under load, each with a bounded, observable
// error count and a measured recovery.
package fault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"ch.local/cloud-developer-platform/internal/drill"
	"ch.local/cloud-developer-platform/internal/report"
)

// Config is drills/fault/config.yaml.
type Config struct {
	Service              string `yaml:"service"`
	WarmupSeconds        int    `yaml:"warmupSeconds"`
	OutageSeconds        int    `yaml:"outageSeconds"`
	ObserveSeconds       int    `yaml:"observeSeconds"`
	RecoveryBoundSeconds int    `yaml:"recoveryBoundSeconds"`
	OutageMaxFailures    int    `yaml:"outageMaxFailures"`
	RotationMaxFailures  int    `yaml:"rotationMaxFailures"`
	ProxyURL             string `yaml:"proxyUrl"`
}

// LoadConfig reads the declared configuration strictly.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.Service != "records" || c.WarmupSeconds <= 0 || c.OutageSeconds <= 0 || c.ObserveSeconds <= 0 || c.RecoveryBoundSeconds <= 0 ||
		c.OutageMaxFailures <= 0 || c.RotationMaxFailures < 0 || c.ProxyURL == "" {
		return c, fmt.Errorf("%s: every value must be set (service records)", path)
	}
	return c, nil
}

// Timeline holds the raw readings the report is built from.
type Timeline struct {
	RunID           string               `json:"runId"`
	Kind            string               `json:"kind"`
	Config          Config               `json:"config"`
	FaultStart      time.Time            `json:"faultStart"`
	FaultEnd        time.Time            `json:"faultEnd"`
	Steps           map[string]time.Time `json:"steps"`
	Checks          []report.Check       `json:"checks"`
	PromStartBefore float64              `json:"promStartBefore"`
	PromStartAfter  float64              `json:"promStartAfter"`
	CountsBefore    map[string]float64   `json:"countsBefore"`
	CountsAfter     map[string]float64   `json:"countsAfter"`
	Meta            map[string]string    `json:"meta"`
}

// setup creates, builds and deploys the service under the lease and starts
// the load; it returns the cleanup to run at the end.
func setup(ctx context.Context, e *drill.Env, cfg Config, tl *Timeline) (cleanup func(error) error, err error) {
	svc := cfg.Service
	if err := e.RequireUnknown(svc, "before the lease"); err != nil {
		return nil, err
	}
	lease, err := e.AcquireLease()
	if err != nil {
		return nil, err
	}
	created := filepath.Join(e.Root, "services", svc)
	deployed := false
	cleanup = func(prev error) error {
		err := prev
		_, _ = e.LoadCall("stop") // a no-op when the run has stopped
		if deployed {
			if derr := e.RequireOwnReleases(svc); derr != nil && err == nil {
				err = derr
			} else if derr == nil {
				if _, derr := e.MustStep(0, "destroy", "platform", "destroy", svc); derr != nil && err == nil {
					err = derr
				}
				_, _ = e.MustStep(0, "inventory", "platform", "inventory")
			}
		}
		if b, rerr := os.ReadFile(filepath.Join(created, ".platform-created")); rerr == nil && string(bytes.TrimSpace(b)) == svc {
			_ = os.RemoveAll(created)
		}
		e.ReleaseLease(lease)
		return err
	}
	fail := func(err error) (func(error) error, error) { return nil, cleanup(err) }
	if err := e.RequireUnknown(svc, "under the lease"); err != nil {
		return fail(err)
	}
	if _, err := os.Lstat(created); err == nil {
		return fail(e.Fail("services/%s exists; remove it first", svc))
	}
	for _, step := range [][]string{
		{"create", "platform", "create", svc},
		{"build", "platform", "build", svc},
		{"deploy", "platform", "deploy", "services/" + svc + "/service.yaml"},
	} {
		if _, err := e.MustStep(0, step[0], step[1:]...); err != nil {
			if step[0] == "deploy" {
				deployed = true
			}
			return fail(err)
		}
	}
	deployed = true
	if tl.PromStartBefore, err = e.PromStart(); err != nil {
		return fail(err)
	}
	if tl.CountsBefore, err = e.LoadCounters(); err != nil {
		return fail(err)
	}
	if err := e.StartLoad(); err != nil {
		return fail(err)
	}
	if err := e.LoadPhase("warmup"); err != nil {
		return fail(err)
	}
	if err := sleep(ctx, time.Duration(cfg.WarmupSeconds)*time.Second); err != nil {
		return fail(err)
	}
	return cleanup, nil
}

// finish stops the load, reads the counters, writes the timeline and builds
// the report.
func finish(e *drill.Env, tl *Timeline) error {
	if err := e.LoadPhase("end"); err != nil {
		return err
	}
	if _, err := e.LoadCall("stop"); err != nil {
		return err
	}
	var err error
	if tl.CountsAfter, err = e.WaitIdleCounters(); err != nil {
		return err
	}
	if tl.PromStartAfter, err = e.PromStart(); err != nil {
		return err
	}
	if _, err := e.DownloadAttempts(); err != nil {
		return err
	}
	if err := e.WriteJSON("timeline.json", tl); err != nil {
		return err
	}
	r, err := Rebuild(e.Out)
	if err != nil {
		return err
	}
	e.Logf("outcome %s", r.Outcome)
	if r.Outcome != "PASS" {
		return e.Fail("drill outcome %s", r.Outcome)
	}
	return nil
}

// RunOutage stops PostgreSQL for the declared time under load (host steps,
// KTD5), then starts it again and observes the recovery. It checks that
// readiness answers 503 during the outage while the node keeps the release
// serving (KTD2).
func RunOutage(ctx context.Context, e *drill.Env, cfg Config) (err error) {
	tl := &Timeline{RunID: e.RunID, Kind: "outage", Config: cfg, Steps: map[string]time.Time{}}
	cleanup, err := setup(ctx, e, cfg, tl)
	if err != nil {
		return err
	}
	defer func() { err = cleanup(err) }()
	before, err := e.Status(cfg.Service)
	if err != nil || before == nil {
		return e.Fail("status before the outage: %v", err)
	}
	if err := e.LoadPhase("outage"); err != nil {
		return err
	}
	tl.Steps["stop requested"] = time.Now().UTC()
	if tl.FaultStart, err = e.HostStep(ctx, "postgres-stop"); err != nil {
		return err
	}
	// Readiness through the proxy while PostgreSQL is down.
	codes := map[int]int{}
	until := tl.FaultStart.Add(time.Duration(cfg.OutageSeconds) * time.Second)
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	for time.Now().Before(until) {
		code := 0
		if resp, rerr := client.Get(cfg.ProxyURL + "/readyz"); rerr == nil {
			code = resp.StatusCode
			_ = resp.Body.Close()
		}
		codes[code]++
		if err := sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	if tl.FaultEnd, err = e.HostStep(ctx, "postgres-start"); err != nil {
		return err
	}
	if err := e.LoadPhase("recovery"); err != nil {
		return err
	}
	if err := sleep(ctx, time.Duration(cfg.ObserveSeconds)*time.Second); err != nil {
		return err
	}
	after, err := e.Status(cfg.Service)
	if err != nil || after == nil {
		return e.Fail("status after the outage: %v", err)
	}
	tl.Checks = []report.Check{
		{Name: "readiness answered 503 during the outage", Pass: codes[503] > 0, Detail: fmt.Sprintf("/readyz through the proxy, once a second: %v (0 = no answer)", codes)},
		{Name: "the release kept serving", Pass: before.Service.Serving == after.Service.Serving && after.ProxyTarget != "",
			Detail: fmt.Sprintf("serving %s before, %s after; proxy target %q", before.Service.Serving, after.Service.Serving, after.ProxyTarget)},
	}
	tl.Meta = e.Conditions(map[string]string{
		"outage":       fmt.Sprintf("docker compose stop postgres for %d s, then start (host steps; the postgres restart is accepted into the container baseline)", cfg.OutageSeconds),
		"bounds":       fmt.Sprintf("at most %d failed valid attempts, all between the stop and the first success; first success within %d s of the start", cfg.OutageMaxFailures, cfg.RecoveryBoundSeconds),
		"observation":  fmt.Sprintf("%d s warm-up, %d s after the start", cfg.WarmupSeconds, cfg.ObserveSeconds),
		"load":         "open loop, 2 valid attempts per second (KTD11)",
		"write limits": "the service's 5 s write deadline and 4 s lock timeout; the client's 2 s timeout",
	})
	return finish(e, tl)
}

// RunRotation rotates records-db-app under load and checks, from the node's
// own record, that the retired member's previous password is refused.
func RunRotation(ctx context.Context, e *drill.Env, cfg Config) (err error) {
	tl := &Timeline{RunID: e.RunID, Kind: "rotation", Config: cfg, Steps: map[string]time.Time{}}
	cleanup, err := setup(ctx, e, cfg, tl)
	if err != nil {
		return err
	}
	defer func() { err = cleanup(err) }()
	var before struct {
		Version int `json:"version"`
	}
	if err := e.Node(http.MethodGet, "/v1/secrets/"+cfg.Service+"-db-app", nil, &before); err != nil {
		return e.Fail("secret version before: %v", err)
	}
	if err := e.LoadPhase("rotation"); err != nil {
		return err
	}
	tl.FaultStart = time.Now().UTC()
	if _, err := e.MustStep(0, "rotate", "platform", "secret", "rotate", cfg.Service, cfg.Service+"-db-app"); err != nil {
		return err
	}
	st, err := e.Status(cfg.Service)
	if err != nil || st == nil {
		return e.Fail("status after the rotation: %v", err)
	}
	rel, _ := st.Release(st.Service.Serving)
	if tl.FaultEnd, err = rel.Switched(); err != nil {
		return e.Fail("the rotation release %s has no switching timestamp: %v", rel.ReleaseID, err)
	}
	tl.Steps["rotation release "+rel.ReleaseID+" switched in"] = tl.FaultEnd
	if err := e.LoadPhase("after-rotation"); err != nil {
		return err
	}
	if err := sleep(ctx, time.Duration(cfg.ObserveSeconds)*time.Second); err != nil {
		return err
	}
	var after struct {
		Version      int `json:"version"`
		RetiredLogin *struct {
			Member  string `json:"member"`
			Refused bool   `json:"refused"`
			Code    string `json:"code"`
			At      string `json:"at"`
		} `json:"retiredLogin"`
	}
	if err := e.Node(http.MethodGet, "/v1/secrets/"+cfg.Service+"-db-app", nil, &after); err != nil {
		return e.Fail("secret version after: %v", err)
	}
	refused, detail := false, "the node recorded no retired-login check"
	if after.RetiredLogin != nil {
		refused = after.RetiredLogin.Refused
		detail = fmt.Sprintf("member %s with its previous password: refused %v, SQLSTATE %s, at %s (the node's own check, ID76)",
			after.RetiredLogin.Member, after.RetiredLogin.Refused, after.RetiredLogin.Code, after.RetiredLogin.At)
	}
	tl.Checks = []report.Check{
		{Name: "rotation release serving", Pass: rel.Kind == "rotation", Detail: fmt.Sprintf("%s kind %s from %s", rel.ReleaseID, rel.Kind, rel.Source)},
		{Name: "secret version advanced", Pass: after.Version == before.Version+1, Detail: fmt.Sprintf("%d before, %d after", before.Version, after.Version)},
		{Name: "retired member refused", Pass: refused, Detail: detail},
	}
	tl.Meta = e.Conditions(map[string]string{
		"rotation":    "platform secret rotate records records-db-app: new password on the inactive member, a rotation release through the readiness gate, then the old member NOLOGIN with a random password (KTD9 step 6)",
		"bounds":      fmt.Sprintf("at most %d failed valid attempts (target 0)", cfg.RotationMaxFailures),
		"observation": fmt.Sprintf("%d s warm-up, %d s after the switch", cfg.WarmupSeconds, cfg.ObserveSeconds),
		"load":        "open loop, 2 valid attempts per second (KTD11)",
	})
	return finish(e, tl)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Rebuild builds the report from a run directory's raw files alone.
func Rebuild(dir string) (report.FaultReport, error) {
	var tl Timeline
	if err := drill.ReadTimeline(filepath.Join(dir, "timeline.json"), &tl); err != nil {
		return report.FaultReport{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "attempts.jsonl"))
	if err != nil {
		return report.FaultReport{}, err
	}
	attempts, events, err := report.ParseJSONL(bytes.NewReader(raw), tl.RunID)
	if err != nil {
		return report.FaultReport{}, err
	}
	var start, end time.Time
	for _, ev := range events {
		switch ev.Name {
		case "start":
			start = ev.TS
		case "stop":
			end = ev.TS
		}
	}
	maxFailures := tl.Config.OutageMaxFailures
	if tl.Kind == "rotation" {
		maxFailures = tl.Config.RotationMaxFailures
	}
	r := report.BuildFault(report.FaultInput{Kind: tl.Kind, RunID: tl.RunID, Attempts: attempts, FaultStart: tl.FaultStart, FaultEnd: tl.FaultEnd,
		RecoveryBound: time.Duration(tl.Config.RecoveryBoundSeconds) * time.Second, MaxFailures: maxFailures, Checks: tl.Checks,
		CountsBefore: tl.CountsBefore, CountsAfter: tl.CountsAfter, PromStartBefore: tl.PromStartBefore, PromStartAfter: tl.PromStartAfter,
		RunStart: start, RunEnd: end, Steps: tl.Steps, Meta: tl.Meta})
	jb, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), append(jb, '\n'), 0o644); err != nil {
		return r, err
	}
	return r, os.WriteFile(filepath.Join(dir, "report.md"), []byte(r.Markdown()), 0o644)
}
