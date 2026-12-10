package backtest

import "testing"

func TestFailureFinalizationRejectsMissingDependencies(t *testing.T) {
	service, err := NewFailureFinalizationServiceWithRepositories(nil, nil, nil)
	if err == nil || service != nil {
		t.Fatalf("constructor = (%v, %v), want error and nil service", service, err)
	}
}
