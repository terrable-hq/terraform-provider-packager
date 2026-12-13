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

data "packager_bundle" "messages" {
  name              = "MailboxMessages"
  entrypoint        = "./api/src/bin/mailbox-messages.rs"
  working_directory = path.root
}

resource "aws_lambda_function" "messages" {
  function_name    = "MailboxMessages"
  role             = "arn:aws:iam::123456789012:role/test"
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
  runtime          = data.packager_bundle.messages.runtime
  handler          = data.packager_bundle.messages.handler
}
