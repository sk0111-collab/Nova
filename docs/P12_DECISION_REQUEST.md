# P12 Decision Request (ADR-008)

Status: **Option B selected (2026-12-23)**. P12-T1/T2/T4/T5 remain deferred for v1.

## Context

- `docs/DECISIONS.md` ADR-008 records that P12 remains blocked: no audited production engine adopted; `DevStaticEcdhEngine` is dev-only and must not ship as production crypto.
- `apps/api/internal/config/config.go` already rejects `NOVA_CRYPTO_ENGINE=dev-static-ecdh` in production.
- This memo records the explicit human decision; it does not implement production PQ/Signal crypto.

## Options (pick one)

### Option A - Defer/waive P12 for v1 (recommended for minimal risk now)

- Keep P12 formally deferred for v1.
- Keep `DevStaticEcdhEngine` dev-only; production config rejection remains as-is.
- No new crypto engine, no DB/message migration, no PQ columns.
- Unblocks launch decision by explicit waiver (Section 17 still records P12 as accepted gap).

### Option B - Approve P12-T3 guard only

- Add CI/guardrail that rejects `dev-static-ecdh` in production builds/config paths (defense-in-depth; aligns with existing runtime rejection).
- No production crypto engine adoption, no migration, no client protocol changes.
- Smallest code change; does **not** deliver real production E2EE.

### Option C - Approve a specific production PQ/hybrid engine (full P12 scope)

- Requires explicit human selection/approval of the engine/library and migration plan before coding.
- Must specify: chosen library/protocol (audited), key/storage schema changes, envelope/DB migration, client compatibility/rollout, and P12-T4/P12-T5 validation.
- Largest scope/risk; do not start without named engine + approval.

## Selected (human)

**P12 decision: B** (approve P12-T3 guard only). C engine/library details: not provided / not approved.

Selected on: 2026-12-23 (recorded in this session by explicit user instruction).

## What Option B means now

- Implemented in this change set: P12-T3 CI/guard script + tests + CI/Make wiring (defense-in-depth only).
- Still deferred (not implemented): P12-T1 audited engine selection, P12-T2 Signal/PQ engine + migration, P12-T4 calls, P12-T5 MLS evaluation/implementation.
- `NOVA_CRYPTO_ENGINE=dev-static-ecdh` remains dev/test only. Production/staging runtime config must reject it (`apps/api/internal/config/config.go`) and production config/manifest paths must not select it.
- No production E2EE claims for v1.

## Reply format (unblock)

Reply with: `P12 decision: A|B|C` and (for C) the exact engine/library + migration scope/approval.
