# Instrument discovery contract

## Purpose

Instrument discovery describes tradable venue listings, not canonical assets. A listing such as BTCUSDT is identified within a venue and market type and references provider-scoped base/quote asset IDs. Those asset references must be resolved through the asset catalog before creating or updating canonical instrument records.

## Request

InstrumentDiscoveryRequest supports bounded query text, venue code, optional market type, optional provider-scoped base/quote asset filters, and the shared opaque cursor pagination contract. Page size is bounded to 1–1000. The adapter must honor context cancellation and return no more than the requested limit.

## Candidate

InstrumentCandidate includes:
- provider-scoped external instrument ID;
- venue code and venue symbol;
- market type: spot, perpetual, or future;
- trading status: active, inactive, or delisted;
- provider-scoped external base and quote asset IDs;
- optional positive exact-decimal price tick and quantity step.

Base and quote references are not canonical asset IDs. They must be resolved independently; a symbol string must never be parsed to infer canonical asset identity. Base and quote references must differ.

## Validation and safety

The shared validator enforces bounded identifiers, valid market/status enums, positive exact-decimal trading increments, page bounds, continuation consistency, and duplicate external instrument ID rejection within a page. Decimal increments remain strings to avoid floating-point precision loss.

Providers advertising instrument.discovery must implement InstrumentDiscoveryAdapter. Unsupported capability is explicit, not an empty success. Provider-specific venue symbol conventions remain opaque metadata and are not treated as globally unique identity.

## Persistence boundary

The existing schema already provides cip.instruments and cip.instrument_provider_mappings. This contract does not add a duplicate table, perform network calls, automatically resolve asset references, or mutate mappings. A later application workflow must resolve base/quote assets and persist instrument plus provider mapping transactionally.
