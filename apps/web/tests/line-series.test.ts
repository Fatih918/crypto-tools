import assert from "node:assert/strict";
import test from "node:test";
import { prepareLineSeries } from "../lib/visualization/line-series.ts";

const dimensions = { width: 720, height: 260, padding: 24 };

test("returns an empty state for an empty series", () => {
  assert.deepEqual(prepareLineSeries([], dimensions), { kind: "empty" });
});

test("rejects a series with fewer than two points", () => {
  const result = prepareLineSeries([{ label: "Only", value: 1 }], dimensions);

  assert.deepEqual(result, {
    kind: "invalid",
    reason: "At least two points are required.",
  });
});

test("rejects non-finite values and blank labels", () => {
  assert.equal(
    prepareLineSeries(
      [
        { label: "A", value: 1 },
        { label: "B", value: Number.NaN },
      ],
      dimensions,
    ).kind,
    "invalid",
  );
  assert.equal(
    prepareLineSeries(
      [
        { label: " ", value: 1 },
        { label: "B", value: 2 },
      ],
      dimensions,
    ).kind,
    "invalid",
  );
});

test("maps a valid series into the configured plot bounds", () => {
  const result = prepareLineSeries(
    [
      { label: "A", value: 10 },
      { label: "B", value: 20 },
      { label: "C", value: 15 },
    ],
    dimensions,
  );

  assert.equal(result.kind, "ready");
  if (result.kind !== "ready") return;

  assert.deepEqual(
    result.points.map(({ x, y }) => ({ x, y })),
    [
      { x: 24, y: 236 },
      { x: 360, y: 24 },
      { x: 696, y: 130 },
    ],
  );
});

test("centers a constant-valued series instead of dividing by zero", () => {
  const result = prepareLineSeries(
    [
      { label: "A", value: 5 },
      { label: "B", value: 5 },
    ],
    dimensions,
  );

  assert.equal(result.kind, "ready");
  if (result.kind !== "ready") return;
  assert.deepEqual(result.points.map((point) => point.y), [130, 130]);
});

test("rejects invalid plot dimensions", () => {
  assert.equal(
    prepareLineSeries(
      [
        { label: "A", value: 1 },
        { label: "B", value: 2 },
      ],
      { width: 20, height: 20, padding: 12 },
    ).kind,
    "invalid",
  );
});
