"""Standalone DO keeps one runtime contract across native installation surfaces."""

from __future__ import annotations

import json
from pathlib import Path
import tomllib

import pytest
import yaml
from jsonschema import Draft202012Validator
from typer.testing import CliRunner

from specify_cli import app
from specify_cli.agents import CommandRegistrar
from specify_cli.integrations import get_integration
from specify_cli.integrations.manifest import IntegrationManifest
from specify_cli.launcher import load_runtime_launcher, write_runtime_launcher_config


ROOT = Path(__file__).resolve().parents[2]
SKILLS = (
    "agy", "claude", "codex", "cursor-agent", "droid", "dsh", "grok", "kimi", "trae", "vibe", "zcode",
)
MAP_COMPANIONS = {"sp-map-scan", "sp-map-build", "sp-map-update"}


def install(project: Path, key: str, profile: str, script_type: str):
    binary = project.parent / "runtime-source" / "specify-runtime"
    binary.parent.mkdir(exist_ok=True)
    binary.write_bytes(b"renderer fixture only\n")
    write_runtime_launcher_config(project, binary)
    integration = get_integration(key)
    manifest = IntegrationManifest(key, project)
    parsed_options = {"workflow_profile": profile}
    if key in {"droid", "dsh"}:
        parsed_options["skills_layout"] = "auto"
    integration.setup(
        project, manifest,
        parsed_options=parsed_options, script_type=script_type,
    )
    return integration, manifest


def assert_do_runtime_binding(project: Path, content: str) -> None:
    launcher = load_runtime_launcher(project)
    assert launcher is not None
    assert f"{launcher.command} playbook find" in content
    assert f"{launcher.command} api show do.prepare" in content
    for route in ("do start", "do next", "do record", "do complete"):
        assert route in content
    assert f"{launcher.command} api ensure --capabilities do.start,do.record,do.validate,do.finish,do.resume,do.show,playbook.find,playbook.show,playbook.update,playbook.validate,do.prepare,do.next,do.complete,playbook.metrics,do.scoped-recovery.v1 --format json" in content
    assert "{{specify-subcmd:" not in content
    assert "{{spec-kit-include:" not in content
    assert "{{project-cognition-workflow}}" not in content
    assert "specify specify-runtime do" not in content
    assert "specify specify-runtime playbook" not in content


@pytest.mark.parametrize("key", SKILLS)
@pytest.mark.parametrize("profile,prefix", [("classic", "sp"), ("advanced", "spx")])
@pytest.mark.parametrize("script_type", ["sh", "ps"])
def test_do_renders_for_every_skill_profile(key, profile, prefix, script_type, tmp_path):
    project = tmp_path / f"{key}-{profile}-{script_type}"
    integration, manifest = install(project, key, profile, script_type)
    skills_dir = integration.skills_dest(project, manifest)
    skill_dir = skills_dir / f"{prefix}-do"
    entry = skill_dir / "SKILL.md"
    content = entry.read_text(encoding="utf-8")
    frontmatter = yaml.safe_load(content.split("---", 2)[1])
    assert frontmatter["description"].startswith(CommandRegistrar.USER_INVOKED_DESCRIPTION_PREFIX)
    if key in {"droid", "dsh"}:
        assert skills_dir == project / ".agents" / "skills"
        assert frontmatter["disable-model-invocation"] is True
        handoff_skill, handoff = (
            ("sp-analyze", "/sp-implement")
            if profile == "classic"
            else ("spx-specify", "/spx-plan")
        )
        handoff_content = (skills_dir / handoff_skill / "SKILL.md").read_text(encoding="utf-8")
        assert f"`{handoff}`" in handoff_content
        wrapper_suffix = "ps1" if script_type == "ps" else "sh"
        wrapper_path = f".specify/integrations/{key}/scripts/update-context.{wrapper_suffix}"
        assert wrapper_path in manifest.files
    assert entry.relative_to(project).as_posix() in manifest.files
    assert_do_runtime_binding(project, content)
    assert "references/operation-contract.md" in content
    assert "`delivery_guidance` before freezing checks" in content
    metadata = yaml.safe_load((skill_dir / "agents/openai.yaml").read_text(encoding="utf-8"))
    assert metadata["policy"]["allow_implicit_invocation"] is False

    reference = skill_dir / "references/operation-contract.md"
    contract = reference.read_text(encoding="utf-8")
    assert reference.relative_to(project).as_posix() in manifest.files
    for required in ("DoSession", "do-record-input", "expected_revision", "source", "playbook", "evidence_ref", "evidence_text"):
        assert required in contract
    assert "`do.file-check-replan.v1`" in contract
    assert f"integration key `{key}`" in contract
    assert "__AGENT__" not in content + contract
    if profile == "advanced":
        assert {p.parent.name for p in skills_dir.glob("sp-*/SKILL.md")} == MAP_COMPANIONS
        assert not (skills_dir / "spec-kit-project-cognition-gate").exists()
        closeout = contract
    else:
        for name in ("INDEX.md", "closeout.md", "source-mutation.md"):
            path = skill_dir / "references" / name
            assert path.is_file()
            assert path.relative_to(project).as_posix() in manifest.files
        assert not any(skills_dir.glob("spx-*/SKILL.md"))
        closeout = (skill_dir / "references/closeout.md").read_text(encoding="utf-8")
    for field in ("delivery_guidance_page.next_argv", "guidance_dispositions", "external_changes_review"):
        assert field in closeout
    assert not (project / ".specify/do").exists()
    assert not (project / ".specify/playbooks").exists()


