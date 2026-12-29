import json
from pathlib import Path

from specify_cli.codex_team.installer import (
    install_codex_team_assets,
    resolve_specify_launcher_spec,
)
from specify_cli.integrations.codex import CodexIntegration
from specify_cli.integrations.manifest import IntegrationManifest


def test_resolve_specify_launcher_spec_prefers_uvx_for_git_direct_url(monkeypatch, tmp_path: Path):
    dist_info_dir = tmp_path / "specify_cli-0.5.1.dev0.dist-info"
    dist_info_dir.mkdir()
    (dist_info_dir / "direct_url.json").write_text(
        json.dumps(
            {
                "url": "https://github.com/chenziyang110/spec-kit-plus.git",
                "vcs_info": {
                    "vcs": "git",
                    "commit_id": "bedf8377221e854d6522472e8765dc88ae67e66c",
                },
            }
        ),
        encoding="utf-8",
    )

    class _FakeDistribution:
        def __init__(self, path: Path):
            self._path = path

        def read_text(self, filename: str) -> str | None:
            return (self._path / filename).read_text(encoding="utf-8")

    monkeypatch.setattr(
        "specify_cli.launcher.importlib_metadata.distribution",
        lambda name: _FakeDistribution(dist_info_dir),
    )
    monkeypatch.setattr(
        "specify_cli.launcher.shutil.which",
        lambda name: f"/fake/{name}" if name == "uvx" else None,
    )

    launcher = resolve_specify_launcher_spec()

    assert launcher.command == (
        "uvx --from "
        "git+https://github.com/chenziyang110/spec-kit-plus.git@"
        "bedf8377221e854d6522472e8765dc88ae67e66c "
        "specify"
    )
    assert launcher.argv == (
        "uvx",
        "--from",
        "git+https://github.com/chenziyang110/spec-kit-plus.git@bedf8377221e854d6522472e8765dc88ae67e66c",
        "specify",
    )


def test_install_codex_team_assets_uses_source_bound_notify_when_launcher_detected(monkeypatch, tmp_path: Path):
    project_root = tmp_path / "project"
    project_root.mkdir()
    manifest = IntegrationManifest("codex", project_root)

    monkeypatch.setattr(
        "specify_cli.codex_team.installer.resolve_specify_launcher_spec",
        lambda: type(
            "_Launcher",
            (),
            {
                "command": (
                    "uvx --from "
                    "git+https://github.com/chenziyang110/spec-kit-plus.git@"
                    "bedf8377221e854d6522472e8765dc88ae67e66c "
                    "specify"
                ),
                "argv": (
                    "uvx",
                    "--from",
                    "git+https://github.com/chenziyang110/spec-kit-plus.git@bedf8377221e854d6522472e8765dc88ae67e66c",
                    "specify",
                ),
            },
        )(),
    )

    install_codex_team_assets(
        project_root,
        manifest,
        integration_key="codex",
    )

    config = json.loads((project_root / ".specify" / "config.json").read_text(encoding="utf-8"))
    assert config["notify"] == (
        "uvx --from "
        "git+https://github.com/chenziyang110/spec-kit-plus.git@"
        "bedf8377221e854d6522472e8765dc88ae67e66c "
        "specify sp-teams notify-hook"
    )
    assert (
        'notify = ["uvx", "--from", '
        '"git+https://github.com/chenziyang110/spec-kit-plus.git@bedf8377221e854d6522472e8765dc88ae67e66c", '
        '"specify", "sp-teams", "notify-hook"]'
    ) in (project_root / ".codex" / "config.toml").read_text(encoding="utf-8")

def test_install_codex_team_assets_creates_notify_hook_config(tmp_path: Path):
    project_root = tmp_path / "project"
    project_root.mkdir()
    
    # Mock manifest
    manifest = IntegrationManifest("codex", project_root)
    
    created = install_codex_team_assets(
        project_root,
        manifest,
        integration_key="codex",
    )
    
    # Fresh installs also create a project-local Codex config.
    assert len(created) == 4
    
    config_path = project_root / ".specify" / "config.json"
    assert config_path.exists()
    assert (project_root / ".codex" / "config.toml").exists()
    
    with open(config_path, "r", encoding="utf-8") as f:
        config = json.load(f)
        
    launcher = resolve_specify_launcher_spec()
    assert "notify" in config
    assert config["notify"] == f"{launcher.command} sp-teams notify-hook"


