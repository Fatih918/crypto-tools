package backtest

import (
	"testing"
	"time"
)

func outcomeRequest(side PatternOutcomeSide, stop float64) PatternOutcomeEvaluationRequest {
	return PatternOutcomeEvaluationRequest{
		CandidateID: "candidate-1", DefinitionID: "head-shoulders", DefinitionVersion: 1,
		SignalConfirmedAt:  time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		DatasetFingerprint: FingerprintDataset([]byte("dataset")),
		Side:               side, StructuralStop: stop, StopResolverID: "structural-swing-v1",
		StopResolverVersion: 1, Policy: DefaultPatternOutcomePolicy(),
	}
}

func outcomeCandle(at time.Time, open, high, low, close float64) OutcomeCandle {
	return OutcomeCandle{OpenTime: at, Open: open, High: high, Low: low, Close: close, IsFinal: true, QualityStatus: "valid"}
}

func TestEvaluatePatternOutcomeLongSuccess(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt
	candles := []OutcomeCandle{
		outcomeCandle(start, 100, 101, 99, 100),
		outcomeCandle(start.Add(time.Hour), 100, 121, 99, 119),
	}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeSuccess || got.TargetPrice != 110 || got.CandlesExamined != 2 {
		t.Fatalf("unexpected outcome: %+v", got)
	}
}

func TestEvaluatePatternOutcomeShortSuccess(t *testing.T) {
	request := outcomeRequest(OutcomeSideShort, 105)
	start := request.SignalConfirmedAt
	candles := []OutcomeCandle{
		outcomeCandle(start, 100, 101, 99, 100),
		outcomeCandle(start.Add(time.Hour), 100, 101, 79, 81),
	}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeSuccess || got.TargetPrice != 90 {
		t.Fatalf("unexpected outcome: %+v", got)
	}
}

func TestEvaluatePatternOutcomeStopFirstWhenBothTouched(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt
	candles := []OutcomeCandle{outcomeCandle(start, 100, 111, 94, 105)}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeFailure {
		t.Fatalf("expected conservative failure, got %+v", got)
	}
}

func TestEvaluatePatternOutcomeOpeningGapPrecedesIntrabarRange(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt

	// A target-crossing open is the first observable event, even if the
	// later candle range also trades through the structural stop.
	targetGap := []OutcomeCandle{
		outcomeCandle(start, 100, 101, 99, 100),
		outcomeCandle(start.Add(time.Hour), 112, 115, 94, 108),
	}
	got, err := EvaluatePatternOutcome(request, targetGap, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeSuccess || got.ResolvedAt == nil || !got.ResolvedAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("expected target at open to resolve successfully, got %+v", got)
	}

	// Conversely, a stop-crossing open resolves as failure before a later
	// intrabar move could reach the target.
	stopGap := []OutcomeCandle{
		outcomeCandle(start, 100, 101, 99, 100),
		outcomeCandle(start.Add(time.Hour), 94, 112, 90, 105),
	}
	got, err = EvaluatePatternOutcome(request, stopGap, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeFailure || got.ResolvedAt == nil || !got.ResolvedAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("expected stop at open to resolve as failure, got %+v", got)
	}
}

func TestEvaluatePatternOutcomeGapAndInsufficientDataAreInconclusive(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt
	gap := []OutcomeCandle{
		outcomeCandle(start, 100, 101, 99, 100),
		outcomeCandle(start.Add(2*time.Hour), 100, 101, 99, 100),
	}
	got, err := EvaluatePatternOutcome(request, gap, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeInconclusive {
		t.Fatalf("expected gap to be inconclusive, got %+v", got)
	}

	short := []OutcomeCandle{outcomeCandle(start, 100, 101, 99, 100)}
	got, err = EvaluatePatternOutcome(request, short, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeInconclusive {
		t.Fatalf("expected short history to be inconclusive, got %+v", got)
	}
}

func TestEvaluatePatternOutcomeExpiredAfterTwentyCandles(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt
	candles := make([]OutcomeCandle, 20)
	for i := range candles {
		candles[i] = outcomeCandle(start.Add(time.Duration(i)*time.Hour), 100, 104, 96, 100)
	}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeExpired || got.CandlesExamined != 20 {
		t.Fatalf("expected expiry after 20 candles, got %+v", got)
	}
}

func TestEvaluatePatternOutcomeRejectsWrongSideStructuralStopAsInconclusive(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 100)
	start := request.SignalConfirmedAt
	candles := []OutcomeCandle{outcomeCandle(start, 100, 101, 99, 100)}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeInconclusive {
		t.Fatalf("expected invalid geometry to be inconclusive, got %+v", got)
	}
}

func TestEvaluatePatternOutcomeRequiresExactNextCandleOpen(t *testing.T) {
	request := outcomeRequest(OutcomeSideLong, 95)
	start := request.SignalConfirmedAt
	candles := []OutcomeCandle{outcomeCandle(start.Add(time.Hour), 100, 101, 99, 100)}
	got, err := EvaluatePatternOutcome(request, candles, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != OutcomeInconclusive {
		t.Fatalf("expected missing entry candle to be inconclusive, got %+v", got)
	}
}
