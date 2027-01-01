package database

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "reflect"
    "strings"
    "time"

    "github.com/Fatih918/crypto-tools/internal/experiment"
    "github.com/Fatih918/crypto-tools/internal/strategy"
    "github.com/jackc/pgx/v5"
)

var (
    ErrParameterInteractionPlanNotFound = errors.New("parameter interaction plan not found")
    ErrParameterInteractionPlanConflict = errors.New("parameter interaction plan conflicts with immutable persisted plan")
    ErrInvalidParameterInteractionRecord = errors.New("invalid parameter interaction record")
)

type ExperimentParameterInteractionRepository struct {
    db experimentDB
    plans *ExperimentRepository
    selections *ExperimentSelectionRepository
    sensitivities *ExperimentParameterSensitivityRepository
}

func NewExperimentParameterInteractionRepository(db experimentDB) (*ExperimentParameterInteractionRepository, error) {
    if db == nil { return nil, errors.New("PostgreSQL database is required") }
    plans, err := NewExperimentRepository(db); if err != nil { return nil, err }
    selections, err := NewExperimentSelectionRepository(db); if err != nil { return nil, err }
    sensitivities, err := NewExperimentParameterSensitivityRepository(db); if err != nil { return nil, err }
    return &ExperimentParameterInteractionRepository{db:db, plans:plans, selections:selections, sensitivities:sensitivities}, nil
}

