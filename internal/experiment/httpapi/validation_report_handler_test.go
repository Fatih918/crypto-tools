package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type validationReportAssemblerStub struct {
	result app.AssembleValidationReportResult
	err    error
	calls  int
}

func (s *validationReportAssemblerStub) Assemble(context.Context, string, string) (app.AssembleValidationReportResult, error) {
	s.calls++
	return s.result, s.err
}

type validationReportReaderStub struct {
	artifact experiment.ValidationReportArtifact
	err      error
	calls    int
}

func (s *validationReportReaderStub) Get(context.Context, string, string) (experiment.ValidationReportArtifact, error) {
	s.calls++
	return s.artifact, s.err
}

func TestValidationReportHandlerAssembleAndRead(t *testing.T) {
	const experimentID = "00000000-0000-4000-8000-000000000001"
	const fingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	artifact := experiment.ValidationReportArtifact{ExperimentID: experimentID}
	assembler := &validationReportAssemblerStub{result: app.AssembleValidationReportResult{Artifact: artifact, Created: true}}
	reader := &validationReportReaderStub{artifact: artifact}
	handler := NewValidationReportHandler(assembler, reader)
	post := httptest.NewRequest(http.MethodPost, "/api/v1/experiments/"+experimentID+"/validation-protocols/"+fingerprint+"/report/assemble", nil)
	postResponse := httptest.NewRecorder()
	handler.ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusCreated || assembler.calls != 1 {
		t.Fatalf("assemble status=%d calls=%d body=%s", postResponse.Code, assembler.calls, postResponse.Body.String())
	}
	get := httptest.NewRequest(http.MethodGet, "/api/v1/experiments/"+experimentID+"/validation-protocols/"+fingerprint+"/report", nil)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK || reader.calls != 1 {
		t.Fatalf("read status=%d calls=%d body=%s", getResponse.Code, reader.calls, getResponse.Body.String())
	}
	if getResponse.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("report response must not be cached")
	}
}

func TestValidationReportHandlerRejectsMutationAndUnexpectedInput(t *testing.T) {
	const experimentID = "00000000-0000-4000-8000-000000000001"
	const fingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	handler := NewValidationReportHandler(&validationReportAssemblerStub{}, &validationReportReaderStub{})
	tests := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/api/v1/experiments/" + experimentID + "/validation-protocols/" + fingerprint + "/report/extra", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/experiments/" + experimentID + "/validation-protocols/" + fingerprint + "/report/assemble", "{\"metrics\":{}}", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/experiments/" + experimentID + "/validation-protocols/" + fingerprint + "/report/assemble?x=1", "", http.StatusBadRequest},
		{http.MethodPut, "/api/v1/experiments/" + experimentID + "/validation-protocols/" + fingerprint + "/report", "", http.StatusMethodNotAllowed},
	}
	for _, test := range tests {
		t.Run(test.method+test.path, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, test.want, rec.Body.String())
			}
		})
	}
}

func TestValidationReportHandlerMapsIntegrityAndUnavailableErrors(t *testing.T) {
	const experimentID = "00000000-0000-4000-8000-000000000001"
	const fingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"not found", database.ErrValidationReportNotFound, http.StatusNotFound},
		{"integrity", database.ErrInvalidValidationReport, http.StatusInternalServerError},
		{"unavailable", errors.New("database down"), http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewValidationReportHandler(nil, &validationReportReaderStub{err: test.err})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/experiments/"+experimentID+"/validation-protocols/"+fingerprint+"/report", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("status=%d want=%d", rec.Code, test.want)
			}
		})
	}
}
