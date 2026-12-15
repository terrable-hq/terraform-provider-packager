# .NET Lambda packages

Install the .NET 10 SDK on the Terraform runner and make `dotnet` available on
`PATH`. Publishing restores packages automatically, so the runner needs access
to your NuGet feeds. MSBuild can execute project code. Only plan trusted inputs.

## Standalone C# file

Use a `.cs` entrypoint for a [file-based Lambda](https://docs.aws.amazon.com/lambda/latest/dg/csharp-handler.html).
The [example](../tests/lambda/dotnet-file/Messages.cs) declares NuGet
dependencies with `#:package` directives and registers the handler in code.
Its Lambda runtime is `dotnet10` and its handler is `Messages`, the executable
assembly name.

```hcl
data "packager_bundle" "messages" {
  name              = "messages"
  working_directory = path.root
  entrypoint        = "Messages.cs"
  target_runtime    = "dotnet10"
}
```

Packager publishes a temporary copy containing only that file. Neighboring
projects, local source files and inherited build settings stay out of the build.
Use a project for code that needs those files.

## Named project

Give the exact `.csproj` path to publish a project with its referenced libraries.
The [Orders example](../tests/lambda/dotnet-project/Orders/) includes a sibling
`Shared` project and exposes two handlers in one ZIP.

```hcl
data "packager_bundle" "orders" {
  name              = "orders"
  working_directory = path.root
  entrypoint        = "Orders/Orders.csproj"
  target_runtime    = "dotnet10"
}
```

Set the Lambda handler to `Orders::Api.Messages::List` or
`Orders::Api.Messages::Create` on the corresponding Lambda resource. Both can
use the same `artifact_path` and `base64sha256`. A project that registers its
own handlers as an executable uses the assembly name alone.

## Build output

Packager uses `dotnet publish` in Release mode for `net10.0` on Linux x86-64.
The ZIP contains the managed assembly, its dependencies, `.deps.json` and
`.runtimeconfig.json` files at the root. Native AOT and app hosts are disabled
so a portable managed app can be built on Windows, macOS or Linux without Docker.
Choose managed dependencies and target the installed Lambda runtime.
