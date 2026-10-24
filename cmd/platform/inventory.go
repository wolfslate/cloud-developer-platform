package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// InventoryEntry is one object in the merged inventory (KTD15).
type InventoryEntry struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Status  string `json:"status"` // owned-removed, retained, failed-to-delete
	Reason  string `json:"reason,omitempty"`
	Removal string `json:"removal,omitempty"`
}

type nodeInventory struct {
	Services []struct {
		ID      string `json:"id"`
		Serving string `json:"serving"`
	} `json:"services"`
	Destroyed []struct {
		Service string `json:"service"`
		Steps   []struct {
			Kind   string `json:"kind"`
			Name   string `json:"name"`
			State  string `json:"state"`
			Detail string `json:"detail"`
		} `json:"steps"`
	} `json:"destroyed"`
	ReleaseDirs []string `json:"releaseDirs"`
}

type hostObject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// inventory prints the node's view, saves it (--save, before the stack goes
// away), or merges a saved node view with the host's listings taken before
// and after `docker compose down -v` (--merge), offline.
func (a app) inventory(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	save := fs.String("save", "", "write the node's inventory to this file")
	merge := fs.Bool("merge", false, "merge saved listings instead of asking the node")
	nodeFile := fs.String("node", "", "saved node inventory (with --merge)")
	before := fs.String("before", "", "host listing before teardown (with --merge)")
	after := fs.String("after", "", "host listing after teardown (with --merge)")
	backups := fs.String("backups", "", "name of the retained backups volume (with --merge)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: platform inventory [--save file] | --merge --node f --before f --after f [--backups name]")
		return exitInvalidInput
	}
	if !*merge {
		var raw json.RawMessage
		if err := a.node.do(http.MethodGet, "/v1/inventory", nil, &raw); err != nil {
			fmt.Fprintf(stderr, "platform inventory: %v\n", err)
			return exitFor(err)
		}
		if *save != "" {
			if err := os.WriteFile(*save, append(raw, '\n'), 0o644); err != nil {
				fmt.Fprintf(stderr, "platform inventory: %v\n", err)
				return exitFailed
			}
			fmt.Fprintf(stdout, "saved the node inventory to %s\n", *save)
			return 0
		}
		var v any
		_ = json.Unmarshal(raw, &v)
		printJSON(stdout, v)
		return 0
	}
	entries, err := mergeInventory(*nodeFile, *before, *after, *backups)
	if err != nil {
		fmt.Fprintf(stderr, "platform inventory: %v\n", err)
		return exitInvalidInput
	}
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.Status]++
		line := fmt.Sprintf("%-17s %-18s %s", e.Status, e.Kind, e.Name)
		if e.Reason != "" {
			line += " (" + e.Reason + ")"
		}
		if e.Removal != "" {
			line += "; remove with: " + e.Removal
		}
		fmt.Fprintln(stdout, line)
	}
	fmt.Fprintf(stdout, "inventory: %d owned-removed, %d retained, %d failed-to-delete\n", counts["owned-removed"], counts["retained"], counts["failed-to-delete"])
	if counts["failed-to-delete"] > 0 {
		return exitFailed
	}
	return 0
}

func mergeInventory(nodeFile, beforeFile, afterFile, backups string) ([]InventoryEntry, error) {
	var node nodeInventory
	b, err := os.ReadFile(nodeFile)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &node); err != nil {
		return nil, fmt.Errorf("%s: %w", nodeFile, err)
	}
	before, err := readHostListing(beforeFile)
	if err != nil {
		return nil, err
	}
	after, err := readHostListing(afterFile)
	if err != nil {
		return nil, err
	}
	var out []InventoryEntry
	for _, d := range node.Destroyed {
		for _, s := range d.Steps {
			e := InventoryEntry{Kind: "node-" + s.Kind, Name: s.Name, Status: "owned-removed"}
			switch s.State {
			case "removed":
			case "retained":
				e.Status, e.Reason = "retained", s.Detail
			default:
				e.Status, e.Reason = "failed-to-delete", s.Detail
			}
			out = append(out, e)
		}
	}
	for _, s := range node.Services {
		out = append(out, InventoryEntry{Kind: "node-service", Name: s.ID, Status: "failed-to-delete",
			Reason: "the node still holds state for it; run platform destroy " + s.ID, Removal: "platform destroy " + s.ID})
	}
	for _, d := range node.ReleaseDirs {
		out = append(out, InventoryEntry{Kind: "node-release-dir", Name: d, Status: "failed-to-delete", Reason: "left on the node's state volume"})
	}
	remaining := map[hostObject]bool{}
	for _, o := range after {
		remaining[o] = true
	}
	seen := map[hostObject]bool{}
	for _, o := range before {
		seen[o] = true
		e := InventoryEntry{Kind: o.Kind, Name: o.Name, Status: "owned-removed"}
		if o.Kind == "volume" && strings.HasSuffix(o.Name, "_registry-data") {
			e.Reason = "registry blobs (garbage collection is not run; KTD7)"
		}
		if remaining[o] {
			if o.Kind == "volume" && o.Name == backups {
				e.Status, e.Reason, e.Removal = "retained", "backups outlive the stack (KTD15)", "make purge-backups"
			} else {
				e.Status, e.Reason = "failed-to-delete", "still present after docker compose down -v"
			}
		}
		out = append(out, e)
	}
	for _, o := range after {
		if !seen[o] {
			out = append(out, InventoryEntry{Kind: o.Kind, Name: o.Name, Status: "failed-to-delete", Reason: "appeared during teardown"})
		}
	}
	return out, nil
}

// readHostListing reads one JSON object per line (scripts/inventory-host.sh).
func readHostListing(path string) ([]hostObject, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []hostObject
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		var o hostObject
		if err := json.Unmarshal([]byte(line), &o); err != nil || o.Kind == "" || o.Name == "" {
			return nil, fmt.Errorf("%s: bad line %q", path, line)
		}
		out = append(out, o)
	}
	return out, s.Err()
}
