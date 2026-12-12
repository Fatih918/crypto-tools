package export

import (
	"context"
	"errors"
	"strings"

	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/jackc/pgx/v5"
	"testing"
)

type unusedBeginner struct{}

func (unusedBeginner) Begin(context.Context) (pgx.Tx, error) { panic("unexpected transaction") }

type unusedCreator struct{}

func (unusedCreator) CreateQueuedInTx(context.Context, pgx.Tx, exportdomain.Metadata) (exportdomain.Metadata, bool, error) {
	panic("unexpected export creation")
}

type unusedQueue struct{}

func (unusedQueue) EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error) {
	panic("unexpected queue admission")
}

func TestSubmissionServiceRejectsInvalidRequests(t *testing.T) {
	service, err := NewSubmissionServiceWithRepositories(unusedBeginner{}, unusedCreator{}, unusedQueue{})
	if err != nil {
		t.Fatalf("construct service: %v", err)
	}
	_, err = service.Submit(context.Background(), SubmissionRequest{
		RunID: " run-with-space ", ExportSchemaVersion: 1, CorrelationID: "correlation",
	})
	if !errors.Is(err, ErrInvalidSubmission) {
		t.Fatalf("Submit() error = %v, want ErrInvalidSubmission", err)
	}
}

func TestNewExportUUIDIsCanonical(t *testing.T) {
	id, err := newExportUUID()
	if err != nil {
		t.Fatalf("newExportUUID() error = %v", err)
	}
	if len(id) != 36 || strings.Count(id, "-") != 4 || strings.ToLower(id) != id {
		t.Fatalf("newExportUUID() = %q, want canonical lowercase UUID", id)
	}
}
