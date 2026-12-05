package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// stubResolver accepts the fixtures' known image and secret.
type stubResolver struct {
	down  bool
	calls int
}

func (s *stubResolver) ImageExists(_ context.Context, image string) error {
	s.calls++
	if s.down {
		return fmt.Errorf("connection refused: %w", contracts.ErrUnreachable)
	}
	if strings.HasSuffix(image, "@sha256:"+strings.Repeat("a", 64)) {
		return nil
	}
	return contracts.ErrNotFound
}

func (s *stubResolver) SecretExists(_ context.Context, name string) error {
	s.calls++
	if name == "records-db-app" {
		return nil
	}
	return contracts.ErrNotFound
}

func manifestFixture(dir, name string) string {
	return filepath.Join("..", "..", "tests", "fixtures", "manifests", dir, name)
}

func runValidate(r *stubResolver, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := app{resolver: r}.run(append([]string{"validate"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

// A valid manifest prints one success line and nothing else.
func TestValidatePrintsOneSuccessLine(t *testing.T) {
	code, out, errOut := runValidate(&stubResolver{}, manifestFixture("valid", "full.yaml"))
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "valid: ") || !strings.Contains(out, "service records") {
		t.Fatalf("stdout %q, want exactly one success line", out)
	}
}

// An invalid manifest exits 2, names the code, field and hint, and prints
// nothing on stdout.
func TestValidateInvalidManifestExits2(t *testing.T) {
	r := &stubResolver{}
	code, out, errOut := runValidate(r, manifestFixture("invalid", "unknown_field--nested.yaml"))
	if code != exitInvalidInput || out != "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	for _, want := range []string{"unknown_field", "resources.limits.gpu", "hint:"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr %q does not contain %q", errOut, want)
		}
	}
	if r.calls != 0 {
		t.Errorf("resolver called %d times for a manifest that fails on its own", r.calls)
	}
}

func TestValidateUnreachableRegistryExits3(t *testing.T) {
	code, out, errOut := runValidate(&stubResolver{down: true}, manifestFixture("valid", "full.yaml"))
	if code != exitUnreachable || out != "" || !strings.Contains(errOut, "registry_unreachable") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestValidateUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a.yaml", "b.yaml"}} {
		code, _, errOut := runValidate(&stubResolver{}, args...)
		if code != exitInvalidInput || !strings.Contains(errOut, "usage") {
			t.Errorf("args %v: exit %d, stderr %q", args, code, errOut)
		}
	}
	code, _, errOut := runValidate(&stubResolver{}, "does-not-exist.yaml")
	if code != exitInvalidInput || !strings.Contains(errOut, "does-not-exist.yaml") {
		t.Errorf("missing file: exit %d, stderr %q", code, errOut)
	}
}
