package experiment

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "reflect"
 "strings"
 "time"

 domain "github.com/Fatih918/crypto-tools/internal/experiment"
 "github.com/Fatih918/crypto-tools/internal/backtest"
 "github.com/Fatih918/crypto-tools/internal/jobs"
 "github.com/Fatih918/crypto-tools/internal/platform/database"
 "github.com/Fatih918/crypto-tools/internal/strategy"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgxpool"
)

const (
 SensitivityCandidateExecuteJobType = "experiment.sensitivity_candidate.execute"
 SensitivityCandidateExecuteJobSchema = "cip.experiment.sensitivity_candidate.execute.v1"
)
var (
 ErrInvalidSensitivityDispatch = errors.New("invalid sensitivity candidate dispatch")
 ErrInvalidSensitivityExecution = errors.New("invalid sensitivity candidate execution")
)
type sensitivityDefinitionResolver interface { Resolve(backtest.StrategyIdentity)(strategy.Definition,error) }
type SensitivityCandidateDispatchRequest struct {
 ExperimentID string
 SensitivityFingerprint string
 CandidateID string
 CreatedAt time.Time
 Priority int16
 MaxAttempts int
}
type SensitivityCandidateDispatch struct {
 Manifest domain.SensitivityCandidateExecutionManifest
 Attempt int
 Job jobs.Job
 Created bool
}
type SensitivityCandidateDispatchService struct {
 pool *pgxpool.Pool
 plans *database.ExperimentRepository
 sensitivities *database.ExperimentParameterSensitivityRepository
 executions *database.ExperimentParameterSensitivityExecutionRepository
 definitions sensitivityDefinitionResolver
 queue interface {
  EnqueueInTx(context.Context,pgx.Tx,jobs.EnqueueRequest)(jobs.Job,error)
  Get(context.Context,string)(jobs.Job,error)
 }
}
func NewPostgresSensitivityCandidateDispatchService(pool *pgxpool.Pool,maxPending int64,definitions sensitivityDefinitionResolver)(*SensitivityCandidateDispatchService,error){
 if pool==nil||definitions==nil{return nil,errors.New("PostgreSQL pool and strategy definition resolver are required")}
 plans,err:=database.NewExperimentRepository(pool);if err!=nil{return nil,err}
 sens,err:=database.NewExperimentParameterSensitivityRepository(pool);if err!=nil{return nil,err}
 execs,err:=database.NewExperimentParameterSensitivityExecutionRepository(pool);if err!=nil{return nil,err}
 queue,err:=jobs.NewRepositoryWithConfig(pool,jobs.RepositoryConfig{MaxPendingJobs:maxPending});if err!=nil{return nil,err}
 return &SensitivityCandidateDispatchService{pool:pool,plans:plans,sensitivities:sens,executions:execs,definitions:definitions,queue:queue},nil
}
func(s *SensitivityCandidateDispatchService)Submit(ctx context.Context,req SensitivityCandidateDispatchRequest)(SensitivityCandidateDispatch,error){
 if s==nil||s.pool==nil||s.plans==nil||s.sensitivities==nil||s.executions==nil||s.definitions==nil||s.queue==nil{return SensitivityCandidateDispatch{},errors.New("sensitivity dispatch service is not initialized")}
 if strings.TrimSpace(req.ExperimentID)!=req.ExperimentID||req.ExperimentID==""||len(req.SensitivityFingerprint)!=64||strings.TrimSpace(req.CandidateID)!=req.CandidateID||req.CandidateID==""||req.CreatedAt.IsZero()||req.CreatedAt.Location()!=time.UTC||req.MaxAttempts<0||req.MaxAttempts>100{return SensitivityCandidateDispatch{},ErrInvalidSensitivityDispatch}
 parent,err:=s.plans.Get(ctx,req.ExperimentID);if err!=nil{return SensitivityCandidateDispatch{},err}
 definition,err:=s.definitions.Resolve(parent.Strategy);if err!=nil{return SensitivityCandidateDispatch{},err}
 sensitivity,err:=s.sensitivities.Get(ctx,req.ExperimentID,req.SensitivityFingerprint,definition);if err!=nil{return SensitivityCandidateDispatch{},err}
 ordinal:=-1
 for i,c:=range sensitivity.Candidates{if c.ID==req.CandidateID{ordinal=i;break}}
 if ordinal<0{return SensitivityCandidateDispatch{},database.ErrSensitivityPlanNotFound}
 manifest,err:=domain.BuildSensitivityCandidateExecutionManifest(sensitivity,parent,ordinal);if err!=nil{return SensitivityCandidateDispatch{},err}
 if _,err:=s.executions.StoreManifest(ctx,req.ExperimentID,sensitivity,parent,manifest,req.CreatedAt);err!=nil{return SensitivityCandidateDispatch{},err}
 tx,err:=s.pool.Begin(ctx);if err!=nil{return SensitivityCandidateDispatch{},err};defer func(){_=tx.Rollback(context.Background())}()
 var locked string
 if err:=tx.QueryRow(ctx,`SELECT candidate_id FROM cip.experiment_parameter_sensitivity_execution_manifests WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 FOR UPDATE`,req.ExperimentID,req.SensitivityFingerprint,req.CandidateID).Scan(&locked);err!=nil{return SensitivityCandidateDispatch{},err}
 rows,err:=tx.Query(ctx,`SELECT attempt_number,outcome,COALESCE(job_id::text,'') FROM cip.experiment_parameter_sensitivity_execution_attempts WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY attempt_number`,req.ExperimentID,req.SensitivityFingerprint,req.CandidateID);if err!=nil{return SensitivityCandidateDispatch{},err}
 type prior struct{n int;outcome,job string};history:=[]prior{}
 for rows.Next(){var p prior;if err:=rows.Scan(&p.n,&p.outcome,&p.job);err!=nil{rows.Close();return SensitivityCandidateDispatch{},err};history=append(history,p)}
 rowsErr:=rows.Err();rows.Close();if rowsErr!=nil{return SensitivityCandidateDispatch{},rowsErr}
 if len(history)>0&&history[len(history)-1].outcome=="accepted"{p:=history[len(history)-1];job,err:=s.queue.Get(ctx,p.job);if err!=nil{return SensitivityCandidateDispatch{},err};if !validSensitivityCandidateQueueBinding(job,req.ExperimentID,req.SensitivityFingerprint,req.CandidateID){return SensitivityCandidateDispatch{},database.ErrInvalidSensitivityRecord};_=tx.Rollback(ctx);return SensitivityCandidateDispatch{Manifest:manifest,Attempt:p.n,Job:job},nil}
 attempt:=len(history)+1;if req.MaxAttempts==0{req.MaxAttempts=3}
 if _,err:=tx.Exec(ctx,"SAVEPOINT sensitivity_queue_admission");err!=nil{return SensitivityCandidateDispatch{},err}
 idem:="sensitivity:candidate:"+req.ExperimentID+":"+req.SensitivityFingerprint+":"+req.CandidateID+fmt.Sprintf(":%d",attempt)
 job,enqueueErr:=s.queue.EnqueueInTx(ctx,tx,jobs.EnqueueRequest{JobType:SensitivityCandidateExecuteJobType,SchemaVersion:SensitivityCandidateExecuteJobSchema,Payload:map[string]any{"experiment_id":req.ExperimentID,"sensitivity_fingerprint":req.SensitivityFingerprint,"candidate_id":req.CandidateID,"manifest_schema_version":domain.SensitivityCandidateExecutionManifestSchemaVersion},CorrelationID:req.ExperimentID,IdempotencyKey:idem,Priority:req.Priority,MaxAttempts:req.MaxAttempts,AvailableAt:req.CreatedAt})
 outcome,jobID,code:="accepted",job.ID,""
 if enqueueErr!=nil{if _,e:=tx.Exec(ctx,"ROLLBACK TO SAVEPOINT sensitivity_queue_admission");e!=nil{return SensitivityCandidateDispatch{},errors.Join(enqueueErr,e)};outcome,jobID,code="failed","","queue_admission_failed";if errors.Is(enqueueErr,jobs.ErrQueueFull){code="queue_full"}else if errors.Is(enqueueErr,jobs.ErrPayloadTooLarge){code="queue_payload_too_large"}}
 payload,_:=json.Marshal(map[string]any{"attempt_number":attempt,"outcome":outcome,"job_id":jobID,"error_code":code,"occurred_at":req.CreatedAt})
 var canonical string;if err:=tx.QueryRow(ctx,"SELECT $1::jsonb::text",string(payload)).Scan(&canonical);err!=nil{return SensitivityCandidateDispatch{},err}
 sum:=sha256.Sum256([]byte(canonical))
 if _,err:=tx.Exec(ctx,`INSERT INTO cip.experiment_parameter_sensitivity_execution_attempts(experiment_id,sensitivity_fingerprint,candidate_id,attempt_number,outcome,job_id,error_code,occurred_at,attempt_payload,attempt_sha256) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,''),$8,$9::jsonb,$10)`,req.ExperimentID,req.SensitivityFingerprint,req.CandidateID,attempt,outcome,jobID,code,req.CreatedAt,canonical,hex.EncodeToString(sum[:]));err!=nil{return SensitivityCandidateDispatch{},err}
 if err:=tx.Commit(ctx);err!=nil{return SensitivityCandidateDispatch{},err}
 if enqueueErr!=nil{return SensitivityCandidateDispatch{Manifest:manifest,Attempt:attempt},fmt.Errorf("enqueue sensitivity candidate: %w",enqueueErr)}
 if !validSensitivityCandidateQueueBinding(job,req.ExperimentID,req.SensitivityFingerprint,req.CandidateID){return SensitivityCandidateDispatch{},ErrInvalidSensitivityDispatch}
 return SensitivityCandidateDispatch{Manifest:manifest,Attempt:attempt,Job:job,Created:true},nil
}
func validSensitivityCandidateQueueBinding(job jobs.Job,exp,fp,candidate string)bool{
 return job.ID!=""&&job.JobType==SensitivityCandidateExecuteJobType&&job.SchemaVersion==SensitivityCandidateExecuteJobSchema&&job.CorrelationID==exp&&reflect.DeepEqual(job.Payload,map[string]any{"experiment_id":exp,"sensitivity_fingerprint":fp,"candidate_id":candidate,"manifest_schema_version":float64(domain.SensitivityCandidateExecutionManifestSchemaVersion)})
}
