package contracts

import (
	"context"
	"strings"
	"testing"
)

// canary is planted in a field in each case below; whatever problem the
// manifest produces, its output must not contain it (CLAUDE.md: error
// messages name the path and rule, never the offending value).
const canary = "CANARY7f3a"

func TestNoProblemEchoesAValue(t *testing.T) {
	good := string(fixture(t, "valid", "full.yaml"))
	replace := func(old, new string) string {
		if !strings.Contains(good, old) {
			t.Fatalf("full.yaml has no %q", old)
		}
		return strings.Replace(good, old, new, 1)
	}
	img := "image: registry:5000/ch/records@" + knownDigest
	cases := map[string]string{
		"contractVersion":      replace("contractVersion: platform.ch/v1", "contractVersion: "+canary),
		"serviceId":            replace("serviceId: records", "serviceId: "+canary),
		"image tag":            replace(img, "image: registry:5000/ch/records:"+canary),
		"image bare":           replace(img, "image: registry:5000/ch/"+strings.ToLower(canary)),
		"image repository":     replace(img, "image: "+canary+"/x@"+knownDigest),
		"image digest":         replace(img, "image: registry:5000/ch/records@sha256:"+canary),
		"image credentials":    replace(img, "image: user:"+canary+"@registry:5000/ch/records@"+knownDigest),
		"image not found":      replace(img, "image: registry:5000/ch/"+strings.ToLower(canary)+"@sha256:"+strings.Repeat("b", 64)),
		"port quoted":          replace("port: 8080", `port: "`+canary+`"`),
		"port tagged":          replace("port: 8080", "port: !!int "+canary),
		"port number":          replace("port: 8080", "port: 80"),
		"readinessPath":        replace("readinessPath: /readyz", "readinessPath: "+canary),
		"metricsPath":          replace("metricsPath: /metrics", "metricsPath: /metrics?"+canary),
		"cpu quantity":         replace("cpu: 100m", "cpu: "+canary),
		"memory quantity":      replace("memory: 256Mi", "memory: 9"+canary),
		"request above limit":  replace("cpu: 100m", "cpu: 977"),
		"env password":         replace("DATABASE_NAME: records", "DB_PASSWORD: "+canary),
		"env url credentials":  replace("DATABASE_NAME: records", "DATABASE_URL: postgres://a:"+canary+"@h/db"),
		"env reference":        replace("DATABASE_NAME: records", "DATABASE_REF: secret://"+canary),
		"env bool":             replace("DATABASE_NAME: records", "DATABASE_NAME: !!bool "+canary),
		"env pem":              replace("DATABASE_NAME: records", `DATABASE_NAME: "-----BEGIN `+canary+`"`),
		"env conflict":         replace("DATABASE_NAME: records", "DATABASE_PASSWORD_FILE: "+canary),
		"env name":             replace("DATABASE_NAME: records", "database_name: "+canary),
		"env number":           replace("DATABASE_NAME: records", "DATABASE_NAME: 977"),
		"secretRefs plaintext": replace("secret://records-db-app", canary),
		"secretRefs unknown":   replace("secret://records-db-app", "secret://"+strings.ToLower(canary)),
		"duplicate key":        good + "port: " + canary + "\n",
		"unknown field":        good + "extra: " + canary + "\n",
		"telemetry not a map":  replace("telemetry:\n  metricsPath: /metrics", "telemetry: "+canary),
		"parse error":          good + "zzz: [" + canary + "\n",
		"second document":      good + "---\n" + canary + "\n",
	}
	for name, manifest := range cases {
		_, problems := Validate(context.Background(), []byte(manifest), &fakeResolver{})
		if len(problems) == 0 {
			t.Errorf("%s: no problem reported", name)
			continue
		}
		if out := problems.Error(); strings.Contains(out, canary) || strings.Contains(out, strings.ToLower(canary)) || strings.Contains(out, "977") {
			t.Errorf("%s: output repeats the value: %s", name, out)
		}
	}
	// The unreachable paths too.
	for _, r := range []*fakeResolver{{registryDown: true}, {nodeDown: true}} {
		data := replace(img, "image: registry:5000/ch/"+strings.ToLower(canary)+"@"+knownDigest)
		_, problems := Validate(context.Background(), []byte(data), r)
		if out := problems.Error(); out == "" || strings.Contains(out, strings.ToLower(canary)) {
			t.Errorf("unreachable resolver: %q", out)
		}
	}
}

// A hostile key cannot move the cursor or forge a line in the output.
func TestProblemOutputEscapesKeys(t *testing.T) {
	good := string(fixture(t, "valid", "full.yaml"))
	data := strings.Replace(good, "DATABASE_NAME: records", `"a\e[31m\nvalid: x\L\U0000202e": records`, 1)
	_, problems := Validate(context.Background(), []byte(data), &fakeResolver{})
	if len(problems) != 1 || problems[0].Code != "invalid_env_name" {
		t.Fatalf("got %v", problems)
	}
	out := problems.Error()
	for _, bad := range []string{"\x1b", "\n", "\u2028", "\u202e"} {
		if strings.Contains(out, bad) {
			t.Fatalf("output contains raw %q: %q", bad, out)
		}
	}
	if !strings.Contains(out, `\u{001B}[31m\u{000A}valid: x\u{2028}\u{202E}`) {
		t.Fatalf("escaped path not shown: %s", out)
	}
	t.Logf("%s", out)
}