def test_install_codex_team_assets_creates_codex_config_with_argv_notify(monkeypatch, tmp_path: Path):
    project_root = tmp_path / "project"
    project_root.mkdir()
    manifest = IntegrationManifest("codex", project_root)

    monkeypatch.setattr(
        "specify_cli.codex_team.installer.can_configure_specify_teams_mcp",
        lambda: True,
    )

    install_codex_team_assets(
        project_root,
        manifest,
        integration_key="codex",
    )

    codex_config = project_root / ".codex" / "config.toml"
    assert codex_config.exists()
    content = codex_config.read_text(encoding="utf-8")
    launcher = resolve_specify_launcher_spec()
    expected_notify = json.dumps([*launcher.argv, "sp-teams", "notify-hook"])
    assert f"notify = {expected_notify}" in content
    assert "[mcp_servers.specify_teams]" in content
    assert 'command = "specify-teams-mcp"' in content
    assert ".codex/config.toml" in manifest.files


def test_install_codex_team_assets_restores_existing_configs_on_uninstall(monkeypatch, tmp_path: Path):
    project_root = tmp_path / "project"
    project_root.mkdir()
    codex_config = project_root / ".codex" / "config.toml"
    codex_config.parent.mkdir(parents=True, exist_ok=True)
    original_codex_config = 'model = "gpt-5.5"\nnotify = ["python", "legacy-hook.py"]\n'
    codex_config.write_text(original_codex_config, encoding="utf-8")

    specify_config = project_root / ".specify" / "config.json"
    specify_config.parent.mkdir(parents=True, exist_ok=True)
    original_specify_config = {
        "notify": "legacy notify",
        "preserve_me": {"enabled": True},
    }
    specify_config.write_text(json.dumps(original_specify_config, indent=2), encoding="utf-8")

    manifest = IntegrationManifest("codex", project_root)
    monkeypatch.setattr(
        "specify_cli.codex_team.installer.can_configure_specify_teams_mcp",
        lambda: False,
    )

    install_codex_team_assets(
        project_root,
        manifest,
        integration_key="codex",
    )
    manifest.save()
    first_backup = (project_root / ".specify/teams/install-state.json").read_bytes()
    manifest = IntegrationManifest.load("codex", project_root)
    install_codex_team_assets(project_root, manifest, integration_key="codex")
    manifest.save()
    assert (project_root / ".specify/teams/install-state.json").read_bytes() == first_backup

    merged_specify_config = json.loads(specify_config.read_text(encoding="utf-8"))
    launcher = resolve_specify_launcher_spec()
    assert merged_specify_config["notify"] == f"{launcher.command} sp-teams notify-hook"
    assert merged_specify_config["preserve_me"] == {"enabled": True}
    expected_notify = json.dumps([*launcher.argv, "sp-teams", "notify-hook"])
    assert f"notify = {expected_notify}" in codex_config.read_text(encoding="utf-8")

    assert ".codex/config.toml" not in manifest.files
    assert ".specify/config.json" not in manifest.files

    removed, skipped = CodexIntegration().uninstall(project_root, manifest)

    assert not skipped
    assert codex_config.exists()
    assert codex_config.read_text(encoding="utf-8") == original_codex_config
    assert json.loads(specify_config.read_text(encoding="utf-8")) == original_specify_config
    assert not (project_root / ".specify" / "teams" / "install-state.json").exists()

def test_install_codex_team_assets_skips_non_codex(tmp_path: Path):
    project_root = tmp_path / "project"
    project_root.mkdir()
    manifest = IntegrationManifest("other", project_root)
    
    created = install_codex_team_assets(
        project_root,
        manifest,
        integration_key="other",
    )
    
    assert len(created) == 0

