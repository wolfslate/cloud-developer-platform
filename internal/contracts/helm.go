package contracts

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// KubernetesVersion is the version the chart output is validated against.
const KubernetesVersion = "1.34.1"

var (
	// ErrRender: helm refused the values or the chart (invalid input).
	ErrRender = errors.New("helm render failed")
	// ErrSchema: the rendered objects fail the Kubernetes schemas.
	ErrSchema = errors.New("rendered objects fail schema validation")
	// ErrSchemaChecksum: a vendored schema does not match its checksum.
	ErrSchemaChecksum = errors.New("vendored schema checksum mismatch")
)

// HelmValues is the one mapping from a manifest to the chart's values (plan
// U8); the CLI and the tests use it. Secret references become secret names;
// values never appear.
func HelmValues(m *Manifest) map[string]any {
	env := map[string]any{}
	for k, v := range m.Env {
		env[k] = v
	}
	refs := map[string]any{}
	for k, v := range m.SecretRefs {
		refs[k] = strings.TrimPrefix(v, "secret://")
	}
	list := func(r ResourceList) map[string]any {
		return map[string]any{"cpu": string(r.CPU), "memory": string(r.Memory)}
	}
	return map[string]any{
		"serviceId":     m.ServiceID,
		"image":         m.Image,
		"port":          m.Port,
		"readinessPath": m.ReadinessPath,
		"metricsPath":   m.Telemetry.MetricsPath,
		"resources":     map[string]any{"requests": list(m.Resources.Requests), "limits": list(m.Resources.Limits)},
		"env":           env,
		"secretRefs":    refs,
	}
}

// Rendered is the chart output and its SHA-256, which goes into the
// release record.
type Rendered struct {
	YAML []byte
	Hash string
}

// RenderHelm renders chartDir with values via `helm template` and validates
// the output with kubeconform in strict mode against the vendored schemas in
// schemaDir, offline (KTD8). It checks the schemas' checksums first.
func RenderHelm(ctx context.Context, chartDir, schemaDir string, values map[string]any) (*Rendered, error) {
	if err := VerifySchemas(schemaDir); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp("", "values-*.json")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := json.NewEncoder(tmp).Encode(values); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	name, _ := values["serviceId"].(string)
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "helm", "template", name, chartDir, "--namespace", "default", "-f", tmp.Name())
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrRender, oneLine(errOut.String()))
	}
	rendered := out.Bytes()

	var kOut bytes.Buffer
	location := filepath.Join(schemaDir, "{{ .NormalizedKubernetesVersion }}-standalone{{ .StrictSuffix }}", "{{ .ResourceKind }}{{ .KindSuffix }}.json")
	k := exec.CommandContext(ctx, "kubeconform", "-strict", "-summary", "-output", "text",
		"-kubernetes-version", KubernetesVersion, "-schema-location", location, "-")
	k.Stdin, k.Stdout, k.Stderr = bytes.NewReader(rendered), &kOut, &kOut
	if err := k.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrSchema, strings.TrimSpace(kOut.String()))
	}
	sum := sha256.Sum256(rendered)
	return &Rendered{YAML: rendered, Hash: "sha256:" + hex.EncodeToString(sum[:])}, nil
}

// VerifySchemas checks every file listed in schemaDir/SHA256SUMS.
func VerifySchemas(schemaDir string) error {
	f, err := os.Open(filepath.Join(schemaDir, "SHA256SUMS"))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSchemaChecksum, err)
	}
	defer f.Close()
	n := 0
	s := bufio.NewScanner(f)
	for s.Scan() {
		want, name, ok := strings.Cut(s.Text(), "  ")
		if !ok || strings.Contains(name, "..") {
			return fmt.Errorf("%w: bad line in SHA256SUMS", ErrSchemaChecksum)
		}
		b, err := os.ReadFile(filepath.Join(schemaDir, name))
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrSchemaChecksum, name, err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != want {
			return fmt.Errorf("%w: %s", ErrSchemaChecksum, name)
		}
		n++
	}
	if err := s.Err(); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: SHA256SUMS lists nothing", ErrSchemaChecksum)
	}
	return nil
}

// oneLine joins a tool's multi-line message so it prints on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
