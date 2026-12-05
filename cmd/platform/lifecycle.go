package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"ch.local/cloud-developer-platform/internal/contracts"
)

func flags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parseArgs accepts flags before or after the positional arguments.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return pos, nil
}

// deploy validates, renders and checks the Helm chart, then asks the node.
// Any failure before the node call exits 2 and sends nothing (U7).
func (a app) deploy(args []string, stdout, stderr io.Writer) int {
	fs := flags("deploy", stderr)
	timeout := fs.Duration("timeout", 180*time.Second, "how long to wait for the operation")
	readiness := fs.Duration("readiness-timeout", 0, "readiness timeout for this release (default: the node's)")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 1 {
		fmt.Fprintln(stderr, "usage: platform deploy <manifest.yaml> [--timeout 180s] [--readiness-timeout 60s]")
		return exitInvalidInput
	}
	data, err := readManifest(pos[0])
	if err != nil {
		fmt.Fprintf(stderr, "platform deploy: %s\n", errText(err))
		return exitInvalidInput
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, problems := contracts.Validate(ctx, data, a.resolver)
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(stderr, "%s: %s\n", pos[0], p)
		}
		if problems.Unreachable() {
			return exitUnreachable
		}
		return exitInvalidInput
	}
	rendered, err := contracts.RenderHelm(ctx, a.chartDir, a.schemaDir, contracts.HelmValues(m))
	if err != nil {
		fmt.Fprintf(stderr, "platform deploy: %s\n", errText(err))
		return exitInvalidInput
	}
	fmt.Fprintf(stdout, "helm: rendered and schema-validated against Kubernetes %s (%s); not installed (B1)\n", contracts.KubernetesVersion, rendered.Hash)
	var op operation
	err = a.node.do(http.MethodPost, "/v1/services/"+m.ServiceID+"/deploy", map[string]any{
		"manifest": string(data), "renderedHash": rendered.Hash, "readinessTimeoutSeconds": int(readiness.Seconds()),
	}, &op)
	if err == nil {
		op, err = a.node.await(op, *timeout, stderr)
	}
	return finish(op, err, stdout, stderr)
}

func (a app) simpleOp(kind string, args []string, stdout, stderr io.Writer) int {
	fs := flags(kind, stderr)
	timeout := fs.Duration("timeout", 180*time.Second, "how long to wait for the operation")
	all := fs.Bool("all", false, "destroy every service the node holds state for")
	pos, err := parseArgs(fs, args)
	allServices := *all && kind == "destroy" && len(pos) == 0
	if err != nil || (len(pos) != 1 && !allServices) {
		fmt.Fprintf(stderr, "usage: platform %s <service> [--timeout 180s] (destroy also takes --all)\n", kind)
		return exitInvalidInput
	}
	services := pos
	if *all {
		var inv struct {
			Services []struct {
				ID string `json:"id"`
			} `json:"services"`
		}
		if err := a.node.do(http.MethodGet, "/v1/inventory", nil, &inv); err != nil {
			fmt.Fprintf(stderr, "platform destroy --all: %s\n", errText(err))
			return exitFor(err)
		}
		for _, s := range inv.Services {
			services = append(services, s.ID)
		}
		if len(services) == 0 {
			fmt.Fprintln(stdout, "destroy --all: the node holds no services")
		}
	}
	code := 0
	for _, service := range services {
		var op operation
		err = a.node.do(http.MethodPost, "/v1/services/"+service+"/"+kind, nil, &op)
		if err == nil {
			op, err = a.node.await(op, *timeout, stderr)
		}
		if c := finish(op, err, stdout, stderr); c != 0 && code == 0 {
			code = c
		}
	}
	return code
}

func (a app) secret(args []string, stdout, stderr io.Writer) int {
	fs := flags("secret", stderr)
	timeout := fs.Duration("timeout", 180*time.Second, "how long to wait for the operation")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 3 || pos[0] != "rotate" {
		fmt.Fprintln(stderr, "usage: platform secret rotate <service> <secret> [--timeout 180s]")
		return exitInvalidInput
	}
	var op operation
	err = a.node.do(http.MethodPost, "/v1/services/"+pos[1]+"/rotate/"+pos[2], nil, &op)
	if err == nil {
		op, err = a.node.await(op, *timeout, stderr)
	}
	return finish(op, err, stdout, stderr)
}

type releaseView struct {
	ReleaseID      string            `json:"releaseId"`
	Kind           string            `json:"kind"`
	Source         string            `json:"source"`
	Phase          string            `json:"phase"`
	FailureReason  string            `json:"failureReason"`
	ImageDigest    string            `json:"imageDigest"`
	ManifestHash   string            `json:"manifestHash"`
	RenderedHash   string            `json:"renderedHash"`
	ConfigRevision string            `json:"configRevision"`
	Slot           string            `json:"slot"`
	RunID          string            `json:"runId"`
	ExitCode       *int              `json:"exitCode"`
	Timestamps     map[string]string `json:"timestamps"`
	Manifest       struct {
		Resources contracts.Resources `json:"resources"`
	} `json:"manifest"`
}

