# .NET Lambda packages

Install the .NET 10 SDK on the Terraform runner and make `dotnet` available on
`PATH`. Publishing restores packages automatically, so the runner needs access
to your NuGet feeds. MSBuild can execute project code. Only plan trusted inputs.

## Standalone C# file

Set `handler` to a `.cs` path for a [file-based Lambda](https://docs.aws.amazon.com/lambda/latest/dg/csharp-handler.html).
The [example](../tests/lambda/dotnet-file/Messages.cs) declares NuGet
dependencies with `#:package` directives and registers the handler in code.
Use `data.packager_bundle.messages.resolved_handler` on the Lambda resource.
It resolves to the published assembly name, `Messages`. Standalone files
reject `>>` overrides.

```hcl
data "packager_bundle" "messages" {
  name              = "messages"
  working_directory = path.root
  handler           = "Messages.cs"
  target_runtime    = "dotnet10"
}
```

Packager publishes a temporary copy containing only that file. Neighboring
projects, local source files and inherited build settings stay out of the build.
Use a project for code that needs those files.

## Named project

Set `handler` to the exact `.csproj` path. Executable projects default to the
published assembly name. Library projects default to
`<Assembly>::<Assembly>.Function::FunctionHandler`.

Append `>>` and the full Lambda handler to select a different class or method.
The [Orders project](../tests/lambda/dotnet-project/Orders/Orders.csproj)
references a sibling `Shared` project and exposes
[`List` and `Create`](../tests/lambda/dotnet-project/Orders/Messages.cs).

```hcl
data "packager_bundle" "orders" {
  name              = "orders"
  working_directory = path.root
  handler           = "Orders/Orders.csproj >> Orders::Api.Messages::List"
  target_runtime    = "dotnet10"
}

resource "aws_lambda_function" "orders" {
  function_name    = "orders"
  role             = var.lambda_role_arn
  runtime          = data.packager_bundle.orders.target_runtime
  handler          = data.packager_bundle.orders.resolved_handler
  filename         = data.packager_bundle.orders.artifact_path
  source_code_hash = data.packager_bundle.orders.base64sha256
}
```

## Build output

Packager uses `dotnet publish` in Release mode for `net10.0` on Linux x86-64.
The ZIP contains the managed assembly, its dependencies, `.deps.json` and
`.runtimeconfig.json` files at the root. Native AOT and app hosts are disabled
so a portable managed app can be built on Windows, macOS or Linux without Docker.
Choose managed dependencies and target the installed Lambda runtime.
