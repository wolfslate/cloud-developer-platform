package restore

import (
	"strings"
	"testing"
	"time"
)

func rows() ([]Record, []Receipt) {
	at := time.Date(2026, 10, 12, 10, 0, 0, 123456789, time.UTC)
	recs := []Record{
		{ID: 1, SchemaVersion: 1, Payload: `{"run": "r", "seq": 1}`, CreatedAt: at},
		{ID: 2, SchemaVersion: 1, Payload: `{"run": "r", "seq": 3}`, CreatedAt: at.Add(time.Second)},
	}
	recs2 := []Receipt{
		{Key: "r-1", RequestHash: "aa", RecordID: 1, Response: []byte(`{"id":1}`), CreatedAt: at},
		{Key: "r-3", RequestHash: "bb", RecordID: 2, Response: []byte(`{"id":2}`), CreatedAt: at.Add(time.Second)},
	}
	return recs, recs2
}

func sum(recs []Record, rcpts []Receipt) string {
	c := NewChecksum()
	for _, r := range recs {
		c.AddRecord(r)
	}
	for _, r := range rcpts {
		c.AddReceipt(r)
	}
	return c.Sum()
}

// The logical checksum of the same rows is identical, also when the
// timestamps come back in another time zone, and changes with one payload
// byte or one receipt hash.
func TestLogicalChecksum(t *testing.T) {
	recs, rcpts := rows()
	base := sum(recs, rcpts)
	same, sameR := rows()
	for i := range same {
		same[i].CreatedAt = same[i].CreatedAt.In(time.FixedZone("x", 3600))
	}
	if sum(same, sameR) != base {
		t.Fatal("the same rows give another checksum")
	}
	p, pr := rows()
	p[1].Payload = strings.Replace(p[1].Payload, "3", "4", 1)
	if sum(p, pr) == base {
		t.Fatal("one payload byte does not change the checksum")
	}
	h, hr := rows()
	hr[0].RequestHash = "ab"
	if sum(h, hr) == base {
		t.Fatal("one receipt hash does not change the checksum")
	}
}

// A restore missing one record fails the identity, count and checksum
// checks and names the missing ID; an identical one passes every check.
func TestCompareNamesTheMissingRecord(t *testing.T) {
	src := Summary{Records: 3, Receipts: 3, MaxID: 3, SequenceLast: 3, SchemaVersion: 1, Checksum: "sha256:a", IDs: []int64{1, 2, 3}}
	for _, c := range Compare(src, src) {
		if !c.Pass {
			t.Fatalf("identical: %+v", c)
		}
	}
	dst := src
	dst.IDs, dst.Records, dst.Receipts, dst.Checksum = []int64{1, 3}, 2, 2, "sha256:b"
	failed := map[string]string{}
	for _, c := range Compare(src, dst) {
		if !c.Pass {
			failed[c.Name] = c.Detail
		}
	}
	if len(failed) != 3 || !strings.Contains(failed["record identities"], "missing on the target [2]") || failed["row counts"] == "" || failed["logical checksum"] == "" {
		t.Fatalf("failed checks %v", failed)
	}
	behind := src
	behind.SequenceLast = 2
	for _, c := range Compare(src, behind) {
		if c.Name == "sequence state" && c.Pass {
			t.Fatal("a sequence behind the restored IDs passes")
		}
	}
}
