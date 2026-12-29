"""Guidance routing tests for the Codex integration."""

from pathlib import Path

from typer.testing import CliRunner

from specify_cli import app
from tests.template_utils import read_skill_with_references


PROJECT_ROOT = Path(__file__).resolve().parents[2]


def _init_codex_project(tmp_path: Path) -> Path:
    runner = CliRunner()
    project = tmp_path / "codex-guidance"
    result = runner.invoke(
        app,
        [
            "init",
            str(project),
            "--ai",
            "codex",
            "--script",
            "sh",
            "--no-git",
            "--ignore-agent-tools",
        ],
    )
    assert result.exit_code == 0, result.output
    return project


def _read_sp_implement(project: Path) -> str:
    return read_skill_with_references(project / ".agents" / "skills" / "sp-implement" / "SKILL.md")


def test_codex_guidance_calls_out_routing_choices(tmp_path: Path) -> None:
    """Ensure the Codex guidance talks about leader-vs-native execution without internal team fallback."""
    project = _init_codex_project(tmp_path)
    content = _read_sp_implement(project)
    lower = content.lower()

    assert "execution_model: adaptive" in lower
    assert "leader-direct" in lower
    assert "one-subagent" in lower
    assert "parallel-subagents" in lower
    assert "native-subagents" in lower
    assert "spawn_agent" in lower
    assert "sp-teams" not in lower


def test_sp_implement_includes_adaptive_native_routing_language(tmp_path: Path) -> None:
    """The implementation skill should describe safe direct and native delegated routes."""
    project = _init_codex_project(tmp_path)
    content = _read_sp_implement(project)
    lower = content.lower()

    assert "spawn_agent" in lower
    assert "subagent-blocked" in lower
    assert "leader-inline-fallback" not in lower
    assert "native-subagents" in lower
    assert "use leader-direct only if the task independently qualifies" in lower
    assert "sp-teams" not in lower


def test_team_guidance_declares_codex_only_scope() -> None:
    """The team guidance template must remain scoped to Codex."""
    template = (PROJECT_ROOT / "templates" / "commands" / "team.md").read_text(encoding="utf-8")
    lower = template.lower()

    assert "codex-only" in lower
    assert "do not surface" in lower
    assert "specify-teams-mcp" in lower
    assert "sp-teams" in lower
