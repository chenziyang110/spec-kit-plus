"""The explicit in-place Codex command is a safe, repeatable installer."""

import os
from pathlib import Path

import click.testing
import pytest
from typer.testing import CliRunner

import specify_cli as cli
from specify_cli import specify_runtime
from specify_cli.integrations.manifest import IntegrationManifest


COMMAND = ["init", ".", "--ai", "codex"]
SKILLS = Path(".agents/skills")
RULE = b"## Keep Implementation Proportional"


@pytest.fixture
def in_place_project(tmp_path, monkeypatch):
    """Run the real installer, isolating native tool/runtime discovery."""
    monkeypatch.chdir(tmp_path)
    monkeypatch.setattr(click.testing._NamedTextIOWrapper, "isatty", lambda self: True)

    def unexpected_prompt(*args, **kwargs):
        pytest.fail("explicit init . --ai codex must not prompt")

    monkeypatch.setattr(cli.typer, "confirm", unexpected_prompt)
    monkeypatch.setattr(cli, "select_with_arrows", unexpected_prompt)
    monkeypatch.setattr(cli, "check_tool", lambda name, *args: name == "git")
    monkeypatch.setattr(cli, "is_git_repo", lambda *args: False)
    monkeypatch.setattr(
        cli,
        "init_git_repo",
        lambda *args, **kwargs: pytest.fail("init must not create Git history in this existing directory"),
    )

    runtime_seed = tmp_path / "runtime-fixture"
    pinned = []
    monkeypatch.setattr(specify_runtime, "ensure_binary", lambda: runtime_seed)
    monkeypatch.setattr(
        specify_runtime,
        "write_project_launcher_config",
        lambda project, binary: pinned.append((project, binary)),
    )
    monkeypatch.setattr(cli, "_run_project_cognition_init_empty", lambda *_: (True, "test fixture"))
    return tmp_path, runtime_seed, pinned


def test_explicit_codex_installs_in_nonempty_project_without_prompts(in_place_project):
    project, runtime_seed, pinned = in_place_project
    user_skill = project / SKILLS / "my-local-skill/SKILL.md"
    user_skill.parent.mkdir(parents=True)
    user_skill.write_bytes(b"# A personal skill\n")
    user_rules = b"# Project rules\n\nRetain this project-owned instruction.\n"
    agents = project / "AGENTS.md"
    agents.write_bytes(user_rules)
    codex_config = project / ".codex/config.toml"
    codex_config.parent.mkdir()
    user_config = b'model = "project-custom-model"\n'
    codex_config.write_bytes(user_config)

    result = CliRunner().invoke(cli.app, COMMAND)

    assert result.exit_code == 0, result.output
    assert "agent detection error" not in result.output.lower()
    assert "codex" in result.output.lower() and "not found" in result.output.lower()
    assert pinned == [(project, runtime_seed)]
    assert user_skill.read_bytes() == b"# A personal skill\n"
    assert agents.read_bytes().startswith(user_rules)
    assert agents.read_bytes().count(RULE) == 1
    assert (project / SKILLS / "sp-plan/SKILL.md").read_bytes().count(RULE) == 1
    assert cli.load_init_options(project)["workflow_profile"] == "classic"
    assert codex_config.read_bytes() == user_config
    assert not (project / ".specify/teams/runtime.json").exists()
    assert "team" not in cli._read_integration_json(project)
    assert not (project / ".git").exists()


def test_exact_codex_command_refreshes_both_recorded_profiles(in_place_project):
    project, runtime_seed, pinned = in_place_project
    previous_script = "sh" if os.name == "nt" else "ps"
    manifest = IntegrationManifest("codex", project, version="0.8.15")
    manifest.skill_layout = "shared"
    for name in ("sp-plan", "spx-plan"):
        manifest.record_file(SKILLS / name / "SKILL.md", b"# Previous managed entry\n")
    manifest.save()
    cli._write_integration_json(project, "codex", previous_script, ["classic", "advanced"])
    cli.save_init_options(project, {
        "ai": "codex",
        "integration": "codex",
        "workflow_profile": "advanced",
        "installed_workflow_profiles": ["classic", "advanced"],
        "script": previous_script,
        "constitution_profile": "library",
        "branch_numbering": "sequential",
    })
    agents = project / "AGENTS.md"
    user_rules = b"# Keep the existing project rules\r\n\r\n"
    footer = b"\r\n\r\nProject-owned footer.\r\n"
    agents.write_bytes(
        user_rules + cli.SPEC_KIT_BLOCK_START.encode() + b"\r\nOld block.\r\n"
        + cli.SPEC_KIT_BLOCK_END.encode() + footer
    )

    result = CliRunner().invoke(cli.app, COMMAND)

    assert result.exit_code == 0, result.output
    assert pinned == [(project, runtime_seed)]
    settings = cli.load_init_options(project)
    assert settings["script"] == previous_script
    assert settings["workflow_profile"] == "advanced"
    assert settings["installed_workflow_profiles"] == ["classic", "advanced"]
    assert settings["constitution_profile"] == "library"
    assert settings["branch_numbering"] == "sequential"
    for name in ("sp-plan", "spx-plan"):
        assert (project / SKILLS / name / "SKILL.md").read_bytes().count(RULE) == 1
    assert agents.read_bytes().startswith(user_rules)
    assert agents.read_bytes().endswith(footer)
    assert agents.read_bytes().count(RULE) == 1


