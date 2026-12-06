package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	intelligenceapp "github.com/Fatih918/crypto-tools/internal/application/intelligence"
	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const validRequestBody = `{
	"id":"54000000-0000-4000-8000-000000000001",
	"asset_id":"53000000-0000-4000-8000-000000000001",
	"generated_at":"2026-12-06T00:00:00Z",
	"policy":{
		"version":"policy-v1",
		"dimensions":[{"dimension":"contract","weight_bps":10000,"required_metrics":["source_code_verified"],"minimum_coverage_bps":10000}],
		"minimum_overall_coverage_bps":10000,
		"severity_points":{"informational":0,"low":2000,"medium":4000,"high":7000,"critical":10000},
		"unavailable_evidence":{"missing":"exclude_from_dimension_score","stale":"exclude_from_dimension_score","unsupported":"exclude_from_dimension_score","conflicted":"exclude_from_dimension_score"}
	},
	"evidence":[],
	"metric_assessments":[]
}`

func TestRiskAssessmentCreateReturnsExplicitJSONContract(t *testing.T) {
	h := &RiskAssessmentHandler{
		create: func(_ *http.Request, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
			if input.ID != "54000000-0000-4000-8000-000000000001" || input.Policy.Version != "policy-v1" {
				t.Fatalf("unexpected mapped input: %+v", input)
			}
			return storedSnapshot(), nil
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/intelligence/risk-assessments", strings.NewReader(validRequestBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	data := response["data"].(map[string]any)
	for _, key := range []string{"id", "asset_id", "schema_version", "generated_at", "policy_version", "status", "overall_coverage_bps", "snapshot_sha256", "policy", "evidence", "metric_assessments"} {
		if _, exists := data[key]; !exists {
			t.Errorf("response missing %q: %s", key, rec.Body.String())
		}
	}
	if _, exists := data["Snapshot"]; exists {
		t.Fatal("response leaked Go-internal snapshot field names")
	}
}

func TestRiskAssessmentCreateRejectsMalformedRequests(t *testing.T) {
	tests := []struct {
		name, body, contentType string
		wantStatus              int
	}{
		{name: "invalid JSON", body: "{", contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: strings.TrimSuffix(validRequestBody, "}") + `, "unexpected":true}`, contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "multiple JSON values", body: validRequestBody + " {}", contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "wrong content type", body: validRequestBody, contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType},
		{name: "invalid UUID", body: strings.Replace(validRequestBody, "54000000-0000-4000-8000-000000000001", "not-a-uuid", 1), contentType: "application/json", wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := &RiskAssessmentHandler{create: func(*http.Request, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
				t.Fatal("create called for invalid request")
				return database.StoredRiskAssessmentSnapshot{}, nil
			}}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/intelligence/risk-assessments", strings.NewReader(test.body))
			req.Header.Set("Content-Type", test.contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != test.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, test.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestRiskAssessmentCreateEnforcesBodyLimit(t *testing.T) {
	h := &RiskAssessmentHandler{create: func(*http.Request, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		t.Fatal("create called for oversized body")
		return database.StoredRiskAssessmentSnapshot{}, nil
	}}
	body := bytes.NewReader([]byte(strings.Repeat(" ", maxRiskAssessmentRequestBytes+1)))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/intelligence/risk-assessments", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d want=413", rec.Code)
	}
}

func TestRiskAssessmentCreateMapsDomainErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "duplicate", err: intelligenceapp.ErrRiskAssessmentAlreadyExists, want: http.StatusConflict},
		{name: "internal", err: errors.New("database unavailable"), want: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := &RiskAssessmentHandler{create: func(*http.Request, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
				return database.StoredRiskAssessmentSnapshot{}, test.err
			}}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/intelligence/risk-assessments", strings.NewReader(validRequestBody))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, test.want, rec.Body.String())
			}
		})
	}
}

func TestRiskAssessmentGetValidatesIDAndMapsErrors(t *testing.T) {
	id := "54000000-0000-4000-8000-000000000001"
	t.Run("invalid id", func(t *testing.T) {
		h := &RiskAssessmentHandler{get: func(*http.Request, string) (database.StoredRiskAssessmentSnapshot, error) {
			t.Fatal("get called with invalid id")
			return database.StoredRiskAssessmentSnapshot{}, nil
		}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/intelligence/risk-assessments/not-a-uuid", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status=%d", rec.Code)
		}
	})
	t.Run("success", func(t *testing.T) {
		h := &RiskAssessmentHandler{get: func(_ *http.Request, got string) (database.StoredRiskAssessmentSnapshot, error) {
			if got != id {
				t.Fatalf("id=%q", got)
			}
			return storedSnapshot(), nil
		}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/intelligence/risk-assessments/"+id, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
	t.Run("not found", func(t *testing.T) {
		h := &RiskAssessmentHandler{get: func(*http.Request, string) (database.StoredRiskAssessmentSnapshot, error) {
			return database.StoredRiskAssessmentSnapshot{}, database.ErrRiskAssessmentSnapshotNotFound
		}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/intelligence/risk-assessments/"+id, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status=%d", rec.Code)
		}
	})
	t.Run("integrity failure", func(t *testing.T) {
		h := &RiskAssessmentHandler{get: func(*http.Request, string) (database.StoredRiskAssessmentSnapshot, error) {
			return database.StoredRiskAssessmentSnapshot{}, database.ErrRiskAssessmentSnapshotIntegrity
		}}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/intelligence/risk-assessments/"+id, nil))
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "integrity_check_failed") {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func storedSnapshot() database.StoredRiskAssessmentSnapshot {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	return database.StoredRiskAssessmentSnapshot{
		ID: "54000000-0000-4000-8000-000000000001",
		Snapshot: database.RiskAssessmentSnapshot{
			SchemaVersion: database.RiskAssessmentSnapshotSchemaVersion, AssetID: "53000000-0000-4000-8000-000000000001",
			GeneratedAt: now,
			Policy:      intelligence.RiskAssessmentPolicy{Version: "policy-v1", Dimensions: []intelligence.RiskDimensionPolicy{{Dimension: intelligence.DimensionContract, WeightBPS: 10000, RequiredMetrics: []string{"source_code_verified"}, MinimumCoverageBPS: 10000}}},
			Evaluation:  intelligence.RiskEvaluation{Status: intelligence.AssessmentInsufficientData, PolicyVersion: "policy-v1"},
		},
		CreatedAt: now,
	}
}
