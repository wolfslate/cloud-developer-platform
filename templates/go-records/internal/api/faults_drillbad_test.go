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
