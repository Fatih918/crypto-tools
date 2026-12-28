package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

const (
	ParameterSensitivitySchemaVersion = 1
	MaxSensitivityDimensions          = 8
	MaxSensitivityCandidates          = 16
)

type SensitivityDirection string

const (
	SensitivityLower SensitivityDirection = "lower"
	SensitivityUpper SensitivityDirection = "upper"
)

// ParameterSensitivityDimension declares one explicit positive numeric step.
// Values are generated one factor at a time; the selected baseline is not rerun.
type ParameterSensitivityDimension struct {
	Name string `json:"name"`
	Step string `json:"step"`
}

type SensitivityBaselineReference struct {
	TrialID              string `json:"trial_id"`
	TrialOrdinal         int    `json:"trial_ordinal"`
	ParameterFingerprint string `json:"parameter_fingerprint"`
	ValidationRunID      string `json:"validation_run_id"`
	ResultFingerprint    string `json:"result_fingerprint"`
	InputFingerprint     string `json:"input_fingerprint"`
}

type ParameterSensitivityCandidate struct {
	ID                   string               `json:"id"`
	Ordinal              int                  `json:"ordinal"`
	ParameterName        string               `json:"parameter_name"`
	Direction            SensitivityDirection `json:"direction"`
	Parameters           json.RawMessage      `json:"parameters"`
	ParameterFingerprint string               `json:"parameter_fingerprint"`
	InputFingerprint     string               `json:"input_fingerprint"`
}

type ParameterSensitivityPlan struct {
	SchemaVersion                int                             `json:"schema_version"`
	SourcePlanFingerprint        string                          `json:"source_plan_fingerprint"`
	SelectionArtifactFingerprint string                          `json:"selection_artifact_fingerprint"`
	DatasetFingerprint           string                          `json:"dataset_fingerprint"`
	Strategy                     backtest.StrategyIdentity       `json:"strategy"`
	ImplementationID             string                          `json:"implementation_id"`
	ValidationRange              backtest.EvaluationRange        `json:"validation_range"`
	Baseline                     SensitivityBaselineReference    `json:"baseline"`
	Dimensions                   []ParameterSensitivityDimension `json:"dimensions"`
	Candidates                   []ParameterSensitivityCandidate `json:"candidates"`
	Fingerprint                  string                          `json:"fingerprint"`
}

