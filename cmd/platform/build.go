package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
)

var imageLine = regexp.MustCompile(`(?m)^image: .*$`)

// build compiles services/<id> with ko, pushes it to the local registry by
// digest and writes that digest into the service's manifest (the only step
// that edits a manifest). The image is reproducible: the timestamps are the
// commit time (ID9), and a build from a modified tree is tagged -dirty
// (ID17). --variant drillbad builds the incident drill's bad revision into
// its own repository and writes service.drillbad.yaml instead.
func (a app) build(args []string, stdout, stderr io.Writer) int {
	fs := flags("build", stderr)
	variant := fs.String("variant", "", "drillbad for the incident drill's bad revision")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 1 || !serviceIDPattern.MatchString(pos[0]) || (*variant != "" && *variant != "drillbad") {
		fmt.Fprintln(stderr, "usage: platform build <service> [--variant drillbad]")
		return exitInvalidInput
	}
	id := pos[0]
	dir := filepath.Join(a.root, "services", id)
	manifestPath := filepath.Join(dir, "service.yaml")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "platform build: %s (run platform create %s first)\n", errText(err), id)
		return exitInvalidInput
	}
	repo := "registry:5000/ch/" + id
	env := os.Environ()
	if *variant == "drillbad" {
		repo += "-drillbad"
		env = append(env, "GOFLAGS=-tags=drillbad")
	}
	epoch, err := gitOut(a.root, "log", "-1", "--format=%ct")
	if err != nil {
		fmt.Fprintf(stderr, "platform build: %s\n", errText(err))
		return exitFailed
	}
	tag, err := gitOut(a.root, "rev-parse", "--short", "HEAD")
	if err != nil {
		fmt.Fprintf(stderr, "platform build: %s\n", errText(err))
		return exitFailed
	}
	if status, _ := gitOut(a.root, "status", "--porcelain"); status != "" {
		tag += "-dirty"
	}
	refs, err := os.CreateTemp("", "image-refs-*")
	if err != nil {
		fmt.Fprintf(stderr, "platform build: %s\n", errText(err))
		return exitFailed
	}
	refs.Close()
	defer func() { _ = os.Remove(refs.Name()) }()
	cmd := exec.Command("ko", "build", "--insecure-registry", "--bare", "--sbom=none", "--tags="+tag,
		"--image-refs="+refs.Name(), "./"+filepath.ToSlash(filepath.Join("services", id, "cmd", "records")))
	cmd.Dir = a.root
	cmd.Env = append(env, "KO_DOCKER_REPO="+repo, "SOURCE_DATE_EPOCH="+epoch, "KO_DATA_DATE_EPOCH="+epoch)
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "platform build: ko: %s\n", errText(err))
		return exitFailed
	}
	b, err := os.ReadFile(refs.Name())
	if err != nil {
		fmt.Fprintf(stderr, "platform build: %s\n", errText(err))
		return exitFailed
	}
	ref, err := name.NewDigest(strings.TrimSpace(string(b)), name.Insecure)
	if err != nil {
		fmt.Fprintf(stderr, "platform build: ko printed %q: %s\n", b, errText(err))
		return exitFailed
	}
	image := repo + "@" + ref.DigestStr()
	if !imageLine.Match(manifest) {
		fmt.Fprintf(stderr, "platform build: %s has no image line\n", manifestPath)
		return exitInvalidInput
	}
	updated := imageLine.ReplaceAll(manifest, []byte("image: "+image))
	out := manifestPath
	if *variant == "drillbad" {
		out = filepath.Join(dir, "service.drillbad.yaml")
	}
	if err := writeFileAtomic(out, updated); err != nil {
		fmt.Fprintf(stderr, "platform build: %s\n", errText(err))
		return exitFailed
	}
	fmt.Fprintf(stdout, "built %s (tag %s); wrote %s\n", image, tag, out)
	// Record the image with the node: a destroy deletes only images that
	// platform build recorded for the service (ownership by record). The
	// node saves the record before it answers.
	var op operation
	if err := a.node.do(http.MethodPost, "/v1/services/"+id+"/images",
		map[string]string{"digest": ref.DigestStr(), "repository": repo, "variant": *variant}, &op); err != nil {
		fmt.Fprintf(stderr, "platform build: recording the image with the node: %s (a destroy will leave it in place)\n", errText(err))
		return exitFor(err)
	}
	if op.State != "succeeded" {
		return finish(op, nil, stdout, stderr)
	}
	fmt.Fprintf(stdout, "recorded %s with the node (operation %s)\n", image, esc(op.ID))
	return 0
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// writeFileAtomic replaces a file the CLI wrote (a service's manifest).
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
