"""Init reports installed assets separately from runtime/cognition readiness."""

import json
import subprocess
import pytest
from typer.testing import CliRunner

import specify_cli as cli
from specify_cli import specify_runtime


def envelope(outer_status, **data):
    return {"status": outer_status, "summary": "runtime response", "data": data}


@pytest.fixture
def init_project(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    monkeypatch.setattr(cli, "check_tool", lambda name, *args: name == "git")
    monkeypatch.setattr(cli, "is_git_repo", lambda *args: False)
    fake_bin = tmp_path / "fixture-runtime"
    monkeypatch.setattr(specify_runtime, "ensure_binary", lambda: fake_bin)
    monkeypatch.setattr(specify_runtime, "write_project_launcher_config", lambda *_: None)
    return tmp_path, fake_bin


def mock_cognition(monkeypatch, binary, *replies):
    calls = []
    original = subprocess.run
    queued = iter(replies)

    def run(args, *positional, **kwargs):
        if args and args[0] == str(binary):
            command = args[2]
            calls.append(command)
            expected, code, body = next(queued)
            assert command == expected
            raw = body if isinstance(body, str) else json.dumps(body)
            return subprocess.CompletedProcess(args, code, stdout=raw, stderr="")
        return original(args, *positional, **kwargs)

    monkeypatch.setattr(cli.subprocess, "run", run)
    return calls


def test_init_partial_when_graph_missing(init_project, monkeypatch):
    root, binary = init_project
    status = root / ".specify/project-cognition/status.json"
    status.parent.mkdir(parents=True)
    content = b'{"existing":"preserve"}\n'
    status.write_bytes(content)
    response = envelope(
        "blocked",
        status="blocked",
        cause_code="missing_graph_store",
        cause_owner="graph_store",
        errors=["status.json exists but project-cognition.db is missing"],
        readiness="blocked",
        recovery_action="run_map_scan_build",
    )
    calls = mock_cognition(monkeypatch, binary, ("init-empty", 10, response))
    result = CliRunner().invoke(cli.app, ["init", ".", "--ai", "codex", "--no-git"])

    assert result.exit_code == 10, result.output
    assert "PARTIAL" in result.output
    assert "project ready" not in result.output.lower()
    assert "project-cognition.db is missing" in " ".join(result.output.split())
    assert "sp-map-scan" in result.output and "sp-map-build" in result.output
    assert "cognition status --format json" in " ".join(result.output.split())
    assert '"cause_code"' not in result.output
    assert status.read_bytes() == content
    assert not (status.parent / "project-cognition.db").exists()
    assert (root / ".agents/skills/sp-plan/SKILL.md").exists()
    assert calls == ["init-empty"]


def test_brownfield_decline_is_not_failed_install(init_project, monkeypatch):
    root, binary = init_project
    (root / "main.py").write_text("print('existing code')", encoding="utf-8")
    calls = mock_cognition(monkeypatch, binary, (
        "init-empty", 0, envelope("ok", status="declined", readiness="needs_rebuild",
            warnings=["project has non-scaffold files; greenfield empty baseline was not created"]),
    ))
    result = CliRunner().invoke(cli.app, ["init", ".", "--ai", "codex", "--no-git"])
    assert result.exit_code == 0, result.output
    assert "intentionally skipped" in " ".join(result.output.split())
    assert "sp-map-scan" in result.output and "sp-map-build" in result.output
    assert "PARTIAL" not in result.output
    assert calls == ["init-empty"]


def test_new_project_runtime_missing_returns_partial(init_project, monkeypatch):
    root, _ = init_project

    def unavailable():
        raise OSError("Runtime download unavailable")

    monkeypatch.setattr(specify_runtime, "ensure_binary", unavailable)
    result = CliRunner().invoke(
        cli.app, ["init", "new-project", "--ai", "codex", "--no-git", "--ignore-agent-tools"]
    )
    assert result.exit_code == 10, result.output
    assert "PARTIAL" in result.output
    assert "project ready" not in result.output.lower()
    assert "Runtime download unavailable" in result.output
    assert "using init ." in " ".join(result.output.split())
    assert (root / "new-project/.agents/skills/sp-plan/SKILL.md").exists()


def test_owner_authorized_status_repair_is_bounded_and_verified(init_project, monkeypatch):
    root, binary = init_project
    calls = mock_cognition(
        monkeypatch, binary,
        ("init-empty", 10, envelope("blocked", status="blocked",
            cause_owner="status", recovery_action="project_cognition.repair_status")),
        ("repair-status", 0, envelope("ok", status="ok")),
        ("init-empty", 0, envelope("ok", status="ok", already_initialized=True, readiness="query_ready")),
    )
    assert cli._run_project_cognition_init_empty(root, binary) == (
        True, "existing status repaired and verified",
    )
    assert calls == ["init-empty", "repair-status", "init-empty"]


def test_unknown_bootstrap_response_cannot_claim_ready(init_project, monkeypatch):
    root, binary = init_project
    calls = mock_cognition(monkeypatch, binary, ("init-empty", 0, "not json"))
    ok, detail = cli._run_project_cognition_init_empty(root, binary)
    assert not ok and "could not be verified" in detail
    assert calls == ["init-empty"]



def test_status_repair_blocked_stops_without_replaying(init_project, monkeypatch):
    root, binary = init_project
    calls = mock_cognition(
        monkeypatch, binary,
        ("init-empty", 10, envelope("blocked", status="blocked",
            cause_owner="status", recovery_action="project_cognition.repair_status")),
        ("repair-status", 10, envelope("blocked", status="blocked",
            errors=["status file is not writable"],
            recovery_action="project_cognition.resolve_status_access")),
    )
    ok, detail = cli._run_project_cognition_init_empty(root, binary)
    assert not ok
    assert "status file is not writable" in detail
    assert "Restore normal access" in detail
    assert calls == ["init-empty", "repair-status"]
