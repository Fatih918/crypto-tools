package backtest

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

func inverseHeadShouldersFixture(count int) []marketdata.Candle {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]marketdata.Candle, count)
	for i := range candles {
		openTime := start.Add(time.Duration(i) * time.Hour)
		candles[i] = marketdata.Candle{
			ID: fmt.Sprintf("candle-%02d", i), InstrumentID: "instrument-1",
			ProviderID: "binance", Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: openTime, CloseTime: openTime.Add(time.Hour - time.Millisecond),
			Open: "100", High: "101", Low: "99", Close: "100",
			Volume: "1", IsFinal: true, QualityStatus: "valid",
		}
	}
	candles[3].Low = "95"
	candles[6].High = "110"
	candles[9].Low = "90"
	candles[12].High = "111"
	candles[15].Low = "96"
	return candles
}

func inverseHeadShouldersManifest(candles []marketdata.Candle, parameters string) domain.BacktestRunManifest {
	return domain.BacktestRunManifest{
		RunID: "run-1",
		Input: domain.BacktestReproducibilityInput{
			Strategy: domain.StrategyConfiguration{
				Identity:         domain.StrategyIdentity{ID: InverseHeadShouldersStrategyID, Version: InverseHeadShouldersStrategyVersion},
				ImplementationID: InverseHeadShouldersImplementation,
				Parameters:       json.RawMessage(parameters),
			},
			Scopes: []domain.InstrumentScope{{
				InstrumentID: "instrument-1", VenueID: "binance", MarketType: "spot", Timeframe: "1h",
			}},
			Range: domain.EvaluationRange{Start: candles[0].OpenTime, End: candles[len(candles)-1].OpenTime.Add(time.Hour)},
		},
	}
}

func TestInverseHeadShouldersV1EmitsValidatedNextOpenSignal(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"

	executor := NewInverseHeadShouldersV1Executor()
	signals, err := executor.Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{"left_bars":2,"right_bars":2}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 1 {
		t.Fatalf("signals = %d, want 1: %+v", len(signals), signals)
	}
	if signals[0].Side != domain.OutcomeSideLong {
		t.Fatalf("signal side = %q, want long", signals[0].Side)
	}
	if signals[0].StructuralStop != "96" {
		t.Fatalf("structural stop = %q, want exact right-shoulder low 96", signals[0].StructuralStop)
	}
	if !signals[0].ConfirmedAt.Equal(candles[19].OpenTime) {
		t.Fatalf("execution timestamp = %s, want next candle open %s", signals[0].ConfirmedAt, candles[19].OpenTime)
	}
	if !signals[0].FeatureRangeStart.Equal(candles[1].OpenTime) {
		t.Fatalf("feature range start = %s, want first swing left-context candle %s", signals[0].FeatureRangeStart, candles[1].OpenTime)
	}
	if !signals[0].FeatureRangeEnd.Equal(candles[18].CloseTime) ||
		!signals[0].AvailableAt.Equal(candles[18].CloseTime) {
		t.Fatalf("feature range end/availability = %s/%s, want breakout close %s",
			signals[0].FeatureRangeEnd, signals[0].AvailableAt, candles[18].CloseTime)
	}
}

func TestInverseHeadShouldersV1DoesNotEmitBeforeBreakout(t *testing.T) {
	candles := inverseHeadShouldersFixture(18)
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want none before breakout", signals)
	}
}

func TestInverseHeadShouldersV1InvalidationPrecedesSameCandleBreakout(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "100", "114", "90", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want invalidation to take precedence", signals)
	}
}

func TestInverseHeadShouldersV1RejectsWickOnlyBreakout(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "100", "113", "99", "111"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "112", "114", "111", "112"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want wick-only breakout rejected", signals)
	}
}

func TestInverseHeadShouldersV1RejectsShoulderMismatch(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[15].Low = "100"
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want mismatched shoulder rejected", signals)
	}
}

func TestInverseHeadShouldersV1RejectsBreakoutOutsideTwentyBarWindow(t *testing.T) {
	candles := inverseHeadShouldersFixture(41)
	candles[38].Open, candles[38].High, candles[38].Low, candles[38].Close = "115", "117", "114", "116"
	candles[39].Open, candles[39].High, candles[39].Low, candles[39].Close = "116", "118", "115", "117"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want breakout after 20-bar window rejected", signals)
	}
}

