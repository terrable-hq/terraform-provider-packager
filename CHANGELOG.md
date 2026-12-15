# Changelog

## Unreleased

- **Breaking.** Rename the bundle input `entrypoint` to `handler`. Supply a
  path for the runtime default or append `>>` and the full Lambda handler
  name. Pass `resolved_handler` to `aws_lambda_function.handler`.
- Add Python handlers with Linux wheels, Java with Maven and Gradle, standalone
  and project-based .NET handlers, Ruby with Bundler and Go with CGO disabled.
- Use `include` to select helpers and assets relative to Python and Ruby handlers.
- Restore npm, pnpm and Yarn dependencies with lifecycle scripts disabled.
- Create missing Node.js, uv project, inline Python script and Ruby lockfiles
  on the first plan or apply. Commit them to share the resolved versions.
  Existing locks stay frozen.
- **Breaking.** Supply `target_runtime` on all bundles. Node.js uses the
  selected Lambda target. The provider no longer derives a minimum version
  from `engines.node`. Rust requires `provided.al2023`.
- **Breaking.** Use the returned `artifact_path`. The ZIP now lives under a
  SHA-256 directory so a subsequent plan cannot overwrite a saved package.
  Preserve that path between plan and apply.

## 0.3.1

The `v0.3.0` tag was reserved without a published release. This release
includes the following changes since `0.2.0`.

- Use the nearest `package.json` file's `engines.node` range to target Node
  syntax for JavaScript and TypeScript. Existing projects with a minimum
  version may see a new ZIP hash. Invalid ranges fail the build.
- Honour Rust project and workspace build settings, including target-specific
  linkers, while keeping the deployment target fixed to Linux x86-64 musl.
- Build Rust Lambda handlers directly from Cargo binary sources, including
  workspace members and explicit `[[bin]]` paths. Package a static Linux x86-64
  executable as `bootstrap` for `provided.al2023`.
- Keep the existing `packager_bundle` outputs for all languages. Terrable or
  the calling Lambda resource sets the runtime and handler.
- Test Cargo package selection, failed builds, executable ZIP permissions and
  repeat Terraform plans alongside the existing Node.js coverage.
- Test Rust deployments from Windows, macOS and Ubuntu. Capture the AWS
  provider's Lambda upload locally and invoke each ZIP on Linux x86-64 in CI.
- Update `golang.org/x/net` to 0.65.0 for HTTP/2 and hostname handling
  security fixes. Building Packager now requires Go 1.26.12 or later.
- Build and verify all six provider archives when `VERSION` increases.
  Publish signed checksums and packages from `main`, then verify installation
  from the Terraform Registry.

## 30/08/2026

- Replaced external Rolldown execution with esbuild v0.28.2 compiled into the
  provider; bundling no longer needs Node.js, npm or a separately installed tool.
- Preserved custom output directories, deterministic ZIPs and artifact outputs;
  deprecated `rolldown_path` as an ignored compatibility field. Generated code
  and hashes change once when upgrading from the Rolldown-backed release.
- Added empty-PATH bundling and Terraform acceptance coverage, useful build-error
  diagnostics, cancellation checks and a generated-handler execution test.
- Removed provider-development npm dependencies and bundled esbuild's licence
  notice; release checks verify esbuild is embedded in every platform binary.

- Added GoReleaser v2.18.0 release packaging, signed draft-release automation,
  protocol-v6 Registry metadata, and cross-platform snapshot checks in CI.
- Ensured CI installs the pinned GoReleaser binary for the shared local and
  hosted snapshot command.
- Updated Go module imports and project links for the renamed
  `terraform-provider-packager` repository; the Terraform source address
  remains `terrable-hq/packager`.

- Added the initial Terraform provider and `packager_bundle` data source.
- Added Rolldown-backed TypeScript and JavaScript bundling for AWS Lambda.
- Added deterministic ZIP artifacts under `.terrable/build` by default, with
  support for a caller-selected output directory.
- Added artifact path, deployment hash, and size outputs for Lambda resources.
- Added unit coverage for bundle validation, failed-build cleanup, Rolldown
  executable resolution, and the Terraform data-source schema.
- Added GitHub Actions checks for formatting, race-tested unit tests, vetting,
  provider compilation, and a real Rolldown integration build.
- Added Terraform Plugin Testing acceptance coverage over protocol v6 for
  default and custom output directories, artifact contents, hashes, sizes, and
  no-drift planning.
