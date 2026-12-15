---
page_title: "packager_bundle Data Source - Terrable Packager"
subcategory: ""
description: |-
  Package a handler for the requested runtime into an AWS Lambda ZIP.
---

# packager_bundle (Data Source)

Builds one AWS Lambda ZIP from the supplied entrypoint and returns its path,
hash and size. The ZIP uses fixed timestamps and permissions for a stable
hash given identical compiled contents. Use the same runtime on `packager_bundle`
and `aws_lambda_function`. Configure the handler on the Lambda resource.

## Example usage

```terraform
data "packager_bundle" "messages" {
  name              = "MailboxMessages"
  target_runtime    = "provided.al2023"
  entrypoint        = "./api/src/bin/mailbox-messages.rs"
  working_directory = path.root
}

resource "aws_lambda_function" "messages" {
  function_name    = "MailboxMessages"
  role             = aws_iam_role.messages.arn
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
  runtime          = "provided.al2023"
  handler          = "bootstrap"
}
```

For JavaScript or TypeScript, use an entrypoint such as `"./api/messages.ts"`
that exports `handler`. Set the Lambda resource's `runtime` to your chosen
Node.js runtime and `handler` to `"index.handler"`.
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

For Rust, use a `.rs` file that Cargo identifies as a binary target, such as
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

## Additional entrypoints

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
- `entrypoint` (required) selects the handler source file.
- `working_directory` (optional) resolves relative paths and defaults to
  the Terraform process working directory.
- `output_directory` (optional) selects the artifact directory and defaults
  to `.terrable/build` beneath `working_directory`.

## Attributes

- `artifact_path` is the absolute path to `<output_directory>/<sha256>/<name>.zip`. Keep each ZIP until all saved plans referencing it have expired.
- `base64sha256` is the base64-encoded SHA-256 hash of the ZIP.
- `size` is the artifact size in bytes.