func TestInverseHeadShouldersV1RequiresFixedSwingParameters(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	_, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{"left_bars":3,"right_bars":2}`),
		Candles:  candles,
	})
	if err == nil {
		t.Fatal("Execute() error = nil, want fixed parameter rejection")
	}
}

func TestInverseHeadShouldersV1IsDeterministic(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"
	input := StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	}
	executor := NewInverseHeadShouldersV1Executor()
	first, err := executor.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("first Execute() error = %v", err)
	}
	second, err := executor.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("second Execute() error = %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated outputs differ: first=%+v second=%+v", first, second)
	}
}

func TestInverseHeadShouldersV1HonorsCancellation(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewInverseHeadShouldersV1Executor().Execute(ctx, StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err == nil {
		t.Fatal("Execute() error = nil, want context cancellation")
	}
}

func TestInverseHeadShouldersV1AcceptsBreakoutOnTwentiethWaitBar(t *testing.T) {
	candles := inverseHeadShouldersFixture(40)
	candles[37].Open, candles[37].High, candles[37].Low, candles[37].Close = "115", "117", "114", "116"
	candles[38].Open, candles[38].High, candles[38].Low, candles[38].Close = "116", "118", "115", "117"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 1 {
		t.Fatalf("signals = %d, want breakout on exactly the twentieth wait candle", len(signals))
	}
	if !signals[0].ConfirmedAt.Equal(candles[38].OpenTime) {
		t.Fatalf("execution time = %s, want next candle open %s", signals[0].ConfirmedAt, candles[38].OpenTime)
	}
}

func TestInverseHeadShouldersV1RejectsBreakoutWithoutNextCandle(t *testing.T) {
	candles := inverseHeadShouldersFixture(19)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want no entry without the exact next candle", signals)
	}
}

func TestInverseHeadShouldersV1RejectsShallowAndDeepHead(t *testing.T) {
	for _, headLow := range []string{"94.5", "70"} {
		t.Run(headLow, func(t *testing.T) {
			candles := inverseHeadShouldersFixture(22)
			candles[9].Low = headLow
			candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
			candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"
			signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
				Manifest: inverseHeadShouldersManifest(candles, `{}`),
				Candles:  candles,
			})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(signals) != 0 {
				t.Fatalf("signals = %+v, want head depth %s rejected", signals, headLow)
			}
		})
	}
}

func TestInterpolatedNecklineSupportsRisingFallingAndFlatLines(t *testing.T) {
	tests := []struct {
		name string
		n1   string
		n2   string
		want string
	}{
		{name: "rising", n1: "100", n2: "110", want: "105"},
		{name: "falling", n1: "110", n2: "100", want: "105"},
		{name: "flat", n1: "100", n2: "100", want: "100"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			n1, _ := new(big.Rat).SetString(test.n1)
			n2, _ := new(big.Rat).SetString(test.n2)
			got, err := interpolatedNeckline(n1, n2, 5, 10)
			if err != nil {
				t.Fatalf("interpolatedNeckline() error = %v", err)
			}
			want, _ := new(big.Rat).SetString(test.want)
			if got.Cmp(want) != 0 {
				t.Fatalf("neckline = %s, want %s", got.RatString(), want.RatString())
			}
		})
	}
}

func TestInverseHeadShouldersV1RejectsImplementationIdentityMismatch(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	manifest := inverseHeadShouldersManifest(candles, `{}`)
	manifest.Input.Strategy.ImplementationID = "inverse-head-shoulders.v0"
	_, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: manifest,
		Candles:  candles,
	})
	if err == nil {
		t.Fatal("Execute() error = nil, want implementation identity mismatch")
	}
}

func TestInverseHeadShouldersV1RejectsEntryAtOrBelowStructuralStop(t *testing.T) {
	candles := inverseHeadShouldersFixture(22)
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "95", "97", "94", "96"
	signals, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
		Manifest: inverseHeadShouldersManifest(candles, `{}`),
		Candles:  candles,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(signals) != 0 {
		t.Fatalf("signals = %+v, want entry at/below right-shoulder stop rejected", signals)
	}
}

func TestInverseHeadShouldersV1RejectsGapsAndNonFinalCandles(t *testing.T) {
	tests := []struct {
		name   string
		mutate func([]marketdata.Candle)
	}{
		{
			name: "gap",
			mutate: func(candles []marketdata.Candle) {
				for i := 10; i < len(candles); i++ {
					candles[i].OpenTime = candles[i].OpenTime.Add(time.Hour)
					candles[i].CloseTime = candles[i].CloseTime.Add(time.Hour)
				}
			},
		},
		{
			name: "provisional",
			mutate: func(candles []marketdata.Candle) {
				candles[18].IsFinal = false
			},
		},
		{
			name: "suspect quality",
			mutate: func(candles []marketdata.Candle) {
				candles[18].QualityStatus = "suspect"
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candles := inverseHeadShouldersFixture(22)
			test.mutate(candles)
			_, err := NewInverseHeadShouldersV1Executor().Execute(context.Background(), StrategyExecutionInput{
				Manifest: inverseHeadShouldersManifest(candles, `{}`),
				Candles:  candles,
			})
			if err == nil {
				t.Fatal("Execute() error = nil, want invalid dataset rejected")
			}
		})
	}
}
