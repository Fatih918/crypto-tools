# Asset identity resolution

## Purpose

Identity resolution evaluates normalized provider candidates against a canonical asset catalog and its provider-scoped mappings. It produces deterministic, auditable decisions but does not create assets or mutate mappings.

## Matching precedence

1. An exact chain ID + chain-normalized contract address is the strongest cross-provider identity.
2. An existing provider ID + external asset ID mapping is authoritative only inside that provider namespace.
3. Name and symbol are descriptive metadata only. They are never matching keys.

If a provider mapping points to a different asset than the candidate's contract identity, the result is a conflict and requires review. Multiple canonical matches or multiple mappings are ambiguous. A dangling mapping to a missing asset invalidates the catalog snapshot.

## Batch duplicates

Candidates sharing an exact contract identity in one batch are grouped deterministically. The lexicographically smallest provider/external ID is the primary proposed candidate; other candidates reference it as duplicates. This does not create an asset or provider mapping.

## Decision statuses

- matched_contract: exact chain/contract match to one canonical asset.
- matched_provider: existing provider-scoped mapping resolves the candidate.
- proposed_new: contract identity is not in the catalog; a separate creation command is required.
- duplicate_candidate: another candidate in the same batch has the same contract identity.
- ambiguous: more than one canonical target is possible.
- conflict: provider mapping contradicts contract identity.
- unresolved: no contract identity or existing provider mapping exists.

Each decision carries provider/external identity, status, matched asset where applicable, matching basis, a reason, and an optional related candidate reference. The result is an audit-ready decision object; persistence and human approval are separate application commands.

## Safety boundary

Resolution is read-only and deterministic. It never merges canonical assets, changes an existing mapping, creates a canonical asset, or infers identity from ticker/name similarity. Callers must persist approved mapping decisions transactionally through the existing cip.asset_provider_mappings table in a later application workflow.
