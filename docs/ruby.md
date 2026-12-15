# Ruby Lambda bundles

Set `handler` to the Ruby source path. The default Lambda handler is the filename without `.rb` followed by `.handler`, so `api/orders/messages.rb` resolves to `messages.handler`. To call a different method, supply the full Lambda handler after `>>`, for example `api/orders/messages.rb >> messages.list`.

```hcl
locals {
  ruby_runtime = "ruby3.4"
}

data "packager_bundle" "messages" {
  name              = "messages"
  handler           = "api/orders/messages.rb"
  target_runtime    = local.ruby_runtime
  working_directory = path.root
  include           = ["lib/formatting.rb"]
}

resource "aws_lambda_function" "messages" {
  function_name    = "messages"
  role             = var.lambda_role_arn
  runtime          = local.ruby_runtime
  handler          = data.packager_bundle.messages.resolved_handler
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
}
```

The ZIP contains `messages.rb` at its root and `lib/formatting.rb` alongside it, so `require_relative "lib/formatting"` still works. List local helpers and assets in `include` using forward slashes relative to the handler directory. Directories, conflicting paths and files outside that directory are rejected, including symlinks that escape it.

## Gem dependencies

Packager searches for `Gemfile` starting beside the handler, stopping at the first match or at `working_directory` inclusive. Two handlers may therefore share `api/Gemfile`. A new `api/orders/Gemfile` takes precedence for orders and gets its own lockfile. An absolute handler outside `working_directory` only uses a Gemfile beside that handler.

If no Gemfile applies, Packager copies the script and includes without running Ruby. Otherwise, install the target Ruby major and minor version with Bundler 2.5.6 or later on the Terraform runner. Use the standard Gemfile.lock path. Custom lock paths in the Gemfile are unsupported. The tests use Ruby 3.4 with Bundler 2.6.9.

On the first plan or apply without a lockfile, Bundler resolves dependencies for the generic `ruby` platform and installs them in a fresh staging directory. After a successful install, Packager creates `Gemfile.lock` beside the selected Gemfile. This requires a writable directory. Commit the generated lock with your Gemfile so other runners use the same versions.

Existing locks are frozen. If the Gemfile changes and the lock is stale, planning fails and leaves it untouched. Run `bundle lock --add-platform ruby` in that project to update the lock, then review and commit the change.

Plan only trusted projects because Gemfiles can execute Ruby code. Packager skips development and test groups and packages pure registry gems in [Lambda's vendor/bundle layout](https://docs.aws.amazon.com/lambda/latest/dg/ruby-package.html). Native extensions and Git or path dependencies are unsupported.

See the [deployment fixture](../tests/lambda/ruby) for a handler using a gem and a local helper.
