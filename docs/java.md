# Java Lambda packages

Install the JDK matching `java21` or `java25` and a compatible Maven or Gradle
version on the Terraform runner. CI uses JDK 21, Maven 3.9 and Gradle 8.14.3.
Ensure `java` and the project's build tool (`mvn` or `gradle`) are on `PATH`.
The build uses the installed tool. Supply registry credentials as you would for
a normal build. Only plan trusted projects because build plugins can run code.

Point `entrypoint` at a Java source file. Use the same runtime when creating
the Lambda function and set its handler to the fully qualified class and method.
For the [Maven](../tests/lambda/maven/) and [Gradle](../tests/lambda/gradle/)
examples the handler is `example.Messages::list`.

```hcl
data "packager_bundle" "messages" {
  name              = "messages"
  working_directory = path.root
  entrypoint        = "orders/src/main/java/example/Messages.java"
  target_runtime    = "java21"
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
