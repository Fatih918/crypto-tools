# Risk Assessment HTTP API

Version: v1

This API exposes immutable, explainable risk-assessment snapshots. It does not provide investment recommendations, safety verdicts, or probability estimates.

## Create a snapshot

`POST /api/v1/intelligence/risk-assessments`

Content type: `application/json`

The request body is limited to 1 MiB. Unknown JSON fields and trailing JSON values are rejected.

Required top-level fields:

- `id`: canonical UUID chosen by the caller; IDs are immutable and are not upserted.
- `asset_id`: canonical UUID of an existing canonical asset.
- `generated_at`: RFC 3339 timestamp.
- `policy`: versioned policy with weighted dimensions, required metrics, coverage thresholds, severity points, and explicit unavailable-evidence actions.
- `evidence`: evidence observations or explicit unavailable states.
- `metric_assessments`: metric-level assessments referencing evidence IDs.

Example:

```json
{
  "id": "54000000-0000-4000-8000-000000000001",
  "asset_id": "53000000-0000-4000-8000-000000000001",
  "generated_at": "2026-12-06T00:00:00Z",
  "policy": {
    "version": "policy-v1",
    "dimensions": [
      {
        "dimension": "contract",
        "weight_bps": 10000,
        "required_metrics": ["source_code_verified"],
        "minimum_coverage_bps": 10000
      }
    ],
    "minimum_overall_coverage_bps": 10000,
    "severity_points": {
      "informational": 0,
      "low": 2000,
      "medium": 4000,
      "high": 7000,
      "critical": 10000
    },
    "unavailable_evidence": {
      "missing": "exclude_from_dimension_score",
      "stale": "exclude_from_dimension_score",
      "unsupported": "exclude_from_dimension_score",
      "conflicted": "exclude_from_dimension_score"
    }
  },
  "evidence": [],
  "metric_assessments": []
}
```

Responses:

- `201 Created`: snapshot created and returned.
- `400 Bad Request`: malformed JSON, unknown fields, invalid identifiers, or invalid assessment inputs.
- `409 Conflict`: the snapshot ID already exists.
- `413 Content Too Large`: request body exceeds 1 MiB.
- `415 Unsupported Media Type`: content type is not application/json.
- `500 Internal Server Error`: persistence or evaluation failure.

## Read a snapshot

`GET /api/v1/intelligence/risk-assessments/{id}`

The ID must be a canonical UUID. The repository verifies the stored snapshot digest, schema version, indexed metadata, and deterministic evaluation before the API returns data.

Responses:

- `200 OK`: verified snapshot.
- `400 Bad Request`: invalid snapshot ID.
- `404 Not Found`: no snapshot exists for the ID.
- `500 Internal Server Error`: integrity verification or persistence failure.

## Response shape

Successful responses use a `data` envelope. The response exposes explicit snake_case fields including the snapshot ID, asset ID, schema version, timestamps, policy version, evaluation status, overall coverage, optional score, SHA-256 digest, policy, evidence, and metric assessments.

Scores are policy-defined risk-index basis points, not calibrated probabilities. A missing score is represented as JSON null; clients must not interpret it as zero.

## Operational notes

- Snapshot writes are append-only at the database layer.
- Repeating a create request with an existing ID returns conflict; no implicit replay or upsert occurs.
- Read operations verify integrity before returning a snapshot.
- The current API does not expose asset-history listing or pagination. That is a separate bounded-query increment.
