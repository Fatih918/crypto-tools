package httpserver

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const durationBucketCount = 11

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type requestMetricKey struct {
	method string
	route  string
	status string
}

type requestMetricValue struct {
	count   uint64
	sum     float64
	buckets [durationBucketCount]uint64
}

type httpMetrics struct {
	mu     sync.Mutex
	values map[requestMetricKey]*requestMetricValue
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{values: make(map[requestMetricKey]*requestMetricValue)}
}

func (m *httpMetrics) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)

		if recorder.status == 0 {
			recorder.status = http.StatusOK
		}
		key := requestMetricKey{
			method: metricMethod(r.Method),
			route:  metricRoute(r.URL.Path),
			status: metricStatus(recorder.status),
		}
		elapsed := time.Since(start).Seconds()

		m.mu.Lock()
		value := m.values[key]
		if value == nil {
			value = &requestMetricValue{}
			m.values[key] = value
		}
		value.count++
		value.sum += elapsed
		for i, bound := range durationBuckets {
			if elapsed <= bound {
				value.buckets[i]++
			}
		}
		m.mu.Unlock()
	})
}

func (m *httpMetrics) serveHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	snapshot := make(map[requestMetricKey]requestMetricValue, len(m.values))
	for key, value := range m.values {
		snapshot[key] = *value
	}
	m.mu.Unlock()

	keys := make([]requestMetricKey, 0, len(snapshot))
	for key := range snapshot {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.method != b.method {
			return a.method < b.method
		}
		if a.route != b.route {
			return a.route < b.route
		}
		return a.status < b.status
	})

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintln(w, "# HELP cip_http_requests_total Total HTTP requests handled by the API.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_http_requests_total counter")
	_, _ = fmt.Fprintln(w, "# HELP cip_http_request_duration_seconds HTTP request duration in seconds.")
	_, _ = fmt.Fprintln(w, "# TYPE cip_http_request_duration_seconds histogram")

	for _, key := range keys {
		value := snapshot[key]
		labels := fmt.Sprintf("method=%q,route=%q,status_class=%q", key.method, key.route, key.status)
		_, _ = fmt.Fprintf(w, "cip_http_requests_total{%s} %d\n", labels, value.count)
		for i, bound := range durationBuckets {
			_, _ = fmt.Fprintf(w, "cip_http_request_duration_seconds_bucket{%s,le=%q} %d\n",
				labels, formatBucket(bound), value.buckets[i])
		}
		_, _ = fmt.Fprintf(w, "cip_http_request_duration_seconds_bucket{%s,le=\"+Inf\"} %d\n",
			labels, value.count)
		_, _ = fmt.Fprintf(w, "cip_http_request_duration_seconds_sum{%s} %g\n", labels, value.sum)
		_, _ = fmt.Fprintf(w, "cip_http_request_duration_seconds_count{%s} %d\n", labels, value.count)
	}
}

func formatBucket(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

func metricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func metricRoute(path string) string {
	switch path {
	case "/healthz":
		return "health"
	case "/readyz":
		return "readiness"
	default:
		if path == "/api/v1/backtests" || strings.HasPrefix(path, "/api/v1/backtests/") {
			return "backtests"
		}
		return "other"
	}
}

func metricStatus(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	default:
		return "5xx"
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}
