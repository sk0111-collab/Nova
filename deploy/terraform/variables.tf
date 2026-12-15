variable "aws_region" {
  description = "AWS region for every resource."
  type        = string
  default     = "us-east-1"
}

variable "name_prefix" {
  description = "Prefix used for resource names and Name tags."
  type        = string
  default     = "nova"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,20}$", var.name_prefix))
    error_message = "name_prefix must be 2-21 lowercase letters, digits, or hyphens."
  }
}

variable "vpc_id" {
  description = "VPC that already exists and hosts the private subnets."
  type        = string
}

variable "private_subnet_ids" {
  description = "At least two private subnet IDs in different availability zones."
  type        = list(string)

  validation {
    condition     = length(var.private_subnet_ids) >= 2
    error_message = "Provide at least two private subnets so RDS and ElastiCache are highly available."
  }
}

variable "app_security_group_ids" {
  description = "Security groups of the API/worker workloads allowed to reach Postgres and Redis."
  type        = list(string)

  validation {
    condition     = length(var.app_security_group_ids) >= 1
    error_message = "Provide at least one application security group."
  }
}

variable "db_username" {
  description = "Master username for the managed Postgres instance."
  type        = string
  default     = "nova"

  validation {
    condition     = can(regex("^[a-z][a-z0-9_]{0,62}$", var.db_username))
    error_message = "db_username must start with a lowercase letter and contain only lowercase letters, digits, or underscores."
  }
}

variable "db_password" {
  description = "Master password for the managed Postgres instance. Supply through TF_VAR_db_password or a secret manager, never a committed tfvars file."
  type        = string
  sensitive   = true

  validation {
    condition     = length(var.db_password) >= 16
    error_message = "db_password must be at least 16 characters."
  }
}

variable "db_instance_class" {
  description = "RDS instance class."
  type        = string
  default     = "db.t4g.medium"
}

variable "db_allocated_storage" {
  description = "Allocated Postgres storage in GiB (gp3)."
  type        = number
  default     = 20

  validation {
    condition     = var.db_allocated_storage >= 20
    error_message = "db_allocated_storage must be at least 20 GiB."
  }
}

variable "db_backup_retention_days" {
  description = "Automated backup retention period in days."
  type        = number
  default     = 7

  validation {
    condition     = var.db_backup_retention_days >= 7
    error_message = "db_backup_retention_days must be at least 7."
  }
}

variable "redis_node_type" {
  description = "ElastiCache node type."
  type        = string
  default     = "cache.t4g.small"
}

variable "redis_auth_token" {
  description = "Optional AUTH token for Redis (16-128 characters). When null, AUTH is disabled but TLS remains mandatory."
  type        = string
  sensitive   = true
  default     = null

  validation {
    condition     = var.redis_auth_token == null || (length(var.redis_auth_token) >= 16 && length(var.redis_auth_token) <= 128)
    error_message = "redis_auth_token must be null or 16-128 characters."
  }
}

variable "private_bucket_name" {
  description = "Globally unique bucket name for private uploads (NOVA_S3_PRIVATE_BUCKET)."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$", var.private_bucket_name))
    error_message = "private_bucket_name must be a valid S3 bucket name."
  }
}

variable "public_bucket_name" {
  description = "Globally unique bucket name for public media (NOVA_S3_PUBLIC_BUCKET)."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$", var.public_bucket_name))
    error_message = "public_bucket_name must be a valid S3 bucket name."
  }
}

variable "web_origins" {
  description = "Browser origins allowed to use presigned uploads against the public bucket."
  type        = list(string)
  default     = ["https://nova.example"]
}

variable "tags" {
  description = "Additional tags applied to every resource."
  type        = map(string)
  default     = {}
}
