package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	intelligenceapp "github.com/Fatih918/crypto-tools/internal/application/intelligence"
	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const maxRiskAssessmentRequestBytes = 1 << 20

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type riskAssessmentCreator interface {
	Create(rctx interface{ Done() <-chan struct{} }, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error)
}

type riskAssessmentReader interface {
	Get(ctx interface{ Done() <-chan struct{} }, id string) (database.StoredRiskAssessmentSnapshot, error)
}

// RiskAssessmentHandler exposes immutable risk assessment snapshots through a
// versioned HTTP contract. The persistence reader verifies snapshot integrity.
type RiskAssessmentHandler struct {
	create func(*http.Request, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error)
	get    func(*http.Request, string) (database.StoredRiskAssessmentSnapshot, error)
}

func NewRiskAssessmentHandler(service *intelligenceapp.RiskAssessmentService, reader interface {
	Get(ctx interface{ Done() <-chan struct{} }, id string) (database.StoredRiskAssessmentSnapshot, error)
}) http.Handler {
	h := &RiskAssessmentHandler{}
	if service != nil {
		h.create = func(r *http.Request, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
			return service.Create(r.Context(), input)
		}
	}
	if reader != nil {
		h.get = func(r *http.Request, id string) (database.StoredRiskAssessmentSnapshot, error) {
			return reader.Get(r.Context(), id)
		}
	}
	return h
}

type createRiskAssessmentRequest struct {
	ID          string                         `json:"id"`
	AssetID     string                         `json:"asset_id"`
	GeneratedAt time.Time                      `json:"generated_at"`
	Policy      riskPolicyDTO                  `json:"policy"`
	Evidence    []riskEvidenceDTO              `json:"evidence"`
	Metrics     []riskMetricAssessmentDTO      `json:"metric_assessments"`
}

