export type SessionState =
  | { readonly kind: "not-configured" }
  | { readonly kind: "anonymous" }
  | {
      readonly kind: "authenticated";
      readonly subject: string;
    };

export interface SessionAdapter {
  getSession(): Promise<SessionState>;
}

/**
 * The current local-first application has no authentication provider.
 * This adapter reports that fact explicitly; it does not create a session,
 * infer identity, or persist credentials.
 */
export function createUnconfiguredSessionAdapter(): SessionAdapter {
  return {
    async getSession(): Promise<SessionState> {
      return { kind: "not-configured" };
    },
  };
}
