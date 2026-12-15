# Terrable Packager

[![CI](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/ci.yml/badge.svg)](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/ci.yml)

Terrable Packager is an experimental Terraform provider that builds AWS
Lambda deployment ZIPs. Set `target_runtime` to the same value as the
Lambda resource's `runtime`. The provider checks the source extension
against that target. Give `handler` a source path and use the returned
`resolved_handler` on the Lambda resource.

After `terraform init`, a plain `terraform apply` restores dependencies,
builds the current sources and deploys the resulting ZIP. Install the
relevant tools on the machine running Terraform. Give it access to your
package registries. Only plan trusted projects because build tools and
plugins can execute code. Packaging targets Lambda Linux x86-64. Only the runtime emulator tests require Docker.

| Source and target | Build | ZIP contents |
| --- | --- | --- |
| JavaScript or TypeScript, `nodejs22.x`, `nodejs24.x`, `nodejs26.x` | Embedded [esbuild](https://esbuild.github.io/) v0.28.2 | CommonJS `index.js` |
| Rust `.rs`, `provided.al2023` | Cargo release build for Linux x86-64 | Executable `bootstrap` |
| [Python](docs/python.md) `python3.11` `python3.12` `python3.13` `python3.14` `python3.15` | uv for dependencies | Handler, explicit includes and Linux wheels |
| [Java](docs/java.md) `java21` `java25` | JDK matching the target plus Maven or Gradle | Application and runtime JARs in `lib/` |
| [.NET](docs/dotnet.md) `dotnet10` | .NET 10 SDK | Framework-dependent Linux x64 publish output |
| [Ruby](docs/ruby.md) `ruby3.3` `ruby3.4` `ruby4.0` | Matching Ruby and Bundler for gems | Handler, explicit includes and pure gems in `vendor/bundle/` |
| [Go](docs/go.md) `provided.al2023` | Go with CGO disabled | Executable `bootstrap` |

**Upgrading from 0.2.0 to 0.4.0.** Rename `entrypoint` to `handler`, remove
`rolldown_path` if present and supply `target_runtime` on every bundle.
Read `artifact_path` for the ZIP location. If you use a custom handler,
append its full Lambda name after `>>` before switching the Lambda resource
to `resolved_handler`.

## First apply and dependency locks

For Node.js, uv projects, Python scripts with inline dependencies and Ruby
Gemfiles, start with the dependency declaration alone. After `terraform init`,
run `terraform apply`. Packager resolves and installs the dependencies and
writes any missing lockfile into the project. A separate `terraform plan`
can also create these files, even if you never apply that plan.

Review and commit generated locks. Until you do, two checkouts can resolve
different versions, including dependencies of dependencies. A runner with a
read-only checkout needs the locks in advance and a writable `output_directory`.
If a manifest change makes a lock stale, planning fails. Update that lock with
the project's package manager and commit it alongside the manifest.

Standalone files without dependencies need no lock. Python `requirements.txt`
continues to work directly. Rust retains Cargo's own lockfile behaviour.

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
  handler           = "src/hello.ts"
  target_runtime    = var.node_runtime
  working_directory = path.root
}

