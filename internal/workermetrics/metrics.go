// Package workermetrics records bounded-cardinality worker telemetry.
package workermetrics

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const durationBucketCount = 7

var durationBuckets = [durationBucketCount]float64{0.1, 0.5, 1, 5, 15, 60, 300}

// Recorder is safe for concurrent use by the supervisor and metrics handler.
type Recorder struct {
	mu sync.Mutex

	polls       map[string]uint64
	heartbeats  map[string]uint64
	completions map[string]uint64
	claimed     uint64
	active      int64
	duration    histogram
}

type histogram struct {
	count   uint64
	sum     float64
	buckets [durationBucketCount]uint64
}

func New() *Recorder {
	return &Recorder{
		polls:       make(map[string]uint64),
		heartbeats:  make(map[string]uint64),
		completions: make(map[string]uint64),
	}
}

func (r *Recorder) ObservePoll(result string) {
	r.mu.Lock()
	r.polls[bounded(result, "empty", "claimed", "error")]++
	r.mu.Unlock()
}

func (r *Recorder) ObserveClaimed() {
	r.mu.Lock()
	r.claimed++
	r.mu.Unlock()
}

func (r *Recorder) ObserveHeartbeat(result string) {
	r.mu.Lock()
	r.heartbeats[bounded(result, "renewed", "cancellation_requested", "lease_lost", "error")]++
	r.mu.Unlock()
}

func (r *Recorder) ObserveJobFinished(outcome string, elapsed time.Duration) {
	seconds := elapsed.Seconds()
	if seconds < 0 {
		seconds = 0
	}
	r.mu.Lock()
	r.completions[bounded(outcome, "succeeded", "failed", "cancelled", "shutdown", "lease_lost", "error")]++
	r.duration.count++
	r.duration.sum += seconds
	for i, bound := range durationBuckets {
		if seconds <= bound {
			r.duration.buckets[i]++
		}
	}
	r.mu.Unlock()
}

func (r *Recorder) AddActiveJobs(delta int64) {
	r.mu.Lock()
	r.active += delta
	if r.active < 0 {
		r.active = 0
	}
	r.mu.Unlock()
}

func bounded(value string, allowed ...string) string {
	for _, candidate := range allowed {
		if value == candidate {
			return value
		}
	}
	return "other"
}

// ServeHTTP exposes Prometheus text format without job IDs, payloads, or worker IDs.
func (r *Recorder) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	r.mu.Lock()
	polls := clone(r.polls)
	heartbeats := clone(r.heartbeats)
	completions := clone(r.completions)
	claimed, active, duration := r.claimed, r.active, r.duration
	r.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_queue_poll_total Queue polling attempts by result.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_queue_poll_total counter")
	writeCounters(w, "cip_worker_queue_poll_total", "result", polls)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_jobs_claimed_total Jobs claimed by this worker process.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_jobs_claimed_total counter")
	_, _ = fmt.Fprintf(w, "cip_worker_jobs_claimed_total %d\n", claimed)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_heartbeats_total Lease heartbeat attempts by result.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_heartbeats_total counter")
	writeCounters(w, "cip_worker_heartbeats_total", "result", heartbeats)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_job_completions_total Finished job executions by outcome.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_job_completions_total counter")
	writeCounters(w, "cip_worker_job_completions_total", "outcome", completions)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_active_jobs Current jobs executing in this worker process.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_active_jobs gauge")
	_, _ = fmt.Fprintf(w, "cip_worker_active_jobs %d\n", active)
	_, _ = fmt.Fprintln(w, "# HELP cip_worker_job_execution_duration_seconds Job execution duration in seconds.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_worker_job_execution_duration_seconds histogram")
	for i, bound := range durationBuckets {
		_, _ = fmt.Fprintf(w, "cip_worker_job_execution_duration_seconds_bucket{le=%q} %d\n", strconv.FormatFloat(bound, 'g', -1, 64), duration.buckets[i])
	}
	_, _ = fmt.Fprintf(w, "cip_worker_job_execution_duration_seconds_bucket{le=\"+Inf\"} %d\n", duration.count)
	_, _ = fmt.Fprintf(w, "cip_worker_job_execution_duration_seconds_sum %g\n", duration.sum)
	_, _ = fmt.Fprintf(w, "cip_worker_job_execution_duration_seconds_count %d\n", duration.count)
}

func writeCounters(w http.ResponseWriter, name, label string, values map[string]uint64) {
	for _, key := range []string{"empty", "claimed", "error", "renewed", "cancellation_requested", "lease_lost", "succeeded", "failed", "cancelled", "shutdown", "other"} {
		if value, ok := values[key]; ok {
			_, _ = fmt.Fprintf(w, "%s{%s=%q} %d\n", name, label, key, value)
		}
	}
}

func clone(values map[string]uint64) map[string]uint64 {
	result := make(map[string]uint64, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}
