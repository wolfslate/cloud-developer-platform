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
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// ContractVersion is the only manifest version this platform accepts.
const ContractVersion = "platform.ch/v1"

// MaxManifestBytes caps the size of a manifest before it is parsed.
const MaxManifestBytes = 64 << 10

// Registry is the only registry a release image may come from: the local
// registry platform build pushes to.
const Registry = "registry:5000"

// reservedEnv are set by the platform itself on every release. The node
// (and the chart) set the database endpoint from the service's database
// target, so a manifest can never point a release at another server (ID87).
var reservedEnv = map[string]bool{"LISTEN_ADDR": true, "ADMIN_ADDR": true, "DATABASE_USER": true, "DATABASE_HOST": true,
	"DATABASE_PORT": true, "DATABASE_NAME": true, "GOMEMLIMIT": true, "GOMAXPROCS": true}

// ValidServiceID reports whether id is a service ID: a lower-case DNS label
// of at most 40 characters.
func ValidServiceID(id string) bool { return serviceIDPattern.MatchString(id) }

// ReservedServiceID reports IDs no service may take: "base" names the shared
// base image's repository, and <id>-drillbad names another service's drill
// repository.
func ReservedServiceID(id string) bool { return id == "base" || strings.HasSuffix(id, "-drillbad") }

// SecretAllowed reports whether a service may reference a secret: its own
// database pair (<id>-db-app) and its own secrets (<id>-...), but never its
// owner credential or one member of the pair, which only the node hands out,
// and never a database credential of another service whose ID starts with
// this one (records-restore-db-app is not a secret of records). The node
// also gives each name to the longest of its service IDs that matches
// (OwnerOf).
func SecretAllowed(serviceID, name string) bool {
	if name == serviceID+"-db-app" {
		return true
	}
	rest, ok := strings.CutPrefix(name, serviceID+"-")
	if !ok || rest == "" {
		return false
	}
	return !strings.HasSuffix(rest, "db-app") && !strings.Contains(rest, "-db-") && !strings.HasPrefix(rest, "db-")
}

// OwnerOf returns the service among services that a secret name belongs
// to: the longest ID for which SecretAllowed holds, or "" for none.
func OwnerOf(services []string, name string) string {
	owner := ""
	for _, s := range services {
		if len(s) > len(owner) && SecretAllowed(s, name) {
			owner = s
		}
	}
	return owner
}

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

// String renders the problem on one line. Path, Message and Hint are
// escaped, because a path is built from manifest keys and a hostile key could
// otherwise move the cursor or forge an output line.
func (p Problem) String() string {
	var b strings.Builder
	if p.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", p.Line)
	}
	b.WriteString(p.Code)
	if p.Path != "" {
		fmt.Fprintf(&b, " at %s", escapeText(p.Path))
	}
	fmt.Fprintf(&b, ": %s; hint: %s", escapeText(p.Message), escapeText(p.Hint))
	return b.String()
}

// EscapeText is escapeText for other packages that print untrusted text
// (node answers, registry errors).
func EscapeText(s string) string { return escapeText(s) }

// escapeText replaces every other (C*: controls, format characters such as
// bidi overrides, surrogates, private use) and separator (Z*, including
// U+2028 and U+2029, except the plain space) character and every invalid
// UTF-8 byte with a \u{XXXX} escape, and the backslash with \\.
func escapeText(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(s[i:], "\uFFFD"):
			b.WriteString(`\u{FFFD}`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == ' ':
			b.WriteRune(r)
		case unicode.In(r, unicode.C, unicode.Z):
			fmt.Fprintf(&b, `\u{%04X}`, r)
		default:
			b.WriteRune(r)
		}
	}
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

