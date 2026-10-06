package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// liveResolver checks references against the registry named in the image
// and against the local node's admin API (GET /v1/secrets/<name>, which
// answers existence and version, never the value).
type liveResolver struct {
	nodeURL   string
	tokenFile string
}

func newLiveResolver() liveResolver {
	r := liveResolver{nodeURL: "http://node:7070", tokenFile: "/secrets/ops/node-admin-token"}
	if v := os.Getenv("PLATFORM_NODE_URL"); v != "" {
		r.nodeURL = v
	}
	return r
}

// ImageExists asks the registry for the manifest by digest. The local
// registry speaks plain HTTP on the compose network, hence name.Insecure.
func (liveResolver) ImageExists(ctx context.Context, image string) error {
	ref, err := name.NewDigest(image, name.Insecure)
	if err != nil {
		return fmt.Errorf("%v: %w", err, contracts.ErrUnreachable)
	}
	_, err = remote.Head(ref, remote.WithContext(ctx))
	var terr *transport.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &terr) && terr.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%v: %w", err, contracts.ErrNotFound)
	}
	return fmt.Errorf("%v: %w", err, contracts.ErrUnreachable)
}

func (r liveResolver) SecretExists(ctx context.Context, secret string) error {
	token, err := os.ReadFile(r.tokenFile)
	if err != nil {
		return fmt.Errorf("reading the node admin token: %v: %w", err, contracts.ErrUnreachable)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.nodeURL+"/v1/secrets/"+url.PathEscape(secret), nil)
	if err != nil {
		return fmt.Errorf("%v: %w", err, contracts.ErrUnreachable)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("%v: %w", err, contracts.ErrUnreachable)
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return fmt.Errorf("node: secret %q: %w", secret, contracts.ErrNotFound)
	}
	return fmt.Errorf("node answered %s: %w", resp.Status, contracts.ErrUnreachable)
}