type statusView struct {
	Service struct {
		ID       string         `json:"id"`
		Serving  string         `json:"serving"`
		Releases []releaseView  `json:"releases"`
		Op       *operation     `json:"op"`
		Destroy  map[string]any `json:"destroy"`
	} `json:"service"`
	ProxyTarget string            `json:"proxyTarget"`
	Notes       map[string]string `json:"notes"`
}

// status prints desired versus observed state; it never waits for a
// running operation.
func (a app) status(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: platform status <service>")
		return exitInvalidInput
	}
	var st statusView
	if err := a.node.do(http.MethodGet, "/v1/services/"+args[0], nil, &st); err != nil {
		fmt.Fprintf(stderr, "platform status: %s\n", errText(err))
		return exitFor(err)
	}
	// Every line quotes node text, so each is escaped as a whole.
	var out strings.Builder
	defer func() {
		for _, line := range strings.SplitAfter(out.String(), "\n") {
			if line != "" {
				fmt.Fprintln(stdout, esc(strings.TrimSuffix(line, "\n")))
			}
		}
	}()
	printStatus(&out, st)
	return 0
}

func printStatus(stdout io.Writer, st statusView) {
	s := st.Service
	fmt.Fprintf(stdout, "service %s\n", s.ID)
	if s.Op != nil {
		fmt.Fprintf(stdout, "operation %s %s %s", s.Op.ID, s.Op.Kind, s.Op.State)
		if s.Op.ErrorCode != "" {
			fmt.Fprintf(stdout, " (%s)", s.Op.ErrorCode)
		}
		fmt.Fprintf(stdout, " release %s\n", orNone(s.Op.ReleaseID))
	}
	if s.Destroy != nil {
		fmt.Fprintln(stdout, "destroy: in progress (rerun platform destroy to continue)")
	}
	var serving *releaseView
	for i := range s.Releases {
		if s.Releases[i].ReleaseID == s.Serving {
			serving = &s.Releases[i]
		}
	}
	if serving == nil {
		fmt.Fprintln(stdout, "serving: none")
	} else {
		r := serving
		fmt.Fprintf(stdout, "serving: %s phase %s slot %s proxy %s\n", r.ReleaseID, r.Phase, r.Slot, orNone(st.ProxyTarget))
		fmt.Fprintf(stdout, "  digest %s\n  manifest %s\n  helm %s\n  config %s\n", r.ImageDigest, r.ManifestHash, r.RenderedHash, r.ConfigRevision)
		res := r.Manifest.Resources
		fmt.Fprintf(stdout, "  resources requests cpu %s memory %s, limits cpu %s memory %s: %s\n",
			res.Requests.CPU, res.Requests.Memory, res.Limits.CPU, res.Limits.Memory, st.Notes["resources"])
		fmt.Fprintf(stdout, "  credentials: %s\n", st.Notes["credentials"])
	}
	fmt.Fprintln(stdout, "releases:")
	for _, r := range s.Releases {
		line := fmt.Sprintf("  %s %s %s", r.ReleaseID, r.Kind, r.Phase)
		if r.FailureReason != "" {
			line += "(" + r.FailureReason + ")"
		}
		if r.ExitCode != nil {
			line += fmt.Sprintf(" exit %d", *r.ExitCode)
		}
		if r.Source != "" {
			line += " from " + r.Source
		}
		if r.RunID != "" {
			line += " run " + r.RunID
		}
		fmt.Fprintf(stdout, "%s digest %s\n", line, shortDigest(r.ImageDigest))
	}
}

func shortDigest(d string) string {
	if len(d) > 19 {
		return d[:19]
	}
	return d
}

func (a app) lease(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "usage: platform lease acquire|heartbeat|release <run-id> [owner]")
		return exitInvalidInput
	}
	body := map[string]string{"runId": args[1]}
	if len(args) > 2 {
		body["owner"] = strings.Join(args[2:], " ")
	}
	method, path := http.MethodPost, "/v1/lease"
	switch args[0] {
	case "acquire":
	case "heartbeat":
		path += "/heartbeat"
	case "release":
		method = http.MethodDelete
	default:
		fmt.Fprintln(stderr, "usage: platform lease acquire|heartbeat|release <run-id> [owner]")
		return exitInvalidInput
	}
	if err := a.node.do(method, path, body, nil); err != nil {
		fmt.Fprintf(stderr, "platform lease %s: %s\n", args[0], errText(err))
		return exitFor(err)
	}
	fmt.Fprintf(stdout, "lease %s: run %s\n", args[0], args[1])
	return 0
}

// printJSON prints v as indented JSON with every non-ASCII control, format
// or separator character as a \u escape (encoding/json leaves bidi
// overrides raw); such characters occur only inside strings.
func printJSON(w io.Writer, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	var out strings.Builder
	for _, r := range buf.String() {
		if r > 0x7f && unicode.In(r, unicode.C, unicode.Z) {
			if r > 0xffff {
				r1, r2 := utf16.EncodeRune(r)
				fmt.Fprintf(&out, `\u%04x\u%04x`, r1, r2)
			} else {
				fmt.Fprintf(&out, `\u%04x`, r)
			}
			continue
		}
		out.WriteRune(r)
	}
	_, _ = io.WriteString(w, out.String())
}
