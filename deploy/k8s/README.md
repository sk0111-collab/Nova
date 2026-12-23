# Kubernetes manifests (P13-T4)

`deploy/k8s` holds the Kustomize base and a production overlay. It renders
without a cluster:

```sh
kubectl kustomize deploy/k8s/base
kubectl kustomize deploy/k8s/overlays/production
```

## Images

| Component               | Dockerfile              | Build context   |
| ----------------------- | ----------------------- | --------------- |
| API, worker, migrations | `apps/api/Dockerfile`   | `apps/api`      |
| Web                     | `apps/web/Dockerfile`   | repository root |
| Admin                   | `apps/admin/Dockerfile` | repository root |

The web and admin builds take `NEXT_PUBLIC_API_URL` (and the web build also
takes `NEXT_PUBLIC_MEDIA_ORIGIN` and `NEXT_PUBLIC_PUBLIC_MEDIA_BUCKET`) as build
arguments because Next.js inlines `NEXT_PUBLIC_*` at build time. The API image
carries the `api`, `worker`, and `migrate` binaries; Kubernetes overrides the
entrypoint for the worker Deployment and migration Job.

## Secrets

`base/secret.yaml` is a render-only placeholder and **must not be applied**.
Create the real Secret out of band:

```sh
kubectl -n nova create secret generic nova-secrets \
  --from-literal=NOVA_JWT_SECRET="$(openssl rand -base64 32)" \
  --from-literal=NOVA_ADMIN_JWT_SECRET="$(openssl rand -base64 32)" \
  --from-literal=NOVA_DATA_KEY="$(openssl rand -base64 32)" \
  --from-literal=NOVA_DB_URL="$MANAGED_POSTGRES_URL" \
  --from-literal=NOVA_REDIS_URL="$MANAGED_REDIS_URL" \
  --from-literal=NOVA_S3_ACCESS_KEY="$S3_ACCESS_KEY" \
  --from-literal=NOVA_S3_SECRET_KEY="$S3_SECRET_KEY"
```

Then remove `secret.yaml` from the overlay resources, or manage it with your
secret operator. The API rejects the placeholder values on purpose, and the
staging/production profiles reject `NOVA_CRYPTO_ENGINE=dev-static-ecdh`.

## Rollout order

1. Delete the previous migration Job (`Jobs` are immutable).
2. Apply the overlay; the `nova-migrate` Job runs `migrate up` against the
   managed database.
3. Once the Job succeeds, roll the API and worker Deployments.
4. Roll web and admin after the API reports ready.

`NOVA_CRYPTO_ENGINE=signal` is the only production-safe value in the base. P12
is still blocked on the audited Signal implementation decision (ADR-008), so the
API will fail its production start check until that engine exists — this is the
intended CI/deploy guard, not a missing manifest value.

## Observability

The API Deployment carries `prometheus.io/scrape` annotations for the internal
`:9090` metrics listener. The public `:8080` listener has no `/metrics` route.
Set `NOVA_OTEL_TRACES_EXPORTER=otlphttp` and
`NOVA_OTEL_EXPORTER_OTLP_ENDPOINT=https://collector.example` in `nova-config`
when a collector is available; production rejects non-HTTPS endpoints.
