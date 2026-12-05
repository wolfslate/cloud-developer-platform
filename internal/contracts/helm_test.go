package contracts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	chartDir  = filepath.Join("..", "..", "deploy", "helm", "records-service")
	schemaDir = filepath.Join("..", "..", "deploy", "helm", "schemas")
)

func knownGood(t *testing.T) *Manifest {
	t.Helper()
	m, problems := Check(fixture(t, "valid", "full.yaml"))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	return m
}

func TestKnownGoodManifestRendersAndValidates(t *testing.T) {
	m := knownGood(t)
	r, err := RenderHelm(context.Background(), chartDir, schemaDir, HelmValues(m))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(r.YAML), "image: "+m.Image+"\n") {
		t.Fatalf("the Deployment's image is not the manifest digest:\n%s", r.YAML)
	}
	for _, kind := range []string{"kind: Deployment", "kind: Service", "kind: ServiceAccount", "secretName: records-db-app"} {
		if !strings.Contains(string(r.YAML), kind) {
			t.Errorf("rendered output lacks %q", kind)
		}
	}
	if strings.Contains(string(r.YAML), "kind: Secret\n") {
		t.Fatal("a Secret object was rendered; secrets are referenced only")
	}
	again, err := RenderHelm(context.Background(), chartDir, schemaDir, HelmValues(m))
	if err != nil || again.Hash != r.Hash {
		t.Fatalf("second render: %v, hash %s vs %s", err, again.Hash, r.Hash)
	}
	t.Logf("rendered %d bytes, %s, kubeconform strict against Kubernetes %s: valid", len(r.YAML), r.Hash, KubernetesVersion)
}

func TestUnknownValueFailsAtRender(t *testing.T) {
	values := HelmValues(knownGood(t))
	values["replicas"] = 3
	_, err := RenderHelm(context.Background(), chartDir, schemaDir, values)
	if !errors.Is(err, ErrRender) {
		t.Fatalf("got %v, want ErrRender", err)
	}
}

// A limit below its request is a policy failure before anything renders.
func TestLimitBelowRequestFailsPolicyFirst(t *testing.T) {
	_, problems := Check(fixture(t, "policy", "request_above_limit--cpu.yaml"))
	if len(problems) != 1 || problems[0].Code != "request_above_limit" {
		t.Fatalf("got %v", problems)
	}
}

func TestTamperedSchemaFailsTheChecksum(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, schemaDir, dir)
	p := filepath.Join(dir, "v1.34.1-standalone-strict", "service-v1.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, ' '), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderHelm(context.Background(), chartDir, dir, HelmValues(knownGood(t))); !errors.Is(err, ErrSchemaChecksum) {
		t.Fatalf("got %v, want ErrSchemaChecksum", err)
	}
}

// The schemas are actually applied: an object kubeconform must reject.
func TestSchemaValidationRejectsABadObject(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, chartDir, dir)
	p := filepath.Join(dir, "templates", "service.yaml")
	b, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "  ports:", "  bogusField: 1\n  ports:", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := RenderHelm(context.Background(), dir, schemaDir, HelmValues(knownGood(t)))
	if !errors.Is(err, ErrSchema) || !strings.Contains(err.Error(), "Invalid: 1") || strings.Contains(err.Error(), "bogusField") {
		t.Fatalf("got %v, want ErrSchema with kubeconform's summary only", err)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Volume names are DNS labels (63 characters at most) whatever the length
// of the secret names, so the chart names them by index.
func TestLongSecretNamesKeepVolumeNamesShort(t *testing.T) {
	m := knownGood(t)
	long := "records-" + strings.Repeat("k", 63-len("records-"))
	m.SecretRefs = map[string]string{"A_FILE": "secret://" + long, "B_FILE": "secret://records-db-app"}
	r, err := RenderHelm(context.Background(), chartDir, schemaDir, HelmValues(m))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(r.YAML), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "- name: secret-"); ok && len("secret-"+name) > 63 {
			t.Fatalf("volume name %q", name)
		}
	}
	if !strings.Contains(string(r.YAML), "secretName: "+long) || !strings.Contains(string(r.YAML), "- name: secret-1") {
		t.Fatalf("rendered:\n%s", r.YAML)
	}
}

// ID87: the chart sets the database endpoint from the platform's values,
// never from the manifest.
func TestChartSetsTheDatabaseEndpoint(t *testing.T) {
	r, err := RenderHelm(context.Background(), chartDir, schemaDir, HelmValues(knownGood(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- name: DATABASE_HOST\n              value: \"postgres\"", "- name: DATABASE_NAME\n              value: \"records\"", "- name: DATABASE_PORT\n              value: \"5432\""} {
		if !strings.Contains(string(r.YAML), want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}