// BuildParameterSensitivityPlan creates a deterministic one-factor-at-a-time
// neighborhood around the validation-selected candidate. It never reads or
// evaluates the final-test partition and never changes non-parameter inputs.
func BuildParameterSensitivityPlan(
	plan Plan,
	artifact SelectionArtifact,
	definition strategy.Definition,
	dimensions []ParameterSensitivityDimension,
) (ParameterSensitivityPlan, error) {
	if err := ValidateSelectionArtifact(artifact, plan); err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selection artifact: %v", ErrInvalidExperiment, err)
	}
	if err := definition.Validate(); err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: strategy definition: %v", ErrInvalidExperiment, err)
	}
	if definition.Identity != plan.Strategy || definition.ImplementationID != plan.ImplementationID {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: strategy definition does not match immutable plan", ErrInvalidExperiment)
	}
	if err := plan.Limits.Validate(); err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: resource limits: %v", ErrInvalidExperiment, err)
	}
	if len(dimensions) == 0 || len(dimensions) > MaxSensitivityDimensions {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity dimensions must be between 1 and %d", ErrInvalidExperiment, MaxSensitivityDimensions)
	}
	if artifact.Selection.SelectedTrialID == "" {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selection artifact has no selected baseline", ErrInvalidExperiment)
	}

	var baselineTrial *Trial
	for index := range plan.Trials {
		if plan.Trials[index].ID == artifact.Selection.SelectedTrialID {
			baselineTrial = &plan.Trials[index]
			break
		}
	}
	if baselineTrial == nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selected baseline trial is missing from immutable plan", ErrInvalidExperiment)
	}
	var baselineDecision *SelectionDecision
	for index := range artifact.Selection.Decisions {
		if artifact.Selection.Decisions[index].TrialID == artifact.Selection.SelectedTrialID {
			baselineDecision = &artifact.Selection.Decisions[index]
			break
		}
	}
	if baselineDecision == nil || !baselineDecision.Eligible || baselineDecision.Status != TrialSucceeded {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selected baseline is not an eligible successful candidate", ErrInvalidExperiment)
	}
	var baselineReference *SelectionCandidateReference
	for index := range artifact.Candidates {
		if artifact.Candidates[index].TrialID == artifact.Selection.SelectedTrialID {
			baselineReference = &artifact.Candidates[index]
			break
		}
	}
	if baselineReference == nil || baselineReference.Validation == nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selected baseline has no validation evidence reference", ErrInvalidExperiment)
	}

	var validationPartition *LeakageSafePartition
	for index := range artifact.LeakageSafeSplit.Partitions {
		if artifact.LeakageSafeSplit.Partitions[index].Name == PartitionValidation {
			validationPartition = &artifact.LeakageSafeSplit.Partitions[index]
			break
		}
	}
	if validationPartition == nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: leakage-safe validation partition is missing", ErrInvalidExperiment)
	}

	baselineInput, err := plan.InputForTrial(baselineTrial.Ordinal)
	if err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: reconstruct selected baseline: %v", ErrInvalidExperiment, err)
	}
	baselineInput.Range = validationPartition.UsableRange
	baselineInputFingerprint, err := backtest.FingerprintBacktestInput(baselineInput)
	if err != nil || baselineInputFingerprint != baselineReference.Validation.InputFingerprint {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: selected baseline validation input does not match immutable evidence", ErrInvalidExperiment)
	}

	parameterDefinitions := make(map[string]strategy.ParameterDefinition, len(definition.Parameters))
	for _, parameter := range definition.Parameters {
		parameterDefinitions[parameter.Name] = parameter
	}
	canonicalDimensions := append([]ParameterSensitivityDimension(nil), dimensions...)
	sort.Slice(canonicalDimensions, func(i, j int) bool { return canonicalDimensions[i].Name < canonicalDimensions[j].Name })
	seenDimensions := make(map[string]struct{}, len(canonicalDimensions))
	for _, dimension := range canonicalDimensions {
		if strings.TrimSpace(dimension.Name) != dimension.Name || dimension.Name == "" {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity parameter name is not canonical", ErrInvalidExperiment)
		}
		if _, exists := seenDimensions[dimension.Name]; exists {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: duplicate sensitivity parameter %q", ErrInvalidExperiment, dimension.Name)
		}
		seenDimensions[dimension.Name] = struct{}{}
		parameter, exists := parameterDefinitions[dimension.Name]
		if !exists {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: unknown sensitivity parameter %q", ErrInvalidExperiment, dimension.Name)
		}
		if parameter.Type != strategy.ParameterInteger && parameter.Type != strategy.ParameterNumber {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity parameter %q must be numeric", ErrInvalidExperiment, dimension.Name)
		}
		step, ok := new(big.Rat).SetString(dimension.Step)
		if len(dimension.Step) == 0 || len(dimension.Step) > 64 || !ok || step.Sign() <= 0 || canonicalSensitivityDecimal(step) != dimension.Step {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity step for %q must be a positive canonical decimal", ErrInvalidExperiment, dimension.Name)
		}
		if parameter.Type == strategy.ParameterInteger && !step.IsInt() {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: integer sensitivity parameter %q requires an integer step", ErrInvalidExperiment, dimension.Name)
		}
	}

	baseParameters, err := decodeJSONObject(baselineTrial.Parameters)
	if err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: decode selected baseline parameters: %v", ErrInvalidExperiment, err)
	}
	baseParameterFingerprint := baselineTrial.ParameterFingerprint
	candidates := make([]ParameterSensitivityCandidate, 0, len(canonicalDimensions)*2)
	seenFingerprints := map[string]struct{}{baseParameterFingerprint: {}}
	for _, dimension := range canonicalDimensions {
		parameter := parameterDefinitions[dimension.Name]
		rawBase, exists := baseParameters[dimension.Name]
		if !exists {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: selected baseline is missing parameter %q", ErrInvalidExperiment, dimension.Name)
		}
		baseValue, ok := new(big.Rat).SetString(string(rawBase))
		if !ok {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: baseline parameter %q is not numeric", ErrInvalidExperiment, dimension.Name)
		}
		step, _ := new(big.Rat).SetString(dimension.Step)
		validNeighbors := 0
		for _, direction := range []struct {
			name string
			sign int64
		}{{name: string(SensitivityLower), sign: -1}, {name: string(SensitivityUpper), sign: 1}} {
			delta := new(big.Rat).Mul(step, new(big.Rat).SetInt64(direction.sign))
			neighbor := new(big.Rat).Add(new(big.Rat).Set(baseValue), delta)
			if parameter.Type == strategy.ParameterInteger && !neighbor.IsInt() {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: integer neighbor for %q is not integral", ErrInvalidExperiment, dimension.Name)
			}
			if !sensitivityValueWithinBounds(parameter, neighbor) {
				continue
			}
			neighborJSON, err := formatSensitivityDecimal(neighbor)
			if err != nil {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: format neighbor for %q: %v", ErrInvalidExperiment, dimension.Name, err)
			}
			updated := make(map[string]json.RawMessage, len(baseParameters))
			for name, value := range baseParameters {
				updated[name] = append(json.RawMessage(nil), value...)
			}
			updated[dimension.Name] = json.RawMessage(neighborJSON)
			encoded, err := json.Marshal(updated)
			if err != nil {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: encode neighbor parameters: %v", ErrInvalidExperiment, err)
			}
			normalized, parameterFingerprint, err := definition.NormalizeParameters(encoded)
			if err != nil {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: normalize neighbor %q: %v", ErrInvalidExperiment, dimension.Name, err)
			}
			if _, duplicate := seenFingerprints[parameterFingerprint]; duplicate {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity grid creates duplicate parameter configuration", ErrInvalidExperiment)
			}
			seenFingerprints[parameterFingerprint] = struct{}{}
			input, err := cloneBacktestInput(baselineInput)
			if err != nil {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: clone baseline input: %v", ErrInvalidExperiment, err)
			}
			input.Strategy.Parameters = normalized
			inputFingerprint, err := backtest.FingerprintBacktestInput(input)
			if err != nil {
				return ParameterSensitivityPlan{}, fmt.Errorf("%w: fingerprint sensitivity input: %v", ErrInvalidExperiment, err)
			}
			candidates = append(candidates, ParameterSensitivityCandidate{
				Ordinal:              len(candidates),
				ParameterName:        dimension.Name,
				Direction:            SensitivityDirection(direction.name),
				Parameters:           append(json.RawMessage(nil), normalized...),
				ParameterFingerprint: parameterFingerprint,
				InputFingerprint:     inputFingerprint,
			})
			validNeighbors++
		}
		if validNeighbors == 0 {
			return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity step for %q produces no in-bound neighbor", ErrInvalidExperiment, dimension.Name)
		}
	}
	if len(candidates) == 0 || len(candidates) > MaxSensitivityCandidates || len(candidates) > plan.Limits.MaxTrials {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity candidate count %d exceeds configured bounds", ErrExperimentTooLarge, len(candidates))
	}
	if plan.DatasetCandleCount > 0 && int64(len(candidates)) > plan.Limits.MaxTotalCandles/plan.DatasetCandleCount {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: sensitivity plan exceeds total candle evaluation budget", ErrExperimentTooLarge)
	}

	result := ParameterSensitivityPlan{
		SchemaVersion:                ParameterSensitivitySchemaVersion,
		SourcePlanFingerprint:        plan.Fingerprint,
		SelectionArtifactFingerprint: artifact.Fingerprint,
		DatasetFingerprint:           plan.DatasetFingerprint,
		Strategy:                     plan.Strategy,
		ImplementationID:             plan.ImplementationID,
		ValidationRange:              validationPartition.UsableRange,
		Baseline: SensitivityBaselineReference{
			TrialID:              baselineTrial.ID,
			TrialOrdinal:         baselineTrial.Ordinal,
			ParameterFingerprint: baselineTrial.ParameterFingerprint,
			ValidationRunID:      baselineReference.Validation.RunID,
			ResultFingerprint:    baselineReference.Validation.ResultFingerprint,
			InputFingerprint:     baselineReference.Validation.InputFingerprint,
		},
		Dimensions: canonicalDimensions,
		Candidates: candidates,
	}
	for index := range result.Candidates {
		candidate := &result.Candidates[index]
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", plan.Fingerprint, artifact.Fingerprint, candidate.Ordinal, candidate.InputFingerprint)))
		candidate.ID = "sensitivity_" + hex.EncodeToString(sum[:16])
	}
	fingerprint, err := fingerprintParameterSensitivityPlan(result)
	if err != nil {
		return ParameterSensitivityPlan{}, fmt.Errorf("%w: fingerprint sensitivity plan: %v", ErrInvalidExperiment, err)
	}
	result.Fingerprint = fingerprint
	return result, nil
}

