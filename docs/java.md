# Java Lambda packages

Install the JDK matching `java21` or `java25` and a compatible Maven or Gradle
version on the Terraform runner. CI uses JDK 21, Maven 3.9 and Gradle 8.14.3.
Ensure `java` and the project's build tool (`mvn` or `gradle`) are on `PATH`.
The build uses the installed tool. Supply registry credentials as you would for
a normal build. Only plan trusted projects because build plugins can run code.

Set `handler` to the Java source path. Packager uses the package declaration
and filename to resolve the fully qualified class name. The [Gradle example](../tests/lambda/gradle/orders/src/main/java/example/Messages.java)
implements `RequestHandler`, so `orders/src/main/java/example/Messages.java`
resolves to `example.Messages`.

For a specific method, append `>>` and the full Lambda handler. This example
runs from the [Maven build root](../tests/lambda/maven/) and selects
[`Messages.list`](../tests/lambda/maven/orders/src/main/java/example/Messages.java).

```hcl
data "packager_bundle" "messages" {
  name              = "messages"
  working_directory = path.root
  handler           = "orders/src/main/java/example/Messages.java >> example.Messages::list"
  target_runtime    = "java21"
}

resource "aws_lambda_function" "messages" {
  function_name    = "messages"
  role             = var.lambda_role_arn
  runtime          = data.packager_bundle.messages.target_runtime
  handler          = data.packager_bundle.messages.resolved_handler
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
}
```

## Module discovery

Use the standard `src/main/java` layout. The module directory directly above
`src` must contain exactly one of `pom.xml`, `build.gradle` or `build.gradle.kts`.
Put `working_directory` at or above the enclosing build. Packager makes a
temporary copy and does not reuse the checkout's `target`, `build` or `.gradle`
directories.

- **Maven** follows explicit `<modules>` declarations in ancestor POMs. Packager
  selects the owning module with `--also-make`, runs `package`, and copies runtime
  dependencies with the Maven Dependency Plugin. The module should produce one
  application JAR in `target`.
- **Gradle** uses the nearest settings file and the Java plugin. An init script
  collects the module's `jar` output and `runtimeClasspath`. Project dependencies
  build their own JARs as needed.

Both examples depend on a `shared` module as well as a library from Maven Central.
No separate dependency install or local publication is needed. An unrelated
module's sources are not compiled, though the build tool still reads its
configuration. The application JAR, including resources, and its runtime JARs
go in [Lambda's `lib/` directory](https://docs.aws.amazon.com/lambda/latest/dg/java-package.html).

Use standard JVM libraries. Native compilation, custom source layouts, shaded
executables and custom distribution tasks are outside this workflow. Pin dependency
and plugin versions. Packager requests reproducible archives, but generated content
such as a build timestamp can still change a JAR and the ZIP hash.
