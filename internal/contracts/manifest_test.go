package contracts

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const knownDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// fakeResolver knows one image and one secret, counts every call, and can
// play an unreachable registry or node.
type fakeResolver struct {
	calls                  []string
	registryDown, nodeDown bool
}

func (f *fakeResolver) ImageExists(_ context.Context, image string) error {
	f.calls = append(f.calls, "image "+image)
	switch {
	case f.registryDown:
		return fmt.Errorf("dial tcp registry:5000: connection refused: %w", ErrUnreachable)
	case strings.HasSuffix(image, "@"+knownDigest):
		return nil
	}
	return fmt.Errorf("manifest unknown: %w", ErrNotFound)
}

func (f *fakeResolver) SecretExists(_ context.Context, name string) error {
	f.calls = append(f.calls, "secret "+name)
	switch {
	case f.nodeDown:
		return fmt.Errorf("dial tcp node:7070: connection refused: %w", ErrUnreachable)
	case name == "records-db-app":
		return nil
	}
	return fmt.Errorf("no such secret: %w", ErrNotFound)
}

var referenceCodes = map[string]bool{"image_not_found": true, "secret_not_found": true}

// Every fixture is covered without editing this test: files under valid/
// pass, and every file under invalid/ and policy/ fails with exactly one
// problem whose code is the filename's prefix (before "--"). Only reference
// failures may reach the resolver; everything else fails before any call
// leaves the process, so nothing could be deployed from it.
func TestManifestFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "tests", "fixtures", "manifests")
	seen := 0
	for _, dir := range []string{"valid", "invalid", "policy"} {
		files, err := filepath.Glob(filepath.Join(root, dir, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no fixtures in %s", dir)
		}
		for _, file := range files {
			seen++
			name := filepath.Base(file)
			t.Run(dir+"/"+name, func(t *testing.T) {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				r := &fakeResolver{}
				m, problems := Validate(context.Background(), data, r)
				if dir == "valid" {
					if len(problems) != 0 {
						t.Fatalf("valid fixture failed: %v", problems)
					}
					if m == nil || m.ServiceID == "" {
						t.Fatalf("valid fixture returned manifest %+v", m)
					}
					t.Logf("valid; resolver calls %v", r.calls)
					return
				}
				want, _, _ := strings.Cut(strings.TrimSuffix(name, ".yaml"), "--")
				if len(problems) != 1 || problems[0].Code != want {
					t.Fatalf("got problems %v, want exactly one %s", problems, want)
				}
				p := problems[0]
				if p.Message == "" || p.Hint == "" {
					t.Fatalf("problem %+v lacks a message or hint", p)
				}
				if p.Path == "" && want != "parse_error" {
					t.Fatalf("problem %+v lacks a field path", p)
				}
				if m != nil {
					t.Fatalf("an invalid manifest was returned: %+v", m)
				}
				if called := len(r.calls) > 0; called != referenceCodes[want] {
					t.Fatalf("resolver calls %v; a %s failure must %s the resolver", r.calls, want,
						map[bool]string{true: "reach", false: "not reach"}[referenceCodes[want]])
				}
				t.Logf("%s; resolver calls %d", p, len(r.calls))
			})
		}
	}
	t.Logf("%d fixtures checked", seen)
}

func TestUnknownFieldNamesItsPath(t *testing.T) {
	for file, path := range map[string]string{
		"unknown_field--top-level.yaml": "replicas",
		"unknown_field--nested.yaml":    "resources.limits.gpu",
	} {
		_, problems := Validate(context.Background(), fixture(t, "invalid", file), &fakeResolver{})
		if len(problems) != 1 || problems[0].Path != path || problems[0].Line == 0 {
			t.Errorf("%s: got %v, want unknown_field at %s with a line number", file, problems, path)
		}
	}
}

// A wrongly typed value is described by its type only; it may be a
// credential written in the wrong place.
func TestTypeErrorsDoNotEchoValues(t *testing.T) {
	data := fixture(t, "valid", "full.yaml")
	data = []byte(strings.Replace(string(data), "DATABASE_NAME: records", "DB_PIN: 918273", 1))
	_, problems := Validate(context.Background(), data, &fakeResolver{})
	if len(problems) != 1 || problems[0].Code != "invalid_type" || strings.Contains(problems[0].String(), "918273") {
		t.Fatalf("got %v, want one invalid_type that does not repeat the value", problems)
	}
}

