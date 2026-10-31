package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"ch.local/cloud-developer-platform/internal/safejson"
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
	fs := flags("inventory", stderr)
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
			fmt.Fprintf(stderr, "platform inventory: %s\n", errText(err))
			return exitFor(err)
		}
		if *save != "" {
			if err := os.WriteFile(*save, append(raw, '\n'), 0o644); err != nil {
				fmt.Fprintf(stderr, "platform inventory: %s\n", errText(err))
				return exitFailed
			}
			fmt.Fprintf(stdout, "saved the node inventory to %s\n", *save)
			return 0
		}
		var v any
		if err := safejson.DecodeLoose(raw, &v); err != nil {
			fmt.Fprintf(stderr, "platform inventory: the node's answer: %s\n", errText(err))
			return exitFailed
		}
		printJSON(stdout, v)
		return 0
	}
	entries, err := mergeInventory(*nodeFile, *before, *after, *backups)
	if err != nil {
		fmt.Fprintf(stderr, "platform inventory: %s\n", errText(err))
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
		fmt.Fprintln(stdout, esc(line))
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
	if err := safejson.DecodeLoose(b, &node); err != nil {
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
				e.Status, e.Reason, e.Removal = "retained", s.Detail, retainedRemoval(s.Kind, s.Name)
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

// retainedRemoval is how an operator removes an object the node left in
// place, once they have checked that nothing else needs it.
func retainedRemoval(kind, name string) string {
	switch kind {
	case "registry-manifest":
		return "docker compose run --rm dev crane delete --insecure " + name + " (only if no other service uses it)"
	case "database":
		return "inspect the objects named in the reason in postgres and drop them by hand if nothing uses them"
	}
	return ""
}

// readHostListing reads one JSON object per line (scripts/inventory-host.sh).
// Lines end at "\n" only and may be of any length.
func readHostListing(path string) ([]hostObject, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []hostObject
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var o hostObject
		if err := safejson.Decode(line, &o); err != nil || o.Kind == "" || o.Name == "" {
			return nil, fmt.Errorf("%s: line %d is not {\"kind\", \"name\"}", path, i+1)
		}
		out = append(out, o)
	}
	return out, nil
}
