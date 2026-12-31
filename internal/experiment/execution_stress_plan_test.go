package experiment

import (
	"reflect"
	"testing"
)

func TestBuildExecutionStressPlanCanonicalizesIDsAndFingerprint(t *testing.T) {
	first, err := BuildExecutionStressPlan("baseline", []string{"stress-b", "stress-a"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildExecutionStressPlan("baseline", []string{"stress-a", "stress-b"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("plans differ for equivalent selection: %+v vs %+v", first, second)
	}
	if first.StressRunIDs[0] != "stress-a" || first.Fingerprint == "" {
		t.Fatalf("plan was not canonicalized/fingerprinted: %+v", first)
	}
	if err := first.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestBuildExecutionStressPlanRejectsInvalidSelections(t *testing.T) {
	cases := []struct {
		name string
		base string
		ids  []string
	}{
		{name: "empty baseline", ids: []string{"a", "b"}},
		{name: "too few", base: "base", ids: []string{"a"}},
		{name: "duplicate", base: "base", ids: []string{"a", "a"}},
		{name: "baseline repeated", base: "base", ids: []string{"base", "a"}},
		{name: "whitespace", base: "base", ids: []string{"a", " b"}},
		{name: "too many", base: "base", ids: []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16", "17"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildExecutionStressPlan(tc.base, tc.ids); err == nil {
				t.Fatal("expected invalid plan error")
			}
		})
	}
}

func TestExecutionStressPlanValidateRejectsTampering(t *testing.T) {
	plan, err := BuildExecutionStressPlan("baseline", []string{"stress-a", "stress-b"})
	if err != nil {
		t.Fatal(err)
	}
	plan.StressRunIDs[0] = "different-run"
	if err := plan.Validate(); err == nil {
		t.Fatal("expected tampered plan to fail validation")
	}
}

func TestExecutionStressPlanValidateRejectsNonCanonicalOrdering(t *testing.T) {
	plan, err := BuildExecutionStressPlan("baseline", []string{"stress-a", "stress-b"})
	if err != nil {
		t.Fatal(err)
	}
	plan.StressRunIDs[0], plan.StressRunIDs[1] = plan.StressRunIDs[1], plan.StressRunIDs[0]
	if err := plan.Validate(); err == nil {
		t.Fatal("non-canonical stress run ordering should be rejected")
	}
}
