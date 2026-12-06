package marketdata

import (
	"encoding/json"
	"testing"
)

func TestReconstructCandleSnapshots(t *testing.T) {
	revisions := []CandleRevision{
		{RevisionID: 4, PreviousSnapshot: json.RawMessage(`{"close":"10","high":"11"}`), ReplacementSnapshot: json.RawMessage(`{"high":"12","close":"10"}`)},
		{RevisionID: 9, PreviousSnapshot: json.RawMessage(`{"close":"10","high":"12"}`), ReplacementSnapshot: json.RawMessage(`{"close":"13","high":"14"}`)},
	}
	states, err := ReconstructCandleSnapshots(revisions)
	if err != nil {
		t.Fatalf("ReconstructCandleSnapshots() error = %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("got %d states, want 3", len(states))
	}
	var first, latest map[string]string
	if err := json.Unmarshal(states[0], &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(states[2], &latest); err != nil {
		t.Fatal(err)
	}
	if first["close"] != "10" || latest["close"] != "13" {
		t.Fatalf("unexpected reconstructed endpoints: first=%v latest=%v", first, latest)
	}
}

func TestReconstructCandleSnapshotsRejectsInvalidHistory(t *testing.T) {
	valid := func(id int64, previous, replacement string) CandleRevision {
		return CandleRevision{RevisionID: id, PreviousSnapshot: json.RawMessage(previous), ReplacementSnapshot: json.RawMessage(replacement)}
	}
	tests := []struct {
		name string
		rows []CandleRevision
	}{
		{name: "empty"},
		{name: "unordered IDs", rows: []CandleRevision{valid(2, `{"v":1}`, `{"v":2}`), valid(1, `{"v":2}`, `{"v":3}`)}},
		{name: "broken chain", rows: []CandleRevision{valid(1, `{"v":1}`, `{"v":2}`), valid(2, `{"v":3}`, `{"v":4}`)}},
		{name: "same snapshot", rows: []CandleRevision{valid(1, `{"v":1}`, `{"v":1}`)}},
		{name: "non object", rows: []CandleRevision{valid(1, `[]`, `{"v":1}`)}},
		{name: "missing snapshot", rows: []CandleRevision{valid(1, "", `{"v":1}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ReconstructCandleSnapshots(tt.rows); err == nil {
				t.Fatal("expected invalid history to fail")
			}
		})
	}
}
