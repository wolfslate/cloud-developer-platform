//go:build drillbad

package api_test

import (
	"net/http"
	"testing"
)

// The drill's bad revision fails exactly every fourth valid request with a
// 500, counting creates and reads alike, while readiness stays healthy.
// Invalid requests do not count.
func TestDrillbadFailsEveryFourthValidRequest(t *testing.T) {
	h := newHarness(t)
	var failed []int
	for i := 1; i <= 12; i++ {
		if rec := h.post("", `{"a":1}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %d: %d", i, rec.Code)
		}
		var code int
		if i%2 == 1 {
			code = h.post("key-"+string(rune('a'+i)), `{"a":1}`).Code
		} else {
			code = h.do(h.public, http.MethodGet, "/v1/records/42", "", "").Code
		}
		if code == http.StatusInternalServerError {
			failed = append(failed, i)
		}
		if rec := h.do(h.public, http.MethodGet, "/readyz", "", ""); rec.Code != 200 {
			t.Fatalf("readyz after request %d: %d", i, rec.Code)
		}
	}
	if len(failed) != 3 || failed[0] != 4 || failed[1] != 8 || failed[2] != 12 {
		t.Fatalf("failed valid requests %v, want [4 8 12]", failed)
	}
	t.Logf("drillbad build: valid requests that failed: %v of 12", failed)
}

// A create the drill fault fails leaves no row and no receipt: the store is
// never called for it, so a retry with the same key creates the record once.
func TestDrillbadFailedCreateLeavesNoRow(t *testing.T) {
	h := newHarness(t)
	var codes []int
	for i := 1; i <= 4; i++ {
		codes = append(codes, h.post("k-"+string(rune('0'+i)), `{"n":1}`).Code)
	}
	if codes[3] != http.StatusInternalServerError || codes[0] != 201 || codes[1] != 201 || codes[2] != 201 {
		t.Fatalf("codes %v, want the fourth to fail", codes)
	}
	h.store.mu.Lock()
	stored := len(h.store.creates)
	h.store.mu.Unlock()
	if stored != 3 {
		t.Fatalf("the store saw %d creates, want 3 (none for the failed request)", stored)
	}
	if rec := h.post("k-4", `{"n":1}`); rec.Code != 201 || rec.Header().Get("Idempotent-Replay") != "" {
		t.Fatalf("retry of the failed key: %d replay=%q, want a first creation", rec.Code, rec.Header().Get("Idempotent-Replay"))
	}
}
