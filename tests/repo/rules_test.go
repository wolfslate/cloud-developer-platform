package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The alert rule tests must pass on the committed rules and fail on each
// mutation of a threshold, the floor, a window or the no-data guard: a rule
// test that cannot fail proves nothing.
func TestRuleTestsPassAndCatchMutations(t *testing.T) {
	if _, err := exec.LookPath("promtool"); err != nil {
		t.Skip("promtool is not on PATH (runs in dev)")
	}
	dir := filepath.Join("..", "..", "observability", "prometheus", "rules")
	rules, err := os.ReadFile(filepath.Join(dir, "records.yml"))
	if err != nil {
		t.Fatal(err)
	}
	tests, err := os.ReadFile(filepath.Join(dir, "records_test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(rulesText string) (bool, string) {
		tmp := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "records.yml"), []byte(rulesText), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "records_test.yml"), tests, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("promtool", "test", "rules", "records_test.yml")
		cmd.Dir = tmp
		out, err := cmd.CombinedOutput()
		return err == nil, string(out)
	}
	if ok, out := run(string(rules)); !ok {
		t.Fatalf("the committed rules fail their tests:\n%s", out)
	}
	for name, m := range map[string][2]string{
		"failure threshold 6%":      {"> 0.05)", "> 0.06)"},
		"no 100-attempt floor":      {">= 100)", ">= 0)"},
		"for 2m":                    {"for: 1m\n        labels:\n          severity: page\n        annotations:\n          summary: More than", "for: 2m\n        labels:\n          severity: page\n        annotations:\n          summary: More than"},
		"for 30s":                   {"for: 1m\n        labels:\n          severity: page\n        annotations:\n          summary: More than", "for: 30s\n        labels:\n          severity: page\n        annotations:\n          summary: More than"},
		"no-data for 2m":            {"for: 1m\n        labels:\n          severity: page\n        annotations:\n          summary: The synthetic", "for: 2m\n        labels:\n          severity: page\n        annotations:\n          summary: The synthetic"},
		"stale after 120 s":         {"> 60)\n", "> 120)\n"},
		"no absent branch":          {"or on() absent_over_time(loadgen_last_attempt_timestamp_seconds[1m])", "or on() vector(0) == 1"},
		"ratio without fresh guard": {`[5m])) and on() loadgen:telemetry_fresh` + "\n\n      - record: loadgen:failed", `[5m]))` + "\n\n      - record: loadgen:failed"},
		"ratio 0 instead of absent": {"/ (loadgen:valid_attempts:increase5m > 0)", "/ loadgen:valid_attempts:increase5m or on() vector(0)"},
		"stale at 61 s":             {"<= bool 60) == 1", "<= bool 61) == 1"},
		"timeouts not failures": {`{outcome=~"http_error|timeout|conn_error"}[5m]))
            / sum`, `{outcome=~"http_error|conn_error"}[5m]))
            / sum`},
		"conn errors not failures": {`{outcome=~"http_error|timeout|conn_error"}[5m]))
            / sum`, `{outcome=~"http_error|timeout"}[5m]))
            / sum`},
		"0/0 not guarded":          {"/ (loadgen:valid_attempts:increase5m > 0)", "/ loadgen:valid_attempts:increase5m"},
		"latency bucket 0.5":       {`le="0.25"}`, `le="0.5"}`},
		"invalid counted as valid": {`{outcome=~"ok|http_error|timeout|conn_error"}[5m])) > 0.05)`, `{outcome=~".+"}[5m])) > 0.05)`},
	} {
		if !strings.Contains(string(rules), m[0]) {
			t.Fatalf("%s: the rules no longer contain %q", name, m[0])
		}
		if ok, _ := run(strings.Replace(string(rules), m[0], m[1], 1)); ok {
			t.Errorf("mutation %q passes the rule tests", name)
		}
	}
}
