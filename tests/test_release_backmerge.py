"""Exercise the backmerge guard against real Git objects, without remote writes."""

import runpy
import subprocess
from pathlib import Path

import pytest


ROOT = Path(__file__).resolve().parents[1]
TAG = "v0.8.21"


@pytest.fixture
def history(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)

    def git(*args):
        return subprocess.check_output(["git", *args], text=True).strip()

    git("init", "-q", "-b", "main")
    git("config", "user.name", "github-actions[bot]")
    git("config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com")
    git("config", "core.autocrlf", "false")

    def commit(version, extra=""):
        Path("pyproject.toml").write_bytes(
            f'[project]\nversion = "{version}"\n{extra}'.encode()
        )
        git("add", "-A")
        git("commit", "-qm", version)
        return git("rev-parse", "HEAD")

    return git, commit


@pytest.mark.parametrize("case", ["clean", "hidden", "wrong-dev", "drift", "extra-commit"])
def test_backmerge_exact_history(history, case):
    git, commit = history
    check = runpy.run_path(str(ROOT / "scripts/check-release-branch.py"))["plan"]
    commit("0.8.21.dev0")
    git("checkout", "-qb", "release")
    revision = commit("0.8.21", "name = 'unexpected'\n" if case == "hidden" else "")
    git("tag", "-a", TAG, "-m", TAG)
    if case == "extra-commit":
        commit("0.8.21.dev1")
    head = commit("0.8.23.dev0" if case == "wrong-dev" else "0.8.22.dev0")
    git("update-ref", "refs/remotes/origin/chore/release-" + TAG, head)
    git("checkout", "-q", "main")
    Path("maintenance.txt").write_text("unrelated change")
    main = commit("0.8.23.dev0" if case == "drift" else "0.8.21.dev0")
    if case != "clean":
        with pytest.raises(ValueError):
            check(TAG, revision, main)
        return
    assert check(TAG, revision, main) == (revision, head, "0.8.22.dev0")
    assert check(TAG, "", main) == (revision, head, "0.8.22.dev0")
    with pytest.raises(ValueError):
        check(TAG, main, main)
    with pytest.raises(ValueError):
        check("v0.8.21^", revision, main)
    git("merge", "--no-ff", "-m", "release PR", head)
    assert check(TAG, revision, git("rev-parse", "HEAD")) is None
