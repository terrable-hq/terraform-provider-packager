---
page_title: "packager_bundle Data Source - Terrable Packager"
subcategory: ""
description: |-
  Package a handler for the requested runtime into an AWS Lambda ZIP.
---

# packager_bundle (Data Source)

Builds one AWS Lambda ZIP and returns its path, hash, size and Lambda handler.
Use the same runtime on `packager_bundle` and `aws_lambda_function`.

## Example usage

```terraform
data "packager_bundle" "messages" {
  name              = "MailboxMessages"
  target_runtime    = "provided.al2023"
  handler           = "./api/src/bin/mailbox-messages.rs"
  working_directory = path.root
}

resource "aws_lambda_function" "messages" {
  function_name    = "MailboxMessages"
  role             = aws_iam_role.messages.arn
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
  runtime          = data.packager_bundle.messages.target_runtime
  handler          = data.packager_bundle.messages.resolved_handler
}
```

## Handler selection

Set `handler` to a source or project path to use Packager's default. To
override it, append `>>` and the **complete Lambda handler name** inside the
quoted string. For example, `"api/messages.ts >> index.create"` selects the
`create` export from the generated `index.js`. Spaces around `>>` are optional.
Packager reserves `>>` in paths and rejects empty or repeated selectors.

| Source | Default `resolved_handler` | Example after `>>` |
| --- | --- | --- |
| JavaScript or TypeScript | `index.handler` | `index.create` |
| [Python](../python.md) `api/messages.py` | `messages.handler` | `messages.create` |
| [Ruby](../ruby.md) `api/messages.rb` | `messages.handler` | `messages.create` |
| [Java](../java.md) `Messages.java` in package `example` | `example.Messages` for a Lambda handler interface | `example.Messages::list` |
| [.NET](../dotnet.md) library project with assembly `Orders` | `Orders::Orders.Function::FunctionHandler` | `Orders::Api.Messages::List` |
| .NET executable project | Published assembly name | Assembly name |
| Standalone C# file | Published assembly name | Overrides unsupported |
| Rust or [Go](../go.md) | `bootstrap` | Overrides unsupported |

Packager checks the file extension against `target_runtime` and accepts a
Lambda name of 1–128 characters without whitespace. An override passes
through unchanged after trimming. Packager does not verify that an export or
method exists. Use an explicit handler when your code follows a different
convention.

A selector changes the Lambda configuration only. Concurrent reads of the
same build inputs can share compilation. With identical ZIP contents and
the same `name` and output directory, two functions get the same
`artifact_path` and `base64sha256` even when their handlers differ.

## JavaScript and TypeScript

Embedded esbuild creates a single CommonJS `index.js`
without requiring Node.js for standalone files. When dependencies are
declared, put npm, pnpm or Yarn on PATH. A missing lock is generated for
the owning project or workspace. Set `packageManager` in `package.json`
to choose the manager. With no manager, lockfile or workspace configuration,
Packager uses npm. Installation runs in a private workspace with lifecycle
scripts disabled.
Node built-ins stay external. Native addons and additional assets are unsupported.
Builds that emit multiple files fail.

Use `nodejs22.x`, `nodejs24.x` or `nodejs26.x`. The Lambda target sets
esbuild syntax compatibility. TypeScript aliases come from `tsconfig.json`.

## Rust

Use a `.rs` file that Cargo identifies as a binary target, such as
`src/main.rs`, `src/bin/messages.rs` or a path configured in `[[bin]]`.
The binary must implement the Lambda Runtime API, typically through
`lambda_http` or `lambda_runtime`. Install Cargo and run
`rustup target add x86_64-unknown-linux-musl` in the Terraform environment.
Packager builds the selected binary in release mode and writes an executable
`bootstrap` at the ZIP root. Use Lambda's default `x86_64` architecture.

Cargo reads project and workspace settings, including `[profile.release]`
and `.cargo/config.toml`. rustup honours `rust-toolchain.toml`. Packager
sets the build directory and Linux musl target explicitly. To override
the default `rust-lld` linker, set `linker` in the exact
`[target.x86_64-unknown-linux-musl]` table or set
`CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER`.

Terraform reads this data source during planning when inputs are known.
Only plan trusted Rust code. Cargo can execute build scripts and procedural
macros, download dependencies and update `Cargo.lock`. Commit a current
lockfile for read-only sources. Cargo's build cache is under
`output_directory/.cargo`. If plan and apply run on separate machines,
preserve the ZIP at the same path between runners.

## First-run lockfiles

A plan or apply can write missing locks for Node.js, Python uv projects or
inline scripts, and Ruby Gemfiles. Commit these files for repeatable builds
and read-only checkouts. If an existing lock is stale, update it using the
project's package manager. Packager leaves existing locks in place.

## Additional source types

| Source | Project discovery |
| --- | --- |
| [Python](../python.md) `.py` | Requirements, a uv project or inline dependencies |
| [Java](../java.md) `.java` | The Maven or Gradle module owning the class and its dependencies |
| [.NET](../dotnet.md) `.cs` or `.csproj` | A standalone executable or the named project and its references |
| [Ruby](../ruby.md) `.rb` | The nearest Gemfile within the project and its lock |
| [Go](../go.md) `.go` | The containing main package, module and workspace |

## Arguments

- `include` (optional) is a set of explicit local files for Python and Ruby. Use paths
  relative to the handler directory. They retain their paths in the ZIP.
- `name` (required) sets the artifact filename without the `.zip` extension.
- `target_runtime` (required) is the Lambda runtime identifier.
- `handler` (required) selects the source or project path with an optional `>>` override.
- `working_directory` (optional) resolves relative paths and defaults to
  the Terraform process working directory.
- `output_directory` (optional) selects the artifact directory and defaults
  to `.terrable/build` beneath `working_directory`.

## Attributes

- `resolved_handler` is the value for `aws_lambda_function.handler`.
- `artifact_path` is the absolute path to `<output_directory>/<sha256>/<name>.zip`. Keep each ZIP until all saved plans referencing it have expired.
- `base64sha256` is the base64-encoded SHA-256 hash of the ZIP.
- `size` is the artifact size in bytes.