def test_dsh_shared_install_refuses_native_flat_skill_shadow(tmp_path):
    integration = get_integration("dsh")
    manifest = IntegrationManifest("dsh", tmp_path)
    native_skill = tmp_path / ".dsh" / "skills" / "sp-do.md"
    native_skill.parent.mkdir(parents=True)
    content = "---\nname: sp-do\ndescription: Project-owned operation\n---\nExisting workflow.\n"
    native_skill.write_text(content, encoding="utf-8")

    with pytest.raises(ValueError, match=r"sp-do\.md"):
        integration.setup(tmp_path, manifest, parsed_options={"skills_layout": "auto"})

    assert native_skill.read_text(encoding="utf-8") == content
    assert not (tmp_path / ".agents" / "skills").exists()


@pytest.mark.parametrize("key", ["qwen", "gemini", "forge", "copilot"])
@pytest.mark.parametrize("script_type", ["sh", "ps"])
def test_do_command_rendering_keeps_triggered_sidecars(key, script_type, tmp_path):
    project = tmp_path / key
    integration, manifest = install(project, key, "classic", script_type)
    command = integration.commands_dest(project) / integration.command_filename("do")
    content = command.read_text(encoding="utf-8")
    if key == "gemini":
        content = tomllib.loads(content)["prompt"]
    assert_do_runtime_binding(project, content)
    assert "references/do/operation-contract.md" in content
    for name in ("INDEX.md", "operation-contract.md", "closeout.md", "source-mutation.md"):
        reference = command.parent / "references/do" / name
        assert reference.is_file()
        assert reference.relative_to(project).as_posix() in manifest.files
        assert "__AGENT__" not in reference.read_text(encoding="utf-8")
    contract = (command.parent / "references/do/operation-contract.md").read_text(encoding="utf-8")
    assert f"integration key `{key}`" in contract
    if key == "forge":
        assert "$ARGUMENTS" not in content
        assert "{{parameters}}" in content
    if key == "copilot":
        companion = project / ".github/prompts/sp.do.prompt.md"
        assert companion.relative_to(project).as_posix() in manifest.files
        assert "agent: sp.do" in companion.read_text(encoding="utf-8")


