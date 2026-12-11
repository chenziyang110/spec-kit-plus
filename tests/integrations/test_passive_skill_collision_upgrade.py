"""Classic setup must not claim an already occupied optional skill bundle."""

from pathlib import Path

import pytest
from typer.testing import CliRunner

import specify_cli as cli
from specify_cli import specify_runtime
from specify_cli.integrations import get_integration
from specify_cli.integrations.manifest import IntegrationManifest


SHARED = Path(".agents/skills")
INTROSPECTION = SHARED / "agent-introspection-debugging"


def test_codex_classic_init_preserves_peer_passive_skill_and_updates_context(
    tmp_path, monkeypatch, caplog,
):
    plan_entry = SHARED / "sp-plan/SKILL.md"
    old_codex = IntegrationManifest("codex", tmp_path, version="0.8.14")
    old_codex.skill_layout = "shared"
    old_codex.record_file(plan_entry, b"# Previous managed Codex plan\n")
    old_codex.save()
    peer = IntegrationManifest("agy", tmp_path)
    original = {
        INTROSPECTION / "SKILL.md": b"# Existing introspection skill\n",
        INTROSPECTION / "references/peer.md": b"# Existing companion reference\n",
    }
    for path, content in original.items():
        peer.record_file(path, content)
    peer.save()
    peer_bytes = peer.manifest_path.read_bytes()

    agents = tmp_path / "AGENTS.md"
    prefix = b"# Project instructions\n\nPreserve these user instructions.\n\n"
    suffix = b"\n\nKeep this user footer too.\n"
    agents.write_bytes(prefix + b"<!-- SPEC-KIT:BEGIN -->\nOld managed block\n<!-- SPEC-KIT:END -->" + suffix)

    # Exercise the real CLI/catalog and context rendering, not binary fetching.
    monkeypatch.chdir(tmp_path)
    monkeypatch.setattr(specify_runtime, "ensure_binary", lambda: tmp_path / "runtime-fixture")
    monkeypatch.setattr(specify_runtime, "write_project_launcher_config", lambda *_: None)
    monkeypatch.setattr(cli, "_run_project_cognition_init_empty", lambda *_: (True, "test fixture"))
    result = CliRunner().invoke(cli.app, [
        "init", ".", "--ai", "codex", "--script", "sh", "--workflow-profile", "classic",
        "--force", "--no-git", "--ignore-agent-tools",
    ])

    assert result.exit_code == 0, result.output
    notices = result.output + caplog.text
    assert "passive" in notices.lower()
    assert "agent-introspection-debugging" in notices
    assert peer.manifest_path.read_bytes() == peer_bytes
    assert all((tmp_path / path).read_bytes() == value for path, value in original.items())
    codex = IntegrationManifest.load("codex", tmp_path)
    assert not any(Path(path).is_relative_to(INTROSPECTION) for path in codex.files)
    assert (tmp_path / SHARED / "c-testing/SKILL.md").is_file()
    plan = (tmp_path / plan_entry).read_text(encoding="utf-8")
    assert plan.count("## Keep Implementation Proportional") == 1
    context = agents.read_bytes()
    assert context.startswith(prefix + b"<!-- SPEC-KIT:BEGIN -->")
    assert context.endswith(b"<!-- SPEC-KIT:END -->" + suffix)
    assert b"Old managed block" not in context
    assert context.count(b"## Keep Implementation Proportional") == 1


def test_required_workflow_collision_still_blocks_without_writing(tmp_path):
    integration = get_integration("codex")
    existing = IntegrationManifest("agy", tmp_path)
    content = b"# Existing workflow belongs to another integration\n"
    occupied = existing.record_file(SHARED / "sp-plan/SKILL.md", content)
    existing.save()
    before = existing.manifest_path.read_bytes()
    codex = IntegrationManifest("codex", tmp_path)

    with pytest.raises(ValueError, match=r"another integration.*sp-plan"):
        integration.setup(tmp_path, codex, parsed_options={"skills_layout": "auto"})

    assert occupied.read_bytes() == content
    assert existing.manifest_path.read_bytes() == before
    assert not (tmp_path / SHARED / "sp-do/SKILL.md").exists()
    assert not codex.files


@pytest.mark.parametrize("location", [SHARED, Path(".codex/skills")], ids=["shared", "native"])
def test_untracked_passive_collision_does_not_install_any_of_its_bundle(tmp_path, location):
    integration = get_integration("codex")
    skill = "code-review-skill"  # The bundled copy has assets and references too.
    user_entry = tmp_path / location / skill / "SKILL.md"
    user_entry.parent.mkdir(parents=True)
    user_entry.write_bytes(b"# User-maintained code review instructions\n")
    manifest = IntegrationManifest("codex", tmp_path)

    integration.setup(tmp_path, manifest, parsed_options={"skills_layout": "auto"})

    assert user_entry.read_bytes() == b"# User-maintained code review instructions\n"
    assert list(user_entry.parent.iterdir()) == [user_entry]
    assert not any(Path(path).is_relative_to(SHARED / skill) for path in manifest.files)
    assert (tmp_path / SHARED / "sp-plan/SKILL.md").is_file()
    if location != SHARED:
        assert not (tmp_path / SHARED / skill).exists()


def test_upgrade_preserves_modified_owned_passive_bundle_and_manifest_hashes(tmp_path):
    integration = get_integration("codex")
    manifest = IntegrationManifest("codex", tmp_path, version="0.8.14")
    manifest.skill_layout = "shared"
    bundle = SHARED / "code-review-skill"
    entry = manifest.record_file(bundle / "SKILL.md", b"# Previous generated version\n")
    reference = manifest.record_file(bundle / "reference/python.md", b"# Previous reference\n")
    manifest.save()
    original_hashes = dict(manifest.files)
    local_edit = b"# Locally edited version of the passive skill\n"
    entry.write_bytes(local_edit)

    integration.setup(tmp_path, manifest, parsed_options={"skills_layout": "auto"})

    assert entry.read_bytes() == local_edit
    assert reference.read_bytes() == b"# Previous reference\n"
    assert {path.relative_to(tmp_path) for path in entry.parent.rglob("*") if path.is_file()} == {
        bundle / "SKILL.md", bundle / "reference/python.md",
    }
    assert {path: digest for path, digest in manifest.files.items() if Path(path).is_relative_to(bundle)} == (
        original_hashes
    )
    assert (tmp_path / SHARED / "sp-plan/SKILL.md").is_file()
