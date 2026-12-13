package experiment

import (
	"regexp"
	"testing"
)

func TestNewTrialRunIDReturnsCanonicalUUID(t *testing.T) {
	first, err := newTrialRunID()
	if err != nil {
		t.Fatalf("generate first run ID: %v", err)
	}
	second, err := newTrialRunID()
	if err != nil {
		t.Fatalf("generate second run ID: %v", err)
	}
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !pattern.MatchString(first) || !pattern.MatchString(second) {
		t.Fatalf("generated IDs are not canonical RFC 4122 version 4 UUIDs: %q, %q", first, second)
	}
	if first == second {
		t.Fatal("independent trial starts generated the same run ID")
	}
}