func TestInlineSecretNamesTheEnvEntry(t *testing.T) {
	_, problems := Validate(context.Background(), fixture(t, "policy", "inline_secret--env-password.yaml"), &fakeResolver{})
	if len(problems) != 1 || problems[0].Path != "env.DB_PASSWORD" {
		t.Fatalf("got %v, want inline_secret at env.DB_PASSWORD", problems)
	}
	if strings.Contains(problems[0].String(), "hunter2") {
		t.Fatalf("the problem repeats the secret value: %s", problems[0])
	}
}

// An unreachable registry or node is a failure, never a pass.
func TestUnreachableReferencesFail(t *testing.T) {
	for _, tc := range []struct {
		resolver *fakeResolver
		want     string
	}{
		{&fakeResolver{registryDown: true}, "registry_unreachable"},
		{&fakeResolver{nodeDown: true}, "node_unreachable"},
	} {
		m, problems := Validate(context.Background(), fixture(t, "valid", "full.yaml"), tc.resolver)
		if m != nil || len(problems) != 1 || problems[0].Code != tc.want {
			t.Errorf("got %v (manifest %v), want exactly %s", problems, m != nil, tc.want)
		}
		if !problems.Unreachable() {
			t.Errorf("%s does not report Unreachable", tc.want)
		}
	}
}

// Problems from one manifest come in a stable order, so output is diffable.
func TestProblemsAreSorted(t *testing.T) {
	data := []byte("contractVersion: platform.ch/v1\nzzz: 1\naaa: 2\n")
	_, problems := Validate(context.Background(), data, &fakeResolver{})
	if len(problems) < 3 {
		t.Fatalf("got %v, want several problems", problems)
	}
	if !sort.SliceIsSorted(problems, func(i, j int) bool {
		return problems[i].Line < problems[j].Line || (problems[i].Line == problems[j].Line && problems[i].Path < problems[j].Path)
	}) {
		t.Fatalf("problems not sorted by line and path: %v", problems)
	}
}

func TestOversizedManifestIsRefused(t *testing.T) {
	data := append([]byte("contractVersion: platform.ch/v1\n# "), []byte(strings.Repeat("x", MaxManifestBytes))...)
	_, problems := Validate(context.Background(), data, &fakeResolver{})
	if len(problems) != 1 || problems[0].Code != "manifest_too_large" {
		t.Fatalf("got %v, want manifest_too_large", problems)
	}
}

// acceptAll resolves every reference; it stands in for a registry that has
// the image the template's placeholder digest will be replaced by.
type acceptAll struct{}

func (acceptAll) ImageExists(context.Context, string) error  { return nil }
func (acceptAll) SecretExists(context.Context, string) error { return nil }

// The template's own manifest passes every check except the reference check
// against a real registry, which its placeholder digest is meant to fail.
func TestTemplateManifestValidates(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "templates", "go-records", "service.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m, problems := Validate(context.Background(), data, acceptAll{})
	if len(problems) != 0 || m.ServiceID != "records" {
		t.Fatalf("template manifest: %v", problems)
	}
	_, problems = Validate(context.Background(), data, &fakeResolver{})
	if len(problems) != 1 || problems[0].Code != "image_not_found" {
		t.Fatalf("template placeholder digest against a registry: %v, want image_not_found", problems)
	}
}

func fixture(t *testing.T, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "manifests", dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSecretOwnership(t *testing.T) {
	services := []string{"records", "records-restore"}
	for name, want := range map[string]string{
		"records-db-app":           "records",
		"records-api-key":          "records",
		"records-restore-db-app":   "records-restore",
		"records-restore-api-key":  "records-restore",
		"records-db-owner":         "",
		"records-db-app-a":         "",
		"records-db-app-b":         "",
		"records-restore-db-owner": "",
		"records-db-other":         "",
		"records-":                 "",
		"billing-db-app":           "",
		"node-admin-token":         "",
	} {
		if got := OwnerOf(services, name); got != want {
			t.Errorf("OwnerOf(%s) = %q, want %q", name, got, want)
		}
	}
	if SecretAllowed("records", "records-restore-db-app") {
		t.Error("records may reference the database credential of records-restore")
	}
}
