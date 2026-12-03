import assert from "node:assert/strict";
import { setTimeout as delay } from "node:timers/promises";
import { test } from "node:test";

import {
  ApiAbortedError,
  ApiHttpError,
  ApiNetworkError,
  ApiResponseError,
  ApiTimeoutError,
  createApiClient,
} from "../lib/api/client.ts";

function response(status: number, body: unknown, requestId = "server-request-id"): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type": "application/json",
      "X-Request-ID": requestId,
    },
  });
}

test("health accepts the documented healthy response and sends a request ID", async () => {
  let request: RequestInit | undefined;
  const client = createApiClient({
    baseUrl: "http://localhost:8080/",
    fetchImpl: async (_input, init) => {
      request = init;
      return response(200, { status: "ok" });
    },
  });

  assert.deepEqual(await client.health(), { status: "ok" });
  assert.equal(request?.method, "GET");
  assert.equal(new Headers(request?.headers).get("Accept"), "application/json");
  assert.ok(new Headers(request?.headers).get("X-Request-ID"));
});

test("readiness distinguishes the documented not-ready response", async () => {
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    fetchImpl: async () => response(503, { status: "not_ready" }),
  });

  assert.deepEqual(await client.readiness(), { status: "not_ready" });
});

test("unexpected HTTP status is surfaced without exposing response details", async () => {
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    fetchImpl: async () => response(500, { error: "private database detail" }),
  });

  await assert.rejects(client.health(), (error: unknown) => {
    assert.ok(error instanceof ApiHttpError);
    assert.equal(error.status, 500);
    assert.equal(error.requestId, "server-request-id");
    assert.equal(error.message.includes("private"), false);
    return true;
  });
});

test("malformed JSON is classified as an invalid response", async () => {
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    fetchImpl: async () => new Response("{", { status: 200 }),
  });

  await assert.rejects(client.health(), ApiResponseError);
});

test("network failures are classified", async () => {
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    fetchImpl: async () => {
      throw new TypeError("socket detail");
    },
  });

  await assert.rejects(client.health(), ApiNetworkError);
});

test("timeout is distinguished from caller cancellation", async () => {
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    timeoutMs: 10,
    fetchImpl: async (_input, init) => {
      await new Promise<void>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => reject(new Error("aborted")), { once: true });
      });
      return response(200, { status: "ok" });
    },
  });

  await assert.rejects(client.health(), ApiTimeoutError);
});

test("caller cancellation is distinguished from timeout", async () => {
  const controller = new AbortController();
  const client = createApiClient({
    baseUrl: "http://localhost:8080",
    timeoutMs: 1_000,
    fetchImpl: async (_input, init) => {
      await new Promise<void>((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => reject(new Error("aborted")), { once: true });
      });
      return response(200, { status: "ok" });
    },
  });

  const pending = client.health(controller.signal);
  await delay(5);
  controller.abort();
  await assert.rejects(pending, ApiAbortedError);
});
