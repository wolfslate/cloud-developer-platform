package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	createdMarker  = ".platform-created"
	modulePath     = "ch.local/cloud-developer-platform"
	templateDir    = "templates/go-records"
	placeholderImg = "registry:5000/ch/records@sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

var serviceIDPattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)

// create copies the record service template to services/<id>/ inside the
// module, rewrites its import paths, and writes its manifest with the
// placeholder digest that build replaces (ID25). It never overwrites.
func (a app) create(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || !serviceIDPattern.MatchString(args[0]) {
		fmt.Fprintln(stderr, "usage: platform create <service>  (a lower-case DNS label)")
		return exitInvalidInput
	}
	id := args[0]
	src := filepath.Join(a.root, templateDir)
	dst := filepath.Join(a.root, "services", id)
	if _, err := os.Lstat(dst); err == nil {
		fmt.Fprintf(stderr, "platform create: %s already exists; not overwriting it\n", dst)
		return exitInvalidInput
	}
	if err := os.MkdirAll(filepath.Join(a.root, "services"), 0o755); err != nil {
		fmt.Fprintf(stderr, "platform create: %s\n", errText(err))
		return exitFailed
	}
	if err := os.Mkdir(dst, 0o755); err != nil {
		fmt.Fprintf(stderr, "platform create: %s\n", errText(err))
		return exitFailed
	}
	oldImport := modulePath + "/" + templateDir
	newImport := modulePath + "/services/" + id
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if rel == "." {
				return nil
			}
			return os.Mkdir(target, 0o755)
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text := string(b)
		if strings.HasSuffix(p, ".go") {
			text = strings.ReplaceAll(text, oldImport, newImport)
		}
		if rel == "service.yaml" {
			text = strings.Replace(text, "serviceId: records\n", "serviceId: "+id+"\n", 1)
			text = strings.Replace(text, "secret://records-db-app", "secret://"+id+"-db-app", 1)
			text = strings.Replace(text, placeholderImg, strings.Replace(placeholderImg, "/ch/records@", "/ch/"+id+"@", 1), 1)
		}
		return writeNewFile(target, text)
	})
	if err == nil {
		// Proof of ownership for anything that later removes the copy: the
		// service and the run that made it (PLATFORM_RUN_ID; "-" outside
		// a run), so a run never removes another run's copy (ID86).
		run := os.Getenv("PLATFORM_RUN_ID")
		if run == "" {
			run = "-"
		}
		err = writeNewFile(filepath.Join(dst, createdMarker), id+" run="+run+"\n")
	}
	if err != nil {
		fmt.Fprintf(stderr, "platform create: %s (partial copy left at %s)\n", errText(err), dst)
		return exitFailed
	}
	fmt.Fprintf(stdout, "created %s from %s; next: platform build %s\n", dst, templateDir, id)
	return 0
}

// writeNewFile creates path, failing if anything is already there.
func writeNewFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
