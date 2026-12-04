import type { LineSeriesInputPoint } from "@/lib/visualization/line-series";

/**
 * Stable presentation fixture only. These values are not market observations,
 * prices, returns, or trading signals and must never feed production logic.
 */
export const visualizationPreviewFixture: readonly LineSeriesInputPoint[] = [
  { label: "Sample 01", value: 12 },
  { label: "Sample 02", value: 18 },
  { label: "Sample 03", value: 15 },
  { label: "Sample 04", value: 23 },
  { label: "Sample 05", value: 20 },
  { label: "Sample 06", value: 27 },
  { label: "Sample 07", value: 24 },
  { label: "Sample 08", value: 31 },
];
