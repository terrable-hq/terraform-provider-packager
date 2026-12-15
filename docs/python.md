# Python Lambda bundles

Set `handler` to the Python source path. The default Lambda handler is the filename without `.py` followed by `.handler`, so `api/orders.py` resolves to `orders.handler`. To call a different function, supply the full Lambda handler after `>>`, for example `api/orders.py >> orders.process`.

```hcl
locals {
  python_runtime = "python3.13"
}

data "packager_bundle" "orders" {
  name              = "orders"
  handler           = "api/orders.py"
  target_runtime    = local.python_runtime
  working_directory = path.root
  include           = ["lib/totals.py", "templates/invoice.json"]
}

resource "aws_lambda_function" "orders" {
  function_name    = "orders"
  role             = var.lambda_role_arn
  runtime          = local.python_runtime
  handler          = data.packager_bundle.orders.resolved_handler
  filename         = data.packager_bundle.orders.artifact_path
  source_code_hash = data.packager_bundle.orders.base64sha256
}
```

Packager copies only the handler, its declared dependencies and explicitly included files. Each `include` path is relative to the handler's directory and keeps that path in the ZIP. Use forward slashes. Directories, paths outside the handler directory and conflicting ZIP paths are rejected. To include several files, use Terraform's `fileset("${path.root}/api", "templates/**")`.

## Declaring dependencies

Standalone handlers need no build tools. For dependencies, install [uv](https://docs.astral.sh/uv/getting-started/installation/) on the Terraform runner. The tests use uv 0.13.15. Use one declaration per handler.

- Put `requirements.txt` beside the handler. Pin dependencies for repeatable builds. Parent requirements files do not apply.
- Use a `[project]` in the nearest applicable `pyproject.toml`, searching through `working_directory`. A file containing only tool settings is ignored. All members of a uv workspace share one `uv.lock` at the workspace root.
- Use [inline script metadata](https://docs.astral.sh/uv/guides/scripts/) for a script with its own lockfile, such as `orders.py.lock` beside `orders.py`.

On the first plan, Packager creates a missing project or script lockfile in the checkout. Review and commit it for repeatable builds. For a read-only checkout or a workspace rooted above `working_directory`, create the lock first with `uv lock` at the workspace root or `uv lock --script api/orders.py` for a script. Packager can use an existing parent workspace lock. A stale lock fails planning and remains unchanged. Run the appropriate lock command to update it.

A conflict fails planning, even if two declarations list the same packages. Local modules still need explicit includes. Development groups and the project itself are excluded from the exported requirements.

## Build target

Packager runs uv during the data source read. It can download packages and a matching Python interpreter for lock checks. It resolves dependencies for the requested Python minor version and Linux x86-64, including platform markers, and installs only wheels into a temporary directory. Packages that require a source build are unsupported. Use a compatible release with a published [Lambda-compatible wheel](https://docs.aws.amazon.com/lambda/latest/dg/python-package.html).

The [deployment fixture](../tests/lambda/python) uses a native wheel, a Linux-only dependency and a local helper.
