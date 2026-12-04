import assert from "node:assert/strict";
import test from "node:test";
import { createUnconfiguredSessionAdapter } from "../lib/session/adapter.ts";

test("unconfigured session adapter reports that authentication is not configured", async () => {
  const adapter = createUnconfiguredSessionAdapter();

  assert.deepEqual(await adapter.getSession(), {
    kind: "not-configured",
  });
});

test("unconfigured session adapter does not retain session state between reads", async () => {
  const adapter = createUnconfiguredSessionAdapter();

  const first = await adapter.getSession();
  const second = await adapter.getSession();

  assert.deepEqual(first, { kind: "not-configured" });
  assert.deepEqual(second, { kind: "not-configured" });
  assert.notStrictEqual(first, second);
});