@pytest.mark.parametrize("profile,prefix", [("classic", "sp"), ("advanced", "spx")])
@pytest.mark.parametrize("script_type", ["sh", "ps"])
def test_do_repair_restores_missing_contract_without_rewriting_user_data(profile, prefix, script_type, tmp_path):
    project = tmp_path / f"repair-{profile}"
    integration, manifest = install(project, "codex", profile, script_type)
    skill_dir = integration.skills_dest(project) / f"{prefix}-do"
    entry = skill_dir / "SKILL.md"
    edited = entry.read_bytes() + b"\n<!-- user-owned operation note -->\n"
    entry.write_bytes(edited)
    reference = skill_dir / "references/operation-contract.md"
    original = reference.read_bytes()
    reference.unlink()
    user_files = {
        ".specify/do/sessions/user-session/session.json": b'{"user":"session"}\n',
        ".specify/do/sessions/user-session/baseline.json": b'{"user":"baseline"}\n',
        ".specify/playbooks/user-method/revisions/1.json": b'{"user":"method"}\n',
    }
    for relative, data in user_files.items():
        path = project / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    before = dict(manifest.files)
    restored = integration.repair_runtime_assets(project, manifest, script_type=script_type)
    assert reference in restored
    assert reference.read_bytes() == original
    assert entry.read_bytes() == edited
    assert manifest.files == before
    for relative, data in user_files.items():
        assert (project / relative).read_bytes() == data
        assert relative not in manifest.files


def run_init(profile: str, script_type: str):
    result = CliRunner().invoke(
        app,
        [
            "init", "--here", "--force", "--ai", "codex",
            "--workflow-profile", profile, "--script", script_type,
            "--no-git", "--ignore-agent-tools",
        ],
        catch_exceptions=False,
    )
    assert result.exit_code == 0, result.output
    return result


@pytest.mark.parametrize("profile,prefix", [("classic", "sp"), ("advanced", "spx")])
@pytest.mark.parametrize("script_type", ["sh", "ps"])
@pytest.mark.usefixtures("unified_runtime_env")
def test_real_init_installs_do_and_shared_playbook_schemas(profile, prefix, script_type, tmp_path, monkeypatch):
    project = tmp_path / f"init-{profile}-{script_type}"
    project.mkdir()
    monkeypatch.chdir(project)
    result = run_init(profile, script_type)
    assert f"${prefix}-do" in result.output
    core = IntegrationManifest.load("speckit", project)
    protected_helper = ".specify/scripts/shared/do_protected_process.py"
    assert (project / protected_helper).read_bytes() == (ROOT / "scripts/shared/do_protected_process.py").read_bytes()
    assert protected_helper in core.files
    for name in ("playbook-definition.schema.json", "playbook-update.schema.json", "playbook-metrics.schema.json", "do-start.schema.json", "do-prepare.schema.json", "do-complete.schema.json", "do-resume.schema.json"):
        relative = f".specify/templates/artifacts/{name}"
        assert (project / relative).read_bytes() == (ROOT / "templates/artifacts" / name).read_bytes()
        assert relative in core.files
    schema = json.loads((project / ".specify/templates/artifacts/do-resume.schema.json").read_text(encoding="utf-8"))
    Draft202012Validator.check_schema(schema)
    validator = Draft202012Validator(schema)
    recovery = {"reason": "native process exited and workspace was inspected", "processes_stopped": True, "side_effects_inspected": True}
    for evidence in ({"evidence_ref": "out/recovery.txt"}, {"evidence_text": "exit=1; process reaped; source status unchanged"}):
        validator.validate({"expected_revision": 1, "recovery": recovery | evidence})
    for evidence in ({}, {"evidence_ref": "out/recovery.txt", "evidence_text": "inspection"}, {"evidence_text": ""}, {"evidence_text": "inspection", "evidence_sha256": "a" * 64}):
        assert not validator.is_valid({"expected_revision": 1, "recovery": recovery | evidence})
    native_recovery = {"reason": "actual connector operation ended and target was inspected", "native_action_settled": True, "side_effects_inspected": True, "evidence_text": "operation ended; actual target independently read"}
    validator.validate({"expected_revision": 1, "attempt_id": "native-attempt", "recovery": native_recovery})
    definition = {
        "operation": "custom", "target": "fixture", "owner": "fixture", "variant": "default", "title": "Write and inspect native output", "goal": "Write and inspect native output",
        "aliases": [], "applicability": {}, "source_files": ["source.txt"], "learning_refs": [],
        "parameters": {"output": {"kind": "path", "required": True, "example": "out/native.json"}},
        "steps": [{"id": "write", "purpose": "Write output", "depends_on": [], "required": True, "expected_result": "Output written", "side_effect": "local_write",
                   "native_action": {"kind": "file", "tool": "fixture.write", "target": "{{param:output}}", "arguments": {"value": True}}}],
        "checks": [{"id": "inspect", "purpose": "Independently read output", "depends_on": ["write"], "required": True, "expected_result": "Value is true", "kind": "observation",
                    "json_pointer": "/value", "expected_json": True, "native_action": {"kind": "file", "tool": "fixture.read", "target": "{{param:output}}", "arguments": {}}}],
    }
    adjustment = {"expected_revision": 1, "replan": {"mode": "unstarted", "retain_verified": True, "request_id": "append-check", "definition": definition}}
    validator.validate(adjustment)
    assert not validator.is_valid(adjustment | {"recovery": native_recovery})
    assert not validator.is_valid(adjustment | {"attempt_id": "invented-failure"})
    start_schema = json.loads((project / ".specify/templates/artifacts/do-prepare.schema.json").read_text(encoding="utf-8"))
    start_validator = Draft202012Validator(start_schema)
    start_validator.validate({"definition": definition, "parameters": {"output": "out/中文.json"}, "agent_id": "agent", "adapter_id": "adapter", "output_scope": ["out"]})
    definition["checks"][0]["kind"] = "exit_code"
    definition["checks"][0].pop("expected_json")
    definition["checks"][0].pop("json_pointer")
    assert not start_validator.is_valid({"definition": definition, "parameters": {"output": "out/native.json"}, "agent_id": "agent", "adapter_id": "adapter"})
    definition["checks"][0].pop("native_action")
    definition["checks"][0]["cwd"] = "."
    definition["checks"][0]["argv"] = ["git", "--version"]
    start_validator.validate({"definition": definition, "parameters": {"output": "out/native.json"}, "agent_id": "agent", "adapter_id": "adapter"})
    definition["steps"][0]["argv"] = ["invented-process"]
    assert not start_validator.is_valid({"definition": definition, "agent_id": "agent", "adapter_id": "adapter"})
    manifest = IntegrationManifest.load("codex", project)
    relative = f".agents/skills/{prefix}-do/SKILL.md"
    assert relative in manifest.files
    assert_do_runtime_binding(project, (project / relative).read_text(encoding="utf-8"))
    assert not (project / ".specify/do").exists()
    assert not (project / ".specify/playbooks").exists()


