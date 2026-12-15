package experiment

import (
	"testing"
	"time"
)

func TestEvidenceAssemblyBackoffIsBoundedAndExponential(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{0, time.Second}, {1, time.Second}, {2, 2 * time.Second},
		{3, 4 * time.Second}, {4, 8 * time.Second}, {5, 16 * time.Second},
		{20, maxEvidenceAssemblyBackoff},
	}
	for _, tc := range cases {
		if got := evidenceAssemblyBackoff(tc.attempt); got != tc.want {
			t.Errorf("evidenceAssemblyBackoff(%d) = %s, want %s", tc.attempt, got, tc.want)
		}
	}
}