// ValidateParameterSensitivityPlan rebuilds the complete domain artifact from
// the immutable source plan, selection evidence, strategy definition, and its
// declared numeric steps. It rejects a self-consistent but semantically altered payload.
func ValidateParameterSensitivityPlan(
	got ParameterSensitivityPlan,
	parent Plan,
	artifact SelectionArtifact,
	definition strategy.Definition,
) error {
	expected, err := BuildParameterSensitivityPlan(parent, artifact, definition, got.Dimensions)
	if err != nil {
		return err
	}
	if expected.Fingerprint != got.Fingerprint {
		return fmt.Errorf("%w: sensitivity plan does not match its immutable sources", ErrInvalidExperiment)
	}
	return nil
}

// InputForCandidate reconstructs an exact M13 input using the immutable parent
// plan and the validation range frozen into this sensitivity plan.
func (p ParameterSensitivityPlan) InputForCandidate(parent Plan, ordinal int) (backtest.BacktestReproducibilityInput, error) {
	if p.SchemaVersion != ParameterSensitivitySchemaVersion || p.SourcePlanFingerprint != parent.Fingerprint ||
		p.DatasetFingerprint != parent.DatasetFingerprint || p.Strategy != parent.Strategy ||
		p.ImplementationID != parent.ImplementationID {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity plan source identity mismatch", ErrInvalidExperiment)
	}
	fingerprint, err := fingerprintParameterSensitivityPlan(p)
	if err != nil || fingerprint != p.Fingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity plan fingerprint mismatch", ErrInvalidExperiment)
	}
	if len(p.Candidates) == 0 || len(p.Candidates) > MaxSensitivityCandidates {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate count is invalid", ErrInvalidExperiment)
	}
	if ordinal < 0 || ordinal >= len(p.Candidates) || p.Candidates[ordinal].Ordinal != ordinal {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate ordinal %d not found", ErrInvalidExperiment, ordinal)
	}
	if !validSensitivityDigest(p.Baseline.ParameterFingerprint) ||
		!validSensitivityDigest(p.Baseline.ResultFingerprint) ||
		!validSensitivityDigest(p.Baseline.InputFingerprint) {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity baseline fingerprints are invalid", ErrInvalidExperiment)
	}
	for index, item := range p.Candidates {
		if item.Ordinal != index || item.ID == "" || item.ParameterName == "" ||
			(item.Direction != SensitivityLower && item.Direction != SensitivityUpper) ||
			!validSensitivityDigest(item.ParameterFingerprint) || !validSensitivityDigest(item.InputFingerprint) {
			return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate %d identity is invalid", ErrInvalidExperiment, index)
		}
		canonical, canonicalErr := canonicalizeJSON(item.Parameters)
		if canonicalErr != nil || string(canonical) != string(item.Parameters) {
			return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate %d parameters are not canonical", ErrInvalidExperiment, index)
		}
		sum := sha256.Sum256(canonical)
		if hex.EncodeToString(sum[:]) != item.ParameterFingerprint {
			return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate %d parameter fingerprint mismatch", ErrInvalidExperiment, index)
		}
		expectedID := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", p.SourcePlanFingerprint, p.SelectionArtifactFingerprint, item.Ordinal, item.InputFingerprint)))
		if item.ID != "sensitivity_"+hex.EncodeToString(expectedID[:16]) {
			return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate %d ID mismatch", ErrInvalidExperiment, index)
		}
	}
	var sourceTrial *Trial
	for index := range parent.Trials {
		if parent.Trials[index].Ordinal == p.Baseline.TrialOrdinal {
			sourceTrial = &parent.Trials[index]
			break
		}
	}
	if sourceTrial == nil || sourceTrial.ID != p.Baseline.TrialID ||
		sourceTrial.ParameterFingerprint != p.Baseline.ParameterFingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity baseline trial binding mismatch", ErrInvalidExperiment)
	}
	baseline, err := parent.InputForTrial(p.Baseline.TrialOrdinal)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: reconstruct sensitivity baseline: %v", ErrInvalidExperiment, err)
	}
	baseline.Range = p.ValidationRange
	baselineFingerprint, err := backtest.FingerprintBacktestInput(baseline)
	if err != nil || baselineFingerprint != p.Baseline.InputFingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity baseline validation input fingerprint mismatch", ErrInvalidExperiment)
	}
	candidate := p.Candidates[ordinal]
	input, err := cloneBacktestInput(baseline)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: clone sensitivity input: %v", ErrInvalidExperiment, err)
	}
	canonicalParameters, err := canonicalizeJSON(candidate.Parameters)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: canonicalize sensitivity parameters: %v", ErrInvalidExperiment, err)
	}
	input.Strategy.Parameters = canonicalParameters
	if err := input.Validate(); err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: reconstructed sensitivity input: %v", ErrInvalidExperiment, err)
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil || inputFingerprint != candidate.InputFingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: sensitivity candidate input fingerprint mismatch", ErrInvalidExperiment)
	}
	return input, nil
}

