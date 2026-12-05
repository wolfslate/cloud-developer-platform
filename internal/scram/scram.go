// Package scram computes and checks PostgreSQL SCRAM-SHA-256 verifiers
// (RFC 5802, RFC 7677), so passwords reach PostgreSQL only as verifiers and
// never as plaintext in a statement or a log (plan KTD9 step 4).
package scram

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Iterations is PostgreSQL's default SCRAM iteration count.
const Iterations = 4096

// Verifier returns the verifier PostgreSQL stores for password, with a
// fresh random salt. Platform passwords are base64url, so SASLprep leaves
// them unchanged.
func Verifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	storedKey, serverKey, err := keys(password, salt, Iterations)
	if err != nil {
		return "", err
	}
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", Iterations, b64(salt), b64(storedKey), b64(serverKey)), nil
}

// Verify reports whether verifier was made from password.
func Verify(verifier, password string) (bool, error) {
	rest, ok := strings.CutPrefix(verifier, "SCRAM-SHA-256$")
	params, keyText, ok2 := strings.Cut(rest, "$")
	iterText, saltText, ok3 := strings.Cut(params, ":")
	storedText, serverText, ok4 := strings.Cut(keyText, ":")
	if !ok || !ok2 || !ok3 || !ok4 {
		return false, errors.New("not a SCRAM-SHA-256 verifier")
	}
	iter, err := strconv.Atoi(iterText)
	if err != nil || iter < 1 {
		return false, errors.New("bad iteration count")
	}
	salt, err := base64.StdEncoding.DecodeString(saltText)
	if err != nil {
		return false, errors.New("bad salt")
	}
	storedKey, serverKey, err := keys(password, salt, iter)
	if err != nil {
		return false, err
	}
	b64 := base64.StdEncoding.EncodeToString
	return hmac.Equal([]byte(b64(storedKey)), []byte(storedText)) && hmac.Equal([]byte(b64(serverKey)), []byte(serverText)), nil
}

func keys(password string, salt []byte, iter int) (storedKey, serverKey []byte, err error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, iter, sha256.Size)
	if err != nil {
		return nil, nil, err
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	return stored[:], mac(salted, "Server Key"), nil
}

func mac(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}
