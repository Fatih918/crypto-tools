package experiment

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// PostgreSQL JSONB emits object keys in length/lexical order and inserts
// insignificant whitespace. Persisted plan validation must remain stable.
func TestPlanValidationAcceptsPostgresJSONBParameterRepresentation(t *testing.T) {
	plan, _, _, _ := selectionFixture(t)
	for index := range plan.Trials {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(plan.Trials[index].Parameters, &values); err != nil {
			t.Fatalf("decode trial parameters: %v", err)
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if len(keys[i]) != len(keys[j]) {
				return len(keys[i]) < len(keys[j])
			}
			return keys[i] < keys[j]
		})
		var persisted strings.Builder
		persisted.WriteByte('{')
		for keyIndex, key := range keys {
			if keyIndex > 0 {
				persisted.WriteString(", ")
			}
			fmt.Fprintf(&persisted, "%s: %s", strconv.Quote(key), values[key])
		}
		persisted.WriteByte('}')
		plan.Trials[index].Parameters = json.RawMessage(persisted.String())
	}

	if err := validatePlanForSelection(plan); err != nil {
		t.Fatalf("validate JSONB-round-tripped plan: %v", err)
	}
	for _, trial := range plan.Trials {
		if _, err := plan.InputForTrial(trial.Ordinal); err != nil {
			t.Fatalf("reconstruct JSONB-round-tripped trial %d: %v", trial.Ordinal, err)
		}
	}
}
