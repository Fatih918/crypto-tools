package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type walkForwardScheduleReaderStub struct {
	result          experiment.WalkForwardScheduleReconciliation
	err             error
	gotExperimentID string
	gotFingerprint  string
}

func (s *walkForwardScheduleReaderStub) Get(_ context.Context, experimentID, fingerprint string) (experiment.WalkForwardScheduleReconciliation, error) {
	s.gotExperimentID, s.gotFingerprint = experimentID, fingerprint
	return s.result, s.err
}

const (
	walkForwardScheduleReportExperimentID = "11111111-1111-4111-8111-111111111111"
	walkForwardScheduleReportFingerprint  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestWalkForwardScheduleReportHandlerReturnsReconciledSchedule(t *testing.T) {
	reader := &walkForwardScheduleReaderStub{result: experiment.WalkForwardScheduleReconciliation{
		ExperimentID:        walkForwardScheduleReportExperimentID,
		ScheduleFingerprint: walkForwardScheduleReportFingerprint,
		ExecutableCount:     2,
		SkippedCount:        1,
		Counts: map[experiment.WalkForwardWindowReconciliationState]int{
			experiment.WalkForwardSucceeded: 1,
			experiment.WalkForwardRunning:   1,
		},
		Windows: []experiment.WalkForwardWindowReconciliation{
			{WindowID: "window-1", WindowIndex: 0, State: experiment.WalkForwardSucceeded},
			{WindowID: "window-2", WindowIndex: 1, State: experiment.WalkForwardRunning},
			{WindowIndex: 2, Skipped: true, SkipReason: "insufficient_history", State: experiment.WalkForwardSkipped},
		},
	}}
	path := "/api/v1/experiments/" + walkForwardScheduleReportExperimentID +
		"/walk-forward-schedules/" + walkForwardScheduleReportFingerprint + "/report"
	recorder := httptest.NewRecorder()
	NewWalkForwardScheduleReportHandler(reader).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if reader.gotExperimentID != walkForwardScheduleReportExperimentID || reader.gotFingerprint != walkForwardScheduleReportFingerprint {
		t.Fatalf("reader key = (%q, %q)", reader.gotExperimentID, reader.gotFingerprint)
	}
	for _, expected := range []string{
		"\"executable_count\":2",
		"\"skipped_count\":1",
		"\"state\":\"succeeded\"",
		"\"state\":\"running\"",
		"\"skip_reason\":\"insufficient_history\"",
	} {
		if !strings.Contains(recorder.Body.String(), expected) {
			t.Fatalf("response missing %q: %s", expected, recorder.Body.String())
		}
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", recorder.Header().Get("Cache-Control"))
	}
}

func TestWalkForwardScheduleReportHandlerRejectsInvalidRequests(t *testing.T) {
	path := "/api/v1/experiments/" + walkForwardScheduleReportExperimentID +
		"/walk-forward-schedules/" + walkForwardScheduleReportFingerprint + "/report"
	tests := []struct {
		name   string
		method string
		path   string
		reader *walkForwardScheduleReaderStub
		want   int
	}{
		{
			name: "wrong method", method: http.MethodPost, path: path,
			reader: &walkForwardScheduleReaderStub{}, want: http.StatusMethodNotAllowed,
		},
		{
			name: "query", method: http.MethodGet, path: path + "?format=xlsx",
			reader: &walkForwardScheduleReaderStub{}, want: http.StatusBadRequest,
		},
		{
			name: "invalid fingerprint", method: http.MethodGet,
			path:   "/api/v1/experiments/" + walkForwardScheduleReportExperimentID + "/walk-forward-schedules/not-a-fingerprint/report",
			reader: &walkForwardScheduleReaderStub{}, want: http.StatusNotFound,
		},
		{
			name: "missing", method: http.MethodGet, path: path,
			reader: &walkForwardScheduleReaderStub{err: database.ErrWalkForwardScheduleNotFound}, want: http.StatusNotFound,
		},
		{
			name: "integrity", method: http.MethodGet, path: path,
			reader: &walkForwardScheduleReaderStub{err: database.ErrInvalidExperimentRecord}, want: http.StatusInternalServerError,
		},
		{
			name: "unavailable", method: http.MethodGet, path: path,
			reader: &walkForwardScheduleReaderStub{err: errors.New("database unavailable")}, want: http.StatusServiceUnavailable,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			NewWalkForwardScheduleReportHandler(test.reader).ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
			if recorder.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.want, recorder.Body.String())
			}
		})
	}
}