@pytest.mark.parametrize("first,second", [("classic", "advanced"), ("advanced", "classic")])
@pytest.mark.usefixtures("unified_runtime_env")
def test_real_init_additive_profiles_preserve_do_edits_and_local_methods(first, second, tmp_path, monkeypatch):
    project = tmp_path / "coexistence"
    project.mkdir()
    monkeypatch.chdir(project)
    run_init(first, "sh")
    name = "sp-do" if first == "classic" else "spx-do"
    entry = project / ".agents/skills" / name / "SKILL.md"
    reference = entry.parent / "references/operation-contract.md"
    preserved = {
        entry: entry.read_bytes() + b"\n<!-- user-owned operation note -->\n",
        reference: reference.read_bytes() + b"\nUser-owned recovery note.\n",
        project / ".specify/do/sessions/existing/session.json": b'{"keep":"session"}\n',
        project / ".specify/do/sessions/existing/baseline.json": b'{"keep":"baseline"}\n',
        project / ".specify/playbooks/existing/revisions/1.json": b'{"keep":"method"}\n',
    }
    for path, data in preserved.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    run_init(second, "sh")
    assert {path: path.read_bytes() for path in preserved} == preserved
    manifest = IntegrationManifest.load("codex", project)
    for name in ("sp-do", "spx-do"):
        assert f".agents/skills/{name}/SKILL.md" in manifest.files
    config = json.loads((project / ".specify/init-options.json").read_text(encoding="utf-8"))
    assert config["installed_workflow_profiles"] == [first, second]
    for manifest_key in ("codex", "speckit"):
        files = IntegrationManifest.load(manifest_key, project).files
        assert not any(p.startswith((".specify/do/", ".specify/playbooks/")) for p in files)
