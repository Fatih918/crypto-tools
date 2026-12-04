import {
  prepareLineSeries,
  type LineSeriesInputPoint,
} from "@/lib/visualization/line-series";

interface LineChartProps {
  readonly title: string;
  readonly description: string;
  readonly seriesLabel: string;
  readonly sourceLabel: string;
  readonly points: readonly LineSeriesInputPoint[];
}

const chartWidth = 720;
const chartHeight = 260;
const chartPadding = 24;

export function LineChart({
  title,
  description,
  seriesLabel,
  sourceLabel,
  points,
}: LineChartProps) {
  const prepared = prepareLineSeries(points, {
    width: chartWidth,
    height: chartHeight,
    padding: chartPadding,
  });

  return (
    <section className="visualization-card" aria-labelledby="line-chart-title">
      <div className="visualization-heading">
        <div>
          <p className="visualization-kicker">VISUALIZATION PREVIEW</p>
          <h3 id="line-chart-title">{title}</h3>
          <p className="visualization-description">{description}</p>
        </div>
        <span className="visualization-source">{sourceLabel}</span>
      </div>

      {prepared.kind === "empty" ? (
        <p className="visualization-state" role="status">
          No data available for this chart.
        </p>
      ) : prepared.kind === "invalid" ? (
        <p className="visualization-state" role="alert">
          Chart data cannot be displayed: {prepared.reason}
        </p>
      ) : (
        <>
          <div className="visualization-plot">
            <svg
              className="line-chart"
              viewBox={`0 0 ${chartWidth} ${chartHeight}`}
              role="img"
              aria-label={`${title}. ${seriesLabel}, ${prepared.points.length} data points.`}
              preserveAspectRatio="none"
            >
              {[0, 1, 2, 3].map((step) => {
                const y =
                  chartPadding +
                  (step / 3) * (chartHeight - chartPadding * 2);

                return (
                  <line
                    key={step}
                    x1={chartPadding}
                    x2={chartWidth - chartPadding}
                    y1={y}
                    y2={y}
                    className="chart-gridline"
                  />
                );
              })}
              <polyline
                points={prepared.points
                  .map((point) => `${point.x},${point.y}`)
                  .join(" ")}
                className="chart-series-line"
              />
              {prepared.points.map((point) => (
                <circle
                  key={point.label}
                  cx={point.x}
                  cy={point.y}
                  r="4"
                  className="chart-series-point"
                >
                  <title>{`${point.label}: ${point.value}`}</title>
                </circle>
              ))}
            </svg>
          </div>
          <div className="visualization-legend">
            <span className="legend-mark" aria-hidden="true" />
            <span>{seriesLabel}</span>
            <span>{prepared.points.length} points</span>
          </div>
        </>
      )}
    </section>
  );
}
