// Package contracts defines the platform's versioned contracts: the service
// manifest (platform.ch/v1), and the release record and backup manifest.
//
// A manifest is untrusted input. Validate decodes it strictly (unknown or
// duplicate keys, aliases, merge keys and custom tags are refused), checks
// the local policy, and only then asks a Resolver whether the image and the
// secrets it references exist. A manifest that fails before the reference
// check never causes a call outside the process.
package contracts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ContractVersion is the only manifest version this platform accepts.
const ContractVersion = "platform.ch/v1"

// MaxManifestBytes caps the size of a manifest before it is parsed.
const MaxManifestBytes = 64 << 10

// Manifest is a service manifest, contract platform.ch/v1. Fields without
// omitempty are required. Every value is a plain string, integer or mapping;
// see docs/decisions/0001-service-manifest-v1.md.
type Manifest struct {
	ContractVersion string            `yaml:"contractVersion" json:"contractVersion"`
	ServiceID       string            `yaml:"serviceId" json:"serviceId"`
	Image           string            `yaml:"image" json:"image"`
	Port            int               `yaml:"port" json:"port"`
	ReadinessPath   string            `yaml:"readinessPath" json:"readinessPath"`
	Resources       Resources         `yaml:"resources" json:"resources"`
	Env             map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	SecretRefs      map[string]string `yaml:"secretRefs,omitempty" json:"secretRefs,omitempty"`
	Telemetry       Telemetry         `yaml:"telemetry" json:"telemetry"`
}

// Resources are the declared requests and limits.
type Resources struct {
	Requests ResourceList `yaml:"requests" json:"requests"`
	Limits   ResourceList `yaml:"limits" json:"limits"`
}

// ResourceList holds a CPU and a memory quantity.
type ResourceList struct {
	CPU    Quantity `yaml:"cpu" json:"cpu"`
	Memory Quantity `yaml:"memory" json:"memory"`
}

// Quantity is a Kubernetes-style quantity: CPU as "500m" or "0.5", memory as
// "256Mi". YAML may give it as a string or an integer.
type Quantity string

// Telemetry says where the service exposes Prometheus metrics.
type Telemetry struct {
	MetricsPath string `yaml:"metricsPath" json:"metricsPath"`
}

// Problem is one validation failure. Code is stable and machine-readable;
// Path names the field ("resources.limits.cpu", "env.DB_PASSWORD"); Line is
// the 1-based line in the manifest, 0 when unknown.
type Problem struct {
	Code    string
	Path    string
	Line    int
	Message string
	Hint    string
}

func (p Problem) String() string {
	var b strings.Builder
	if p.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", p.Line)
	}
	b.WriteString(p.Code)
	if p.Path != "" {
		fmt.Fprintf(&b, " at %s", p.Path)
	}
	fmt.Fprintf(&b, ": %s; hint: %s", p.Message, p.Hint)
	return b.String()
}

// Problems is every failure found in one manifest, sorted by line and path.
type Problems []Problem

func (ps Problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.String()
	}
	return strings.Join(lines, "\n")
}

// Unreachable reports whether a reference could not be checked because the
// registry or the node did not answer, as opposed to a bad manifest.
func (ps Problems) Unreachable() bool {
	for _, p := range ps {
		if p.Code == "registry_unreachable" || p.Code == "node_unreachable" {
			return true
		}
	}
	return false
}

// Resolver errors. A Resolver wraps ErrNotFound when the registry or node
// answered that the reference does not exist; any other error means the
// reference could not be checked, which is a failure, never a pass.
var (
	ErrNotFound    = errors.New("not found")
	ErrUnreachable = errors.New("unreachable")
)

// Resolver checks that a manifest's references exist. It never returns
// secret values.
type Resolver interface {
	ImageExists(ctx context.Context, image string) error
	SecretExists(ctx context.Context, name string) error
}

