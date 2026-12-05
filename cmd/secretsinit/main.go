// Command secretsinit generates every local credential once (plan KTD9).
//
// It writes into three directories, one per volume: bootstrap (live
// PostgreSQL superuser, platform_ops SCRAM verifier), node (application
// credentials) and ops (operator credentials). An existing value is never
// overwritten, so running it again changes nothing.
//
// It also reads the pg-data volume (read-only). Once PostgreSQL has
// initialised its cluster there, the cluster holds the superuser password
// and the platform_ops verifier, so a lost value cannot be regenerated: the
// new one would never reach PostgreSQL. secretsinit then refuses and points
// to a full reset rather than writing values that silently do not work.
package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"ch.local/cloud-developer-platform/internal/scram"
)

// clusterDir is PostgreSQL's data directory inside the pg-data volume
// (PGDATA in compose.yaml). It exists once the cluster has been initialised.
const clusterDir = "pgdata"

const resetHint = "partial resets are not supported: run `docker compose --profile '*' down -v` " +
	"(it removes every volume of this project, including the database), then `make up`"

var passwords = []string{
	"bootstrap/postgres-superuser",
	"node/records-db-owner",
	"node/records-db-app-a",
	"node/records-db-app-b",
	"ops/platform-ops",
	"ops/restore-db-superuser",
	"ops/node-admin-token",
	"ops/loadgen-control-token",
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: secretsinit <root containing bootstrap/ node/ ops/> <pg-data volume>")
		os.Exit(2)
	}
	if err := initSecrets(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "secretsinit:", err)
		os.Exit(1)
	}
	fmt.Println("secretsinit: all values present")
}

func initSecrets(root, pgVolume string) error {
	for _, dir := range []string{filepath.Join(root, "bootstrap"), filepath.Join(root, "node"), filepath.Join(root, "ops"), pgVolume} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a directory (volume not mounted?): %v", dir, err)
		}
		mounted, err := isMount(dir)
		if err != nil {
			return err
		}
		if !mounted {
			return fmt.Errorf("%s is not a mounted volume; values written there would be lost with the container", dir)
		}
	}
	if err := checkConsistent(root, pgVolume); err != nil {
		return err
	}
	for _, name := range passwords {
		if err := ensure(root, name, randomValue); err != nil {
			return err
		}
	}
	// postgres sees platform_ops only as a verifier, never the password.
	return ensure(root, "bootstrap/platform-ops.scram", func() (string, error) {
		pw, err := os.ReadFile(filepath.Join(root, "ops/platform-ops"))
		if err != nil {
			return "", err
		}
		return scram.Verifier(string(pw))
	})
}

// checkConsistent refuses before anything is written when existing state
// pins a value that is missing or that no longer matches.
func checkConsistent(root, pgVolume string) error {
	_, err := os.Lstat(filepath.Join(pgVolume, clusterDir))
	cluster := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if cluster {
		for _, name := range []string{"bootstrap/postgres-superuser", "ops/platform-ops"} {
			if _, found, err := readRegular(root, name); err != nil {
				return err
			} else if !found {
				return fmt.Errorf("%s is missing, but the PostgreSQL cluster in %s already holds the old value; %s", name, pgVolume, resetHint)
			}
		}
	}
	verifier, haveVerifier, err := readRegular(root, "bootstrap/platform-ops.scram")
	if err != nil || !haveVerifier {
		return err
	}
	password, havePassword, err := readRegular(root, "ops/platform-ops")
	if err != nil {
		return err
	}
	if !havePassword {
		return fmt.Errorf("bootstrap/platform-ops.scram exists but ops/platform-ops is missing; a new password would not match the verifier; %s", resetHint)
	}
	ok, err := scram.Verify(string(verifier), string(password))
	if err != nil {
		return fmt.Errorf("bootstrap/platform-ops.scram: %w", err)
	}
	if !ok {
		return fmt.Errorf("bootstrap/platform-ops.scram does not match ops/platform-ops; %s", resetHint)
	}
	return nil
}

// readRegular reads root/name if it is a regular file. found is false when
// nothing is there; anything else at that path is an error.
func readRegular(root, name string) (data []byte, found bool, err error) {
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	case !info.Mode().IsRegular():
		return nil, false, fmt.Errorf("%s exists and is not a regular file (%v); not touching it", name, info.Mode().Type())
	}
	data, err = os.ReadFile(path)
	return data, err == nil, err
}

// isMount reports whether path is on a different device from its parent,
// which is how a volume mounted at path looks from inside the container.
var isMount = func(path string) (bool, error) {
	var st, parent syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false, err
	}
	if err := syscall.Stat(filepath.Dir(path), &parent); err != nil {
		return false, err
	}
	return st.Dev != parent.Dev, nil
}

// ensure writes name only when nothing is there yet. A regular file is kept
// as it is; anything else at that path is an error and is left untouched.
func ensure(root, name string, value func() (string, error)) error {
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode().IsRegular():
		return nil
	case err == nil:
		return fmt.Errorf("%s exists and is not a regular file (%v); not touching it", name, info.Mode().Type())
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	v, err := value()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return writeNew(path, v)
}

// writeNew stages the value in a fresh temp file and links it into place, so
// a crash never leaves a partial value and an existing file is never replaced.
func writeNew(path, value string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".secretsinit-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = fill(tmp, value)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// Link fails if path appeared meanwhile, unlike rename.
	if err := os.Link(tmp.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func fill(f *os.File, value string) error {
	if err := f.Chmod(0o640); err != nil {
		return err
	}
	if _, err := f.WriteString(value); err != nil {
		return err
	}
	return f.Sync()
}

func randomValue() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
