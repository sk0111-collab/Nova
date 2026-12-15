# Terraform skeleton for the managed infrastructure (P13-T4).
#
# This renders and validates, but it is intentionally not a complete
# production platform: state backend, DNS, TLS certificates, IAM for the
# workloads, and secret rotation are left to the operator. See README.md.

terraform {
  required_version = ">= 1.9.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }

  # Remote state is required for anything shared. Pick a backend and commit the
  # block once the bucket/table exists, for example:
  #
  # backend "s3" {
  #   bucket         = "nova-terraform-state"
  #   key            = "prod/terraform.tfstate"
  #   region         = "us-east-1"
  #   dynamodb_table = "nova-terraform-locks"
  #   encrypt        = true
  # }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = local.tags
  }
}
