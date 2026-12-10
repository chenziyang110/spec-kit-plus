"""Tests for AgyIntegration (Antigravity)."""

from contextlib import ExitStack
import mmap
import os

import pytest


class TestAgyAutoPromote:
    """--ai agy auto-promotes to integration path."""

    def test_ai_agy_without_ai_skills_auto_promotes(self, tmp_path):
        """--ai agy should work the same as --integration agy."""
        from typer.testing import CliRunner
        from specify_cli import app

        runner = CliRunner()
        target = tmp_path / "test-proj"
        result = runner.invoke(app, ["init", str(target), "--ai", "agy", "--no-git", "--script", "sh"])

        assert result.exit_code == 0, f"init --ai agy failed: {result.output}"
        assert (target / ".agents" / "skills" / "sp-plan" / "SKILL.md").exists()


@pytest.mark.skipif(os.name != "nt", reason="requires an actual Windows file mapping")
def test_agy_reinit_keeps_unchanged_mapped_assets(tmp_path, monkeypatch):
    from typer.testing import CliRunner
    from specify_cli import app, specify_runtime

    def unavailable_runtime():
        raise specify_runtime.SpecifyRuntimeError("runtime download outside this test")

    monkeypatch.setattr(specify_runtime, "ensure_binary", unavailable_runtime)
    monkeypatch.chdir(tmp_path)
    existing = tmp_path / "existing-source.txt"
    existing.write_bytes(b"preserve my work\n")
    argv = [
        "init", ".", "--ai", "agy", "--script", "ps", "--workflow-profile", "classic",
        "--force", "--no-git", "--ignore-agent-tools",
    ]
    runner = CliRunner()
    first = runner.invoke(app, argv)
    assert first.exit_code == 0, first.output
    relative_paths = (
        ".specify/integrations/agy/scripts/update-context.ps1",
        ".specify/scripts/powershell/common.ps1",
    )
    with ExitStack() as stack:
        watched = {}
        for relative in relative_paths:
            path = tmp_path / relative
            handle = stack.enter_context(path.open("rb"))
            mapping = stack.enter_context(mmap.mmap(handle.fileno(), 0, access=mmap.ACCESS_READ))
            watched[path] = (mapping, mapping[:], path.stat().st_mtime_ns)
        repeated = runner.invoke(app, argv)
        assert repeated.exit_code == 0, repeated.output
        for path, (mapping, before, timestamp) in watched.items():
            assert mapping[:] == path.read_bytes() == before
            assert path.stat().st_mtime_ns == timestamp
    assert existing.read_bytes() == b"preserve my work\n"


def test_agy_named_init_keeps_partial_project_on_install_conflict(tmp_path, monkeypatch):
    from typer.testing import CliRunner
    from specify_cli import app, specify_runtime
    from specify_cli.integrations import get_integration

    project = tmp_path / "new-project"
    observed = project / "another-writer.txt"

    def unavailable_runtime():
        raise specify_runtime.SpecifyRuntimeError("runtime download outside this test")

    def fail_integration(root, _manifest, **_):
        assert root == project
        observed.write_bytes(b"must not be removed")
        raise FileExistsError("A generated file changed during setup")

    monkeypatch.setattr(specify_runtime, "ensure_binary", unavailable_runtime)
    monkeypatch.setattr(get_integration("agy"), "setup", fail_integration)
    result = CliRunner().invoke(app, [
        "init", str(project), "--ai", "agy", "--script", "ps", "--workflow-profile",
        "classic", "--no-git", "--ignore-agent-tools",
    ])
    assert result.exit_code == 1, result.output
    assert "Step: Install integration" in result.output
    assert "Partial files were kept" in result.output
    assert observed.read_bytes() == b"must not be removed"
