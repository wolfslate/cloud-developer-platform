//go:build !drillbad

package api_test

import (
	"net/http"
	"testing"
)

// Without the drillbad tag the fault hook never fails a request.
func TestNormalBuildFailsNothing(t *testing.T) {
	h := newHarness(t)
	for i := 1; i <= 12; i++ {
		var code int
		if i%2 == 1 {
			code = h.post("key-"+string(rune('a'+i)), `{"a":1}`).Code
		} else {
			code = h.do(h.public, http.MethodGet, "/v1/records/42", "", "").Code
		}
		if code == http.StatusInternalServerError {
			t.Fatalf("request %d failed with 500 in a normal build", i)
		}
	}
}
