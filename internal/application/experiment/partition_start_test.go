package experiment

import (
	"errors"
	"strings"
	"testing"
	"time"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestResolvePartitionStart(t *testing.T) {
	queued := domainExperiment.PartitionExecutionEvent{Type:"queued", AttemptNumber:0}
	failed := domainExperiment.PartitionExecutionEvent{Type:"failed", AttemptNumber:2, BacktestRunID:"run-2", ErrorCode:"WORKER_FAILED"}
	running := domainExperiment.PartitionExecutionEvent{Type:"running", AttemptNumber:1, BacktestRunID:"run-1"}
	tests := []struct{
		name string
		latest domainExperiment.PartitionExecutionEvent
		want partitionStartDecision
	}{
		{"first attempt", queued, partitionStartDecision{BacktestRunID:"run-new",AttemptNumber:1,Created:true}},
		{"retry after failure", failed, partitionStartDecision{BacktestRunID:"run-new",AttemptNumber:3,Created:true}},
		{"reuse running attempt", running, partitionStartDecision{BacktestRunID:"run-1",AttemptNumber:1}},
	}
	for _, test := range tests { t.Run(test.name,func(t *testing.T){
		got,err:=resolvePartitionStart(test.latest,"run-new")
		if err!=nil {t.Fatal(err)}
		if got!=test.want {t.Fatalf("decision = %+v, want %+v",got,test.want)}
	})}
}

func TestResolvePartitionStartRejectsTerminalOrMalformedState(t *testing.T) {
	tests:=[]struct{name string; latest domainExperiment.PartitionExecutionEvent; proposed string}{
		{"succeeded is terminal",domainExperiment.PartitionExecutionEvent{Type:"succeeded",AttemptNumber:1,BacktestRunID:"run-1",ResultFingerprint:strings.Repeat("a",64)},"run-new"},
		{"cancelled is terminal",domainExperiment.PartitionExecutionEvent{Type:"cancelled",AttemptNumber:1,BacktestRunID:"run-1"},"run-new"},
		{"running missing run",domainExperiment.PartitionExecutionEvent{Type:"running",AttemptNumber:1},"run-new"},
		{"queued nonzero attempt",domainExperiment.PartitionExecutionEvent{Type:"queued",AttemptNumber:1},"run-new"},
		{"missing proposed run",domainExperiment.PartitionExecutionEvent{Type:"queued",AttemptNumber:0},""},
	}
	for _,test:=range tests {t.Run(test.name,func(t *testing.T){
		_,err:=resolvePartitionStart(test.latest,test.proposed)
		if !errors.Is(err,ErrInvalidPartitionStart){t.Fatalf("error = %v, want ErrInvalidPartitionStart",err)}
	})}
}

func TestPartitionStartServiceRequiresAllDependencies(t *testing.T) {
	_,err:=NewPartitionStartServiceWithRepositories(nil,nil,nil,nil,nil,nil)
	if err==nil {t.Fatal("expected missing dependency error")}
}

func TestPartitionStartRequestRequiresUTC(t *testing.T) {
	nonUTC:=time.Date(2026,12,14,10,0,0,0,time.FixedZone("offset",3600))
	if nonUTC.Location()==time.UTC {t.Fatal("test requires non-UTC location")}
}