type riskPolicyDTO struct {
	Version                   string                    `json:"version"`
	Dimensions                []riskDimensionPolicyDTO  `json:"dimensions"`
	MinimumOverallCoverageBPS int                       `json:"minimum_overall_coverage_bps"`
	SeverityPoints            riskSeverityPointsDTO     `json:"severity_points"`
	UnavailableEvidence       riskUnavailablePolicyDTO  `json:"unavailable_evidence"`
}
type riskDimensionPolicyDTO struct {
	Dimension          string   `json:"dimension"`
	WeightBPS          int      `json:"weight_bps"`
	RequiredMetrics    []string `json:"required_metrics"`
	MinimumCoverageBPS int      `json:"minimum_coverage_bps"`
}
type riskSeverityPointsDTO struct {
	Informational int `json:"informational"`
	Low           int `json:"low"`
	Medium        int `json:"medium"`
	High          int `json:"high"`
	Critical      int `json:"critical"`
}
type riskUnavailablePolicyDTO struct {
	Missing     string `json:"missing"`
	Stale       string `json:"stale"`
	Unsupported string `json:"unsupported"`
	Conflicted  string `json:"conflicted"`
}
type riskEvidenceDTO struct {
	ID         string    `json:"id"`
	Category   string    `json:"category"`
	Metric     string    `json:"metric"`
	Status     string    `json:"status"`
	Value      string    `json:"value"`
	Unit       string    `json:"unit"`
	Source     string    `json:"source"`
	Reference  string    `json:"reference"`
	ObservedAt time.Time `json:"observed_at"`
	Reason     string    `json:"reason"`
}
type riskMetricAssessmentDTO struct {
	Dimension   string   `json:"dimension"`
	Metric      string   `json:"metric"`
	Status      string   `json:"status"`
	Severity    string   `json:"severity"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type riskAssessmentResponse struct {
	Data riskAssessmentDataDTO `json:"data"`
}
type riskAssessmentDataDTO struct {
	ID             string                   `json:"id"`
	AssetID        string                   `json:"asset_id"`
	SchemaVersion  int                      `json:"schema_version"`
	GeneratedAt    time.Time                `json:"generated_at"`
	CreatedAt      time.Time                `json:"created_at"`
	PolicyVersion  string                   `json:"policy_version"`
	Status         string                   `json:"status"`
	CoverageBPS    int                      `json:"overall_coverage_bps"`
	ScoreBPS       *int                     `json:"score_bps"`
	SHA256         string                   `json:"snapshot_sha256"`
	Policy         riskPolicyDTO            `json:"policy"`
	Evidence       []riskEvidenceDTO        `json:"evidence"`
	Metrics        []riskMetricAssessmentDTO `json:"metric_assessments"`
}

type apiError struct { Error string `json:"error"` }

func (h *RiskAssessmentHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/intelligence/risk-assessments":
		h.createSnapshot(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/intelligence/risk-assessments/"):
		h.getSnapshot(w, r)
	default:
		writeAPIJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
	}
}

func (h *RiskAssessmentHandler) createSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.create == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "risk_assessment_unavailable"})
		return
	}
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeAPIJSON(w, http.StatusUnsupportedMediaType, apiError{Error: "content_type_must_be_application_json"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRiskAssessmentRequestBytes)
	var request createRiskAssessmentRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeDecodeError(w, err)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "request_must_contain_one_json_value"})
		return
	}
	input, err := request.toInput()
	if err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid_risk_assessment_request"})
		return
	}
	created, err := h.create(r, input)
	if err != nil {
		switch {
		case errors.Is(err, intelligenceapp.ErrInvalidRiskAssessmentRequest), errors.Is(err, database.ErrInvalidRiskAssessmentSnapshot):
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid_risk_assessment_request"})
		case errors.Is(err, intelligenceapp.ErrRiskAssessmentAlreadyExists):
			writeAPIJSON(w, http.StatusConflict, apiError{Error: "risk_assessment_already_exists"})
		default:
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "risk_assessment_create_failed"})
		}
		return
	}
	writeAPIJSON(w, http.StatusCreated, riskAssessmentResponse{Data: toRiskAssessmentData(created)})
}

func (h *RiskAssessmentHandler) getSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.get == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "risk_assessment_unavailable"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/intelligence/risk-assessments/")
	if strings.Contains(id, "/") || !canonicalUUID.MatchString(id) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid_risk_assessment_id"})
		return
	}
	stored, err := h.get(r, id)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrRiskAssessmentSnapshotNotFound):
			writeAPIJSON(w, http.StatusNotFound, apiError{Error: "risk_assessment_not_found"})
		case errors.Is(err, database.ErrRiskAssessmentSnapshotIntegrity):
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "risk_assessment_integrity_check_failed"})
		default:
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "risk_assessment_read_failed"})
		}
		return
	}
	writeAPIJSON(w, http.StatusOK, riskAssessmentResponse{Data: toRiskAssessmentData(stored)})
}

func (r createRiskAssessmentRequest) toInput() (database.RiskAssessmentSnapshotInput, error) {
	if !canonicalUUID.MatchString(r.ID) || !canonicalUUID.MatchString(r.AssetID) || r.GeneratedAt.IsZero() {
		return database.RiskAssessmentSnapshotInput{}, fmt.Errorf("id, asset_id and generated_at are required and canonical")
	}
	policy := intelligence.RiskAssessmentPolicy{
		Version: r.Policy.Version, MinimumOverallCoverageBPS: r.Policy.MinimumOverallCoverageBPS,
		SeverityPoints: intelligence.SeverityPoints{Informational:r.Policy.SeverityPoints.Informational, Low:r.Policy.SeverityPoints.Low, Medium:r.Policy.SeverityPoints.Medium, High:r.Policy.SeverityPoints.High, Critical:r.Policy.SeverityPoints.Critical},
		UnavailableEvidence: intelligence.UnavailableEvidencePolicy{
			Missing: intelligence.UnavailableEvidenceAction(r.Policy.UnavailableEvidence.Missing),
			Stale: intelligence.UnavailableEvidenceAction(r.Policy.UnavailableEvidence.Stale),
			Unsupported: intelligence.UnavailableEvidenceAction(r.Policy.UnavailableEvidence.Unsupported),
			Conflicted: intelligence.UnavailableEvidenceAction(r.Policy.UnavailableEvidence.Conflicted),
		},
	}
	for _, d := range r.Policy.Dimensions {
		policy.Dimensions = append(policy.Dimensions, intelligence.RiskDimensionPolicy{
			Dimension: intelligence.RiskDimension(d.Dimension), WeightBPS:d.WeightBPS,
			RequiredMetrics:d.RequiredMetrics, MinimumCoverageBPS:d.MinimumCoverageBPS,
		})
	}
	evidence := make([]intelligence.Evidence, 0, len(r.Evidence))
	for _, e := range r.Evidence {
		evidence = append(evidence, intelligence.Evidence{
			ID:e.ID, Category:e.Category, Metric:e.Metric, Status:intelligence.EvidenceStatus(e.Status),
			Value:e.Value, Unit:e.Unit, Source:e.Source, Reference:e.Reference, ObservedAt:e.ObservedAt, Reason:e.Reason,
		})
	}
	metrics := make([]intelligence.MetricAssessment, 0, len(r.Metrics))
	for _, m := range r.Metrics {
		metrics = append(metrics, intelligence.MetricAssessment{
			Dimension:intelligence.RiskDimension(m.Dimension), Metric:m.Metric,
			Status:intelligence.EvidenceStatus(m.Status), Severity:intelligence.RiskSeverity(m.Severity),
			EvidenceIDs:m.EvidenceIDs,
		})
	}
	return database.RiskAssessmentSnapshotInput{ID:r.ID, AssetID:r.AssetID, GeneratedAt:r.GeneratedAt, Policy:policy, Evidence:evidence, Metrics:metrics}, nil
}

func toRiskAssessmentData(stored database.StoredRiskAssessmentSnapshot) riskAssessmentDataDTO {
	s := stored.Snapshot
	p := s.Policy
	result := riskAssessmentDataDTO{
		ID:stored.ID, AssetID:s.AssetID, SchemaVersion:s.SchemaVersion, GeneratedAt:s.GeneratedAt,
		CreatedAt:stored.CreatedAt, PolicyVersion:p.Version, Status:string(s.Evaluation.Status),
		CoverageBPS:s.Evaluation.OverallCoverageBPS, ScoreBPS:s.Evaluation.ScoreBPS,
		SHA256:fmt.Sprintf("%x", stored.SHA256),
		Policy:riskPolicyDTO{Version:p.Version, MinimumOverallCoverageBPS:p.MinimumOverallCoverageBPS,
			SeverityPoints:riskSeverityPointsDTO{Informational:p.SeverityPoints.Informational, Low:p.SeverityPoints.Low, Medium:p.SeverityPoints.Medium, High:p.SeverityPoints.High, Critical:p.SeverityPoints.Critical},
			UnavailableEvidence:riskUnavailablePolicyDTO{Missing:string(p.UnavailableEvidence.Missing), Stale:string(p.UnavailableEvidence.Stale), Unsupported:string(p.UnavailableEvidence.Unsupported), Conflicted:string(p.UnavailableEvidence.Conflicted)}},
		Evidence:make([]riskEvidenceDTO,0,len(s.Evidence)), Metrics:make([]riskMetricAssessmentDTO,0,len(s.MetricAssessments)),
	}
	for _, d := range p.Dimensions { result.Policy.Dimensions=append(result.Policy.Dimensions,riskDimensionPolicyDTO{Dimension:string(d.Dimension),WeightBPS:d.WeightBPS,RequiredMetrics:d.RequiredMetrics,MinimumCoverageBPS:d.MinimumCoverageBPS}) }
	for _, e := range s.Evidence { result.Evidence=append(result.Evidence,riskEvidenceDTO{ID:e.ID,Category:e.Category,Metric:e.Metric,Status:string(e.Status),Value:e.Value,Unit:e.Unit,Source:e.Source,Reference:e.Reference,ObservedAt:e.ObservedAt,Reason:e.Reason}) }
	for _, m := range s.MetricAssessments { result.Metrics=append(result.Metrics,riskMetricAssessmentDTO{Dimension:string(m.Dimension),Metric:m.Metric,Status:string(m.Status),Severity:string(m.Severity),EvidenceIDs:m.EvidenceIDs}) }
	return result
}

func isJSONContentType(value string) bool {
	mediaType := strings.TrimSpace(strings.Split(value, ";")[0])
	return strings.EqualFold(mediaType, "application/json")
}
func writeDecodeError(w http.ResponseWriter, err error) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) { writeAPIJSON(w,http.StatusRequestEntityTooLarge,apiError{Error:"request_body_too_large"}); return }
	writeAPIJSON(w,http.StatusBadRequest,apiError{Error:"invalid_json"})
}
func writeAPIJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type","application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
