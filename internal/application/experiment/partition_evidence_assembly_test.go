package experiment

import (
	"testing"
	"time"
)

func TestEvidenceAssemblyBackoffIsBoundedAndExponential(t *testing.T) {
	cases := []struct { attempt int; want time.Duration }{
		{0, time.Second}, {1, time.Second}, {2, 2*time.Second},
		{3, 4*time.Second}, {4, 8*time.Second}, {5, 16*time.Second},
		{20, maxEvidenceAssemblyBackoff},
	}
	for _, tc := range cases {
		if got := evidenceAssemblyBackoff(tc.attempt); got != tc.want {
			t.Errorf("evidenceAssemblyBackoff(%d) = %s, want %s", tc.attempt, got, tc.want)
		}
	}
}

func TestEvidenceAssemblyClaimTokenIsUnique(t *testing.T) {
	first, err := newEvidenceAssemblyClaimToken()
	if err != nil { t.Fatal(err) }
	second, err := newEvidenceAssemblyClaimToken()
	if err != nil { t.Fatal(err) }
	if len(first) != 32 || len(second) != 32 || first == second {
		t.Fatalf("claim tokens must be distinct 128-bit hex values: %q, %q", first, second)
	}
}
