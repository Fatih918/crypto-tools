package httpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

type Server struct {
	httpServer *http.Server
}

type ReadinessCheck func(context.Context) error

func New(addr string, logger *slog.Logger, checks ...ReadinessCheck) *Server {
	return newServer(addr, logger, nil, nil, nil, nil, checks...)
}

func NewWithScanner(addr string, logger *slog.Logger, check ReadinessCheck, scannerHandler http.Handler) *Server {
	return newServer(addr, logger, scannerHandler, nil, nil, nil, check)
}

func NewWithHandlers(addr string, logger *slog.Logger, check ReadinessCheck, scannerHandler, riskAssessmentHandler http.Handler) *Server {
	return newServer(addr, logger, scannerHandler, riskAssessmentHandler, nil, nil, check)
}

func NewWithBacktestHandler(addr string, logger *slog.Logger, check ReadinessCheck, scannerHandler, riskAssessmentHandler, backtestHandler http.Handler, experimentHandlers ...http.Handler) *Server {
	var experimentHandler http.Handler
	if len(experimentHandlers) > 0 {
		experimentHandler = experimentHandlers[0]
	}
	return newServer(addr, logger, scannerHandler, riskAssessmentHandler, backtestHandler, experimentHandler, check)
}

func newServer(addr string, logger *slog.Logger, scannerHandler, riskAssessmentHandler, backtestHandler, experimentHandler http.Handler, checks ...ReadinessCheck) *Server {
	mux := http.NewServeMux()
	metrics := newHTTPMetrics()
	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc("GET /metrics", metrics.serveHTTP)
	if scannerHandler != nil {
		mux.Handle("GET /api/v1/market/scanner", scannerHandler)
	}
	if riskAssessmentHandler != nil {
		mux.Handle("/api/v1/intelligence/risk-assessments", riskAssessmentHandler)
		mux.Handle("/api/v1/intelligence/risk-assessments/", riskAssessmentHandler)
	}
	if backtestHandler != nil {
		mux.Handle("/api/v1/backtests", backtestHandler)
		mux.Handle("/api/v1/backtests/", backtestHandler)
	}
	if experimentHandler != nil {
		mux.Handle("/api/v1/experiments/", experimentHandler)
	}

	var check ReadinessCheck
	if len(checks) > 0 {
		check = checks[0]
	}
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		readyHandler(w, r, check)
	})

	handler := metrics.middleware(mux)
	handler = requestID(handler)
	handler = accessLog(logger, handler)
	handler = recoverPanic(logger, handler)

	return &Server{httpServer: &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}}
}

func (s *Server) ListenAndServe() error {
	return s.httpServer.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

type healthResponse struct {
	Status string `json:"status"`
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

func readyHandler(w http.ResponseWriter, r *http.Request, check ReadinessCheck) {
	if check != nil {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := check(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "not_ready"})
			return
		}
	}
	writeJSON(w, http.StatusOK, healthResponse{Status: "ready"})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
