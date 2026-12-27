package experiment

import (
    "strings"
    "testing"
    "time"
)

func TestValidationEvaluationAttemptIsImmutableAndDeterministic(t *testing.T) {
    at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
    first, err := BuildValidationEvaluationAttempt("evaluation_example", 1, ValidationAttemptFailed, at, "worker_unavailable")
    if err != nil { t.Fatal(err) }
    replay, err := BuildValidationEvaluationAttempt("evaluation_example", 1, ValidationAttemptFailed, at, "worker_unavailable")
    if err != nil { t.Fatal(err) }
    if first.Fingerprint != replay.Fingerprint { t.Fatal("identical attempts must have stable fingerprints") }
    if err := first.Validate(); err != nil { t.Fatal(err) }
    tampered := first
    tampered.ErrorCode = "different_error"
    if err := tampered.Validate(); err == nil { t.Fatal("tampered attempt must be rejected") }
    retry, err := BuildValidationEvaluationAttempt("evaluation_example", 2, ValidationAttemptAccepted, at.Add(time.Minute), "")
    if err != nil { t.Fatal(err) }
    if retry.Fingerprint == first.Fingerprint { t.Fatal("distinct attempt number/outcome must change identity") }
}

func TestValidationEvaluationAttemptRejectsInvalidOutcomes(t *testing.T) {
    at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
    cases := []struct{name string; outcome ValidationAttemptOutcome; errorCode string}{
        {"failed without error", ValidationAttemptFailed, ""},
        {"accepted with error", ValidationAttemptAccepted, "bad"},
        {"unknown outcome", ValidationAttemptOutcome("pending"), ""},
    }
    for _, tc := range cases {
        t.Run(tc.name, func(t *testing.T) {
            if _, err := BuildValidationEvaluationAttempt("evaluation_example", 1, tc.outcome, at, tc.errorCode); err == nil {
                t.Fatal("expected invalid attempt to fail")
            }
        })
    }
    if _, err := BuildValidationEvaluationAttempt("evaluation_example", 0, ValidationAttemptAccepted, at, ""); err == nil { t.Fatal("zero attempt number must fail") }
    if _, err := BuildValidationEvaluationAttempt("evaluation_example", 1, ValidationAttemptAccepted, at.In(time.FixedZone("offset", 3600)), ""); err == nil { t.Fatal("non-UTC timestamp must fail") }
    if _, err := BuildValidationEvaluationAttempt(strings.TrimSpace(" evaluation_example "), 1, ValidationAttemptAccepted, at, ""); err == nil { t.Fatal("noncanonical evaluation ID must fail") }
}
