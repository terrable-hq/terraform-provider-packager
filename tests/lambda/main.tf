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
  cases = jsondecode(file("${path.module}/cases.json"))
}

data "packager_bundle" "messages" {
  for_each = local.cases

  name              = each.key
  handler           = each.value.handler
  target_runtime    = each.value.runtime
  include           = try(each.value.include, null)
  working_directory = path.root
}

output "bundles" {
  value = data.packager_bundle.messages
}

resource "aws_lambda_function" "messages" {
  for_each = local.cases

  function_name    = each.key
  role             = "arn:aws:iam::123456789012:role/test"
  filename         = data.packager_bundle.messages[each.key].artifact_path
  source_code_hash = data.packager_bundle.messages[each.key].base64sha256
  runtime          = each.value.runtime
  handler          = data.packager_bundle.messages[each.key].resolved_handler
}
