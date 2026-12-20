# P12 Decision Request (ADR-008)

Status: **decision needed** (blocks P12-T1..T5). No production crypto code changes were made.

## Context
- `docs/DECISIONS.md` ADR-008 records that P12 remains blocked: no audited production engine adopted; `DevStaticEcdhEngine` is dev-only and must not ship as production crypto.
- `apps/api/internal/config/config.go` already rejects `NOVA_CRYPTO_ENGINE=dev-static-ecdh` in production.
- This memo is only to get an explicit human decision; it does not modify ADR-008.

## Options (pick one)

### Option A — Defer/waive P12 for v1 (recommended for minimal risk now)
- Keep P12 formally deferred for v1.
- Keep `DevStaticEcdhEngine` dev-only; production config rejection remains as-is.
- No new crypto engine, no DB/message migration, no PQ columns.
- Unblocks launch decision by explicit waiver (Section 17 still records P12 as accepted gap).

### Option B — Approve P12-T3 guard only
- Add CI/guardrail that rejects `dev-static-ecdh` in production builds/config paths (defense-in-depth; aligns with existing runtime rejection).
- No production crypto engine adoption, no migration, no client protocol changes.
- Smallest code change; does **not** deliver real production E2EE.

### Option C — Approve a specific production PQ/hybrid engine (full P12 scope)
- Requires explicit human selection/approval of the engine/library and migration plan before coding.
- Must specify: chosen library/protocol (audited), key/storage schema changes, envelope/DB migration, client compatibility/rollout, and P12-T4/P12-T5 validation.
- Largest scope/risk; do not start without named engine + approval.

## Selected (human)
**P12 decision: B** (approve P12-T3 guard only). C engine/library details: not provided / not approved.

## Reply format (unblock)
Reply with: `P12 decision: A|B|C` and (for C) the exact engine/library + migration scope/approval.
