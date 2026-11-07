// Package incident is `make incident-drill` (plan U12, R20): under fixed
// load, deploy the drill's bad revision, wait for the failure alert, follow
// the rollback runbook with `platform rollback`, observe recovery, and build
// the timeline report from raw data.
package incident

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"ch.local/cloud-developer-platform/internal/drill"
	"ch.local/cloud-developer-platform/internal/report"
	"ch.local/cloud-developer-platform/internal/safejson"
)

// Config is drills/incident/config.yaml.
type Config struct {
	Service              string            `yaml:"service"`
	AttemptsPerSecond    float64           `yaml:"attemptsPerSecond"`
	WarmupSeconds        int               `yaml:"warmupSeconds"`
	AlertBoundSeconds    int               `yaml:"alertBoundSeconds"`
	PollSeconds          int               `yaml:"pollSeconds"`
	WindowSeconds        int               `yaml:"windowSeconds"`
	MinAttempts          int               `yaml:"minAttempts"`
	CleanWindows         int               `yaml:"cleanWindows"`
	RecoveryBoundSeconds int               `yaml:"recoveryBoundSeconds"`
	CountTolerance       float64           `yaml:"countTolerance"`
	Targets              map[string]string `yaml:"targets"`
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
	if c.Service != "records" || c.WarmupSeconds <= 0 || c.AlertBoundSeconds <= 0 || c.PollSeconds <= 0 || c.WindowSeconds <= 0 ||
		c.MinAttempts <= 0 || c.CleanWindows <= 0 || c.RecoveryBoundSeconds <= 0 || c.CountTolerance <= 0 {
		return c, fmt.Errorf("%s: every value must be set and positive (service records)", path)
	}
	return c, nil
}

// Report converts the declared configuration for the report builder.
func (c Config) Report() report.IncidentConfig {
	s := func(n int) time.Duration { return time.Duration(n) * time.Second }
	return report.IncidentConfig{Warmup: s(c.WarmupSeconds), AlertBound: s(c.AlertBoundSeconds), PollEvery: s(c.PollSeconds),
		Window: s(c.WindowSeconds), MinAttempts: c.MinAttempts, CleanWindows: c.CleanWindows, RecoveryBound: s(c.RecoveryBoundSeconds),
		CountTolerance: c.CountTolerance, AttemptsPerSecond: c.AttemptsPerSecond}
}

// Timeline holds the raw readings the report is built from, besides the
// JSONL and the alert polls.
type Timeline struct {
	RunID             string             `json:"runId"`
	Config            Config             `json:"config"`
	GoodRelease       string             `json:"goodRelease"`
	BadRelease        string             `json:"badRelease"`
	RollbackRelease   string             `json:"rollbackRelease"`
	FaultTS           time.Time          `json:"faultTs"`           // the bad release's switching timestamp (node record)
	RollbackTS        time.Time          `json:"rollbackTs"`        // the rollback release's switching timestamp
	RollbackCommandTS time.Time          `json:"rollbackCommandTs"` // when `platform rollback` started
	PromStartBefore   float64            `json:"promStartBefore"`
	PromStartAfter    float64            `json:"promStartAfter"`
	CountsBefore      map[string]float64 `json:"countsBefore"`
	CountsAfter       map[string]float64 `json:"countsAfter"`
	Meta              map[string]string  `json:"meta"`
}

