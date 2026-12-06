package marketdata

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// CandleRevision is one database-observed replacement of a candle snapshot.
// Revision IDs must be supplied in ascending database order.
type CandleRevision struct {
	RevisionID          int64           `json:"revision_id"`
	PreviousSnapshot    json.RawMessage `json:"previous_snapshot"`
	ReplacementSnapshot json.RawMessage `json:"replacement_snapshot"`
}

// ReconstructCandleSnapshots validates a revision chain and returns every
// observed state, beginning with the first previous snapshot and ending with
// the latest replacement. It does not claim that any snapshot is exchange truth.
func ReconstructCandleSnapshots(revisions []CandleRevision) ([]json.RawMessage, error) {
	if len(revisions) == 0 {
		return nil, errors.New("candle revision history is empty")
	}

	states := make([]json.RawMessage, 0, len(revisions)+1)
	var previousID int64
	var priorReplacement json.RawMessage

	for i, revision := range revisions {
		if revision.RevisionID <= 0 || (i > 0 && revision.RevisionID <= previousID) {
			return nil, fmt.Errorf("revision %d: IDs must be positive and strictly increasing", i)
		}
		previous, err := canonicalCandleSnapshot(revision.PreviousSnapshot)
		if err != nil {
			return nil, fmt.Errorf("revision %d previous snapshot: %w", i, err)
		}
		replacement, err := canonicalCandleSnapshot(revision.ReplacementSnapshot)
		if err != nil {
			return nil, fmt.Errorf("revision %d replacement snapshot: %w", i, err)
		}
		if bytes.Equal(previous, replacement) {
			return nil, fmt.Errorf("revision %d does not change the candle snapshot", i)
		}
		if i == 0 {
			states = append(states, previous)
		} else if !bytes.Equal(priorReplacement, previous) {
			return nil, fmt.Errorf("revision %d breaks snapshot continuity", i)
		}
		states = append(states, replacement)
		previousID = revision.RevisionID
		priorReplacement = replacement
	}
	return states, nil
}

func canonicalCandleSnapshot(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, errors.New("snapshot is required")
	}
	var snapshot map[string]json.RawMessage
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("snapshot must be a JSON object: %w", err)
	}
	if snapshot == nil {
		return nil, errors.New("snapshot must be a non-null JSON object")
	}
	canonical, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	return canonical, nil
}
