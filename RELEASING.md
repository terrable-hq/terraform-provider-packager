# Releasing Terrable Packager

## Cut a release

1. Update `CHANGELOG.md` and set [VERSION](VERSION) to one stable
   `MAJOR.MINOR.PATCH` number, for example `0.4.0`. Omit the `v` prefix,
   suffixes and leading zeroes. Choose the increment in the pull request.
2. Check the PR's **Release snapshot** job. It compares the merge result
   with the base commit and checks the version against existing protected
   tags. A version change builds and tests all six versioned archives.
3. Merge into `main`. Open the [Release run](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/release.yml)
   for that push. When **Prepare release** finishes, confirm the commit and
   planned version. Click **Review deployments**, select **publish** and
   click **Approve and deploy**. Follow **verify** through the Registry install.

For automatic releases, the workflow compares `VERSION` before and after
the push to `main`. With an unchanged version, it stops before setting up
Go or building any packages. Deleting the file or reformatting it without
increasing the version fails validation.

## Publish an untagged version already on main

If the original run stopped before tagging, open [Actions → Release](https://github.com/terrable-hq/terraform-provider-packager/actions/workflows/release.yml)
and click **Run workflow**. Select `main` and start the run. This builds
the current commit on `main`, including any changes since the version bump.
Review the commit and version before approving **publish**.

Manual runs read `VERSION` from the commit and require a version higher
than every existing release tag. If the tag was already reserved, retry
the failed jobs on the original run or choose a higher version in a PR.

## When two PRs choose the same version

Both can pass against `0.3.0`. Once the first PR lands with `0.4.0`, the
second must be brought up to date with `main`. If CI tests the stale branch
against the new base while its PR diff still proposes `0.4.0`, **Release
snapshot** fails even if the tag has yet to be created.

Updating the branch can remove the identical change automatically. Check
the CI summary before merging. Leave `VERSION` at `0.4.0` to merge without
publishing, or set a higher version such as `0.4.1` to release the second
change. Keep **Require branches to be up to date before merging** enabled
on `main` so an old green check cannot authorise a stale merge.

## What runs on PRs and on main

[CI](.github/workflows/ci.yml) runs on pull requests. Windows, macOS and
Linux each run the builder and Terraform acceptance tests and deploy every
[Lambda case](tests/lambda/cases.json) to a local endpoint. Linux runners
invoke all three hosts' ZIPs in the emulators. The PR also tests the
provider archives in **Release snapshot**.

[Release](.github/workflows/release.yml) trusts the checks completed before
merge. For a planned release, a single Linux runner builds all
six provider archives from the merged commit. It uses the same
[archive build](.github/actions/build-archives/action.yml) as the PR, with
GoReleaser v2.18.0, a local tag, read-only permissions, no signing credentials
and no restored Go cache. The release runs independently of CodeQL.

After approval, **publish** runs on a separate runner without a checkout.
It downloads the archives by artifact ID from the same run, verifies filenames
and hashes, signs the checksum file with GPG and verifies the detached
signature. Before writing, it checks all published
GitHub releases by numeric version, including plain version tags historically
marked as prereleases on GitHub. It creates the protected tag at the merged
commit and publishes the following assets through a GitHub release.

- Six ZIPs for Linux, macOS and Windows on AMD64 and ARM64
- The versioned protocol 6.0 Registry manifest
- SHA-256 checksums covering the ZIPs and manifest
- A binary detached signature for the checksums

The Terraform Registry ingests the release for `terrable-hq/packager`.
The final job waits for all six platforms and checks a clean, exact-version
`terraform init` against the public Registry on Linux.

## One-time configuration

Restrict the **publish** environment to the branch `main` and require a
maintainer to approve deployment. If the only reviewer also merges releases,
leave **Prevent self-review** unchecked. Set these values in the environment.

| Name | Kind | Value |
| --- | --- | --- |
| `RELEASE_APP_CLIENT_ID` | Variable | Client ID of Terrable Packager Releases |
| `RELEASE_APP_PRIVATE_KEY` | Secret | Entire App PEM private key |
| `GPG_PRIVATE_KEY` | Secret | ASCII-armored RSA release signing key |
| `PASSPHRASE` | Secret | Passphrase for that signing key |

Install the private GitHub App on this repository alone with Contents read
and write. Keep these three tag rulesets active.

| Ruleset | Target | Rules | Bypass |
| --- | --- | --- | --- |
| Release tag creation | `v*` | Restrict creation | Terrable Packager Releases only |
| Other tags | All except `v*` | Restrict creation | None |
| Tag immutability | All tags | Require signed commits and block updates, force pushes and deletion | None |

Keep creation restrictions separate from tag immutability. The App needs
permission to create a release tag once. Enable GitHub release immutability
to protect the published assets as well.

Keep `main` protected and require the **Release snapshot** check.
The App authenticates GitHub requests. The separate GPG key signs packages.
Keep the corresponding public key registered for the `terrable-hq` namespace
and maintain the [Registry integration](https://developer.hashicorp.com/terraform/registry/providers/publishing).

## Checks and recovery

Run `make test-release` for offline release tests using Python 3.9+, Bash
and jq. For the full suite, install Go, Terraform, Node.js, Rust with Cargo
and GoReleaser v2.18.0. Keep GoReleaser pinned in CI and update the embedded
esbuild dependency, archive tests and third-party notice together.

```shell
rustup target add x86_64-unknown-linux-musl
make ci
make release-snapshot
```

- **Build or signing failed.** No new remote tag was created. Fix the
  issue and retry the failed jobs on that run. If a code change is needed,
  merge the fix and manually run **Release** from the updated `main`.
- **Tag reserved, upload failed.** Retry the same run. The publisher accepts
  its lightweight tag only at the original SHA. An existing draft blocks the
  retry. Inspect it and remove only an incomplete, unpublished draft before
  retrying. Never move a tag or replace published assets.
- **Registry verification failed.** Check the published assets, signing key
  and Registry integration. Resync the provider if necessary. Retry only the
  failed verification job. To check an existing version locally, run
  `bash scripts/verify_registry.sh 0.3.1` with the published version.
