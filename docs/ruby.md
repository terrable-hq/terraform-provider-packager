# Ruby Lambda bundles

Point `entrypoint` at the Ruby handler file. Set `target_runtime` to the same runtime as the Lambda function.

```hcl
locals {
  ruby_runtime = "ruby3.4"
}

data "packager_bundle" "messages" {
  name              = "messages"
  entrypoint        = "api/orders/messages.rb"
  target_runtime    = local.ruby_runtime
  working_directory = path.root
  include           = ["lib/formatting.rb"]
}

resource "aws_lambda_function" "messages" {
  function_name    = "messages"
  role             = var.lambda_role_arn
  runtime          = local.ruby_runtime
  handler          = "messages.handler"
  filename         = data.packager_bundle.messages.artifact_path
  source_code_hash = data.packager_bundle.messages.base64sha256
}
```

The ZIP contains `messages.rb` at its root and `lib/formatting.rb` alongside it, so `require_relative "lib/formatting"` still works. List local helpers and assets in `include` using forward slashes relative to the handler directory. Directories, conflicting paths and files outside that directory are rejected, including symlinks that escape it.

## Gem dependencies

Packager searches for `Gemfile` starting beside the handler, stopping at the first match or at `working_directory` inclusive. Two handlers may therefore share `api/Gemfile`. A new `api/orders/Gemfile` takes precedence for orders. Its own `Gemfile.lock` must be present and current, even when a parent lock is valid. An absolute handler outside `working_directory` only uses a Gemfile beside that handler.

If no Gemfile applies, Packager copies the script and includes without running Ruby. Otherwise, install the target Ruby major and minor version with Bundler on the Terraform runner. The tests use Ruby 3.4 with Bundler 2.6.9. Use `bundle lock --add-platform ruby` to make the generic Ruby platform available in the lockfile. Commit both files.

During planning, Bundler reads the selected Gemfile, which can run Ruby code. Plan only trusted projects. Packager uses frozen dependency versions and a fresh staging directory. It skips development and test groups and packages pure registry gems in [Lambda's vendor/bundle layout](https://docs.aws.amazon.com/lambda/latest/dg/ruby-package.html). Native extensions and Git or path dependencies are unsupported.

See the [deployment fixture](../tests/lambda/ruby) for a handler using a gem and a local helper.
