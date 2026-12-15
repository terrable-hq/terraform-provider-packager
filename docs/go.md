# Go Lambda handlers

Use `provided.al2023` and set `handler` to a file in a Go `main` package.
Packager builds the whole directory for Linux x86-64 and writes one executable
`bootstrap` at the ZIP root. The program must implement the Lambda Runtime
API. The [example handler](../tests/lambda/golang/main.go) calls
[`lambda.Start`](https://docs.aws.amazon.com/lambda/latest/dg/golang-handler.html)
with a function in [another source file](../tests/lambda/golang/message.go).

Install Go on the Terraform runner and put `go` on `PATH`. Use a Go version
that supports your project's `go.mod` and any `go.work` file. The example
uses Go 1.26. Commit current module files and checksums and allow access
to any required module proxies or private repositories.

## Example

With the example module in `messages/`, pass the source path to Packager.
Go registers its handler in code, so `resolved_handler` is always `bootstrap`
and Packager rejects `>>` overrides.

```hcl
variable "lambda_role_arn" {
  type = string
}

locals {
  go_runtime = "provided.al2023"
}

data "packager_bundle" "messages" {
  name              = "messages"
  handler           = "messages/main.go"
  working_directory = path.module
  target_runtime    = local.go_runtime
}

resource "aws_lambda_function" "messages" {
  function_name    = "messages"
  role             = var.lambda_role_arn
  runtime          = local.go_runtime
  handler          = data.packager_bundle.messages.resolved_handler
  architectures    = ["x86_64"]
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
}
```

## Package selection

Packager runs `go list` and `go build` from the directory containing the
selected file. Go resolves the [module and workspace](https://go.dev/ref/mod#workspaces)
and downloads dependencies as needed. Keep the selected package in a local
module. If an active workspace omits it, add the module to the workspace
or correct the runner's `GOWORK` setting.

Both commands use `GOOS=linux`, `GOARCH=amd64`, `GOAMD64=v1`, `CGO_ENABLED=0`
and the [`lambda.norpc` build tag](https://docs.aws.amazon.com/lambda/latest/dg/golang-package.html).
The selected file must participate in that build. A test file, a Windows-only
file or a library package fails planning. Dependencies that require cgo need
a pure Go alternative.

The build omits local source paths and version control metadata. With the
same toolchain and build inputs, repeating a plan produces the same ZIP.
Changes to code used by the function, including sibling files and local
workspace modules, can change the ZIP hash.
