"""Check the VERSION change on the tested commit, including multi-commit pushes."""
import re
import subprocess
import sys

VERSION = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")


def git(*args):
    return subprocess.check_output(["git", *args], text=True)


def read_version(ref):
    value = git("show", f"{ref}:VERSION").removesuffix("\n")
    if not VERSION.fullmatch(value):
        raise ValueError("VERSION must contain a single MAJOR.MINOR.PATCH, e.g. 0.3.1")
    return value


def number(version):
    return tuple(map(int, version.split(".")))


def plan(base, pr_head=None):
    previous = git("ls-tree", base, "--", "VERSION")
    current = git("ls-tree", "HEAD", "--", "VERSION")
    if current == previous:
        # Git can merge two identical bumps without a conflict. Check whether
        # the PR still changes VERSION relative to its own merge base.
        if pr_head and git("diff", "--name-only", f"{base}...{pr_head}", "--", "VERSION"):
            raise ValueError(
                "This PR changes VERSION, but the base branch already has that version. "
                "Update the branch, then increase VERSION to release or keep it unchanged to skip."
            )
        return ""
    if not current.startswith("100644 blob "):
        raise ValueError("VERSION must be a regular file and cannot be deleted")

    version = read_version("HEAD")
    if previous and number(version) <= number(read_version(base)):
        raise ValueError("VERSION must increase relative to the base commit")

    # A reserved tag cannot be moved, even if its release failed to publish.
    versions = [tag[1:] for tag in git("tag", "--list", "v*").splitlines()
                if VERSION.fullmatch(tag[1:])]
    if versions:
        latest = max(versions, key=number)
        if version == latest and git("rev-parse", "refs/tags/v" + latest) == git("rev-parse", "HEAD"):
            return version  # Retry a failed publication on its original commit.
        if number(version) <= number(latest):
            raise ValueError(f"VERSION must exceed existing tag v{latest}")
    return version


if __name__ == "__main__":
    try:
        print("version=" + plan(*sys.argv[1:]))
    except ValueError as error:
        sys.exit(str(error))
