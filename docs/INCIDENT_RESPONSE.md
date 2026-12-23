# Incident Response (P13-T5)

This document defines how Nova operators detect, triage, contain, and recover
from production incidents. It is an operator runbook, not a legal notice.

## Severity levels

| Severity | Meaning                                           | Examples                                                                              | Initial response                      |
| -------- | ------------------------------------------------- | ------------------------------------------------------------------------------------- | ------------------------------------- |
| SEV-1    | Active security breach, data loss, or full outage | Credential leak, unauthorized admin access, DB corruption/loss, total API outage      | Immediate, continuous until contained |
| SEV-2    | Major degradation or contained security issue     | Elevated 5xx, WS outage, push/email outage, suspicious auth pattern, failed migration | Within 30 minutes                     |
| SEV-3    | Partial degradation, no data loss                 | Single background job failing, elevated latency, non-critical UI errors               | Same business day                     |
| SEV-4    | Minor defect / follow-up                          | Cosmetic bug, doc gap, low-volume error                                               | Normal backlog                        |

Escalate one level when customer data confidentiality/integrity is uncertain.

## Roles

- **Incident commander (IC):** owns timeline, decisions, and communications.
- **Ops lead:** executes infrastructure changes (scale, rollback, restore, secrets).
- **App lead:** diagnoses application behavior, validates fixes, reviews logs.
- **Comms owner:** prepares internal/user-facing updates after IC approval.

One person may hold multiple roles in a small team, but the IC role must be
explicit.

## First 15 minutes

1. **Acknowledge** the alert/report and create an incident channel/thread.
2. **Assign** IC and roles.
3. **Classify** severity and affected surface (API, web, admin, worker, DB,
   Redis, S3, push, SMTP).
4. **Capture evidence** before destructive actions:
   - timestamps (UTC), reporter, affected endpoints/users/tenants;
   - `kubectl -n nova get pods`;
   - `kubectl -n nova logs deploy/nova-api --tail=200`;
   - `kubectl -n nova logs deploy/nova-worker --tail=200`;
   - relevant Grafana panels / Prometheus alerts (`deploy/prometheus/alerts.yml`);
   - request IDs from error responses (`X-Request-Id`).
5. **Contain** first, then eradicate.

## Detection sources

- Prometheus alerts: `deploy/prometheus/alerts.yml`.
- Grafana dashboard: `deploy/grafana/nova-dashboard.json`.
- API/worker structured JSON logs (trace/span IDs when OTel is enabled).
- Health/readiness probes: `GET /healthz`, `GET /readyz`.
- User reports, support inbox, admin moderation queue anomalies.
- CI/security alerts (Semgrep, Trivy, govulncheck, pnpm audit, ZAP).

## Containment playbooks

### API outage / high 5xx

- Check rollout state: `kubectl -n nova rollout status deploy/nova-api`.
- If caused by a bad release, roll back:

```sh
kubectl -n nova rollout undo deployment/nova-api
kubectl -n nova rollout undo deployment/nova-worker
```

- If DB is unhealthy, stop writes (scale API/worker to 0) before restore.
- Confirm `/readyz` and error-rate recovery before declaring mitigated.

### Bad migration / data integrity risk

- Freeze writes: scale API and worker to 0.
- Record `SELECT version, dirty FROM schema_migrations;` and the failing output.
- Restore from snapshot/logical backup using `docs/BACKUP_RESTORE.md`.
- Do not run `migrate force` blindly; inspect the migration SQL first.

### Suspected credential/token leak

- Rotate affected secrets in the secret manager and Kubernetes Secret:
  `NOVA_JWT_SECRET`, `NOVA_ADMIN_JWT_SECRET`, `NOVA_DATA_KEY`, DB/Redis/S3/SMTP
  credentials as applicable.
- Restart API/worker after secret rotation.
- Invalidate sessions where possible (user/admin session revocation paths).
- Preserve audit evidence (logs, admin audit records, request IDs).
- Assess whether data was accessed/exfiltrated; escalate to SEV-1.

### Abuse / spam / account takeover wave

- Apply rate-limit/WAF controls at the edge.
- Use admin moderation endpoints to suspend abusive accounts/content.
- Review `admin_audit_logs` and auth-related logs.
- Force password resets / revoke sessions for affected users.
- File a follow-up for detection gaps.

### Object storage exposure

- Revert bucket policy/public-access changes immediately.
- Confirm private bucket remains non-public (`block_public_*` true).
- Rotate S3 credentials if leaked.
- Inventory affected object keys and versions; restore prior object versions if
  needed.

## Communications

- Internal updates: every 30 minutes for SEV-1/2 until mitigated.
- External/user updates: only IC-approved, factual, no speculation.
- Security incidents: do not disclose exploit details before a fix is deployed.
- Record decisions, timestamps, and command output summaries in the incident log.

## Recovery and closure

An incident is resolved only when:

- impact has stopped (alerts cleared or within normal baseline);
- data integrity is verified (see `docs/BACKUP_RESTORE.md` verification);
- temporary mitigations are either removed or documented as permanent controls;
- monitoring is in place for recurrence.

Within 5 business days produce a post-incident review containing:

- timeline (UTC);
- root cause and contributing factors;
- customer/data impact;
- what detected it and what should have detected it sooner;
- corrective actions with owners and due dates.

## Evidence to preserve

- Request IDs, logs, metrics screenshots/links, alert timestamps.
- Deployment/version (`git` SHA, image tag, migration version).
- DB snapshot ID / backup filename and checksum when used.
- Admin audit log entries related to the incident.
- For security incidents: preserve access logs and do not rotate/delete evidence
  before capture.

## Local drill notes

- Restore drill procedure and evidence: `docs/BACKUP_RESTORE.md` ("Restore drill
  log").
- Security CI triage and accepted gaps: `docs/SECURITY_CI.md`.
- Observability endpoints and metrics: `docs/OBSERVABILITY.md`.
