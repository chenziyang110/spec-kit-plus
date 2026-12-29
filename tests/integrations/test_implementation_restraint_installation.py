"""Deliver shared implementation and conclusion rules to native, explicitly invoked workflows."""

from pathlib import Path
import tomllib

import pytest

from specify_cli import _bootstrap_integration_context_file, _install_shared_infra
from specify_cli.integrations import get_integration
from specify_cli.integrations.manifest import IntegrationManifest


ROOT = Path(__file__).resolve().parents[2]
FRAGMENT = Path("command-partials/common/implementation-restraint.md")
HEADING = "## Keep Implementation Proportional"
CONCLUSION_FRAGMENT = Path("command-partials/common/user-facing-conclusion.md")
CONCLUSION_HEADING = "## User-Facing Conclusion"


@pytest.fixture
def restraint() -> str:
    return (ROOT / "templates" / FRAGMENT).read_text(encoding="utf-8").strip()


@pytest.fixture
def conclusion() -> str:
    return (ROOT / "templates" / CONCLUSION_FRAGMENT).read_text(encoding="utf-8").strip()


@pytest.mark.parametrize("profile", ["classic", "advanced"])
def test_every_codex_workflow_skill_gets_the_same_restraint_once(
    tmp_path: Path, profile: str, restraint: str, conclusion: str
) -> None:
    integration = get_integration("codex")
    manifest = IntegrationManifest("codex", tmp_path)
    integration.setup(tmp_path, manifest, parsed_options={"workflow_profile": profile})
    skills = integration.skills_dest(tmp_path)

    if profile == "classic":
        names = {
            "sp-teams" if source.stem == "team" else f"sp-{source.stem.replace('.', '-')}"
            for source in integration.list_command_templates()
        }
        assert "sp-quick" in names
    else:
        names = {source.name for source in integration.list_advanced_skill_templates()}
        assert "spx-quick" in names
        names.update({"sp-map-scan", "sp-map-build", "sp-map-update"})

    installed = {
        entry.parent.name
        for entry in skills.glob("*/SKILL.md")
        if entry.parent.name.startswith(("sp-", "spx-"))
    }
    assert installed == names
    for name in sorted(names):
        entry = skills / name / "SKILL.md"
        content = entry.read_text(encoding="utf-8")
        assert restraint in content, entry
        assert content.count(HEADING) == 1, entry
        assert conclusion in content, entry
        assert content.count(CONCLUSION_HEADING) == 1, entry
        assert "User-invoked workflow only" in content, entry
    # Passive skills must not be turned into final-report workflows.
    for entry in skills.glob("*/SKILL.md"):
        if entry.parent.name not in names:
            assert CONCLUSION_HEADING not in entry.read_text(encoding="utf-8"), entry


@pytest.mark.parametrize(
    ("agent", "options", "entry"),
    [
        ("generic", {"commands_dir": ".myagent/commands"}, ".myagent/commands/sp.plan.md"),
        ("gemini", {}, ".gemini/commands/sp.plan.toml"),
        ("claude", {}, ".claude/skills/sp-implement-teams/SKILL.md"),
    ],
)
def test_native_command_formats_and_claude_teams_get_restraint(
    tmp_path: Path,
    agent: str,
    options: dict[str, str],
    entry: str,
    restraint: str,
    conclusion: str,
) -> None:
    integration = get_integration(agent)
    manifest = IntegrationManifest(agent, tmp_path)
    integration.setup(tmp_path, manifest, parsed_options=options)

    path = tmp_path / entry
    raw = path.read_text(encoding="utf-8")
    content = tomllib.loads(raw)["prompt"] if path.suffix == ".toml" else raw
    assert restraint in content
    assert content.count(HEADING) == 1
    assert conclusion in content
    assert content.count(CONCLUSION_HEADING) == 1


def test_shared_infra_and_bootstrap_render_restraint_in_existing_project_context(
    tmp_path: Path, restraint: str, conclusion: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    # This tests fragment installation and managed-block rendering, not a
    # machine-local launcher subprocess. Keep launcher selection deterministic.
    from specify_cli import launcher

    monkeypatch.setattr(
        launcher, "resolve_specify_launcher_spec", launcher.default_specify_launcher_spec
    )
    integration = get_integration("codex")
    manifest = IntegrationManifest("codex", tmp_path)
    context = tmp_path / "AGENTS.md"
    before = "# Team rules\n\nKeep existing project conventions.\n\n"
    after = "\n\nPrivate project instructions stay here."
    context.write_text(
        before + "<!-- SPEC-KIT:BEGIN -->\nOld block\n<!-- SPEC-KIT:END -->" + after,
        encoding="utf-8",
    )

    assert _install_shared_infra(tmp_path, "ps")
    installed = tmp_path / ".specify" / "templates" / FRAGMENT
    assert installed.read_text(encoding="utf-8").strip() == restraint
    installed_conclusion = tmp_path / ".specify" / "templates" / CONCLUSION_FRAGMENT
    assert installed_conclusion.read_text(encoding="utf-8").strip() == conclusion
    assert _bootstrap_integration_context_file(tmp_path, integration, manifest) == context

    actual = context.read_text(encoding="utf-8")
    assert actual.startswith(before + "<!-- SPEC-KIT:BEGIN -->")
    assert actual.endswith("<!-- SPEC-KIT:END -->" + after)
    assert "Old block" not in actual
    assert restraint in actual
    assert actual.count(HEADING) == 1
    assert conclusion in actual
    assert actual.count(CONCLUSION_HEADING) == 1
    _bootstrap_integration_context_file(tmp_path, integration, manifest)
    assert context.read_text(encoding="utf-8") == actual


def test_conclusion_rule_covers_four_elements_without_new_gate(conclusion: str) -> None:
    for label in (
        "Outcome and scope",
        "Done and verified",
        "Not done and gaps",
        "Next action",
    ):
        assert f"**{label}**" in conclusion
    assert "ongoing questions or discussion" in conclusion
    assert "smallest authorized path" in conclusion
    assert "last verified checkpoint and pending effects" in conclusion
    assert "sanitized fixes after success" in conclusion
    assert "resume the original task" in conclusion
    assert "refresh-and-reconcile" in conclusion
    assert "reuse completed work" in conclusion
    assert "repeat an uncertain side effect" in conclusion
    assert "internal child-workflow handoffs" in conclusion
    assert "not a new report file, task, validation step, approval, or authority" in conclusion
