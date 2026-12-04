export type HealthResponse = {
  status: "ok";
};

export type ReadinessResponse =
  | { status: "ready" }
  | { status: "not_ready" };

export type ApiClientOptions = {
  baseUrl: string;
  timeoutMs?: number;
  fetchImpl?: typeof fetch;
};

export class ApiNetworkError extends Error {
  constructor() {
    super("The API could not be reached");
    this.name = "ApiNetworkError";
  }
}

export class ApiTimeoutError extends Error {
  constructor() {
    super("The API request timed out");
    this.name = "ApiTimeoutError";
  }
}

export class ApiAbortedError extends Error {
  constructor() {
    super("The API request was aborted");
    this.name = "ApiAbortedError";
  }
}

export class ApiHttpError extends Error {
  public readonly status: number;
  public readonly requestId: string | null;

  constructor(status: number, requestId: string | null) {
    super(`The API returned HTTP ${status}`);
    this.name = "ApiHttpError";
    this.status = status;
    this.requestId = requestId;
  }
}

export class ApiResponseError extends Error {
  constructor() {
    super("The API returned an invalid response");
    this.name = "ApiResponseError";
  }
}

type RequestResult = {
  status: number;
  body: unknown;
  requestId: string | null;
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function newRequestId(): string {
  return globalThis.crypto.randomUUID();
}

export function createApiClient(options: ApiClientOptions) {
  const baseUrl = options.baseUrl.replace(/\/$/, "");
  const timeoutMs = options.timeoutMs ?? 5_000;
  const fetchImpl = options.fetchImpl ?? fetch;

  if (!Number.isFinite(timeoutMs) || timeoutMs <= 0) {
    throw new Error("timeoutMs must be a positive finite number");
  }

  async function get(path: "/healthz" | "/readyz", signal?: AbortSignal): Promise<RequestResult> {
    const controller = new AbortController();
    const requestId = newRequestId();
    let timedOut = false;

    const onAbort = () => controller.abort();
    signal?.addEventListener("abort", onAbort, { once: true });
    if (signal?.aborted) controller.abort();

    const timeout = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, timeoutMs);

    try {
      let response: Response;
      try {
        response = await fetchImpl(`${baseUrl}${path}`, {
          method: "GET",
          headers: {
            Accept: "application/json",
            "X-Request-ID": requestId,
          },
          signal: controller.signal,
          cache: "no-store",
        });
      } catch {
        if (timedOut) throw new ApiTimeoutError();
        if (signal?.aborted) throw new ApiAbortedError();
        throw new ApiNetworkError();
      }

      const responseRequestId = response.headers.get("X-Request-ID") ?? null;
      let body: unknown;
      try {
        body = await response.json();
      } catch {
        throw new ApiResponseError();
      }

      return {
        status: response.status,
        body,
        requestId: responseRequestId,
      };
    } finally {
      clearTimeout(timeout);
      signal?.removeEventListener("abort", onAbort);
    }
  }

  return {
    async health(signal?: AbortSignal): Promise<HealthResponse> {
      const result = await get("/healthz", signal);
      if (result.status < 200 || result.status >= 300) {
        throw new ApiHttpError(result.status, result.requestId);
      }
      if (!isRecord(result.body) || result.body.status !== "ok") {
        throw new ApiResponseError();
      }
      return { status: "ok" };
    },

    async readiness(signal?: AbortSignal): Promise<ReadinessResponse> {
      const result = await get("/readyz", signal);
      if (!isRecord(result.body)) throw new ApiResponseError();

      if (result.status === 200 && result.body.status === "ready") {
        return { status: "ready" };
      }
      if (result.status === 503 && result.body.status === "not_ready") {
        return { status: "not_ready" };
      }
      if (result.status < 200 || result.status >= 300) {
        throw new ApiHttpError(result.status, result.requestId);
      }
      throw new ApiResponseError();
    },
  };
}
