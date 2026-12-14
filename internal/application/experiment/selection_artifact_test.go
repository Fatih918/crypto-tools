package experiment

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

type selectionArtifactPlanStub struct {
	plan  domain.Plan
	err   error
	calls int
}

func (s *selectionArtifactPlanStub) Get(context.Context, string) (domain.Plan, error) {
	s.calls++
	return s.plan, s.err
}

type selectionArtifactStoreStub struct {
	artifact domain.SelectionArtifact
	created  bool
	err      error
	stores   int
	gets     int
}

func (s *selectionArtifactStoreStub) Store(_ context.Context, _ string, artifact domain.SelectionArtifact, _ time.Time) (bool, error) {
	s.stores++
	s.artifact = artifact
	return s.created, s.err
}

func (s *selectionArtifactStoreStub) Get(context.Context, string, string) (domain.SelectionArtifact, error) {
	s.gets++
	return s.artifact, s.err
}

func TestSelectionArtifactServiceRejectsIncompleteRequestBeforeReadingPlan(t *testing.T) {
	plans := &selectionArtifactPlanStub{}
	store := &selectionArtifactStoreStub{}
	service, err := NewSelectionArtifactServiceWithRepositories(plans, store)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = service.Persist(context.Background(), SelectionArtifactRequest{
		ExperimentID: "experiment-1",
		CreatedAt:    time.Time{},
	})
	if !errors.Is(err, ErrInvalidSelectionArtifactRequest) {
		t.Fatalf("persist error = %v, want ErrInvalidSelectionArtifactRequest", err)
	}
	if plans.calls != 0 || store.stores != 0 {
		t.Fatal("invalid request reached repositories")
	}
}

func TestSelectionArtifactServiceGetDelegatesToImmutableStore(t *testing.T) {
	artifact := domain.SelectionArtifact{Fingerprint: "artifact-fingerprint"}
	plans := &selectionArtifactPlanStub{}
	store := &selectionArtifactStoreStub{artifact: artifact}
	service, err := NewSelectionArtifactServiceWithRepositories(plans, store)
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.Get(context.Background(), "experiment-1", "artifact-fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	if got.Fingerprint != artifact.Fingerprint || store.gets != 1 {
		t.Fatalf("get result = %+v, calls = %d", got, store.gets)
	}
}
