# Asset Catalog domain

## Purpose

The Asset Catalog owns canonical economic asset identity. It does not own venue-specific listings, candles, or provider transport.

## Identity rules

- A ticker or display symbol is descriptive metadata, never a globally unique identity.
- A contract-backed asset is identified by the pair of chain ID and chain-normalized contract address.
- Contract address normalization is chain-specific and must happen at the provider/chain adapter boundary. The domain package preserves the normalized value and never lowercases it implicitly.
- An asset without a contract address has no globally safe identity from its name or ticker. It must be linked through an explicit provider-scoped external asset ID.
- Provider external IDs are unique only inside their provider namespace.
- An instrument remains a venue-specific listing that references base and quote assets. It is not an asset alias.

## Ownership

The `internal/asset` package owns the canonical Asset model, validation, and identity primitives. The existing `cip.assets` table remains the single persistence source of truth. Market-data persistence temporarily accepts the asset domain type as an alias while continuing to own venues, instruments, candles, ingestion, and coverage.

No new asset table or duplicate identity store is introduced in M9.1. Provider mapping persistence and reconciliation behavior are implemented in later M9 increments.

## Non-goals

M9.1 does not call provider APIs, automatically merge assets, infer identity from ticker similarity, or expose public scanner endpoints. Those behaviors require explicit provider discovery and identity-resolution policies.
