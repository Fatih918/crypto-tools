package workermetrics

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRecorderExposesWorkerLifecycleMetrics(t *testing.T) {
	recorder := New()
	recorder.ObservePoll("empty")
	recorder.ObservePoll("claimed")
	recorder.ObservePoll("untrusted-label")
	recorder.ObserveClaimed()
	recorder.ObserveHeartbeat("renewed")
	recorder.ObserveHeartbeat("lease_lost")
	recorder.ObserveJobFinished("succeeded", 750*time.Millisecond)
	recorder.AddActiveJobs(1)

	response := httptest.NewRecorder()
	recorder.ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	body := response.Body.String()

	for _, expected := range []string{
		"cip_worker_queue_poll_total{result=\"empty\"} 1",
		"cip_worker_queue_poll_total{result=\"claimed\"} 1",
		"cip_worker_queue_poll_total{result=\"other\"} 1",
		"cip_worker_jobs_claimed_total 1",
		"cip_worker_heartbeats_total{result=\"renewed\"} 1",
		"cip_worker_heartbeats_total{result=\"lease_lost\"} 1",
		"cip_worker_job_completions_total{outcome=\"succeeded\"} 1",
		"cip_worker_active_jobs 1",
		"cip_worker_job_execution_duration_seconds_count 1",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("metrics output missing %q:\n%s", expected, body)
		}
	}
	for _, forbidden := range []string{"job_id", "worker_id", "payload", "untrusted-label"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("metrics output must not expose %q", forbidden)
		}
	}
}

func TestRecorderClampsActiveJobsAtZero(t *testing.T) {
	recorder := New()
	recorder.AddActiveJobs(-1)
	response := httptest.NewRecorder()
	recorder.ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(response.Body.String(), "cip_worker_active_jobs 0") {
		t.Fatalf("active job gauge should not become negative: %s", response.Body.String())
	}
}
