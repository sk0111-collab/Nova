output "db_endpoint" {
  description = "Postgres hostname; use it to build NOVA_DB_URL with ?sslmode=require."
  value       = aws_db_instance.postgres.address
}

output "db_port" {
  description = "Postgres port."
  value       = aws_db_instance.postgres.port
}

output "db_name" {
  description = "Database name created by RDS."
  value       = aws_db_instance.postgres.db_name
}

output "redis_primary_endpoint" {
  description = "ElastiCache primary endpoint. TLS is mandatory; set NOVA_REDIS_URL to rediss://..."
  value       = aws_elasticache_replication_group.redis.primary_endpoint_address
}

output "redis_port" {
  description = "Redis port."
  value       = aws_elasticache_replication_group.redis.port
}

output "private_bucket_name" {
  description = "Value for NOVA_S3_PRIVATE_BUCKET."
  value       = aws_s3_bucket.private.bucket
}

output "public_bucket_name" {
  description = "Value for NOVA_S3_PUBLIC_BUCKET."
  value       = aws_s3_bucket.public.bucket
}

output "private_bucket_arn" {
  description = "ARN of the private bucket."
  value       = aws_s3_bucket.private.arn
}

output "public_bucket_arn" {
  description = "ARN of the public media bucket."
  value       = aws_s3_bucket.public.arn
}

output "postgres_security_group_id" {
  description = "Security group that accepts Postgres traffic from app_security_group_ids."
  value       = aws_security_group.postgres.id
}

output "redis_security_group_id" {
  description = "Security group that accepts Redis traffic from app_security_group_ids."
  value       = aws_security_group.redis.id
}
