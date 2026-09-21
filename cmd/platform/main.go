// Command platform is the developer CLI. It runs only inside the dev
// container; bin/platform is the host wrapper.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
)

// Exit codes (plan U7): 0 success, 1 operation failed, 2 invalid input,
// 3 platform unreachable, 4 locked.
const exitInvalidInput = 2

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: platform <command>\ncommands: version")
		return exitInvalidInput
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "platform %s %s\n", revision(), runtime.Version())
		return 0
	default:
		fmt.Fprintf(stderr, "platform: unknown command %q\n", args[0])
		return exitInvalidInput
	}
}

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
