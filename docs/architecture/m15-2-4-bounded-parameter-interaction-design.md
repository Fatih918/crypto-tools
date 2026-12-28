# M15.2.4 — Bounded parameter interaction design

## Purpose

Explore whether two numeric strategy parameters interact without turning sensitivity analysis into an unbounded grid search. This increment is a deterministic domain design only; it does not enqueue or execute M13 backtests.

## Input contract

The builder requires the immutable parent experiment plan, the integrity-verified M14 selection artifact, the canonical M15.2.1 one-factor sensitivity plan, the matching strategy definition, and an explicit list of parameter pairs.

Each pair must reference two distinct parameters already declared in the one-factor sensitivity plan. Pair names are canonicalized lexicographically; duplicate pairs and unknown parameters are rejected.

## Candidate generation

For each requested pair, the builder combines the available lower/upper neighbor of the first parameter with the available lower/upper neighbor of the second parameter. Each generated candidate changes exactly those two parameter values; every other strategy parameter and every non-parameter M13 assumption remains fixed.

The baseline is referenced but never rerun. Candidate input fingerprints are derived from the validation usable range in the sensitivity plan. The final-test partition and its evidence are not read.

## Determinism and bounds

- At most 8 explicitly requested pairs.
- At most 32 generated candidates.
- At most the parent experiment's MaxTrials candidate budget.
- Aggregate candle evaluation cost must fit the parent MaxTotalCandles budget.
- Pair ordering and candidate ordering are deterministic.
- Candidate IDs bind source sensitivity fingerprint, pair names, directions, and exact input fingerprint.
- Duplicate normalized parameter configurations fail closed; candidates are never silently truncated to fit a budget.

## Non-goals

- No full Cartesian product or automatic all-pairs expansion.
- No adaptive or Bayesian search.
- No candidate execution, queue lifecycle, persistence schema, or result classification in this domain increment.
- No baseline rerun, final-test access, or live trading.

## Acceptance

Domain tests cover deterministic pair canonicalization, exact two-parameter changes, validation-range binding, invalid/duplicate pair rejection, tamper detection after envelope rehash, and candidate/candle budget enforcement.