// Validate parses and checks a manifest, then its references. It returns the
// manifest only when there is no problem.
func Validate(ctx context.Context, data []byte, r Resolver) (*Manifest, Problems) {
	m, lines, problems := parse(data)
	if len(problems) > 0 {
		return nil, problems
	}
	if problems := checkReferences(ctx, m, lines, r); len(problems) > 0 {
		return nil, problems
	}
	return m, nil
}

// parse decodes and checks everything that needs no outside call. lines maps
// field paths to their line numbers.
func parse(data []byte) (*Manifest, map[string]int, Problems) {
	if len(data) > MaxManifestBytes {
		return nil, nil, Problems{{Code: "manifest_too_large", Message: fmt.Sprintf("manifest is %d bytes, over the %d-byte limit", len(data), MaxManifestBytes), Hint: "a service manifest is a few dozen lines"}}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		msg := err.Error()
		if errors.Is(err, io.EOF) {
			msg = "the manifest is empty"
		}
		return nil, nil, Problems{{Code: "parse_error", Message: msg, Hint: "the manifest must be one YAML mapping"}}
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, nil, Problems{{Code: "unsupported_yaml", Path: "(document)", Line: extra.Line, Message: "more than one YAML document", Hint: "remove the '---' separator and everything after it"}}
	}
	root := doc.Content[0]
	if p, ok := findUnsupported(root, ""); ok {
		return nil, nil, Problems{p}
	}

	s := &schemaWalk{lines: map[string]int{}}
	s.walk(root, reflect.TypeFor[Manifest](), "")
	if len(s.problems) > 0 {
		return nil, nil, sorted(s.problems)
	}
	var m Manifest
	if err := root.Decode(&m); err != nil {
		return nil, nil, Problems{{Code: "invalid_type", Path: "(document)", Line: root.Line, Message: err.Error(), Hint: "check the value types against the contract"}}
	}
	if problems := checkPolicy(&m, s.lines); len(problems) > 0 {
		return nil, nil, sorted(problems)
	}
	return &m, s.lines, nil
}

// findUnsupported finds the first YAML feature outside the contract:
// aliases, merge keys and custom tags. Anchors alone change nothing.
func findUnsupported(n *yaml.Node, path string) (Problem, bool) {
	switch {
	case n.Kind == yaml.AliasNode:
		return Problem{Code: "unsupported_yaml", Path: orRoot(path), Line: n.Line, Message: "YAML aliases are not part of the manifest contract", Hint: "write the value out in full"}, true
	case strings.HasPrefix(n.Tag, "!") && !strings.HasPrefix(n.Tag, "!!"):
		return Problem{Code: "unsupported_yaml", Path: orRoot(path), Line: n.Line, Message: fmt.Sprintf("custom YAML tag %q", n.Tag), Hint: "remove the tag"}, true
	}
	for i := 0; i < len(n.Content); i++ {
		child, childPath := n.Content[i], path
		if n.Kind == yaml.MappingNode {
			if i%2 == 0 {
				if child.Value == "<<" && child.Tag == "!!merge" {
					return Problem{Code: "unsupported_yaml", Path: join(path, "<<"), Line: child.Line, Message: "YAML merge keys are not part of the manifest contract", Hint: "write the fields out in full"}, true
				}
				continue
			}
			childPath = join(path, n.Content[i-1].Value)
		}
		if p, ok := findUnsupported(child, childPath); ok {
			return p, true
		}
	}
	return Problem{}, false
}

// schemaWalk compares the YAML tree with the Go type: every key must be a
// field, no key may repeat, required fields must be present, and scalars must
// have the right YAML type.
type schemaWalk struct {
	problems Problems
	lines    map[string]int
}

var quantityType = reflect.TypeFor[Quantity]()

func (s *schemaWalk) add(code, path string, line int, msg, hint string) {
	s.problems = append(s.problems, Problem{Code: code, Path: orRoot(path), Line: line, Message: msg, Hint: hint})
}

