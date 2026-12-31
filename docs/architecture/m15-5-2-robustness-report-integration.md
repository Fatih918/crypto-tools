# M15.5.2 — Final-test robustness report integration

## Purpose

Attach the M15.4 bias/robustness diagnostics to the immutable M15.5 validation report without treating caller-supplied universe or trial data as verified evidence.

## Assembly contract

- The report is built only when the protocol-declared final-test evaluation has a succeeded M13 run and integrity-verified result.
- The final-test run is re-resolved from the persisted validation protocol, accepted queue attempt, immutable evaluation/run binding, and M13 run manifest.
- Execution-stress evidence is selected by the exact final-test baseline run. If no artifact exists, stress coverage is explicitly incomplete. If more than one stress plan references the same baseline, assembly rejects the ambiguity rather than selecting the latest record.
- When present, the stress artifact is independently re-resolved against immutable M13 manifests/results before assembly. The robustness report embeds its artifact fingerprint and exact scenario set.
- Validation-report persistence verifies that the embedded robustness report references an existing immutable stress artifact with matching baseline run, input/result fingerprints, baseline net PnL, and scenarios.
- The report domain verifies that robustness identity matches the protocol final-test evaluation.
- Missing point-in-time universe and complete trial-ledger sources remain explicit incomplete diagnostics. They are not replaced with current instrument membership or client-provided counts.
- Promotion distinguishes missing evidence (incomplete) from a demonstrated failed invariant (fail). Both block promotion.

## Current limitations

The current instrument registry is a current-state catalogue, not a historical point-in-time universe ledger. It cannot establish delisted-asset coverage for an earlier evaluation date. The existing trial lifecycle ledger is experiment-scoped; it is not yet reconciled with every sensitivity, interaction, walk-forward, and other research candidate. Therefore the survivorship and data-snooping checks remain incomplete until those authoritative sources are connected.

## Verification

The PR adds deterministic domain tests for final-test identity and incomplete-gate semantics, application tests for protocol-scoped stress evidence resolution, and PostgreSQL acceptance coverage for baseline/fingerprint lookups. Full CI remains the acceptance gate.