// Run is the drill. It returns an error unless the report's outcome is PASS.
func Run(ctx context.Context, e *drill.Env, cfg Config) (err error) {
	svc := cfg.Service
	tl := Timeline{RunID: e.RunID, Config: cfg}
	if err := e.RequireUnknown(svc, "before the lease"); err != nil {
		return err
	}
	if err := e.RequireRules("RecordsFailureRatioHigh", "LoadgenTelemetryMissing"); err != nil {
		return err
	}
	lease, err := e.AcquireLease()
	if err != nil {
		return err
	}
	defer e.ReleaseLease(lease)
	if err := e.RequireUnknown(svc, "under the lease"); err != nil {
		return err
	}
	created := filepath.Join(e.Root, "services", svc)
	if _, err := os.Lstat(created); err == nil {
		return e.Fail("services/%s exists; remove it first", svc)
	}
	defer func() {
		if b, rerr := os.ReadFile(filepath.Join(created, ".platform-created")); rerr == nil && string(bytes.TrimSpace(b)) == svc {
			_ = os.RemoveAll(created)
		}
	}()
	for _, step := range [][]string{
		{"create", "platform", "create", svc},
		{"build", "platform", "build", svc},
		{"build-drillbad", "platform", "build", svc, "--variant", "drillbad"},
		{"validate", "platform", "validate", "services/" + svc + "/service.yaml"},
		{"validate-drillbad", "platform", "validate", "services/" + svc + "/service.drillbad.yaml"},
		{"deploy-good", "platform", "deploy", "services/" + svc + "/service.yaml"},
	} {
		if _, err := e.MustStep(0, step[0], step[1:]...); err != nil {
			return err
		}
	}
	// From here on the service is ours: destroy it whatever happens.
	defer func() {
		if derr := destroy(e, svc); derr != nil && err == nil {
			err = derr
		}
	}()
	st, err := e.Status(svc)
	if err != nil || st == nil {
		return e.Fail("status after the good deploy: %v", err)
	}
	tl.GoodRelease = st.Service.Serving

	if tl.PromStartBefore, err = e.PromStart(); err != nil {
		return err
	}
	if tl.CountsBefore, err = e.LoadCounters(); err != nil {
		return err
	}
	if err := e.StartLoad(); err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			_, _ = e.LoadCall("stop")
		}
	}()
	if err := e.LoadPhase("warmup"); err != nil {
		return err
	}
	if err := sleep(ctx, time.Duration(cfg.WarmupSeconds)*time.Second); err != nil {
		return err
	}

	// Fault: the bad revision passes readiness and then fails requests.
	if err := e.LoadPhase("fault"); err != nil {
		return err
	}
	if _, err := e.MustStep(0, "deploy-drillbad", "platform", "deploy", "services/"+svc+"/service.drillbad.yaml"); err != nil {
		return err
	}
	if st, err = e.Status(svc); err != nil || st == nil {
		return e.Fail("status after the bad deploy: %v", err)
	}
	bad, _ := st.Release(st.Service.Serving)
	tl.BadRelease = bad.ReleaseID
	if tl.FaultTS, err = bad.Switched(); err != nil {
		return e.Fail("the bad release %s has no switching timestamp: %v", bad.ReleaseID, err)
	}
	e.Logf("fault: %s switched in at %s", bad.ReleaseID, drill.Stamp(tl.FaultTS))

	polls, err := os.Create(filepath.Join(e.Out, "alert-polls.jsonl"))
	if err != nil {
		return err
	}
	defer polls.Close()
	poll := func() (report.AlertPoll, error) {
		alerts, err := e.Alerts()
		p := report.AlertPoll{TS: time.Now().UTC(), State: "inactive"}
		if err != nil {
			return p, err
		}
		for _, a := range alerts {
			if a.Name == "RecordsFailureRatioHigh" {
				p.State, p.ActiveAt, p.Firing = a.State, a.ActiveAt, a.State == "firing"
			}
		}
		b, _ := json.Marshal(p)
		_, werr := polls.Write(append(b, '\n'))
		return p, werr
	}
	every := time.Duration(cfg.PollSeconds) * time.Second
	alertDeadline := tl.FaultTS.Add(time.Duration(cfg.AlertBoundSeconds) * time.Second)
	fired := false
	for time.Now().Before(alertDeadline) {
		p, err := poll()
		if err != nil {
			e.Logf("alert poll: %v", err)
		}
		if p.Firing {
			fired = true
			e.Logf("alert firing at %s (active since %s)", drill.Stamp(p.TS), drill.Stamp(p.ActiveAt))
			break
		}
		if err := sleep(ctx, every); err != nil {
			return err
		}
	}
	if !fired {
		e.Logf("the alert did not fire within %ds; rolling back anyway", cfg.AlertBoundSeconds)
	}

	// Recovery action: the runbook's command (docs/runbooks/incident.md).
	if err := e.LoadPhase("recovery"); err != nil {
		return err
	}
	tl.RollbackCommandTS = time.Now().UTC()
	if _, err := e.MustStep(0, "rollback", "platform", "rollback", svc); err != nil {
		return err
	}
	if st, err = e.Status(svc); err != nil || st == nil {
		return e.Fail("status after the rollback: %v", err)
	}
	rb, _ := st.Release(st.Service.Serving)
	tl.RollbackRelease = rb.ReleaseID
	if tl.RollbackTS, err = rb.Switched(); err != nil {
		return e.Fail("the rollback release %s has no switching timestamp: %v", rb.ReleaseID, err)
	}
	e.Logf("recovery action: %s switched in at %s", rb.ReleaseID, drill.Stamp(tl.RollbackTS))

	// Observe until the recovery rule completes, or fails at its bound.
	rcfg := cfg.Report()
	bound := tl.RollbackTS.Add(rcfg.RecoveryBound + rcfg.Window)
	for time.Now().Before(bound) {
		if err := sleep(ctx, every); err != nil {
			return err
		}
		if _, err := poll(); err != nil {
			e.Logf("alert poll: %v", err)
		}
		raw, err := e.DownloadAttempts()
		if err != nil {
			continue
		}
		attempts, _, err := report.ParseJSONL(bytes.NewReader(raw), e.RunID)
		if err != nil {
			return e.Fail("the client's JSONL: %v", err)
		}
		ws := report.RecoveryWindows(attempts, tl.RollbackTS, rcfg, time.Now().Add(-3*time.Second))
		if len(ws) > 0 && ws[len(ws)-1].CleanRun >= rcfg.CleanWindows {
			e.Logf("recovered at %s", drill.Stamp(ws[len(ws)-1].End))
			break
		}
	}
	if err := e.LoadPhase("end"); err != nil {
		return err
	}
	if _, err := e.LoadCall("stop"); err != nil {
		return err
	}
	stopped = true
	if tl.CountsAfter, err = e.WaitIdleCounters(); err != nil {
		return err
	}
	if tl.PromStartAfter, err = e.PromStart(); err != nil {
		return err
	}
	if _, err := e.DownloadAttempts(); err != nil {
		return err
	}
	tl.Meta = e.Conditions(map[string]string{
		"good release image":  imageOf(st, tl.GoodRelease),
		"bad release image":   imageOf(st, tl.BadRelease),
		"good manifest hash":  hashOf(st, tl.GoodRelease),
		"bad manifest hash":   hashOf(st, tl.BadRelease),
		"load":                "open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11)",
		"warm-up":             fmt.Sprintf("%d s", cfg.WarmupSeconds),
		"observation":         fmt.Sprintf("alert polled every %d s for at most %d s; recovery windows of %d s, %d clean in a row, at least %d valid attempts each, bound %d s", cfg.PollSeconds, cfg.AlertBoundSeconds, cfg.WindowSeconds, cfg.CleanWindows, cfg.MinAttempts, cfg.RecoveryBoundSeconds),
		"alert rule":          "RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12)",
		"proposed targets":    fmt.Sprintf("success %s; latency %s (not evaluated by a drill)", cfg.Targets["success"], cfg.Targets["latency"]),
		"prometheus start":    fmt.Sprintf("%.3f before, %.3f after", tl.PromStartBefore, tl.PromStartAfter),
		"report built from":   "attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report " + e.RunID + ")",
		"clock authority":     "fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13)",
		"credential, limits":  "not isolated, declared not enforced (local node, ADR 0002)",
		"grafana, prometheus": "dashboard uid records; alerts from /api/v1/alerts",
	})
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

