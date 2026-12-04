# Session and security boundary

## Current operating mode

CIP is local-first and currently has no authentication provider or user-account system.

- The web application does not show a login form or claim that a user is authenticated.
- The current session adapter returns `not-configured`. This is an explicit capability state, not an anonymous identity or an authenticated local user.
- No access token, refresh token, password, or session credential is stored in browser storage.
- No client-side role or permission checks are treated as authorization.
- The Go API remains the authority for authentication and authorization when those capabilities are introduced.

The Go API currently defaults to `127.0.0.1:8080`. This loopback default is appropriate for the local-only development baseline, but it is not a substitute for authentication if the bind address is changed to a network interface or the service is deployed remotely. Do not expose an unauthenticated API to an untrusted network.

## Session adapter contract

`apps/web/lib/session/adapter.ts` defines a small, UI-independent seam:

- `not-configured`: no authentication provider has been integrated; this is the only state returned by the current implementation.
- `anonymous`: a configured provider has confirmed that no user session exists.
- `authenticated`: a configured provider has validated a session and supplies an opaque subject identifier.

The adapter is asynchronous so a future provider can validate a server-managed session. It does not define token transport, cookie policy, identity claims, or authorization rules. Those belong to a separately reviewed provider integration and backend contract.

The default adapter is deliberately inert. It does not mint IDs, infer identity from the machine, create a local password, or persist session state. Its behavior is covered by unit tests.

## Requirements before network or multi-user deployment

1. Select an authentication provider and document the threat model.
2. Enforce authentication and authorization in Go middleware or the owning backend boundary; frontend route guards are presentation only.
3. Prefer server-managed, Secure, HttpOnly, appropriately SameSite cookies for browser sessions where compatible with the selected provider. Define CSRF protections for state-changing requests.
4. Define session expiry, rotation, revocation, logout, and account recovery behavior.
5. Validate issuer, audience, signature, expiry, and intended token use when using signed tokens. Never accept unsigned or algorithm-confused tokens.
6. Define CORS, trusted origins, reverse-proxy headers, TLS termination, and cookie scope explicitly.
7. Add tests proving unauthenticated requests are rejected and authorization is enforced on every protected backend operation.
8. Keep secrets server-side; never expose provider secrets through `NEXT_PUBLIC_*`, client bundles, logs, or browser storage.

## Non-goals for M8.4

- No home-grown password authentication.
- No fake login/logout UI.
- No token persistence or browser-managed session cookies.
- No user database, roles, permissions, or protected business endpoints.
- No claim that loopback binding alone secures a network deployment.

M8.4 establishes the explicit frontend seam and current local-session behavior. Provider selection and actual authentication remain a separately scoped security integration.
