# Provider Asset Discovery contract

## Purpose

Provider asset discovery retrieves provider-scoped asset candidates through a normalized capability contract. It does not create or merge canonical catalog records.

## Contract

- Providers must advertise `asset.discovery` and implement `provider.AssetDiscoveryAdapter`.
- Requests support a bounded query (256 Unicode characters), optional chain ID, an opaque UTF-8 cursor (maximum 4 KiB), and the shared page-size contract (1–1000).
- Responses use normalized `AssetCandidate` values and provider-scoped `ExternalID` (maximum 512 bytes); candidate names and symbols are bounded to 256 and 64 Unicode characters.
- A page cannot exceed the requested limit, contain duplicate external IDs, or expose inconsistent continuation metadata.
- Candidates require valid asset metadata. Chain ID and contract address are paired; contract addresses are already normalized by chain-specific adapter logic.
- Context cancellation and provider error classification remain mandatory adapter responsibilities.

## Identity and persistence boundary

An `AssetCandidate` is not an `asset.Asset` canonical record. The external ID is meaningful only within the provider namespace. Names and symbols are never identity keys. Candidates must be passed to the Asset Catalog identity-resolution workflow before persistence or merge decisions.

## Non-goals

This contract does not implement concrete provider adapters, automatic multi-page traversal, persistence, canonical asset creation, or scanner APIs. Those are separate M9 increments.