def test_required_peer_workflow_collision_reports_partial_and_preserves_ownership(in_place_project):
    project, runtime_seed, pinned = in_place_project
    workflow = SKILLS / "sp-plan/SKILL.md"
    original = b"# Another integration owns this workflow\n"
    peer = IntegrationManifest("agy", project)
    peer.skill_layout = "shared"
    peer.record_file(workflow, original)
    peer.save()
    cli._write_integration_json(project, "gemini", "sh", ["classic"])
    cli.save_init_options(project, {
        "ai": "gemini", "integration": "gemini", "script": "sh", "workflow_profile": "classic",
    })
    state_paths = (peer.manifest_path, project / cli.INTEGRATION_JSON, project / cli.INIT_OPTIONS_FILE)
    before = {path: path.read_bytes() for path in state_paths}
    agents = project / "AGENTS.md"
    user_rules = b"# Rules outside the generated block\n"
    agents.write_bytes(user_rules)

    result = CliRunner().invoke(cli.app, COMMAND)

    assert result.exit_code == 10, result.output
    assert "partial" in result.output.lower(), result.output
    assert "sp-plan" in result.output
    assert "project ready" not in result.output.lower()
    assert pinned == [(project, runtime_seed)]
    assert all(path.read_bytes() == content for path, content in before.items())
    assert (project / workflow).read_bytes() == original
    assert agents.read_bytes().startswith(user_rules)
    assert agents.read_bytes().count(RULE) == 1
    assert (project / ".specify/templates/agent-file-template.md").is_file()
    codex = IntegrationManifest("codex", project)
    if codex.manifest_path.is_file():
        assert workflow.as_posix() not in IntegrationManifest.load("codex", project).files


def test_init_with_active_shared_conflict_recommends_switch_before_writing(in_place_project):
    project, _, pinned = in_place_project
    agy = IntegrationManifest("agy", project, version="0.8.15")
    agy.skill_layout = "shared"
    skill = agy.record_file(SKILLS / "sp-quick/SKILL.md", b"# Active Antigravity workflow\n")
    agy.save()
    cli._write_integration_json(project, "agy", "sh", ["classic"])
    cli.save_init_options(project, {"ai": "agy", "integration": "agy", "script": "sh"})
    agents = project / "AGENTS.md"
    agents.write_bytes(b"# Project-owned context\r\n")
    watched = (skill, agents, agy.manifest_path, project / cli.INTEGRATION_JSON, project / cli.INIT_OPTIONS_FILE)
    original = {path: path.read_bytes() for path in watched}

    result = CliRunner().invoke(cli.app, COMMAND)

    assert result.exit_code == 1, result.output
    assert "specify integration switch codex" in result.output
    assert "sp-quick" in result.output
    assert "project ready" not in result.output.lower()
    assert pinned == []
    assert not (project / ".specify/config.json").exists()
    assert not (project / ".specify/templates").exists()
    assert {path: path.read_bytes() for path in watched} == original


def test_same_command_retries_when_runtime_becomes_available(in_place_project, monkeypatch):
    project, runtime_seed, pinned = in_place_project
    (project / "README.md").write_text("# Existing project\n", encoding="utf-8")
    ensure_binary = specify_runtime.ensure_binary

    def unavailable():
        raise OSError("Test download interrupted")

    monkeypatch.setattr(specify_runtime, "ensure_binary", unavailable)
    first = CliRunner().invoke(cli.app, COMMAND)
    assert first.exit_code == 10, first.output
    assert "Test download interrupted" in first.output
    assert "project ready" not in first.output.lower()
    assert (project / SKILLS / "sp-plan/SKILL.md").is_file()
    assert pinned == []

    monkeypatch.setattr(specify_runtime, "ensure_binary", ensure_binary)
    resumed = CliRunner().invoke(cli.app, COMMAND)
    assert resumed.exit_code == 0, resumed.output
    assert pinned == [(project, runtime_seed)]
    assert (project / "AGENTS.md").read_bytes().count(RULE) == 1


def test_same_command_resumes_after_a_profile_write_fails(in_place_project, monkeypatch):
    project, _, _ = in_place_project
    (project / "README.md").write_text("# Existing project\n", encoding="utf-8")
    record_file = IntegrationManifest.record_file
    written = []

    def interrupt_second_skill(manifest, relative, content):
        if manifest.key == "codex" and Path(relative).is_relative_to(SKILLS):
            if written:
                raise PermissionError("Test temporary sharing failure")
            written.append(Path(relative))
        return record_file(manifest, relative, content)

    with monkeypatch.context() as patch:
        patch.setattr(IntegrationManifest, "record_file", interrupt_second_skill)
        first = CliRunner().invoke(cli.app, COMMAND)
    assert first.exit_code == 1, first.output
    assert "Test temporary sharing failure" in first.output
    assert (project / written[0]).is_file()
    assert written[0].as_posix() in IntegrationManifest.load("codex", project).files
    assert not (project / cli.INTEGRATION_JSON).exists()

    resumed = CliRunner().invoke(cli.app, COMMAND)
    assert resumed.exit_code == 0, resumed.output
    assert (project / SKILLS / "sp-plan/SKILL.md").is_file()
