// Command drill is the driver of the operational drills (plan KTD5). It runs
// detached in `dev`, started by scripts/drill.sh, which also performs the
// host steps it requests.
//
//	drill incident <run-id>           make incident-drill (U12)
//	drill restore <run-id>            make restore-drill (U13)
//	drill fault-outage <run-id>       make fault-drill, database outage (U14)
//	drill fault-rotation <run-id>     make fault-drill, credential rotation (U14)
//	drill report <kind> <run-dir>     rebuild a report from a run's raw files
//	drill verify-clean <kind> <run-id> after a drill ended however it ended:
//	                                  exit 1 and list what it left behind
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"

	"ch.local/cloud-developer-platform/drills/fault"
	"ch.local/cloud-developer-platform/drills/incident"
	"ch.local/cloud-developer-platform/drills/restore"
	"ch.local/cloud-developer-platform/internal/drill"
)

var runIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

const usage = "usage: drill incident|restore|fault-outage|fault-rotation <run-id> | drill report incident|restore|fault <run-dir> | drill verify-clean <kind> <run-id>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 3 && args[0] == "report" {
		var outcome string
		var err error
		switch args[1] {
		case "incident":
			r, e := incident.Rebuild(args[2])
			outcome, err = r.Outcome, e
		case "restore":
			r, e := restore.Rebuild(args[2])
			outcome, err = r.Outcome, e
		case "fault":
			r, e := fault.Rebuild(args[2])
			outcome, err = r.Outcome, e
		default:
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "drill report: %v\n", err)
			return 1
		}
		fmt.Printf("report rebuilt in %s: %s\n", args[2], outcome)
		return 0
	}
	if len(args) == 3 && args[0] == "verify-clean" && runIDPattern.MatchString(args[2]) {
		root, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		e, err := drill.NewEnv(args[1], args[2], root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "drill verify-clean: %v\n", err)
			return 1
		}
		defer func() { _ = e.Close() }()
		left, err := e.Leftovers()
		if err != nil {
			fmt.Fprintf(os.Stderr, "drill verify-clean: could not check: %v\n", err)
			return 1
		}
		for _, l := range left {
			fmt.Printf("LEFTOVER: %s\n", l)
		}
		if len(left) > 0 {
			return 1
		}
		fmt.Printf("verified clean: the node knows none of %v, the lease is not held by %s, its load run has stopped, no destroy since it started kept a database\n", drill.Services(args[1]), args[2])
		return 0
	}
	if len(args) != 2 || !runIDPattern.MatchString(args[1]) {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	kind, runID := args[0], args[1]
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	e, err := drill.NewEnv(kind, runID, root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "drill: %v\n", err)
		return 1
	}
	defer func() { _ = e.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	cfgDir := filepath.Join(root, "drills")
	switch kind {
	case "incident":
		cfg, cerr := incident.LoadConfig(filepath.Join(cfgDir, "incident", "config.yaml"))
		if cerr != nil {
			err = cerr
			break
		}
		err = incident.Run(ctx, e, cfg)
	case "restore":
		cfg, cerr := restore.LoadConfig(filepath.Join(cfgDir, "restore", "config.yaml"))
		if cerr != nil {
			err = cerr
			break
		}
		err = restore.Run(ctx, e, cfg)
	case "fault-outage", "fault-rotation":
		cfg, cerr := fault.LoadConfig(filepath.Join(cfgDir, "fault", "config.yaml"))
		if cerr != nil {
			err = cerr
			break
		}
		if kind == "fault-outage" {
			err = fault.RunOutage(ctx, e, cfg)
		} else {
			err = fault.RunRotation(ctx, e, cfg)
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err != nil {
		e.Logf("drill failed: %v", err)
		return 1
	}
	e.Logf("drill passed")
	return 0
}