func fingerprintParameterSensitivityPlan(plan ParameterSensitivityPlan) (string, error) {
	plan.Fingerprint = ""
	payload, err := json.Marshal(plan)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func sensitivityValueWithinBounds(parameter strategy.ParameterDefinition, value *big.Rat) bool {
	numeric, _ := value.Float64()
	if math.IsNaN(numeric) || math.IsInf(numeric, 0) {
		return false
	}
	if parameter.Minimum != nil && numeric < *parameter.Minimum {
		return false
	}
	if parameter.Maximum != nil && numeric > *parameter.Maximum {
		return false
	}
	return true
}

func formatSensitivityDecimal(value *big.Rat) (string, error) {
	denominator := new(big.Int).Set(value.Denom())
	twos, fives := 0, 0
	two, five := big.NewInt(2), big.NewInt(5)
	zero := big.NewInt(0)
	for new(big.Int).Mod(denominator, two).Cmp(zero) == 0 {
		denominator.Div(denominator, two)
		twos++
	}
	for new(big.Int).Mod(denominator, five).Cmp(zero) == 0 {
		denominator.Div(denominator, five)
		fives++
	}
	if denominator.Cmp(big.NewInt(1)) != 0 {
		return "", fmt.Errorf("value has no finite decimal representation")
	}
	scale := twos
	if fives > scale {
		scale = fives
	}
	if scale > 18 {
		return "", fmt.Errorf("decimal precision exceeds 18 places")
	}
	formatted := value.FloatString(scale)
	if strings.Contains(formatted, ".") {
		formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	}
	if formatted == "-0" || formatted == "" {
		formatted = "0"
	}
	if len(formatted) > 64 {
		return "", fmt.Errorf("decimal representation exceeds 64 bytes")
	}
	return formatted, nil
}

func validSensitivityDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && value == strings.ToLower(value)
}

