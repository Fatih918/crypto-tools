"use client";

import { useEffect } from "react";

export default function Error({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    // Keep the boundary intentionally quiet; detailed errors belong in server logs.
    void error;
  }, [error]);

  return (
    <main className="route-state" role="alert">
      <p className="eyebrow">APPLICATION ERROR</p>
      <h1>Something went wrong.</h1>
      <p className="route-state-copy">
        The page could not be rendered. You can retry without losing the rest of the workspace.
      </p>
      <button className="backend-status-refresh" type="button" onClick={reset}>
        Try again
      </button>
    </main>
  );
}
