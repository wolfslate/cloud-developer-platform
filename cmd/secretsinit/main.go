// Command secretsinit generates every local credential once (plan KTD9).
//
// It writes into three directories, one per volume: bootstrap (live
// PostgreSQL superuser, platform_ops SCRAM verifier), node (application
// credentials) and ops (operator credentials). An existing value is never
// overwritten, so running it again changes nothing.
package main

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const scramIterations = 4096

var passwords = []string{
	"bootstrap/postgres-superuser",
	"node/records-db-owner",
	"node/records-db-app-a",
	"node/records-db-app-b",
	"ops/platform-ops",
	"ops/restore-db-superuser",
	"ops/node-admin-token",
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: secretsinit <root containing bootstrap/ node/ ops/>")
		os.Exit(2)
	}
	if err := initSecrets(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "secretsinit:", err)
		os.Exit(1)
	}
	fmt.Println("secretsinit: all values present")
}

func initSecrets(root string) error {
	for _, dir := range []string{"bootstrap", "node", "ops"} {
		if info, err := os.Stat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a directory (volume not mounted?): %v", dir, err)
		}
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
		return scramVerifier(string(pw))
	})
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
	defer os.Remove(tmp.Name())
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

// scramVerifier returns the SCRAM-SHA-256 verifier PostgreSQL stores for a
// password (RFC 5802, RFC 7677). The values are base64url, so SASLprep leaves
// them unchanged.
func scramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, scramIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations, b64(salt), b64(storedKey[:]), b64(serverKey)), nil
}

func hmacSHA256(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}
