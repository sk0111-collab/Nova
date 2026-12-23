# Terraform skeleton (P13-T4)

This directory provisions the three managed services the production Kustomize
overlay expects: RDS for PostgreSQL 16, ElastiCache for Redis 7.1, and the
private/public S3 buckets. It is a skeleton, not a turnkey platform.

```sh
cd deploy/terraform
terraform init
terraform fmt -check -recursive
terraform validate
terraform plan -out=tfplan     # requires credentials and tfvars
```

`terraform validate` needs no cloud credentials. `plan`/`apply` do.

## What is created

| Resource                                  | Purpose                                                                  | Connection               |
| ----------------------------------------- | ------------------------------------------------------------------------ | ------------------------ |
| `aws_db_instance.postgres`                | Multi-AZ Postgres 16, gp3, encrypted, 7-day backups, deletion protection | `NOVA_DB_URL`            |
| `aws_elasticache_replication_group.redis` | Two-node Redis 7.1 with automatic failover, TLS and at-rest encryption   | `NOVA_REDIS_URL`         |
| `aws_s3_bucket.private`                   | Encrypted, versioned, private uploads; denies non-TLS access             | `NOVA_S3_PRIVATE_BUCKET` |
| `aws_s3_bucket.public`                    | Public-read media objects with presigned-upload CORS                     | `NOVA_S3_PUBLIC_BUCKET`  |

Security groups only accept Postgres/Redis traffic from
`app_security_group_ids`; the databases live in `private_subnet_ids` and are not
publicly accessible.

## Required inputs

- `vpc_id`, `private_subnet_ids` (at least two AZs), `app_security_group_ids`
- `db_password` (sensitive; pass via `TF_VAR_db_password`)
- `private_bucket_name`, `public_bucket_name` (globally unique)

See `terraform.tfvars.example`. Copy it to `terraform.tfvars` (gitignored) or
pass `-var-file`.

## What is intentionally left out

- **State backend**: uncomment and fill the `backend "s3"` block in
  `versions.tf`; never share local state.
- **Secrets management**: the skeleton takes the Postgres password and optional
  Redis AUTH token as sensitive variables. In a real deployment, source them
  from AWS Secrets Manager (or your manager of choice) instead of a tfvars file,
  and rotate them.
- **DNS/TLS**: certificates, hosted zones, and the `nova-tls` Secret referenced
  by `deploy/k8s/base/ingress.yaml`.
- **Workload IAM**: the API needs `s3:PutObject`/`s3:GetObject` on the private
  bucket and presign permissions; attach that through IRSA.
- **Provider lock**: run `terraform init` once and commit
  `.terraform.lock.hcl` so every operator resolves provider `6.75.0` identically.

## Wiring into Kubernetes

After `apply`, take the outputs and place them in `deploy/k8s/base/configmap.yaml`
(bucket names, S3 endpoint) and in the `nova-secrets` Secret (database and Redis
URLs). Production requires TLS for Postgres and Redis:

```
NOVA_DB_URL=postgres://nova:<password>@<db_endpoint>:5432/nova?sslmode=require
NOVA_REDIS_URL=rediss://:<auth-token>@<redis_primary_endpoint>:6379/0
```

The API refuses `NOVA_ENV=production` with placeholder secrets and refuses
`NOVA_CRYPTO_ENGINE=dev-static-ecdh` in that profile (ADR-008).
