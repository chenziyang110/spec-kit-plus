"""Plan a version-only PR from Git objects. Never check out the proposed branch."""

import os
import re
import subprocess
import tomllib


def git(*args):
    return subprocess.check_output(["git", *args]).decode("utf-8")


def parent(commit):
    parents = git("show", "-s", "--format=%P", commit).split()
    if len(parents) != 1:
        raise ValueError("expected a single-parent release commit")
    return parents[0]


def version_file(commit):
    if not git("ls-tree", commit, "pyproject.toml").startswith("100644 blob "):
        raise ValueError("expected a regular pyproject.toml")
    return git("show", f"{commit}:pyproject.toml")


def check_bump(before, after, expected):
    if git("diff", "--no-renames", "--name-only", before, after) != "pyproject.toml\n":
        raise ValueError("not an isolated version bump")
    original = version_file(before)
    old = tomllib.loads(original)["project"]["version"]
    line = f'version = "{old}"'
    if original.count(line) != 1 or version_file(after) != original.replace(line, f'version = "{expected}"'):
        raise ValueError(f"expected only the version change to {expected}")
    return old


def plan(tag, tested_revision, main):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag):
        raise ValueError("expected vMAJOR.MINOR.PATCH")
    revision = git("rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}").strip()
    if tested_revision and revision != tested_revision:
        raise ValueError("tag no longer matches the published revision")
    head = git("rev-parse", "--verify", f"refs/remotes/origin/chore/release-{tag}").strip()
    if parent(head) != revision:
        raise ValueError("release branch must be exactly one commit past the tag")
    common = git("merge-base", main, head).strip()
    if common == head:
        return None
    base = parent(revision)
    if common != base or version_file(main) != version_file(base):
        raise ValueError("main's version or release ancestry changed; review manually")
    version = tag[1:]
    major, minor, patch = map(int, version.split("."))
    dev = f"{major}.{minor}.{patch + 1}.dev0"
    old = check_bump(base, revision, version)
    if tuple(map(int, old.removesuffix(".dev0").split("."))) > (major, minor, patch):
        raise ValueError("refusing a version rollback")
    check_bump(revision, head, dev)
    return revision, head, dev


if __name__ == "__main__":
    result = plan(os.environ["TAG"], os.environ["TESTED_REVISION"], os.environ["GITHUB_SHA"])
    if result is None:
        print("Release branch already merged.")
    else:
        revision, head, dev = result
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print(f"revision={revision}\nhead={head}\ndev={dev}", file=output)
