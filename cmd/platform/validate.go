package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// validate checks one manifest, including its references. Exit 0 prints one
// success line; exit 2 lists every problem; exit 3 means the registry or node
// could not be asked, which is never a pass.
func (a app) validate(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: platform validate <manifest.yaml>")
		return exitInvalidInput
	}
	path := args[0]
	data, err := readManifest(path)
	if err != nil {
		fmt.Fprintf(stderr, "platform validate: %s\n", errText(err))
		return exitInvalidInput
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, problems := contracts.Validate(ctx, data, a.resolver)
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(stderr, "%s: %s\n", path, p)
		}
		if problems.Unreachable() {
			return exitUnreachable
		}
		return exitInvalidInput
	}
	fmt.Fprintf(stdout, "valid: %s (service %s, image %s)\n", path, m.ServiceID, m.Image)
	return 0
}

// readManifest reads at most one byte past the limit, so an oversized file
// is reported by Validate without being read whole.
func readManifest(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, contracts.MaxManifestBytes+1))
}