func canonicalSensitivityDecimal(value *big.Rat) string {
	formatted, err := formatSensitivityDecimal(value)
	if err != nil {
		return ""
	}
	return formatted
}


const SensitivityCandidateExecutionManifestSchemaVersion = 1

// SensitivityCandidateExecutionManifest is the immutable, referenceable
// execution contract for one generated neighbor. It contains the exact M13
// input derived from the persisted sensitivity plan and never includes the
// selected baseline or final-test input.
type SensitivityCandidateExecutionManifest struct {
	SchemaVersion                int                                   `json:"schema_version"`
	ExecutionID                  string                                `json:"execution_id"`
	SensitivityFingerprint       string                                `json:"sensitivity_fingerprint"`
	CandidateID                  string                                `json:"candidate_id"`
	CandidateOrdinal             int                                   `json:"candidate_ordinal"`
	SourcePlanFingerprint        string                                `json:"source_plan_fingerprint"`
	SelectionArtifactFingerprint string                                `json:"selection_artifact_fingerprint"`
	DatasetFingerprint           string                                `json:"dataset_fingerprint"`
	ValidationRange              backtest.EvaluationRange              `json:"validation_range"`
	Input                        backtest.BacktestReproducibilityInput `json:"input"`
	InputFingerprint             string                                `json:"input_fingerprint"`
	Fingerprint                  string                                `json:"fingerprint"`
}

