package node

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// PulledImage is an extracted image ready to run.
type PulledImage struct {
	Entrypoint string // path inside the release root
	Args       []string
	Stats      ExtractStats
}

// ErrUnsupportedImage: the image cannot run on the local node.
var ErrUnsupportedImage = errors.New("unsupported image")

// PullAndExtract fetches image (repository@sha256:...) and writes its
// flattened filesystem into dest. The local registry speaks plain HTTP on
// the compose network, hence name.Insecure. The entrypoint must be one
// static ELF binary: without a chroot, an interpreter path or a shell would
// resolve on the node's own filesystem (KTD1).
func PullAndExtract(ctx context.Context, image, dest string, lim ExtractLimits) (*PulledImage, error) {
	ref, err := platformDigest(image)
	if err != nil {
		return nil, err
	}
	img, err := remote.Image(ref, remote.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	got, err := img.Digest()
	if err != nil {
		return nil, err
	}
	if got.String() != ref.DigestStr() {
		return nil, fmt.Errorf("registry served %s for %s", got, ref.DigestStr())
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		return nil, err
	}
	if len(cfg.Config.Entrypoint) != 1 {
		return nil, fmt.Errorf("entrypoint %v is not one binary: %w", cfg.Config.Entrypoint, ErrUnsupportedImage)
	}
	rc := mutate.Extract(img)
	defer func() { _ = rc.Close() }()
	stats, err := Extract(rc, dest, lim)
	if err != nil {
		return nil, err
	}
	entry := filepath.Clean(strings.TrimLeft(cfg.Config.Entrypoint[0], "/"))
	if err := checkStaticELF(dest, entry); err != nil {
		return nil, err
	}
	return &PulledImage{Entrypoint: entry, Args: cfg.Config.Cmd, Stats: stats}, nil
}

func checkStaticELF(root, entry string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	f, err := r.Open(entry)
	if err != nil {
		return fmt.Errorf("entrypoint %s: %w", entry, ErrUnsupportedImage)
	}
	defer f.Close()
	ef, err := elf.NewFile(f)
	if err != nil {
		return fmt.Errorf("entrypoint %s is not an ELF binary: %w", entry, ErrUnsupportedImage)
	}
	defer func() { _ = ef.Close() }()
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			return fmt.Errorf("entrypoint %s needs a dynamic loader: %w", entry, ErrUnsupportedImage)
		}
	}
	return nil
}

// ErrForeignRegistry: an image outside the platform's registry.
var ErrForeignRegistry = errors.New("not the platform's registry")

// platformDigest parses image and refuses any registry but the platform's,
// so the node never pulls from, or deletes in, a registry it does not own.
func platformDigest(image string) (name.Digest, error) {
	ref, err := name.NewDigest(image, name.Insecure)
	if err != nil {
		return name.Digest{}, err
	}
	if ref.Context().RegistryStr() != contracts.Registry {
		return name.Digest{}, fmt.Errorf("%w: images come from %s", ErrForeignRegistry, contracts.Registry)
	}
	return ref, nil
}

// DeleteManifest removes image's manifest from the registry by digest. A
// manifest that is already gone counts as removed.
func DeleteManifest(ctx context.Context, image string) error {
	ref, err := platformDigest(image)
	if err != nil {
		return err
	}
	err = remote.Delete(ref, remote.WithContext(ctx))
	if err != nil && strings.Contains(err.Error(), "MANIFEST_UNKNOWN") {
		return nil
	}
	return err
}
