export interface LineSeriesInputPoint {
  readonly label: string;
  readonly value: number;
}

export interface PlotPoint extends LineSeriesInputPoint {
  readonly x: number;
  readonly y: number;
}

export type PreparedLineSeries =
  | { readonly kind: "empty" }
  | { readonly kind: "invalid"; readonly reason: string }
  | { readonly kind: "ready"; readonly points: readonly PlotPoint[] };

export interface PlotDimensions {
  readonly width: number;
  readonly height: number;
  readonly padding: number;
}

/**
 * Converts untrusted chart input into bounded SVG coordinates.
 * This function performs presentation mapping only; it does not calculate
 * indicators, interpolate missing market data, or infer financial meaning.
 */
export function prepareLineSeries(
  input: readonly LineSeriesInputPoint[],
  dimensions: PlotDimensions,
): PreparedLineSeries {
  if (input.length === 0) {
    return { kind: "empty" };
  }

  if (
    !Number.isFinite(dimensions.width) ||
    !Number.isFinite(dimensions.height) ||
    !Number.isFinite(dimensions.padding) ||
    dimensions.width <= dimensions.padding * 2 ||
    dimensions.height <= dimensions.padding * 2 ||
    dimensions.padding < 0
  ) {
    return { kind: "invalid", reason: "Invalid chart dimensions." };
  }

  if (input.length < 2) {
    return { kind: "invalid", reason: "At least two points are required." };
  }

  if (
    input.some(
      (point) =>
        point.label.trim().length === 0 || !Number.isFinite(point.value),
    )
  ) {
    return { kind: "invalid", reason: "Series contains invalid points." };
  }

  const min = Math.min(...input.map((point) => point.value));
  const max = Math.max(...input.map((point) => point.value));
  const valueRange = max - min;
  const plotWidth = dimensions.width - dimensions.padding * 2;
  const plotHeight = dimensions.height - dimensions.padding * 2;

  const points = input.map((point, index): PlotPoint => {
    const normalized = valueRange === 0 ? 0.5 : (point.value - min) / valueRange;

    return {
      ...point,
      x: dimensions.padding + (index / (input.length - 1)) * plotWidth,
      y: dimensions.padding + (1 - normalized) * plotHeight,
    };
  });

  return { kind: "ready", points };
}
