---
page_title: "Terrable Packager Provider"
description: |-
  Build AWS Lambda deployment ZIPs for an explicit target runtime.
---

# Terrable Packager Provider

Set `target_runtime` for each entrypoint. Use the same value for your
Lambda resource. Add the default build directory `.terrable/` to
your project's `.gitignore`.

## Requirements

JavaScript and TypeScript use embedded esbuild for the requested Node.js
runtime. Packager installs declared dependencies using npm, pnpm or Yarn and a matching lockfile. The ZIP contains
CommonJS `index.js`.

Rust uses the project's Cargo release profile to build a static Linux
x86-64 `bootstrap` executable.
Install Cargo and the `x86_64-unknown-linux-musl` Rust target where Terraform
runs. Point `entrypoint` at a Cargo binary source such as
`./api/src/bin/mailbox-messages.rs`. Only plan trusted projects because
Cargo can download dependencies and execute build scripts during planning.

See [Python](python.md) for `python3.11` `python3.12` `python3.13` `python3.14` `python3.15` using uv for dependencies.

See [Java](java.md) for `java21` `java25` using JDK matching the target plus Maven or Gradle.

See [.NET](dotnet.md) for `dotnet10` using .NET 10 SDK.

See [Ruby](ruby.md) for `ruby3.3` `ruby3.4` `ruby4.0` using Matching Ruby and Bundler for gems.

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
  target_runtime    = "nodejs24.x"
  entrypoint        = "src/handler.ts"
  working_directory = path.root
  output_directory  = ".terrable/build"
}
```

The [bundle data source](data-sources/bundle.md) returns `artifact_path`,
`base64sha256` and `size`. Use the path as the Lambda resource's `filename`
and the hash as its `source_code_hash`. Set the Lambda `handler` on its resource.

Packaging runs when Terraform reads the data source, normally during planning.
Preserve the ZIP at the same path if plan and apply run on separate machines.

The provider has no provider-level configuration arguments.
