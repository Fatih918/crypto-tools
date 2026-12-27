package experiment

import "strings"

// isLowercaseSHA256 validates canonical lowercase SHA-256 identifiers used by
// reference-only queue envelopes and immutable lifecycle requests.
func isLowercaseSHA256(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}