def test_managed_team_config_refresh_is_idempotent_and_repairs_only_known_drift(monkeypatch, tmp_path: Path):
    from specify_cli.codex_team.installer import is_managed_team_config

    monkeypatch.setattr(
        "specify_cli.codex_team.installer.can_configure_specify_teams_mcp",
        lambda: True,
    )
    manifest = IntegrationManifest("codex", tmp_path)
    install_codex_team_assets(tmp_path, manifest, integration_key="codex")
    manifest.save()
    config = tmp_path / ".codex/config.toml"
    original = config.read_bytes()
    expected_manifest = dict(manifest.files)

    def refresh():
        current = IntegrationManifest.load("codex", tmp_path)
        install_codex_team_assets(tmp_path, current, integration_key="codex")
        current.save()
        return current

    for _ in range(2):
        current = refresh()
        assert current.files == expected_manifest
        assert current.check_modified() == []
        assert config.read_bytes() == original

    # Emulate the old Windows append-a-blank-per-refresh bug.
    config.write_bytes(b"\r\n\r\n" + original.replace(b"\n", b"\r\n"))
    assert ".codex/config.toml" in current.check_modified()
    assert is_managed_team_config(tmp_path, current, ".codex/config.toml")
    current = refresh()
    assert current.check_modified() == []
    assert config.read_bytes() == original
    assert current.files == expected_manifest

    # A real launcher upgrade refreshes both owned configs and their hashes.
    from specify_cli.launcher import SpecifyLauncherSpec
    monkeypatch.setattr(
        "specify_cli.codex_team.installer.resolve_specify_launcher_spec",
        lambda: SpecifyLauncherSpec("specify-next", ("specify-next",)),
    )
    before_upgrade = dict(current.files)
    current = refresh()
    assert current.check_modified() == []
    assert current.files[".codex/config.toml"] != before_upgrade[".codex/config.toml"]
    assert current.files[".specify/config.json"] != before_upgrade[".specify/config.json"]
    expected_manifest = dict(current.files)
    upgraded = config.read_bytes()
    assert b"specify-next" in upgraded

    # A real edit is not the known blank-line drift and must stay untouched.
    edited = b'# local model settings\n' + upgraded
    config.write_bytes(edited)
    assert not is_managed_team_config(tmp_path, current, ".codex/config.toml")
    current = refresh()
    assert config.read_bytes() == edited
    assert current.files == expected_manifest
    assert current.check_modified() == [".codex/config.toml"]

def test_repeat_preserves_preexisting_user_config_edits_and_original_backup(monkeypatch, tmp_path: Path):
    monkeypatch.setattr(
        "specify_cli.codex_team.installer.can_configure_specify_teams_mcp",
        lambda: True,
    )
    codex = tmp_path / ".codex/config.toml"
    runtime = tmp_path / ".specify/config.json"
    codex.parent.mkdir()
    runtime.parent.mkdir()
    codex.write_bytes(b'model = "custom"\r\nnotify = ["old-hook"]\r\n')
    runtime.write_bytes(b'{"notify":"old-hook","user_setting":true}\r\n')
    manifest = IntegrationManifest("codex", tmp_path)
    install_codex_team_assets(tmp_path, manifest, integration_key="codex")
    manifest.save()
    state = tmp_path / ".specify/teams/install-state.json"
    first_backup = state.read_bytes()
    edited_codex = b'model = "new-custom"\nnotify = ["new-hook"]\n'
    edited_runtime = b'{"notify":"new-hook","user_setting":false}\n'
    codex.write_bytes(edited_codex)
    runtime.write_bytes(edited_runtime)
    manifest = IntegrationManifest.load("codex", tmp_path)
    install_codex_team_assets(tmp_path, manifest, integration_key="codex")
    manifest.save()
    assert codex.read_bytes() == edited_codex
    assert runtime.read_bytes() == edited_runtime
    assert state.read_bytes() == first_backup
    assert ".codex/config.toml" not in manifest.files
    assert ".specify/config.json" not in manifest.files
