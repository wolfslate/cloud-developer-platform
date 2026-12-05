// Command platform is the developer CLI. It runs only inside the dev
// container; bin/platform is the host wrapper.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	"ch.local/cloud-developer-platform/internal/contracts"
)

// Exit codes (plan U7): 0 success, 1 operation failed, 2 invalid input,
// 3 platform unreachable, 4 locked.
const (
	exitInvalidInput = 2
	exitUnreachable  = 3
)

// app holds what commands reach outside the process, so tests can swap it.
type app struct {
	resolver  contracts.Resolver
	node      *nodeClient
	chartDir  string
	schemaDir string
	root      string // repository root (services/, templates/)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	return app{resolver: newLiveResolver(), node: newNodeClient(), chartDir: "deploy/helm/records-service",
		schemaDir: "deploy/helm/schemas", root: "."}.run(args, stdout, stderr)
}

func (a app) run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return exitInvalidInput
	}
	switch args[0] {
	case "validate":
		return a.validate(args[1:], stdout, stderr)
	case "create":
		return a.create(args[1:], stdout, stderr)
	case "build":
		return a.build(args[1:], stdout, stderr)
	case "deploy":
		return a.deploy(args[1:], stdout, stderr)
	case "status":
		return a.status(args[1:], stdout, stderr)
	case "rollback", "destroy":
		return a.simpleOp(args[0], args[1:], stdout, stderr)
	case "secret":
		return a.secret(args[1:], stdout, stderr)
	case "inventory":
		return a.inventory(args[1:], stdout, stderr)
	case "lease":
		return a.lease(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "platform %s %s\n", revision(), runtime.Version())
		return 0
	default:
		fmt.Fprintf(stderr, "platform: unknown command %q\n", args[0])
		return exitInvalidInput
	}
}

const usage = `usage: platform <command>
commands:
  create <service>                         copy the record service template to services/<service>
  build <service> [--variant drillbad]     build and push its image; write the digest into its manifest
  validate <manifest.yaml>                 check a manifest and its references
  deploy <manifest.yaml> [--timeout 180s] [--readiness-timeout 60s]
  status <service>
  rollback <service> [--timeout 180s]
  destroy <service> [--timeout 180s]
  secret rotate <service> <secret> [--timeout 180s]
  inventory [--host <host-listing.json>]
  lease acquire|heartbeat|release <run-id> [owner]
  version
Mutating calls send PLATFORM_RUN_ID as the run ID when it is set.`

// revision is the VCS revision Go stamped into the binary, with "+dirty" for
// a modified tree.
func revision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "unknown", ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			rev = s.Value
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "+dirty"
		}
	}
	return rev + dirty
}
