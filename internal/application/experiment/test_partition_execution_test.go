package experiment

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

type testExecutionPlanStub struct {
	plan  domain.Plan
	err   error
	calls int
}

func (s *testExecutionPlanStub) Get(context.Context, string) (domain.Plan, error) {
	s.calls++
	return s.plan, s.err
}

type testExecutionSelectionStub struct {
	artifact domain.SelectionArtifact
	err      error
	calls    int
	order    *[]string
}

func (s *testExecutionSelectionStub) Get(context.Context, string, string) (domain.SelectionArtifact, error) {
	s.calls++
	if s.order != nil {
		*s.order = append(*s.order, "artifact-readback")
	}
	return s.artifact, s.err
}

type testExecutionStoreStub struct {
	execution domain.TestPartitionExecution
	created   bool
	err       error
	stores    int
	order     *[]string
}

func (s *testExecutionStoreStub) Store(_ context.Context, _ string, execution domain.TestPartitionExecution, _ time.Time) (bool, error) {
	s.stores++
	s.execution = execution
	if s.order != nil {
		*s.order = append(*s.order, "execution-store")
	}
	return s.created, s.err
}
func (s *testExecutionStoreStub) Get(context.Context, string, string) (domain.TestPartitionExecution, error) {
	return s.execution, s.err
}

func TestTestPartitionExecutionServiceRejectsInvalidRequestBeforeRepositoryAccess(t *testing.T) {
	plans := &testExecutionPlanStub{}
	selections := &testExecutionSelectionStub{}
	executions := &testExecutionStoreStub{}
	service, err := NewTestPartitionExecutionServiceWithRepositories(plans, selections, executions)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = service.Create(context.Background(), TestPartitionExecutionRequest{ExperimentID: "experiment-1"})
	if !errors.Is(err, ErrInvalidTestPartitionExecutionRequest) {
		t.Fatalf("Create error = %v", err)
	}
	if plans.calls != 0 || selections.calls != 0 || executions.stores != 0 {
		t.Fatal("invalid request reached repositories")
	}
}

func TestTestPartitionExecutionServiceRequiresArtifactReadbackBeforePersistence(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	artifactErr := errors.New("artifact integrity check failed")
	order := []string{}
	plans := &testExecutionPlanStub{}
	selections := &testExecutionSelectionStub{err: artifactErr, order: &order}
	executions := &testExecutionStoreStub{order: &order}
	service, err := NewTestPartitionExecutionServiceWithRepositories(plans, selections, executions)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = service.Create(context.Background(), TestPartitionExecutionRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", CreatedAt: now,
	})
	if !errors.Is(err, artifactErr) {
		t.Fatalf("Create error = %v, want artifact readback error", err)
	}
	if !reflect.DeepEqual(order, []string{"artifact-readback"}) {
		t.Fatalf("repository order = %v", order)
	}
	if plans.calls != 0 || executions.stores != 0 {
		t.Fatal("plan or execution repository accessed before successful artifact read-back")
	}
}

func TestTestPartitionExecutionServicePersistsOnlyAfterArtifactReadback(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	order := []string{}
	artifact := domain.SelectionArtifact{Fingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	plans := &testExecutionPlanStub{}
	selections := &testExecutionSelectionStub{artifact: artifact, order: &order}
	executions := &testExecutionStoreStub{created: true, order: &order}
	service, err := NewTestPartitionExecutionServiceWithRepositories(plans, selections, executions)
	if err != nil {
		t.Fatal(err)
	}
	// The empty plan/artifact deliberately fails domain validation after read-back;
	// persistence must still remain untouched.
	_, _, err = service.Create(context.Background(), TestPartitionExecutionRequest{
		ExperimentID: "experiment-1", ArtifactFingerprint: artifact.Fingerprint, CreatedAt: now,
	})
	if err == nil {
		t.Fatal("invalid plan/artifact unexpectedly created a test execution")
	}
	if !reflect.DeepEqual(order, []string{"artifact-readback"}) {
		t.Fatalf("repository order = %v", order)
	}
	if executions.stores != 0 {
		t.Fatal("invalid identity reached persistence")
	}
}
