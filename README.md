# Terrable Packager

[![CI](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/ci.yml/badge.svg)](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/ci.yml)

Terrable Packager is an experimental Terraform provider that builds AWS
Lambda deployment ZIPs from JavaScript, TypeScript and Rust. The source file
selects the build. The `packager_bundle` data source returns the ZIP's path,
SHA-256 hash and size. Terrable or your own `aws_lambda_function` resource
sets the Lambda runtime and handler.

| Entrypoint | Build | ZIP contents |
| --- | --- | --- |
| JavaScript or TypeScript | Embedded [esbuild](https://esbuild.github.io/) v0.28.2 | CommonJS `index.js` |
| Rust `.rs` | Cargo release build for Linux x86-64 | Executable `bootstrap` |

## Package a handler

```hcl
terraform {
  required_providers {
    packager = {
      source = "terrable-hq/packager"
    }
  }
}

variable "node_runtime" {
  type = string
}

data "packager_bundle" "hello" {
  name              = "hello"
  entrypoint        = "src/hello.ts"
  working_directory = path.root
}

resource "aws_lambda_function" "hello" {
  function_name    = "hello"
  filename         = data.packager_bundle.hello.artifact_path
  source_code_hash = data.packager_bundle.hello.base64sha256
  runtime          = var.node_runtime
  handler          = "index.handler"

  # Supply the execution role and other Lambda configuration here.
}
```

This writes `.terrable/build/hello.zip`. Add `.terrable/` to your project's
`.gitignore`. To change the destination, set `output_directory` to an absolute
path or a path relative to `working_directory`, such as `"build/lambda"`.
The data source also reports the ZIP's `size` in bytes.

Terraform builds the ZIP when it reads the data source, usually during
planning. If plan and apply run on different machines, preserve the ZIP at
the same path or rebuild the plan on the apply runner.

## Rust

Point `entrypoint` at a Cargo binary source. A Terrable API module with Rust
support passes each handler's `source` through to Packager and selects the
Lambda settings per function. You can mix Rust and Node.js in one API.

```hcl
module "api" {
  source   = "../terrable"
  api_name = "my_api"

  handlers = {
    MailboxMessages = {
      source = "./api/src/bin/mailbox-messages.rs"
      http   = { GET = "/v1/mailbox/messages" }
    }
  }
}
```

If you manage the Lambda directly, set `runtime = "provided.al2023"` and
`handler = "bootstrap"` on the [Lambda resource](docs/data-sources/bundle.md#example-usage)
and use the default `x86_64` architecture.

Install Rust and Cargo in the environment that runs Terraform, including
inside a Terraform container. Add the Linux target once for that toolchain.

```shell
rustup target add x86_64-unknown-linux-musl
```

Packager uses Cargo metadata to find the package and binary that own the
source. This supports `src/main.rs`, `src/bin/*.rs`, workspaces and explicit
`[[bin]]` paths. The Terraform name can differ from the Cargo binary name.
A regular module or library file cannot serve as the entrypoint.

Your binary must run a Lambda Runtime API client. For the HTTP API example,
use [lambda_http](https://docs.rs/lambda_http/) in `api/Cargo.toml`.

```toml
[package]
name = "api"
version = "0.1.0"
edition = "2021"

[dependencies]
lambda_http = { version = "1", default-features = false, features = ["apigw_http"] }
tokio = { version = "1", features = ["macros", "rt"] }
```

A minimal `api/src/bin/mailbox-messages.rs` can echo the incoming route.

```rust
use lambda_http::{run, service_fn, Error, Request, Response};

#[tokio::main(flavor = "current_thread")]
async fn main() -> Result<(), Error> {
    run(service_fn(|event: Request| async move {
        let body = format!("{} {} from Rust", event.method(), event.uri().path());
        Ok::<_, Error>(
            Response::builder()
                .header("content-type", "text/plain")
                .body(body)?,
        )
    }))
    .await
}
```

Cargo builds the selected binary from its package directory. It reads
`Cargo.toml`, the workspace's `[profile.release]` and applicable
`.cargo/config.toml` files. With rustup, you can pin the compiler in
`rust-toolchain.toml` and include `targets = ["x86_64-unknown-linux-musl"]`
under `[toolchain]`. Packager always requests that Linux target and its own
build directory, even if your local Cargo defaults differ.

The default linker is Rust's bundled `rust-lld`. For native dependencies,
set `linker` under `[target.x86_64-unknown-linux-musl]` in
`.cargo/config.toml`, or set `CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER`.
Use the exact target for a custom linker because Cargo rejects overlapping
`cfg` linker rules. See [AWS's Rust deployment guide](https://docs.aws.amazon.com/lambda/latest/dg/rust-package.html)
for the Lambda runtime contract.

**Only plan trusted Rust projects.** Cargo can download dependencies, execute
build scripts and procedural macros, and create or update `Cargo.lock`.
Commit an up-to-date lockfile for repeatable builds and read-only source mounts.
Packager keeps Cargo's build cache in `.cargo/` under `output_directory`.
You only need the ZIP for a saved plan's apply.

## JavaScript and TypeScript

Export a function named `handler`. The embedded bundler runs without Node.js,
npm or external tools. Install your application's dependencies before planning,
typically with `npm ci`. Node built-ins stay external for the Lambda runtime.
TypeScript is transpiled without type checking. Packager does not load
JavaScript bundler plugins or bundle native addons. Builds producing multiple
outputs, such as CSS, fail to prevent silently dropping assets.

### Node.js compatibility

Packager walks up from the handler's directory to the nearest `package.json`.
Set `engines.node` there to target the lowest Node version your project supports.

```json
{
  "engines": { "node": "^20.19.0 || >=22.12.0" }
}
```

This example targets Node 20.19.0. Each package in a monorepo can declare its
own range. Discovery stops at the first manifest even if it omits `engines.node`.
Without a minimum (for example, `*` or `<24`), esbuild keeps its default
syntax target. Invalid or unsatisfiable ranges fail the build.

esbuild still reads `tsconfig.json` for options such as path aliases.
Its TypeScript `target` setting doesn't select the Node version. Changing
`engines.node` can change the ZIP hash on the next plan. It only controls
syntax transforms. Choose a compatible Lambda runtime in Terraform and
ensure it provides the APIs your code uses.

## Development

Use Go 1.26.12 or later. The integration suite also needs Node.js and Rust
with the Linux target above. Acceptance tests need the Terraform CLI and
the same Rust toolchain.

```shell
make test
make test-integration
make test-acceptance
```

The Node.js smoke test bundles the TypeScript fixture with an empty `PATH`
and invokes the generated handler in Node.js. Rust integration tests cover
workspace packages, release settings, linker overrides and failed builds.
Terraform acceptance tests check the ZIP contents, mode, hash and size,
an update after changing only `engines.node`, and empty repeat plans.

Run `make ci` for the local test suite, formatting, race detection, `go vet`
and provider compilation.

### Cross-platform Node.js and Rust deployment tests

On Windows, macOS and Ubuntu, CI packages a [TypeScript handler that imports
JavaScript](tests/lambda/node) and a [Rust handler](tests/lambda/rust) in
one Terraform plan. Each host applies the saved plan with the real AWS
provider and dummy credentials. A local test server checks both Lambda
`CreateFunction` requests, including the runtime, handler and architecture.
Each uploaded ZIP must match the planned ZIP byte for byte.

Linux x86-64 runners check each ZIP's contents and permissions, then invoke
the captured handlers in the Node.js 24 and AL2023 Lambda runtime emulators.
Both must respond to the same HTTP event with status 200 and the expected
method, path and runtime name. These tests create no resources in AWS.

To capture both uploads locally, install the development tools above and run
the following from the repository root. Terraform and Cargo need network
access to fetch the AWS provider and the fixture's locked dependencies.

```powershell
$env:PACKAGER_LAMBDA_ZIPS = Join-Path $env:TEMP "packager-zips"
go test ./tests/lambda -count=1 -v -timeout=15m
```

On macOS or Linux, you can also invoke both handlers using Docker with Linux
x86-64 support, Python 3 and `unzip`.

```shell
export PACKAGER_LAMBDA_ZIPS="$(mktemp -d)"
go test ./tests/lambda -count=1 -v -timeout=15m
bash tests/lambda/invoke.sh node "$PACKAGER_LAMBDA_ZIPS/NodeMessages.zip"
bash tests/lambda/invoke.sh rust "$PACKAGER_LAMBDA_ZIPS/RustMessages.zip"
```

### Try an unreleased provider

Run `make build` here and `terraform init` in the consuming project.
Initialization selects a published version. Use a separate Terraform CLI
configuration file such as `packager-dev.tfrc` to run plans with the local binary.

```hcl
provider_installation {
  dev_overrides {
    "terrable-hq/packager" = "/absolute/path/to/terraform-provider-packager"
  }
  direct {}
}
```

Point the override at the directory containing the executable. Run
`TF_CLI_CONFIG_FILE="$PWD/packager-dev.tfrc" terraform plan` from the consuming
project. Rust support starts with Packager 0.3.1 on the Registry.

## Releases

To release, increase [VERSION](VERSION) in a pull request. After merging it
into `main`, wait for CI to pass and approve the **publish** deployment.
GitHub Actions tags that commit, publishes the signed provider packages
and checks installation from the Terraform Registry.
Merges that leave `VERSION` unchanged run CI only.
See [RELEASING.md](RELEASING.md) for setup, checks and recovery.