// BuildSensitivityCandidateExecutionManifest derives one candidate's exact
// M13 input from the immutable sensitivity plan and parent plan. The stable
// execution identity is independent of queue delivery attempts.
func BuildSensitivityCandidateExecutionManifest(sensitivity ParameterSensitivityPlan, parent Plan, ordinal int) (SensitivityCandidateExecutionManifest, error) {
	input, err := sensitivity.InputForCandidate(parent, ordinal)
	if err != nil {
		return SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: reconstruct sensitivity candidate input: %v", ErrInvalidExperiment, err)
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil || inputFingerprint != sensitivity.Candidates[ordinal].InputFingerprint {
		return SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: candidate execution input fingerprint mismatch", ErrInvalidExperiment)
	}
	candidate := sensitivity.Candidates[ordinal]
	executionSeed := fmt.Sprintf("%s:%s:%s", sensitivity.Fingerprint, candidate.ID, inputFingerprint)
	executionHash := sha256.Sum256([]byte(executionSeed))
	manifest := SensitivityCandidateExecutionManifest{
		SchemaVersion:                SensitivityCandidateExecutionManifestSchemaVersion,
		ExecutionID:                  "sensitivity_execution_" + hex.EncodeToString(executionHash[:16]),
		SensitivityFingerprint:       sensitivity.Fingerprint,
		CandidateID:                  candidate.ID,
		CandidateOrdinal:             ordinal,
		SourcePlanFingerprint:         sensitivity.SourcePlanFingerprint,
		SelectionArtifactFingerprint: sensitivity.SelectionArtifactFingerprint,
		DatasetFingerprint:            sensitivity.DatasetFingerprint,
		ValidationRange:               sensitivity.ValidationRange,
		Input:                         input,
		InputFingerprint:              inputFingerprint,
	}
	fingerprint, err := fingerprintSensitivityCandidateExecutionManifest(manifest)
	if err != nil {
		return SensitivityCandidateExecutionManifest{}, fmt.Errorf("%w: fingerprint candidate execution manifest: %v", ErrInvalidExperiment, err)
	}
	manifest.Fingerprint = fingerprint
	return manifest, nil
}

// ValidateSensitivityCandidateExecutionManifest rebuilds the manifest from
// canonical domain inputs. It does not trust the embedded M13 input or IDs.
func ValidateSensitivityCandidateExecutionManifest(got SensitivityCandidateExecutionManifest, sensitivity ParameterSensitivityPlan, parent Plan) error {
	expected, err := BuildSensitivityCandidateExecutionManifest(sensitivity, parent, got.CandidateOrdinal)
	if err != nil {
		return err
	}
	if expected.Fingerprint != got.Fingerprint || expected.ExecutionID != got.ExecutionID ||
		expected.SensitivityFingerprint != got.SensitivityFingerprint ||
		expected.CandidateID != got.CandidateID || expected.InputFingerprint != got.InputFingerprint {
		return fmt.Errorf("%w: candidate execution manifest differs from canonical reconstruction", ErrInvalidExperiment)
	}
	return nil
}

func fingerprintSensitivityCandidateExecutionManifest(manifest SensitivityCandidateExecutionManifest) (string, error) {
	manifest.Fingerprint = ""
	payload, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
