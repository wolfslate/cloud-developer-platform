package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Exit codes (plan U7).
const (
	exitFailed = 1
	exitLocked = 4
)

// nodeClient talks to the local node's admin API.
type nodeClient struct {
	url       string
	tokenFile string
	runID     string
	client    *http.Client
}

func newNodeClient() *nodeClient {
	url := os.Getenv("PLATFORM_NODE_URL")
	if url == "" {
		url = "http://node:7070"
	}
	return &nodeClient{url: url, tokenFile: "/secrets/ops/node-admin-token", runID: os.Getenv("PLATFORM_RUN_ID"),
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
}

// apiError is a non-2xx answer, mapped to an exit code.
type apiError struct {
	status int
	code   string
	msg    string
	holder string
}

func (e *apiError) Error() string {
	s := fmt.Sprintf("node answered %d %s: %s", e.status, e.code, e.msg)
	if e.holder != "" {
		s += " (held by " + e.holder + ")"
	}
	return s
}

// errUnreachable wraps transport failures.
var errUnreachable = errors.New("the node is unreachable")

func (c *nodeClient) do(method, path string, body, out any) error {
	token, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return fmt.Errorf("%w: reading the admin token: %v", errUnreachable, err)
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.url+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	if c.runID != "" {
		req.Header.Set("X-Run-ID", c.runID)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error    string          `json:"error"`
			Message  string          `json:"message"`
			Holder   json.RawMessage `json:"holder"`
			Problems []struct {
				Code, Path, Message, Hint string
				Line                      int
			} `json:"problems"`
		}
		_ = json.Unmarshal(b, &e)
		ae := &apiError{status: resp.StatusCode, code: e.Error, msg: e.Message}
		if len(e.Holder) > 0 {
			var s string
			if json.Unmarshal(e.Holder, &s) == nil {
				ae.holder = s
			} else {
				var l struct {
					RunID string `json:"runId"`
					Owner string `json:"owner"`
				}
				_ = json.Unmarshal(e.Holder, &l)
				ae.holder = "run " + l.RunID + " (" + l.Owner + ")"
			}
		}
		for _, p := range e.Problems {
			ae.msg += fmt.Sprintf("; %s at %s", p.Code, p.Path)
		}
		return ae
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// exitFor maps an error from the node to an exit code.
func exitFor(err error) int {
	var ae *apiError
	switch {
	case errors.Is(err, errUnreachable):
		return exitUnreachable
	case errors.As(err, &ae) && (ae.status == http.StatusConflict || ae.status == http.StatusLocked):
		return exitLocked
	case errors.As(err, &ae) && ae.status == http.StatusBadRequest:
		return exitInvalidInput
	case errors.As(err, &ae) && ae.status == http.StatusUnauthorized:
		return exitUnreachable
	}
	return exitFailed
}

type operation struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Service   string `json:"service"`
	State     string `json:"state"`
	ReleaseID string `json:"releaseId"`
	ErrorCode string `json:"errorCode"`
	Error     string `json:"error"`
}

// await polls an operation until it ends or timeout passes. Stopping the
// CLI does not cancel the operation on the node (KTD3).
func (c *nodeClient) await(op operation, timeout time.Duration, stderr io.Writer) (operation, error) {
	deadline := time.Now().Add(timeout)
	for op.State == "running" {
		if time.Now().After(deadline) {
			return op, fmt.Errorf("operation %s still running after %s; it continues on the node (platform status %s)", op.ID, timeout, op.Service)
		}
		time.Sleep(time.Second)
		if err := c.do(http.MethodGet, "/v1/operations/"+op.ID, nil, &op); err != nil {
			return op, err
		}
	}
	return op, nil
}

// finish prints an operation's outcome and returns the exit code.
func finish(op operation, err error, stdout, stderr io.Writer) int {
	if err != nil {
		fmt.Fprintf(stderr, "platform: %v\n", err)
		return exitFor(err)
	}
	if op.State != "succeeded" {
		fmt.Fprintf(stderr, "platform: %s %s failed: %s (release %s, operation %s)\n", op.Kind, op.Service, op.ErrorCode, orNone(op.ReleaseID), op.ID)
		return exitFailed
	}
	fmt.Fprintf(stdout, "%s %s succeeded: release %s (operation %s)\n", op.Kind, op.Service, orNone(op.ReleaseID), op.ID)
	return 0
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
