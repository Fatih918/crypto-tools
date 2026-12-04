"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  ApiAbortedError,
  ApiHttpError,
  ApiNetworkError,
  ApiResponseError,
  ApiTimeoutError,
  createApiClient,
} from "@/lib/api/client";
import { getApiBaseUrl } from "@/lib/config/api";

type BackendStatus =
  | { kind: "checking" }
  | { kind: "ready" }
  | { kind: "not-ready" }
  | { kind: "unavailable"; message: string };

const api = createApiClient({ baseUrl: getApiBaseUrl() });

function getFailureMessage(error: unknown): string {
  if (error instanceof ApiTimeoutError) {
    return "The backend did not respond before the request timed out.";
  }
  if (error instanceof ApiNetworkError) {
    return "The backend could not be reached. Check that the Go API is running.";
  }
  if (error instanceof ApiHttpError) {
    return `The backend returned HTTP ${error.status}.`;
  }
  if (error instanceof ApiResponseError) {
    return "The backend returned a response that does not match its contract.";
  }
  if (error instanceof ApiAbortedError) {
    return "The status check was cancelled.";
  }
  return "The backend status could not be determined.";
}

export function BackendStatusPanel() {
  const [status, setStatus] = useState<BackendStatus>({ kind: "checking" });
  const [lastChecked, setLastChecked] = useState<string | null>(null);
  const activeRequest = useRef<AbortController | null>(null);

  const checkBackend = useCallback(async () => {
    activeRequest.current?.abort();
    const controller = new AbortController();
    activeRequest.current = controller;

    try {
      const [health, readiness] = await Promise.all([
        api.health(controller.signal),
        api.readiness(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      if (health.status !== "ok") {
        throw new ApiResponseError();
      }
      setStatus(
        readiness.status === "ready"
          ? { kind: "ready" }
          : { kind: "not-ready" },
      );
    } catch (error) {
      if (controller.signal.aborted || error instanceof ApiAbortedError) return;
      setStatus({ kind: "unavailable", message: getFailureMessage(error) });
    } finally {
      if (activeRequest.current === controller) {
        activeRequest.current = null;
        if (!controller.signal.aborted) {
          setLastChecked(new Date().toISOString());
        }
      }
    }
  }, []);

  const refresh = useCallback(() => {
    setStatus({ kind: "checking" });
    void checkBackend();
  }, [checkBackend]);

  useEffect(() => {
    let cancelled = false;

    void Promise.resolve().then(() => {
      if (!cancelled) {
        return checkBackend();
      }
    });

    return () => {
      cancelled = true;
      activeRequest.current?.abort();
    };
  }, [checkBackend]);

  const isChecking = status.kind === "checking";
  const statusLabel =
    status.kind === "ready"
      ? "Operational"
      : status.kind === "not-ready"
        ? "Dependency not ready"
        : status.kind === "unavailable"
          ? "Unavailable"
          : "Checking";

  return (
    <section
      className="backend-status"
      aria-labelledby="backend-status-title"
      aria-busy={isChecking}
    >
      <div className="backend-status-main">
        <div className="backend-status-heading">
          <span
            className={`backend-status-indicator backend-status-${status.kind}`}
            aria-hidden="true"
          />
          <div>
            <p className="backend-status-label">SYSTEM CONNECTION</p>
            <h2 id="backend-status-title">Backend status</h2>
          </div>
        </div>
        <p className="backend-status-value" role="status" aria-live="polite">
          {statusLabel}
        </p>
        {status.kind === "not-ready" ? (
          <p className="backend-status-detail">
            The API process is reachable, but a required dependency is not ready.
          </p>
        ) : null}
        {status.kind === "unavailable" ? (
          <p className="backend-status-detail">{status.message}</p>
        ) : null}
        {status.kind === "checking" ? (
          <p className="backend-status-detail">Checking API health and readiness…</p>
        ) : null}
        {lastChecked ? (
          <p className="backend-status-timestamp">
            Last checked: {new Date(lastChecked).toLocaleTimeString()}
          </p>
        ) : null}
      </div>
      <button
        className="backend-status-refresh"
        type="button"
        onClick={() => void refresh()}
        disabled={isChecking}
      >
        {isChecking ? "Checking…" : "Refresh status"}
      </button>
    </section>
  );
}