// Check parses a manifest and applies every check that needs no outside
// call (schema and policy). The local node uses it to re-validate a deploy:
// whether the image and secrets exist is part of the deploy itself there,
// where a missing one becomes a recorded failed release.
func Check(data []byte) (*Manifest, Problems) {
	m, _, problems := parse(data)
	return m, problems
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
		msg := "the manifest is not valid YAML"
		if errors.Is(err, io.EOF) {
			msg = "the manifest is empty"
		} else if m := yamlErrorLine.FindStringSubmatch(err.Error()); m != nil {
			msg += " (the parser stopped at line " + m[1] + ")"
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
		// The decoder's own text can quote a value, so it is not shown.
		return nil, nil, Problems{{Code: "invalid_type", Path: "(document)", Line: root.Line, Message: "a value does not match its declared type", Hint: "check the value types against the contract"}}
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
	case n.Style&yaml.TaggedStyle != 0 || !allowedTags[n.Tag]:
		return Problem{Code: "unsupported_yaml", Path: orRoot(path), Line: n.Line, Message: "explicit or custom YAML tags are not part of the manifest contract", Hint: "remove the tag; values are plain strings, integers and mappings"}, true
	}
	for i := 0; i < len(n.Content); i++ {
		child, childPath := n.Content[i], path
		if n.Kind == yaml.MappingNode {
			if i%2 == 0 {
				// Keys must be plain strings: an alias, a merge key or a
				// tagged key (!!binary) could resolve to a name that is not
				// the text a reader sees.
				switch {
				case child.Kind == yaml.AliasNode:
					return Problem{Code: "unsupported_yaml", Path: orRoot(path), Line: child.Line, Message: "a key is a YAML alias", Hint: "write every key out in full"}, true
				case child.Tag == "!!merge":
					return Problem{Code: "unsupported_yaml", Path: join(path, "<<"), Line: child.Line, Message: "YAML merge keys are not part of the manifest contract", Hint: "write the fields out in full"}, true
				case child.Kind != yaml.ScalarNode || child.Tag != "!!str" || child.Style&yaml.TaggedStyle != 0:
					return Problem{Code: "unsupported_yaml", Path: orRoot(path), Line: child.Line, Message: "a key is not a plain string", Hint: "write every key as plain text"}, true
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

// allowedTags are the YAML core tags a manifest may resolve to; anything
// else (!!binary, !!set, verbatim or %TAG tags) is refused.
var allowedTags = map[string]bool{
	"!!str": true, "!!int": true, "!!bool": true, "!!null": true, "!!float": true,
	"!!timestamp": true, "!!map": true, "!!seq": true, "!!merge": true,
}

var (
	yamlErrorLine = regexp.MustCompile(`^yaml: line ([0-9]+):`)
	plainInteger  = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})$`)
)

// isPlainInteger reports a scalar written as plain decimal digits: no
// quotes, no tag, and none of YAML 1.1's octal, hex or underscore forms.
func isPlainInteger(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!int" && n.Style == 0 && plainInteger.MatchString(n.Value)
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
		if n.Kind != yaml.ScalarNode || (n.Tag != "!!str" && !isPlainInteger(n)) {
			s.add("invalid_type", path, n.Line, "expected a quantity such as 500m or 256Mi", "write the quantity as a string")
		}
	case typ.Kind() == reflect.String:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected a string, got %s", describe(n)), "quote the value")
		}
	case typ.Kind() == reflect.Int:
		if !isPlainInteger(n) {
			s.add("invalid_type", path, n.Line, fmt.Sprintf("expected a plain decimal integer, got %s", describe(n)), "write the number in decimal digits, without quotes, sign or leading zero")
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
				s.add("duplicate_key", childPath, key.Line, "the key appears more than once", "keep one entry")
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
				s.add("duplicate_key", childPath, key.Line, "the field appears more than once", "keep one entry")
			case !known:
				s.add("unknown_field", childPath, key.Line, "the field is not part of "+ContractVersion, "allowed fields here: "+strings.Join(names, ", "))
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
		add("unsupported_contract_version", "contractVersion", "the contract version is not supported", "use "+ContractVersion)
	}
	serviceOK := serviceIDPattern.MatchString(m.ServiceID)
	if !serviceOK {
		add("invalid_service_id", "serviceId", "the service ID is not a lower-case DNS label of at most 40 characters", "use lower-case letters, digits and '-', starting with a letter")
	} else if ReservedServiceID(m.ServiceID) {
		serviceOK = false
		add("reserved_service_id", "serviceId", "the service ID is reserved (base, or ends in -drillbad)", "choose another service ID")
	}
	if code, msg, hint := checkImage(m.Image); code != "" {
		add(code, "image", msg, hint)
	}
	if m.Port < 1024 || m.Port > 65535 {
		add("invalid_port", "port", "the port is outside 1024-65535", "use an unprivileged port such as 8080")
	}
	if !httpPathPattern.MatchString(m.ReadinessPath) {
		add("invalid_readiness_path", "readinessPath", "the readiness path is not an absolute HTTP path", "start with '/', no query string, fragment or spaces")
	}
	if !httpPathPattern.MatchString(m.Telemetry.MetricsPath) {
		add("invalid_metrics_path", "telemetry.metricsPath", "the metrics path is not an absolute HTTP path", "start with '/', no query string, fragment or spaces")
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
			add("invalid_quantity", reqPath, fmt.Sprintf("not a positive %s quantity within range", r.name), r.hint)
		}
		if !limOK {
			add("invalid_quantity", limPath, fmt.Sprintf("not a positive %s quantity within range", r.name), r.hint)
		}
		if reqOK && limOK && reqV > limV {
			add("request_above_limit", reqPath, "the request is above the limit", "lower the request or raise the limit")
		}
	}
	for _, name := range sortedKeys(m.Env) {
		path, value := "env."+name, m.Env[name]
		_, inSecretRefs := m.SecretRefs[name]
		switch {
		case inSecretRefs:
			add("env_conflict", path, "the name is set in both env and secretRefs", "keep it in one place")
		case !envNamePattern.MatchString(name):
			add("invalid_env_name", path, "not an upper-case environment variable name", "use A-Z, 0-9 and '_', not starting with a digit")
		case reservedEnv[name]:
			add("reserved_env_name", path, "the platform sets this variable itself", "remove it; the node and the chart set it")
		case credentialName.MatchString(name):
			add("inline_secret", path, "the name looks like a credential, so env must not hold its value", "move it to secretRefs as secret://<name>")
		case strings.HasPrefix(value, "secret://"):
			add("inline_secret", path, "a secret reference belongs in secretRefs, not env", "move it to secretRefs")
		case urlCredentials.MatchString(value) || strings.Contains(value, "-----BEGIN"):
			add("inline_secret", path, "the value contains credentials", "keep credentials in a secret and reference it from secretRefs")
		}
	}
	for _, name := range sortedKeys(m.SecretRefs) {
		path := "secretRefs." + name
		switch {
		case !envNamePattern.MatchString(name):
			add("invalid_env_name", path, "not an upper-case environment variable name", "use A-Z, 0-9 and '_', not starting with a digit")
		case reservedEnv[name]:
			add("reserved_env_name", path, "the platform sets this variable itself", "use another name")
		case !secretRefPattern.MatchString(m.SecretRefs[name]):
			add("invalid_secret_ref", path, "the value is not a secret:// reference", "use secret://<name> with a lower-case name")
		case serviceOK && !SecretAllowed(m.ServiceID, strings.TrimPrefix(m.SecretRefs[name], "secret://")):
			add("secret_not_allowed", path, "a service may reference only its own database pair (<service>-db-app) and its own secrets (<service>-...), never the owner credential or one member of the pair", "use secret://"+m.ServiceID+"-db-app")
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
	case strings.Count(image, "@") > 1:
		return "invalid_image", "the image reference has more than one '@' (credentials are not allowed)", "use <repository>@sha256:<64 hex>"
	case tagged:
		return "image_tag_not_allowed", "the image reference uses a tag", "reference the image by digest only: <repository>@sha256:<64 hex>"
	case !hasDigest:
		return "missing_image_digest", "the image reference has no digest", "append @sha256:<64 hex> (platform build writes it)"
	case !repoPattern.MatchString(repo):
		return "invalid_image", "the repository part is not host[:port]/path in lower case (credentials are not allowed)", "use host[:port]/path, lower case"
	case repo[:strings.Index(repo, "/")] != Registry:
		return "image_registry_not_allowed", "the image is not in the platform's registry", "push it with platform build; images come from " + Registry
	case !digestPattern.MatchString(digest):
		return "invalid_image_digest", "the digest is not sha256 followed by 64 lower-case hex characters", "copy the full digest from the build output"
	}
	return "", "", ""
}

func (r ResourceList) get(name string) Quantity {
	if name == "cpu" {
		return r.CPU
	}
	return r.Memory
}

// MilliCPU returns a CPU quantity in millicores.
func (q Quantity) MilliCPU() (int64, bool) { return parseCPU(q) }

// Bytes returns a memory quantity in bytes.
func (q Quantity) Bytes() (int64, bool) { return parseMemory(q) }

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
	shift := memoryShift[m[2]]
	if v > math.MaxInt64>>shift {
		return 0, false
	}
	v <<= shift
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
			ps = append(ps, Problem{Code: "registry_unreachable", Path: "image", Line: lines["image"], Message: "could not reach the registry to check the image", Hint: "start the stack (make up) and retry; validation never passes without the check"})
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
			ps = append(ps, Problem{Code: "secret_not_found", Path: path, Line: lines[path], Message: "the node has no secret with the referenced name", Hint: "use a secret the platform generated, or fix the name"})
			continue
		}
		ps = append(ps, Problem{Code: "node_unreachable", Path: path, Line: lines[path], Message: "could not reach the node to check the secret", Hint: "start the local node and retry; validation never passes without the check"})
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