// Store persists the immutable interaction envelope, declared pairs, and every
// candidate atomically. All source artifacts are reloaded from canonical stores.
func (r *ExperimentParameterInteractionRepository) Store(
    ctx context.Context, experimentID string, interaction experiment.ParameterInteractionPlan,
    definition strategy.Definition, createdAt time.Time,
) (bool, error) {
    if r == nil || r.db == nil || r.plans == nil || r.selections == nil || r.sensitivities == nil {
        return false, errors.New("parameter interaction repository is not initialized")
    }
    if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
        return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidParameterInteractionRecord)
    }
    parent, err := r.plans.Get(ctx, experimentID)
    if err != nil { return false, fmt.Errorf("read immutable parent plan: %w", err) }
    artifact, err := r.selections.GetForPlan(ctx, experimentID, parent.Fingerprint)
    if err != nil { return false, fmt.Errorf("read canonical selection artifact: %w", err) }
    sensitivity, err := r.sensitivities.Get(ctx, experimentID, interaction.SourceSensitivityFingerprint, definition)
    if err != nil { return false, fmt.Errorf("read canonical sensitivity plan: %w", err) }
    if err := experiment.ValidateParameterInteractionPlan(interaction, parent, artifact, sensitivity, definition); err != nil {
        return false, fmt.Errorf("%w: validate interaction plan: %v", ErrInvalidParameterInteractionRecord, err)
    }
    encoded, err := json.Marshal(interaction); if err != nil { return false, fmt.Errorf("encode interaction plan: %w", err) }
    canonical, err := canonicalSensitivityJSON(ctx, r.db, encoded); if err != nil { return false, err }
    digest := sensitivityDigest(canonical)
    tx, err := r.db.Begin(ctx); if err != nil { return false, fmt.Errorf("begin interaction persistence: %w", err) }
    defer func(){ _ = tx.Rollback(context.Background()) }()
    tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_interaction_plans
        (experiment_id,interaction_fingerprint,source_sensitivity_fingerprint,dataset_fingerprint,
         candidate_count,pair_count,schema_version,plan_payload,plan_sha256,created_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10) ON CONFLICT DO NOTHING`,
        experimentID, interaction.Fingerprint, interaction.SourceSensitivityFingerprint, interaction.DatasetFingerprint,
        len(interaction.Candidates), len(interaction.Pairs), interaction.SchemaVersion, canonical, digest, createdAt)
    if err != nil { return false, fmt.Errorf("insert immutable interaction plan: %w", err) }
    if tag.RowsAffected() == 0 {
        var existing, existingDigest string
        err := tx.QueryRow(ctx, `SELECT plan_payload::text,plan_sha256 FROM cip.experiment_parameter_interaction_plans
            WHERE experiment_id=$1 AND interaction_fingerprint=$2 FOR SHARE`, experimentID, interaction.Fingerprint).Scan(&existing,&existingDigest)
        if errors.Is(err, pgx.ErrNoRows) { return false, ErrParameterInteractionPlanConflict }
        if err != nil { return false, fmt.Errorf("read existing interaction plan: %w", err) }
        if sensitivityDigest(existing) != existingDigest || existingDigest != digest || existing != canonical {
            return false, ErrParameterInteractionPlanConflict
        }
        if err := tx.Commit(ctx); err != nil { return false, fmt.Errorf("commit interaction replay: %w", err) }
        if _, err := r.Get(ctx, experimentID, interaction.Fingerprint, definition); err != nil {
            return false, fmt.Errorf("verify existing interaction replay: %w", err)
        }
        return false, nil
    }
    for i, pair := range interaction.Pairs {
        if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_interaction_pairs
            (experiment_id,interaction_fingerprint,ordinal,first_parameter,second_parameter)
            VALUES ($1,$2,$3,$4,$5)`, experimentID, interaction.Fingerprint, i, pair.First, pair.Second); err != nil {
            return false, fmt.Errorf("insert interaction pair %d: %w", i, err)
        }
    }
    for _, candidate := range interaction.Candidates {
        candidateJSON, err := json.Marshal(candidate); if err != nil { return false, fmt.Errorf("encode interaction candidate: %w", err) }
        params, err := canonicalSensitivityRawJSON(candidate.Parameters); if err != nil { return false, fmt.Errorf("%w: candidate parameters: %v", ErrInvalidParameterInteractionRecord, err) }
        if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_parameter_interaction_candidates
            (experiment_id,interaction_fingerprint,candidate_id,ordinal,first_parameter,first_direction,
             second_parameter,second_direction,parameter_fingerprint,input_fingerprint,parameters,candidate_payload)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12::jsonb)`,
            experimentID, interaction.Fingerprint, candidate.ID, candidate.Ordinal, candidate.FirstParameter,
            string(candidate.FirstDirection), candidate.SecondParameter, string(candidate.SecondDirection),
            candidate.ParameterFingerprint, candidate.InputFingerprint, string(params), string(candidateJSON)); err != nil {
            return false, fmt.Errorf("insert interaction candidate %q: %w", candidate.ID, err)
        }
    }
    if err := tx.Commit(ctx); err != nil { return false, fmt.Errorf("commit interaction plan and children: %w", err) }
    return true, nil
}

// Get verifies envelope digest, normalized pair/candidate rows, and rebuilds
// the complete plan from the immutable parent, selection, and sensitivity source.
func (r *ExperimentParameterInteractionRepository) Get(
    ctx context.Context, experimentID, fingerprint string, definition strategy.Definition,
) (experiment.ParameterInteractionPlan, error) {
    if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || len(fingerprint) != 64 {
        return experiment.ParameterInteractionPlan{}, ErrInvalidParameterInteractionRecord
    }
    tx, err := r.db.Begin(ctx); if err != nil { return experiment.ParameterInteractionPlan{}, fmt.Errorf("begin interaction read: %w", err) }
    defer func(){ _ = tx.Rollback(context.Background()) }()
    var payload,digest,sourceSensitivity,dataset string
    var candidateCount,pairCount,schema int
    err = tx.QueryRow(ctx, `SELECT plan_payload::text,plan_sha256,source_sensitivity_fingerprint,dataset_fingerprint,
        candidate_count,pair_count,schema_version FROM cip.experiment_parameter_interaction_plans
        WHERE experiment_id=$1 AND interaction_fingerprint=$2`, experimentID,fingerprint).
        Scan(&payload,&digest,&sourceSensitivity,&dataset,&candidateCount,&pairCount,&schema)
    if errors.Is(err,pgx.ErrNoRows) { return experiment.ParameterInteractionPlan{},ErrParameterInteractionPlanNotFound }
    if err != nil { return experiment.ParameterInteractionPlan{},fmt.Errorf("read interaction plan: %w",err) }
    if sensitivityDigest(payload) != digest { return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: JSONB digest mismatch",ErrInvalidParameterInteractionRecord) }
    var stored experiment.ParameterInteractionPlan
    if err := json.Unmarshal([]byte(payload),&stored); err != nil { return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: decode plan: %v",ErrInvalidParameterInteractionRecord,err) }
    if stored.Fingerprint != fingerprint || stored.SourceSensitivityFingerprint != sourceSensitivity ||
        stored.DatasetFingerprint != dataset || len(stored.Candidates) != candidateCount ||
        len(stored.Pairs) != pairCount || stored.SchemaVersion != schema {
        return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: normalized columns differ from payload",ErrInvalidParameterInteractionRecord)
    }
    pairRows,err:=tx.Query(ctx,`SELECT ordinal,first_parameter,second_parameter FROM cip.experiment_parameter_interaction_pairs
        WHERE experiment_id=$1 AND interaction_fingerprint=$2 ORDER BY ordinal`,experimentID,fingerprint)
    if err != nil { return experiment.ParameterInteractionPlan{},fmt.Errorf("read interaction pairs: %w",err) }
    pairs:=make([]experiment.ParameterInteractionPair,0,pairCount)
    for pairRows.Next() {
        var ordinal int; var pair experiment.ParameterInteractionPair
        if err:=pairRows.Scan(&ordinal,&pair.First,&pair.Second); err!=nil { pairRows.Close(); return experiment.ParameterInteractionPlan{},err }
        if ordinal != len(pairs) { pairRows.Close(); return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: pair ordinal gap",ErrInvalidParameterInteractionRecord) }
        pairs=append(pairs,pair)
    }
    rowsErr:=pairRows.Err(); pairRows.Close(); if rowsErr!=nil{return experiment.ParameterInteractionPlan{},rowsErr}
    if !reflect.DeepEqual(pairs,stored.Pairs) { return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: pair rows differ from payload",ErrInvalidParameterInteractionRecord) }

    rows,err:=tx.Query(ctx,`SELECT candidate_id,ordinal,first_parameter,first_direction,second_parameter,second_direction,
        parameter_fingerprint,input_fingerprint,parameters::text,candidate_payload::text
        FROM cip.experiment_parameter_interaction_candidates
        WHERE experiment_id=$1 AND interaction_fingerprint=$2 ORDER BY ordinal`,experimentID,fingerprint)
    if err != nil { return experiment.ParameterInteractionPlan{},fmt.Errorf("read interaction candidates: %w",err) }
    candidates:=make([]experiment.ParameterInteractionCandidate,0,candidateCount)
    for rows.Next() {
        var candidate experiment.ParameterInteractionCandidate
        var ordinal int; var firstDirection,secondDirection,params,candidateJSON string
        if err:=rows.Scan(&candidate.ID,&ordinal,&candidate.FirstParameter,&firstDirection,&candidate.SecondParameter,&secondDirection,
            &candidate.ParameterFingerprint,&candidate.InputFingerprint,&params,&candidateJSON); err!=nil { rows.Close(); return experiment.ParameterInteractionPlan{},err }
        candidate.Ordinal=ordinal; candidate.FirstDirection=experiment.SensitivityDirection(firstDirection); candidate.SecondDirection=experiment.SensitivityDirection(secondDirection)
        if err:=json.Unmarshal([]byte(candidateJSON),&candidate); err!=nil { rows.Close(); return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: decode candidate: %v",ErrInvalidParameterInteractionRecord,err) }
        // Decode the candidate JSON independently, then compare every normalized column.
        var normalized experiment.ParameterInteractionCandidate
        if err:=json.Unmarshal([]byte(candidateJSON),&normalized); err!=nil { rows.Close(); return experiment.ParameterInteractionPlan{},err }
        rowParams,err:=canonicalSensitivityRawJSON(json.RawMessage(params)); if err!=nil { rows.Close(); return experiment.ParameterInteractionPlan{},err }
        candidateParams,err:=canonicalSensitivityRawJSON(normalized.Parameters); if err!=nil { rows.Close(); return experiment.ParameterInteractionPlan{},err }
        if normalized.ID != candidate.ID || normalized.Ordinal != ordinal || normalized.FirstParameter != candidate.FirstParameter ||
            string(normalized.FirstDirection) != firstDirection || normalized.SecondParameter != candidate.SecondParameter ||
            string(normalized.SecondDirection) != secondDirection || normalized.ParameterFingerprint != candidate.ParameterFingerprint ||
            normalized.InputFingerprint != candidate.InputFingerprint || string(rowParams) != string(candidateParams) {
            rows.Close(); return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: candidate normalized columns differ from payload",ErrInvalidParameterInteractionRecord)
        }
        normalized.Parameters=rowParams
        candidates=append(candidates,normalized)
    }
    rowsErr=rows.Err(); rows.Close(); if rowsErr!=nil{return experiment.ParameterInteractionPlan{},rowsErr}
    if len(candidates)!=candidateCount { return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: candidate row count mismatch",ErrInvalidParameterInteractionRecord) }
    for i:=range stored.Candidates {
        normalized,err:=canonicalSensitivityRawJSON(stored.Candidates[i].Parameters); if err!=nil{return experiment.ParameterInteractionPlan{},err}
        stored.Candidates[i].Parameters=normalized
    }
    for i:=range candidates {
        if !reflect.DeepEqual(candidates[i],stored.Candidates[i]) { return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: candidate row order or content mismatch",ErrInvalidParameterInteractionRecord) }
    }
    stored.Pairs=pairs; stored.Candidates=candidates
    if err:=tx.Commit(ctx); err!=nil{return experiment.ParameterInteractionPlan{},fmt.Errorf("commit interaction read: %w",err)}
    parent,err:=r.plans.Get(ctx,experimentID); if err!=nil{return experiment.ParameterInteractionPlan{},err}
    artifact,err:=r.selections.GetForPlan(ctx,experimentID,parent.Fingerprint); if err!=nil{return experiment.ParameterInteractionPlan{},err}
    sensitivity,err:=r.sensitivities.Get(ctx,experimentID,stored.SourceSensitivityFingerprint,definition); if err!=nil{return experiment.ParameterInteractionPlan{},err}
    if err:=experiment.ValidateParameterInteractionPlan(stored,parent,artifact,sensitivity,definition); err!=nil {
        return experiment.ParameterInteractionPlan{},fmt.Errorf("%w: canonical reconstruction failed: %v",ErrInvalidParameterInteractionRecord,err)
    }
    return stored,nil
}