func destroy(e *drill.Env, svc string) error {
	if err := e.RequireOwnReleases(svc); err != nil {
		return err
	}
	if _, err := e.MustStep(0, "destroy", "platform", "destroy", svc); err != nil {
		return err
	}
	_, err := e.MustStep(0, "inventory", "platform", "inventory")
	return err
}

func imageOf(st *drill.Service, rel string) string {
	if r, ok := st.Release(rel); ok {
		return r.ImageDigest
	}
	return "unknown"
}

func hashOf(st *drill.Service, rel string) string {
	if r, ok := st.Release(rel); ok {
		return r.ManifestHash
	}
	return "unknown"
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Rebuild builds the report from a run directory's raw files alone and
// writes report.json and report.md there: the report is a function of the
// raw data (KTD13).
func Rebuild(dir string) (report.IncidentReport, error) {
	var tl Timeline
	if err := drill.ReadTimeline(filepath.Join(dir, "timeline.json"), &tl); err != nil {
		return report.IncidentReport{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "attempts.jsonl"))
	if err != nil {
		return report.IncidentReport{}, err
	}
	attempts, events, err := report.ParseJSONL(bytes.NewReader(raw), tl.RunID)
	if err != nil {
		return report.IncidentReport{}, err
	}
	var polls []report.AlertPoll
	pb, err := os.ReadFile(filepath.Join(dir, "alert-polls.jsonl"))
	if err != nil {
		return report.IncidentReport{}, err
	}
	for _, line := range bytes.Split(bytes.TrimSuffix(pb, []byte("\n")), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var p report.AlertPoll
		if err := safejson.DecodeLoose(line, &p); err != nil {
			return report.IncidentReport{}, fmt.Errorf("alert-polls.jsonl: %w", err)
		}
		polls = append(polls, p)
	}
	start, end, err := runBounds(events)
	if err != nil {
		return report.IncidentReport{}, err
	}
	r := report.BuildIncident(report.IncidentInput{
		Config: tl.Config.Report(), RunID: tl.RunID, Attempts: attempts, Events: events,
		BadRelease: tl.BadRelease, RollbackRel: tl.RollbackRelease, FaultTS: tl.FaultTS, RollbackTS: tl.RollbackTS,
		RollbackCommandTS: tl.RollbackCommandTS, Polls: polls, PromStartBefore: tl.PromStartBefore, PromStartAfter: tl.PromStartAfter,
		PromCountsBefore: tl.CountsBefore, PromCountsAfter: tl.CountsAfter, RunStart: start, RunEnd: end, Meta: tl.Meta,
	})
	jb, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), append(jb, '\n'), 0o644); err != nil {
		return r, err
	}
	return r, os.WriteFile(filepath.Join(dir, "report.md"), []byte(r.Markdown()), 0o644)
}

// runBounds is the load's start and stop events.
func runBounds(events []report.Event) (time.Time, time.Time, error) {
	var start, end time.Time
	for _, ev := range events {
		switch ev.Name {
		case "start":
			start = ev.TS
		case "stop":
			end = ev.TS
		}
	}
	if start.IsZero() || end.IsZero() {
		return start, end, errors.New("the JSONL lacks the run's start or stop event")
	}
	return start, end, nil
}
