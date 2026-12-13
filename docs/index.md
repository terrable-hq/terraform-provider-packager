---
page_title: "Terrable Packager Provider"
description: |-
  Package JavaScript, TypeScript and Rust Lambda handlers into deployment ZIPs.
---

# Terrable Packager Provider

Terrable Packager builds one AWS Lambda deployment ZIP per handler. Each
entrypoint selects its own build, so one project can mix JavaScript,
TypeScript and Rust. Build output defaults to `.terrable/build`. Add
`.terrable/` to your project's `.gitignore`.

## Requirements

JavaScript and TypeScript use embedded esbuild. Install imported packages
before running Terraform, typically with `npm ci`. Bundling requires no local
Node.js installation. The nearest `package.json` can set the minimum Node
syntax target through `engines.node`. The ZIP contains CommonJS `index.js`.

Rust uses the project's Cargo release profile to build a static Linux
x86-64 `bootstrap` executable.
Install Cargo and the `x86_64-unknown-linux-musl` Rust target where Terraform
runs. Point `entrypoint` at a Cargo binary source such as
`./api/src/bin/mailbox-messages.rs`. Only plan trusted projects because
Cargo can download dependencies and execute build scripts during planning.

## Example usage

```terraform
terraform {
  required_providers {
    packager = {
      source = "terrable-hq/packager"
    }
  }
}

data "packager_bundle" "handler" {
  name              = "handler"
  entrypoint        = "src/handler.ts"
  working_directory = path.root
  output_directory  = ".terrable/build"
}
```

The [bundle data source](data-sources/bundle.md) returns `artifact_path`,
`base64sha256` and `size`. Use the path as the Lambda resource's `filename`
and the hash as its `source_code_hash`. Terrable or your own
`aws_lambda_function` resource sets the Lambda `runtime` and `handler`.

Packaging runs when Terraform reads the data source, normally during planning.
Preserve the ZIP at the same path if plan and apply run on separate machines.

The provider has no provider-level configuration arguments.
