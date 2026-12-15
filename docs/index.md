---
page_title: "Terrable Packager Provider"
description: |-
  Build AWS Lambda deployment ZIPs for an explicit target runtime.
---

# Terrable Packager Provider

Set `target_runtime` for each handler. Use the same value for your
Lambda resource. Add the default build directory `.terrable/` to
your project's `.gitignore`.

## Requirements

Packaging targets Linux x86-64. Install the tools for your handlers on the
Terraform runner. Plan only trusted projects because build tools can execute
code. A fresh apply restores dependencies and builds your current code.
Planning can create missing Node.js, uv and Bundler lockfiles in the project.
Commit them for repeatable builds. Stale locks fail planning.

| Handler | Target runtime | Build requirements |
| --- | --- | --- |
| JavaScript or TypeScript | `nodejs22.x`, `nodejs24.x`, `nodejs26.x` | Embedded esbuild. Use npm, pnpm or Yarn for dependencies. |
| Rust | `provided.al2023` | Cargo with the `x86_64-unknown-linux-musl` target |
| [Python](python.md) | `python3.11` through `python3.15` | uv for dependencies |
| [Java](java.md) | `java21`, `java25` | Matching JDK and Maven or Gradle |
| [.NET](dotnet.md) | `dotnet10` | .NET 10 SDK |
| [Ruby](ruby.md) | `ruby3.3`, `ruby3.4`, `ruby4.0` | Matching Ruby and Bundler for gems |
| [Go](go.md) | `provided.al2023` | Go with CGO disabled |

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
  handler           = "src/handler.ts"
  working_directory = path.root
  output_directory  = ".terrable/build"
}
```

The [bundle data source](data-sources/bundle.md) returns `artifact_path`,
`base64sha256`, `size` and `resolved_handler`. On the Lambda resource, use the
path as `filename`, the hash as `source_code_hash` and `resolved_handler` as
`handler`. To select a different export, set the bundle's `handler` to
`"src/handler.ts >> index.create"`.

Packaging runs when Terraform reads the data source, normally during planning.
Preserve the ZIP at the same path if plan and apply run on separate machines.

The provider has no provider-level configuration arguments.
