terraform {
  required_providers {
    packager = {
      source = "terrable-hq/packager"
    }
    aws = {
      source  = "hashicorp/aws"
      version = "6.57.1"
    }
  }
}

variable "lambda_endpoint" {
  type = string
}

provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  endpoints {
    lambda = var.lambda_endpoint
  }
}

locals {
  handlers = {
    NodeMessages = {
      entrypoint = "./node/handler.ts"
      runtime    = "nodejs24.x"
      handler    = "index.handler"
    }
    RustMessages = {
      entrypoint = "./rust/src/bin/mailbox-messages.rs"
      runtime    = "provided.al2023"
      handler    = "bootstrap"
    }
  }
}

data "packager_bundle" "messages" {
  for_each = local.handlers

  name              = each.key
  entrypoint        = each.value.entrypoint
  working_directory = path.root
}

resource "aws_lambda_function" "messages" {
  for_each = local.handlers

  function_name    = each.key
  role             = "arn:aws:iam::123456789012:role/test"
  filename         = data.packager_bundle.messages[each.key].artifact_path
  source_code_hash = data.packager_bundle.messages[each.key].base64sha256
  runtime          = each.value.runtime
  handler          = each.value.handler
}