func (s *schemaWalk) walk(n *yaml.Node, typ reflect.Type, path string) {
	s.lines[path] = n.Line
	switch {
	case typ == quantityType:
		if n.Kind != yaml.ScalarNode || (n.Tag != "!!str" && n.Tag != "!!int") {
			s.add("invalid_type", path, n.Line, "expected a quantity such as 500m or 256Mi", "write the quantity as a string")
		}
	case typ.Kind() == reflect.String:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected a string, got %s", describe(n)), "quote the value")
		}
	case typ.Kind() == reflect.Int:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected an integer, got %s", describe(n)), "write the number without quotes")
		}
	case typ.Kind() == reflect.Map:
		if n.Kind != yaml.MappingNode {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected a mapping of names to strings, got %s", describe(n)), "use NAME: value lines")
			return
		}
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			childPath := join(path, key.Value)
			if seen[key.Value] {
				s.add("duplicate_key", childPath, key.Line, fmt.Sprintf("key %q appears more than once", key.Value), "keep one entry")
				continue
			}
			seen[key.Value] = true
			s.walk(value, typ.Elem(), childPath)
		}
	case typ.Kind() == reflect.Struct:
		if n.Kind != yaml.MappingNode {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected a mapping, got %s", describe(n)), "see docs/decisions/0001-service-manifest-v1.md for the layout")
			return
		}
		fields := map[string]reflect.StructField{}
		var names []string
		for i := range typ.NumField() {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			fields[name] = f
			names = append(names, name)
		}
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			childPath := join(path, key.Value)
			f, known := fields[key.Value]
			switch {
			case seen[key.Value]:
				s.add("duplicate_key", childPath, key.Line, fmt.Sprintf("field %q appears more than once", key.Value), "keep one entry")
			case !known:
				s.add("unknown_field", childPath, key.Line, fmt.Sprintf("field %q is not part of %s", key.Value, ContractVersion), "allowed fields here: "+strings.Join(names, ", "))
			default:
				s.walk(value, f.Type, childPath)
			}
			seen[key.Value] = true
		}
		for _, name := range names {
			if !seen[name] && !strings.HasSuffix(fields[name].Tag.Get("yaml"), ",omitempty") {
				s.add("missing_field", join(path, name), n.Line, fmt.Sprintf("required field %q is missing", name), "add "+name)
			}
		}
	}
}