resource "aws_lambda_function" "hello" {
  function_name    = "hello"
  filename         = data.packager_bundle.hello.artifact_path
  source_code_hash = data.packager_bundle.hello.base64sha256
  runtime          = var.node_runtime
  handler          = data.packager_bundle.hello.resolved_handler

  # Supply the execution role and other Lambda configuration here.
}
```

Here `src/hello.ts` exports a function called `handler`, so Packager returns
`index.handler`. For a named export such as `create`, set
`handler = "src/hello.ts >> index.create"`. Spaces around `>>` are optional.
The [runtime defaults](docs/data-sources/bundle.md#handler-selection) cover
all supported languages.

This writes `.terrable/build/<sha256>/hello.zip`. Add `.terrable/` to your project's
`.gitignore`. To change the destination, set `output_directory` to an absolute
path or a path relative to `working_directory`, such as `"build/lambda"`.
The data source also reports the ZIP's `size` in bytes.

A plain `terraform apply` plans against the current local source. Packaging
runs during the data source read, normally at plan time. Unknown inputs can
defer the read until apply. The SHA-256 directory identifies the final ZIP
bytes. Later builds leave earlier ZIPs available to saved plans.

Keep the ZIP at its original absolute path if applying a saved plan on a
different runner. Remove a hash directory only once no saved plan needs it.
To run the overlapping-plan deployment check locally, set
`PACKAGER_TEST_OVERLAP=1` alongside `PACKAGER_LAMBDA_ZIPS` below.

## Rust

Point `handler` at a Cargo binary source.

```hcl
data "packager_bundle" "messages" {
  name           = "MailboxMessages"
  handler        = "./api/src/bin/mailbox-messages.rs"
  target_runtime = "provided.al2023"
}
```

Use `data.packager_bundle.messages.resolved_handler` on the
[Lambda resource](docs/data-sources/bundle.md#example-usage). This returns
`bootstrap` for Rust. Use the default `x86_64` architecture.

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

Export `handler` or specify a named export with `>> index.exportName`.
A standalone file without declared
dependencies or a lock uses embedded esbuild alone. For managed projects,
make the chosen package manager available on PATH. A normal Terraform plan
or apply restores dependencies from a clean checkout in a private workspace.

| Manager | Lockfile | Installation |
| --- | --- | --- |
| npm | `package-lock.json` or `npm-shrinkwrap.json` | `npm ci --ignore-scripts` |
| pnpm | `pnpm-lock.yaml` | Frozen install with scripts disabled |
| Yarn Classic | `yarn.lock` | Frozen install with scripts disabled |
| Yarn 3 or 4 | `yarn.lock` | Immutable install with the build step skipped |

Set `packageManager` in `package.json` to choose the manager explicitly.
Packager checks workspace membership before using a parent lock. With no
lock or explicit manager, `pnpm-workspace.yaml` selects pnpm, and `.yarnrc`
or `.yarnrc.yml` selects Yarn. With no hints, Packager defaults to npm and
writes `package-lock.json`. Conflicting choices fail planning. For modern Yarn,
pin the intended version in `packageManager` so Corepack selects Yarn 3 or 4.

The first resolution runs in a private copy. Packager then installs from the
lock without changing the project's `node_modules`. Handlers in an unchanged
workspace can share one install during the same provider process.

Lifecycle scripts stay disabled. Git dependencies that may run packaging hooks
are unsupported. Use portable dependencies that work without
`postinstall`. Package manager configuration and plugins can still execute
code, so only plan trusted projects. Node built-ins stay external and
TypeScript is transpiled without type checking. Native addons and additional
esbuild outputs such as CSS are unsupported.

### Node.js compatibility

The requested Lambda runtime determines esbuild's syntax target.
`engines.node` no longer controls the build. esbuild reads TypeScript
path aliases from `tsconfig.json`. Ensure the chosen runtime provides the
APIs your code uses.

## Development

Use Go 1.26.12 or later. For the full integration suite, put Terraform,
Node.js, npm, Corepack's pnpm and Yarn shims, Rust with the Linux target,
uv, JDK 21, Maven, Gradle, .NET SDK 10 and Ruby 3.4 with Bundler on PATH.
See the [host setup in CI](.github/workflows/ci.yml) for the tested versions.
The unit suite needs only Go.

```shell
make test
make test-integration
make test-acceptance
```

The Node.js smoke test bundles the TypeScript fixture with an empty `PATH`
and invokes the generated handler in Node.js. Rust integration tests cover
workspace packages, release settings, linker overrides and failed builds.
Terraform acceptance tests check the ZIP contents, mode, hash and size,
stable output after changing only `engines.node`, and empty repeat plans.

Run `make ci` for the local test suite, formatting, race detection, `go vet`
and provider compilation.

### Cross-platform deployment tests

The nine [deployment cases](tests/lambda/cases.json) declare the handler expression,
runtime, expected Lambda handler, pinned emulator image and expected ZIP files for
each example. Each host runs one Terraform deployment with all cases.
The AWS provider uses dummy credentials and a local Lambda endpoint.
Tests check the runtime, handler and architecture, read each planned
artifact path and compare the ZIP bytes, hash and size with the upload.

Linux runners check the permissions and invoke every uploaded ZIP unchanged.
Each handler must respond to the same HTTP event with status 200 and the
expected method, path and language. These tests create no AWS resources.

To capture the uploads locally, install the development tools and allow
network access for the AWS provider and the fixture dependencies.

```powershell
$env:PACKAGER_LAMBDA_ZIPS = Join-Path $env:TEMP "packager-zips"
go test ./tests/lambda -count=1 -v -timeout=15m
```

On macOS or Linux, you can also invoke all handlers using Docker with Linux
x86-64 support, Python 3 and `unzip`.

```shell
export PACKAGER_LAMBDA_ZIPS="$(mktemp -d)"
go test ./tests/lambda -count=1 -v -timeout=15m
python3 tests/lambda/invoke.py "$PACKAGER_LAMBDA_ZIPS"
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
project.

## Releases

Increase [VERSION](VERSION) in a pull request. The full test suite runs
on the PR. After merging, open the [Release run](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/release.yml)
for that commit on `main`. Once the packages are built, approve the **publish**
deployment. GitHub Actions tags the commit, publishes the signed provider
packages and checks installation from the Terraform Registry.
An ordinary push with no `VERSION` change stops after the version check.
To publish an untagged version already on `main`, use **Run workflow** on
the Release page and select `main`.
See [RELEASING.md](RELEASING.md) for setup, checks and recovery.
