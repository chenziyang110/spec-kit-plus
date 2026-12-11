"""Do not activate a dormant skill integration using a stale inventory."""

import hashlib

import pytest
from typer.testing import CliRunner

import specify_cli as cli
from specify_cli.integrations.manifest import IntegrationManifest


COMMAND = ["integration", "switch", "codex", "--script", "sh"]
LEGACY_QUICK = ".codex/skills/sp-quick/SKILL.md"
LEGACY_PLAN = ".codex/skills/sp-plan/SKILL.md"


@pytest.fixture
def dormant_codex_project(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    monkeypatch.setattr(cli, "_install_shared_infra", lambda *_args, **_kwargs: True)

    agy = IntegrationManifest("agy", tmp_path, version="0.8.15")
    agy.skill_layout = "shared"
    active_skill = agy.record_file(".agents/skills/sp-quick/SKILL.md", "# Antigravity Quick")
    agy.record_file(
        ".agents/skills/agent-introspection-debugging/SKILL.md",
        "# Antigravity bundled skill",
    )
    agy.save()
    cli._write_integration_json(tmp_path, "agy", "sh", ["classic"])
    cli.save_init_options(tmp_path, {
        "integration": "agy",
        "ai": "agy",
        "script": "sh",
        "workflow_profile": "classic",
        "installed_workflow_profiles": ["classic"],
    })

    codex = IntegrationManifest("codex", tmp_path, version="0.6.20")
    missing = codex.record_file(LEGACY_QUICK, "# Old Codex Quick")
    existing = codex.record_file(LEGACY_PLAN, "# Old Codex Plan")
    codex.save()
    missing.unlink()

    custom = tmp_path / ".agents/skills/local-build/SKILL.md"
    custom.parent.mkdir()
    agents = tmp_path / "AGENTS.md"
    source = tmp_path / "main.py"
    protected = {
        custom: b"# Project-local Skill\n",
        agents: b"# Project-owned rules\r\n",
        source: b"print('user source')\n",
    }
    for path, data in protected.items():
        path.write_bytes(data)

    return tmp_path, agy, codex, active_skill, existing, protected


def test_switch_can_retry_after_archiving_completely_missing_inventory(dormant_codex_project):
    project, agy, codex, _, existing, protected = dormant_codex_project
    existing.unlink()

    watched = (
        agy.manifest_path,
        codex.manifest_path,
        project / cli.INTEGRATION_JSON,
        project / cli.INIT_OPTIONS_FILE,
        *(project / name for name in agy.files),
        *protected,
    )
    before = {path: path.read_bytes() for path in watched}
    runner = CliRunner()
    blocked = runner.invoke(cli.app, COMMAND)
    assert blocked.exit_code != 0, blocked.output
    assert "missing" in blocked.output.lower()
    assert "2" in blocked.output
    # The diagnostic must include a concrete path rather than just a count.
    normalized_output = blocked.output.replace("\\", "/")
    assert LEGACY_PLAN in normalized_output or LEGACY_QUICK in normalized_output
    assert "archive" in blocked.output.lower()
    assert "Uninstalling current integration" not in blocked.output
    assert "Switched to integration" not in blocked.output
    assert {path: path.read_bytes() for path in watched} == before

    backup = project / "codex.manifest.backup.json"
    codex.manifest_path.rename(backup)
    result = runner.invoke(cli.app, COMMAND)

    assert result.exit_code == 0, result.output
    assert cli._read_integration_json(project)["integration"] == "codex"
    installed = IntegrationManifest.load("codex", project)
    assert installed.version == cli.get_speckit_version()
    assert installed.manifest_path == codex.manifest_path
    assert installed.skill_layout == "shared"
    quick = ".agents/skills/sp-quick/SKILL.md"
    assert hashlib.sha256((project / quick).read_bytes()).hexdigest() == installed.files[quick]
    assert backup.read_bytes() == before[codex.manifest_path]
    for path, contents in protected.items():
        if path.name == "AGENTS.md":
            assert path.read_bytes().startswith(contents)
        else:
            assert path.read_bytes() == contents


@pytest.mark.parametrize("flags", [[], ["--force"]], ids=["default", "force"])
def test_switch_preserves_active_integration_when_dormant_target_is_incomplete(dormant_codex_project, flags):
    project, agy, codex, active, existing, protected = dormant_codex_project
    watched = (
        agy.manifest_path,
        codex.manifest_path,
        project / cli.INTEGRATION_JSON,
        project / cli.INIT_OPTIONS_FILE,
        *(project / name for name in agy.files),
        existing,
        *protected,
    )
    before = {path: path.read_bytes() for path in watched}

    result = CliRunner().invoke(cli.app, [*COMMAND, *flags])

    assert result.exit_code != 0, result.output
    assert "sp-quick" in result.output
    assert "missing" in result.output.lower()
    assert "restore" in result.output.lower()
    assert "archive" not in result.output.lower()
    assert "Switched to integration" not in result.output
    assert "Uninstalling current integration" not in result.output
    assert {path: path.read_bytes() for path in watched} == before
    assert active.is_file()
    assert not (project / LEGACY_QUICK).exists()


def test_switch_reports_repair_when_the_stale_target_is_already_active(dormant_codex_project):
    project, agy, codex, _, existing, protected = dormant_codex_project
    # Recreate state left by the previous falsely successful switch.
    agy.uninstall(project)
    existing.unlink()
    cli._write_integration_json(project, "codex", "sh", ["classic"])
    cli.save_init_options(project, {
        "ai": "codex",
        "integration": "codex",
        "script": "sh",
        "workflow_profile": "classic",
    })
    watched = (codex.manifest_path, project / cli.INTEGRATION_JSON, project / cli.INIT_OPTIONS_FILE, *protected)
    before = {path: path.read_bytes() for path in watched}

    result = CliRunner().invoke(cli.app, COMMAND)

    assert result.exit_code != 0, result.output
    assert "missing" in result.output.lower()
    assert "specify init . --ai codex" in result.output
    assert "Nothing to switch" not in result.output
    assert {path: path.read_bytes() for path in watched} == before
