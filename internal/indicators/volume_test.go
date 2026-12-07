package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func volumeCandles(closes, volumes []float64) []Candle {
	candles := closePriceCandles(closes...)
	for i := range candles {
		candles[i].Volume = volumes[i]
	}
	return candles
}

func TestCalculateVolumeSMAUsesDeclaredUnitAndRollingWindow(t *testing.T) {
	candles := volumeCandles(
		[]float64{10, 11, 12, 11, 13},
		[]float64{100, 200, 300, 400, 500},
	)
	series, err := CalculateVolumeSMA(candles, time.Hour, 3, VolumeUnitQuote)
	if err != nil {
		t.Fatalf("CalculateVolumeSMA() error = %v", err)
	}
	if series.Indicator != "volume_sma_quote" || series.Parameters["period"] != 3 {
		t.Fatalf("unexpected volume SMA metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertValue(t, series.Points[2], 200)
	assertValue(t, series.Points[3], 300)
	assertValue(t, series.Points[4], 400)
}

func TestVolumeSMAUnitAndPeriodOne(t *testing.T) {
	candles := volumeCandles([]float64{10, 11}, []float64{7, 9})
	series, err := CalculateVolumeSMA(candles, time.Hour, 1, VolumeUnitBase)
	if err != nil {
		t.Fatalf("CalculateVolumeSMA() error = %v", err)
	}
	if series.Indicator != "volume_sma_base" {
		t.Fatalf("indicator = %q, want volume_sma_base", series.Indicator)
	}
	assertValue(t, series.Points[0], 7)
	assertValue(t, series.Points[1], 9)

	short, err := CalculateVolumeSMA(candles, time.Hour, 3, VolumeUnitBase)
	if err != nil {
		t.Fatalf("CalculateVolumeSMA() insufficient data error = %v", err)
	}
	for _, point := range short.Points {
		assertWarmup(t, point)
	}
}

func TestCalculateOBVTracksCloseDirection(t *testing.T) {
	candles := volumeCandles(
		[]float64{10, 11, 11, 9, 12},
		[]float64{100, 110, 120, 130, 140},
	)
	series, err := CalculateOBV(candles, time.Hour, VolumeUnitBase)
	if err != nil {
		t.Fatalf("CalculateOBV() error = %v", err)
	}
	if series.Indicator != "obv_base" || len(series.Parameters) != 0 {
		t.Fatalf("unexpected OBV metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertValue(t, series.Points[1], 110)
	assertValue(t, series.Points[2], 110)
	assertValue(t, series.Points[3], -20)
	assertValue(t, series.Points[4], 120)
}

func TestVolumeIndicatorsRejectInvalidUnitAndCandles(t *testing.T) {
	candles := closePriceCandles(10, 11)
	if _, err := CalculateVolumeSMA(candles, time.Hour, 2, "unknown"); err == nil {
		t.Fatal("VolumeSMA must reject unknown volume unit")
	}
	if _, err := CalculateOBV(candles, time.Hour, "unknown"); err == nil {
		t.Fatal("OBV must reject unknown volume unit")
	}
	if _, err := CalculateVolumeSMA(candles, 0, 2, VolumeUnitBase); err == nil {
		t.Fatal("VolumeSMA must reject non-positive interval")
	}
	if _, err := CalculateOBV(candles, 0, VolumeUnitQuote); err == nil {
		t.Fatal("OBV must reject non-positive interval")
	}
}

func TestVolumeIndicatorsRejectNonFiniteCalculations(t *testing.T) {
	max := math.MaxFloat64
	overflowing := volumeCandles([]float64{10, 11, 12}, []float64{max, max, max})
	if _, err := CalculateVolumeSMA(overflowing, time.Hour, 2, VolumeUnitBase); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("CalculateVolumeSMA() error = %v, want non-finite calculation error", err)
	}
	if _, err := CalculateOBV(overflowing, time.Hour, VolumeUnitQuote); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("CalculateOBV() error = %v, want non-finite calculation error", err)
	}
}

func TestVolumeIndicatorsPreserveTimestampAlignment(t *testing.T) {
	candles := volumeCandles([]float64{10, 12, 11}, []float64{5, 7, 9})
	for _, calculate := range []struct {
		name string
		run  func() (IndicatorSeries, error)
	}{
		{name: "volume SMA", run: func() (IndicatorSeries, error) {
			return CalculateVolumeSMA(candles, time.Hour, 2, VolumeUnitQuote)
		}},
		{name: "OBV", run: func() (IndicatorSeries, error) {
			return CalculateOBV(candles, time.Hour, VolumeUnitQuote)
		}},
	} {
		t.Run(calculate.name, func(t *testing.T) {
			series, err := calculate.run()
			if err != nil {
				t.Fatalf("calculation error = %v", err)
			}
			for i, point := range series.Points {
				if !point.OpenTime.Equal(candles[i].OpenTime) {
					t.Errorf("point %d timestamp = %s, want %s", i, point.OpenTime, candles[i].OpenTime)
				}
				for key, value := range point.Values {
					if math.IsNaN(value) || math.IsInf(value, 0) {
						t.Errorf("point %d value %q is not finite: %v", i, key, value)
					}
				}
			}
		})
	}
}
