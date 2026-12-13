---
page_title: "packager_bundle Data Source - Terrable Packager"
subcategory: ""
description: |-
  Package a JavaScript, TypeScript or Rust entrypoint into an AWS Lambda ZIP.
---

# packager_bundle (Data Source)

Builds one AWS Lambda ZIP. Packager selects the build from the source file
and returns the runtime and handler settings for that artifact. The ZIP
uses fixed timestamps and permissions for a stable hash given identical
compiled contents.

## Example usage

```terraform
data "packager_bundle" "messages" {
  name              = "MailboxMessages"
  entrypoint        = "./api/src/bin/mailbox-messages.rs"
  working_directory = path.root
}

resource "aws_lambda_function" "messages" {
  function_name    = "MailboxMessages"
  role             = aws_iam_role.messages.arn
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
  runtime          = data.packager_bundle.messages.runtime
  handler          = data.packager_bundle.messages.handler
}
```

For JavaScript or TypeScript, use an entrypoint such as `"./api/messages.ts"`
that exports `handler`. Embedded esbuild creates a single CommonJS `index.js`
without requiring Node.js. Install imported dependencies before planning.
Node built-ins stay external. Native addons and additional assets are unsupported.
Builds that emit multiple files fail.

For Rust, use a `.rs` file that Cargo identifies as a binary target, such as
`src/main.rs`, `src/bin/messages.rs` or a path configured in `[[bin]]`.
The binary must implement the Lambda Runtime API, typically through
`lambda_http` or `lambda_runtime`. Install Cargo and run
`rustup target add x86_64-unknown-linux-musl` in the Terraform environment.
Packager builds the selected binary in release mode and writes an executable
`bootstrap` at the ZIP root. Use Lambda's default `x86_64` architecture.

Terraform reads this data source during planning when inputs are known.
Only plan trusted Rust code. Cargo can execute build scripts and procedural
macros, download dependencies and update `Cargo.lock`. Commit a current
lockfile for read-only sources. Cargo's build cache is under
`output_directory/.cargo`. If plan and apply run on separate machines,
preserve the ZIP at the same path between runners.

## Arguments

- `name` (required) sets the artifact filename without the `.zip` extension.
- `entrypoint` (required) selects the handler source file.
- `working_directory` (optional) resolves relative paths and defaults to
  the Terraform process working directory.
- `output_directory` (optional) selects the artifact directory and defaults
  to `.terrable/build` beneath `working_directory`.

## Attributes

- `artifact_path` is the absolute path to the generated ZIP.
- `base64sha256` is the base64-encoded SHA-256 hash of the ZIP.
- `size` is the artifact size in bytes.
- `runtime` is `provided.al2023` for Rust and `nodejs24.x` for JavaScript or TypeScript.
- `handler` is `bootstrap` for Rust and `index.handler` for JavaScript or TypeScript.