var (
	serviceIDPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)
	repoPattern      = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]{1,5})?(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)
	digestPattern    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	httpPathPattern  = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]{0,255}$`)
	envNamePattern   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	secretRefPattern = regexp.MustCompile(`^secret://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)$`)
	credentialName   = regexp.MustCompile(`(?i)(PASSWORD|PASSWD|SECRET|TOKEN|API_?KEY|CREDENTIAL|PRIVATE_?KEY)`)
	urlCredentials   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/@\s:]*:[^/@\s]+@`)
	cpuMilli         = regexp.MustCompile(`^([0-9]{1,6})m$`)
	cpuCores         = regexp.MustCompile(`^([0-9]{1,3})(\.([0-9]{1,3}))?$`)
	memoryBytes      = regexp.MustCompile(`^([0-9]{1,12})(Ki|Mi|Gi)?$`)
)

// checkPolicy applies the local release's rules to a decoded manifest.
func checkPolicy(m *Manifest, lines map[string]int) Problems {
	var ps Problems
	add := func(code, path, msg, hint string) {
		ps = append(ps, Problem{Code: code, Path: path, Line: lines[path], Message: msg, Hint: hint})
	}
	if m.ContractVersion != ContractVersion {
		add("unsupported_contract_version", "contractVersion", fmt.Sprintf("contract version %q is not supported", m.ContractVersion), "use "+ContractVersion)
	}
	if !serviceIDPattern.MatchString(m.ServiceID) {
		add("invalid_service_id", "serviceId", fmt.Sprintf("service ID %q is not a lower-case DNS label of at most 40 characters", m.ServiceID), "use lower-case letters, digits and '-', starting with a letter")
	}
	if code, msg, hint := checkImage(m.Image); code != "" {
		add(code, "image", msg, hint)
	}
	if m.Port < 1024 || m.Port > 65535 {
		add("invalid_port", "port", fmt.Sprintf("port %d is outside 1024-65535", m.Port), "use an unprivileged port such as 8080")
	}
	if !httpPathPattern.MatchString(m.ReadinessPath) {
		add("invalid_readiness_path", "readinessPath", fmt.Sprintf("readiness path %q is not an absolute HTTP path", m.ReadinessPath), "start with '/', no query string, fragment or spaces")
	}
	if !httpPathPattern.MatchString(m.Telemetry.MetricsPath) {
		add("invalid_metrics_path", "telemetry.metricsPath", fmt.Sprintf("metrics path %q is not an absolute HTTP path", m.Telemetry.MetricsPath), "start with '/', no query string, fragment or spaces")
	}
	for _, r := range []struct {
		name  string
		parse func(Quantity) (int64, bool)
		hint  string
	}{
		{"cpu", parseCPU, "use millicores (500m) or cores (0.5)"},
		{"memory", parseMemory, "use bytes or Ki, Mi, Gi (256Mi)"},
	} {
		reqPath, limPath := "resources.requests."+r.name, "resources.limits."+r.name
		req, lim := m.Resources.Requests.get(r.name), m.Resources.Limits.get(r.name)
		reqV, reqOK := r.parse(req)
		limV, limOK := r.parse(lim)
		if !reqOK {
			add("invalid_quantity", reqPath, fmt.Sprintf("%q is not a positive %s quantity", req, r.name), r.hint)
		}
		if !limOK {
			add("invalid_quantity", limPath, fmt.Sprintf("%q is not a positive %s quantity", lim, r.name), r.hint)
		}
		if reqOK && limOK && reqV > limV {
			add("request_above_limit", reqPath, fmt.Sprintf("request %s is above limit %s", req, lim), "lower the request or raise the limit")
		}
	}
	for _, name := range sortedKeys(m.Env) {
		path, value := "env."+name, m.Env[name]
		_, inSecretRefs := m.SecretRefs[name]
		switch {
		case inSecretRefs:
			add("env_conflict", path, fmt.Sprintf("%s is set in both env and secretRefs", name), "keep it in one place")
		case !envNamePattern.MatchString(name):
			add("invalid_env_name", path, fmt.Sprintf("%q is not an upper-case environment variable name", name), "use A-Z, 0-9 and '_', not starting with a digit")
		case credentialName.MatchString(name):
			add("inline_secret", path, fmt.Sprintf("%s looks like a credential and must not hold a plaintext value", name), "move it to secretRefs as secret://<name>")
		case strings.HasPrefix(value, "secret://"):
			add("inline_secret", path, "a secret reference belongs in secretRefs, not env", "move it to secretRefs")
		case urlCredentials.MatchString(value) || strings.Contains(value, "-----BEGIN"):
			add("inline_secret", path, fmt.Sprintf("the value of %s contains credentials", name), "keep credentials in a secret and reference it from secretRefs")
		}
	}
	for _, name := range sortedKeys(m.SecretRefs) {
		path := "secretRefs." + name
		switch {
		case !envNamePattern.MatchString(name):
			add("invalid_env_name", path, fmt.Sprintf("%q is not an upper-case environment variable name", name), "use A-Z, 0-9 and '_', not starting with a digit")
		case !secretRefPattern.MatchString(m.SecretRefs[name]):
			add("invalid_secret_ref", path, fmt.Sprintf("%q is not a secret reference", m.SecretRefs[name]), "use secret://<name> with a lower-case name")
		}
	}
	return ps
}

// checkImage returns a problem code when image is not repository@sha256:<64 hex>.
func checkImage(image string) (code, msg, hint string) {
	repo, digest, hasDigest := strings.Cut(image, "@")
	lastSlash := strings.LastIndex(repo, "/")
	tagged := strings.Contains(repo[lastSlash+1:], ":")
	switch {
	case tagged:
		return "image_tag_not_allowed", fmt.Sprintf("image %q uses a tag", image), "reference the image by digest only: <repository>@sha256:<64 hex>"
	case !hasDigest:
		return "missing_image_digest", fmt.Sprintf("image %q has no digest", image), "append @sha256:<64 hex> (platform build writes it)"
	case !repoPattern.MatchString(repo):
		return "invalid_image", fmt.Sprintf("%q is not a repository reference", repo), "use host[:port]/path, lower case"
	case !digestPattern.MatchString(digest):
		return "invalid_image_digest", fmt.Sprintf("digest %q is not sha256 followed by 64 hex characters", digest), "copy the full digest from the build output"
	}
	return "", "", ""
}

func (r ResourceList) get(name string) Quantity {
	if name == "cpu" {
		return r.CPU
	}
	return r.Memory
}

func parseCPU(q Quantity) (int64, bool) {
	if m := cpuMilli.FindStringSubmatch(string(q)); m != nil {
		v, _ := strconv.ParseInt(m[1], 10, 64)
		return v, v > 0
	}
	if m := cpuCores.FindStringSubmatch(string(q)); m != nil {
		whole, _ := strconv.ParseInt(m[1], 10, 64)
		frac, _ := strconv.ParseInt((m[3] + "000")[:3], 10, 64)
		v := whole*1000 + frac
		return v, v > 0
	}
	return 0, false
}

var memoryShift = map[string]uint{"": 0, "Ki": 10, "Mi": 20, "Gi": 30}

func parseMemory(q Quantity) (int64, bool) {
	m := memoryBytes.FindStringSubmatch(string(q))
	if m == nil {
		return 0, false
	}
	v, _ := strconv.ParseInt(m[1], 10, 64)
	v <<= memoryShift[m[2]]
	return v, v > 0
}

// checkReferences asks the resolver about the image and each secret. After
// one unreachable answer from the node, the remaining secrets are not tried.
func checkReferences(ctx context.Context, m *Manifest, lines map[string]int, r Resolver) Problems {
	var ps Problems
	if err := r.ImageExists(ctx, m.Image); err != nil {
		if errors.Is(err, ErrNotFound) {
			ps = append(ps, Problem{Code: "image_not_found", Path: "image", Line: lines["image"], Message: "the registry has no manifest for this digest", Hint: "build and push the image (platform build) or fix the digest"})
		} else {
			ps = append(ps, Problem{Code: "registry_unreachable", Path: "image", Line: lines["image"], Message: "could not check the image: " + err.Error(), Hint: "start the stack (make up) and retry; validation never passes without the check"})
		}
	}
	for _, name := range sortedKeys(m.SecretRefs) {
		path := "secretRefs." + name
		secret := strings.TrimPrefix(m.SecretRefs[name], "secret://")
		err := r.SecretExists(ctx, secret)
		if err == nil {
			continue
		}
		if errors.Is(err, ErrNotFound) {
			ps = append(ps, Problem{Code: "secret_not_found", Path: path, Line: lines[path], Message: fmt.Sprintf("the node has no secret %q", secret), Hint: "use a secret the platform generated, or fix the name"})
			continue
		}
		ps = append(ps, Problem{Code: "node_unreachable", Path: path, Line: lines[path], Message: "could not check the secret: " + err.Error(), Hint: "start the local node and retry; validation never passes without the check"})
		break
	}
	return sorted(ps)
}

func sorted(ps Problems) Problems {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Line != ps[j].Line {
			return ps[i].Line < ps[j].Line
		}
		return ps[i].Path < ps[j].Path
	})
	return ps
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func orRoot(path string) string {
	if path == "" {
		return "(document)"
	}
	return path
}

// describe names a node's YAML type. It never includes the value, which
// may be a credential written in the wrong place.
func describe(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	}
	return "a YAML " + strings.TrimPrefix(n.Tag, "!!")
}
