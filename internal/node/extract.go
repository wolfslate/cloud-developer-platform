package node

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// ExtractLimits caps what one image may write (KTD1).
type ExtractLimits struct {
	MaxBytes int64
	MaxFiles int
}

const (
	maxPathBytes = 1024
	maxPathDepth = 32
)

// ExtractStats counts what was written and skipped.
type ExtractStats struct {
	Files   int
	Dirs    int
	Skipped int
	Bytes   int64
}

var (
	// ErrUnsafeEntry: an entry would land outside the release root.
	ErrUnsafeEntry = errors.New("unsafe image entry")
	// ErrTooLarge: the image exceeds the extraction caps.
	ErrTooLarge = errors.New("image too large")
)

// Extract writes a flattened image filesystem (a tar stream) under dest.
// Every write goes through os.Root, so no entry, symlink or ".." can reach
// outside dest. Regular files and directories are written with permission
// bits only (no setuid, setgid or sticky); device nodes, FIFOs, symlinks and
// hard links are skipped, because a release runs as the node's own user
// without namespaces and needs none of them.
func Extract(r io.Reader, dest string, lim ExtractLimits) (ExtractStats, error) {
	var st ExtractStats
	root, err := os.OpenRoot(dest)
	if err != nil {
		return st, err
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return st, nil
		}
		if err != nil {
			return st, err
		}
		name, err := cleanName(h.Name)
		if err != nil {
			return st, err
		}
		if name == "." {
			continue
		}
		// Every entry counts, directories too, and paths are bounded, so
		// a deep or wide tree cannot get past the caps.
		if len(name) > maxPathBytes || strings.Count(name, "/") >= maxPathDepth {
			return st, fmt.Errorf("an entry path is longer than %d bytes or deeper than %d levels: %w", maxPathBytes, maxPathDepth, ErrTooLarge)
		}
		if st.Files+st.Dirs >= lim.MaxFiles {
			return st, fmt.Errorf("more than %d entries: %w", lim.MaxFiles, ErrTooLarge)
		}
		mode := os.FileMode(h.Mode).Perm()
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, mode|0o700); err != nil {
				return st, fmt.Errorf("%s: %w", name, err)
			}
			st.Dirs++
		case tar.TypeReg:
			st.Files++
			if dir := path.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return st, fmt.Errorf("%s: %w", name, err)
				}
			}
			if err := writeEntry(root, name, mode, tr, &st, lim.MaxBytes); err != nil {
				return st, err
			}
		default:
			st.Skipped++
		}
	}
}

func writeEntry(root *os.Root, name string, mode os.FileMode, r io.Reader, st *ExtractStats, maxBytes int64) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	n, err := io.Copy(f, io.LimitReader(r, maxBytes-st.Bytes+1))
	st.Bytes += n
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if st.Bytes > maxBytes {
		return fmt.Errorf("more than %d bytes: %w", maxBytes, ErrTooLarge)
	}
	// OpenFile applies the umask; set the image's permission bits exactly.
	return root.Chmod(name, mode)
}

// cleanName turns a tar entry name into a path relative to the root. ko
// writes absolute names (/ko-app/records); any name that climbs out of the
// root is refused, not clamped.
func cleanName(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%q: %w", name, ErrUnsafeEntry)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("%q: %w", name, ErrUnsafeEntry)
		}
	}
	return path.Clean("./" + strings.TrimLeft(name, "/")), nil
}
