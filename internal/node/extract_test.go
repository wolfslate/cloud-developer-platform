package node

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name     string
	typ      byte
	mode     int64
	body     string
	linkname string
}

func tarOf(t *testing.T, entries ...entry) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Size: int64(len(e.body)), Linkname: e.linkname}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

var limits = ExtractLimits{MaxBytes: 1 << 20, MaxFiles: 100}

func TestExtractWritesFilesWithSafeModes(t *testing.T) {
	dest := t.TempDir()
	stats, err := Extract(tarOf(t,
		entry{name: "/ko-app/", typ: tar.TypeDir, mode: 0o755},
		entry{name: "/ko-app/records", typ: tar.TypeReg, mode: 0o4755, body: "binary"}, // setuid in the image
		entry{name: "./etc/passwd", typ: tar.TypeReg, mode: 0o644, body: "nonroot:x:65532"},
		entry{name: "etc/fifo", typ: tar.TypeFifo, mode: 0o644},
		entry{name: "dev/null", typ: tar.TypeChar, mode: 0o666},
		entry{name: "usr/lib/link", typ: tar.TypeSymlink, linkname: "/etc/passwd"},
		entry{name: "usr/lib/hard", typ: tar.TypeLink, linkname: "etc/passwd"},
	), dest, limits)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dest, "ko-app", "records"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetuid != 0 || info.Mode().Perm() != 0o755 {
		t.Fatalf("binary mode %v, want 0755 without setuid", info.Mode())
	}
	for _, skipped := range []string{"etc/fifo", "dev/null", "usr/lib/link", "usr/lib/hard"} {
		if _, err := os.Lstat(filepath.Join(dest, skipped)); err == nil {
			t.Errorf("%s was materialized", skipped)
		}
	}
	if stats.Files != 2 || stats.Skipped != 4 || stats.Bytes != int64(len("binary")+len("nonroot:x:65532")) {
		t.Fatalf("stats %+v", stats)
	}
}

func TestExtractRefusesEscapes(t *testing.T) {
	outside := t.TempDir()
	dest := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(dest, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../escape", "a/../../escape", "/../escape"} {
		_, err := Extract(tarOf(t, entry{name: name, typ: tar.TypeReg, mode: 0o644, body: "x"}), dest, limits)
		if !errors.Is(err, ErrUnsafeEntry) {
			t.Errorf("%q: got %v, want ErrUnsafeEntry", name, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(dest)); len(entries) != 1 {
		t.Fatalf("something was written next to the root: %v", entries)
	}
	// A directory symlink planted earlier cannot be used to write outside.
	if err := os.Symlink(outside, filepath.Join(dest, "via")); err != nil {
		t.Fatal(err)
	}
	_, err := Extract(tarOf(t, entry{name: "via/file", typ: tar.TypeReg, mode: 0o644, body: "x"}), dest, limits)
	if err == nil {
		t.Fatal("wrote through a symlink")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the root: %v", entries)
	}
}

func TestExtractStopsAtTheCaps(t *testing.T) {
	_, err := Extract(tarOf(t, entry{name: "big", typ: tar.TypeReg, mode: 0o644, body: strings.Repeat("x", 2048)}), t.TempDir(), ExtractLimits{MaxBytes: 1024, MaxFiles: 10})
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "1024") {
		t.Fatalf("byte cap: %v", err)
	}
	_, err = Extract(tarOf(t,
		entry{name: "a", typ: tar.TypeReg, mode: 0o644, body: "1"},
		entry{name: "b", typ: tar.TypeReg, mode: 0o644, body: "2"},
	), t.TempDir(), ExtractLimits{MaxBytes: 1024, MaxFiles: 1})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file cap: %v", err)
	}
}

// Directories count toward the entry cap, and paths are bounded in length
// and depth.
func TestExtractCountsDirectoriesAndBoundsPaths(t *testing.T) {
	var dirs []entry
	for i := 0; i < 5; i++ {
		dirs = append(dirs, entry{name: fmt.Sprintf("d%d/", i), typ: tar.TypeDir, mode: 0o755})
	}
	if _, err := Extract(tarOf(t, dirs...), t.TempDir(), ExtractLimits{MaxBytes: 1024, MaxFiles: 3}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("directory cap: %v", err)
	}
	deep := strings.Repeat("d/", maxPathDepth) + "f"
	if _, err := Extract(tarOf(t, entry{name: deep, typ: tar.TypeReg, mode: 0o644, body: "x"}), t.TempDir(), limits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("depth cap: %v", err)
	}
	long := strings.Repeat("x", maxPathBytes+1)
	if _, err := Extract(tarOf(t, entry{name: long, typ: tar.TypeReg, mode: 0o644, body: "x"}), t.TempDir(), limits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("length cap: %v", err)
	}
}
