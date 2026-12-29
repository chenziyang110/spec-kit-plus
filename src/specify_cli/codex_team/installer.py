"""Install helpers for Codex-only team/runtime assets."""

from __future__ import annotations

import hashlib
import json
import logging
from pathlib import Path
import re
import shutil
from typing import Any

from specify_cli.atomic_io import atomic_write_text, read_local_state_text, safe_local_state_path
from specify_cli.launcher import (
    SpecifyLauncherSpec,
    resolve_specify_launcher_spec,
)

from .state_paths import codex_team_state_root

CODEX_TEAM_HELPER_FILES = (
    ".specify/teams/runtime.json",
    ".specify/teams/README.md",
    ".specify/config.json",
)
CODEx_TEAM_HELPER_FILES = CODEX_TEAM_HELPER_FILES

CODEX_TEAM_INSTALL_STATE_FILE = ".specify/teams/install-state.json"
_TEAM_CONFIG_PATHS = (".specify/config.json", ".codex/config.toml")
logger = logging.getLogger(__name__)
TEAM_NOTIFY_TOML_TOKENS = ("sp-teams", "notify-hook")
SPECIFY_TEAMS_MCP_SERVER_NAME = "specify_teams"
SPECIFY_TEAMS_MCP_COMMAND = "specify-teams-mcp"

__all__ = [
    "CODEX_TEAM_HELPER_FILES",
    "CODEx_TEAM_HELPER_FILES",
    "CODEX_TEAM_INSTALL_STATE_FILE",
    "can_configure_specify_teams_mcp",
    "codex_team_assets_for_project",
    "install_codex_team_assets",
    "integration_supports_codex_team",
    "missing_codex_team_assets",
    "restore_codex_team_project_configs",
    "resolve_specify_launcher_spec",
    "upgrade_existing_codex_project",
]


def integration_supports_codex_team(integration_key: str | None) -> bool:
    """Return whether the integration should receive Codex team assets."""
    return integration_key == "codex"


def can_configure_specify_teams_mcp() -> bool:
    """Return whether the optional teams MCP facade can be configured."""
    try:
        # Prefer v1 FastMCP; fall back to v2 MCPServer.
        from mcp.server.fastmcp import FastMCP  # noqa: F401
    except ImportError:
        try:
            from mcp.server import MCPServer  # noqa: F401
        except ImportError:
            return False
    return shutil.which(SPECIFY_TEAMS_MCP_COMMAND) is not None


def codex_team_assets_for_project(project_root: Path) -> list[Path]:
    """Return the helper files that define the installed Codex team surface."""
    return [project_root / rel for rel in CODEX_TEAM_HELPER_FILES]


def is_managed_team_config(project_root: Path, manifest, relative: str) -> bool:
    """Recognize exact owned config bytes, including the old notify blank drift."""
    from specify_cli.integrations.manifest import _matches_recorded_hash

    expected = manifest.files.get(relative) if manifest is not None else None
    if expected is None:
        return False
    try:
        path = safe_local_state_path(project_root / relative, root=project_root)
        if _matches_recorded_hash(path, expected):
            return True
        if relative == ".codex/config.toml":
            old = read_local_state_text(path, root=project_root).replace("\r\n", "\n")
            recovered = old.lstrip("\n")
            # Prior refreshes only accumulated blank lines before notify. Do
            # not adopt changes to any substantive user config or launcher.
            if old != recovered and recovered.startswith("notify = ["):
                return expected in {
                    hashlib.sha256(recovered.encode("utf-8")).hexdigest(),
                    hashlib.sha256(recovered.replace("\n", "\r\n").encode("utf-8")).hexdigest(),
                }
    except (OSError, ValueError):
        pass
    return False


def _record_tracked_file(
    manifest,
    created: list[Path],
    project_root: Path,
    rel_path: str,
    content: str,
) -> None:
    path = manifest.record_file(rel_path, content)
    created.append(path)


def _load_json_object(path: Path) -> dict[str, Any]:
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        raise ValueError(f"{path} contains invalid JSON: {exc}") from exc
    if not isinstance(payload, dict):
        raise ValueError(f"{path} must contain a JSON object.")
    return payload


def _json_text(payload: dict[str, Any]) -> str:
    return json.dumps(payload, ensure_ascii=False, indent=2) + "\n"


def _escape_toml_string(value: str) -> str:
    return value.replace("\\", "\\\\").replace('"', '\\"')


def _notify_json_command(launcher: SpecifyLauncherSpec) -> str:
    return f"{launcher.command} sp-teams notify-hook"


def _notify_line(launcher: SpecifyLauncherSpec) -> str:
    values = ", ".join(
        f'"{_escape_toml_string(token)}"' for token in launcher.argv + TEAM_NOTIFY_TOML_TOKENS
    )
    return f"notify = [{values}]"


def _split_root_and_tables(content: str) -> tuple[list[str], list[str]]:
    root_lines: list[str] = []
    table_lines: list[str] = []
    in_root = True
    for line in content.splitlines():
        if in_root and re.match(r"^\s*\[[^\]]+\]\s*$", line):
            in_root = False
        if in_root:
            root_lines.append(line)
        else:
            table_lines.append(line)
    return root_lines, table_lines


def _strip_root_notify(root_lines: list[str]) -> list[str]:
    stripped: list[str] = []
    index = 0
    while index < len(root_lines):
        line = root_lines[index]
        if re.match(r"^\s*notify\s*=", line):
            bracket_depth = line.count("[") - line.count("]")
            index += 1
            while bracket_depth > 0 and index < len(root_lines):
                bracket_depth += root_lines[index].count("[") - root_lines[index].count("]")
                index += 1
            # The separator belongs to the replaced notify line. Otherwise
            # each reinstall turns it into another leading empty line.
            while index < len(root_lines) and not root_lines[index].strip():
                index += 1
            continue
        stripped.append(line)
        index += 1
    return stripped


def _merge_notify_root_lines(
    root_lines: list[str],
    launcher: SpecifyLauncherSpec,
) -> list[str]:
    desired_notify = _notify_line(launcher)
    sanitized_root = _strip_root_notify(root_lines)
    prefix: list[str] = []
    index = 0
    while index < len(sanitized_root):
        candidate = sanitized_root[index]
        if candidate.strip() == "" or candidate.lstrip().startswith("#"):
            prefix.append(candidate)
            index += 1
            continue
        break
    body = sanitized_root[index:]

    merged: list[str] = list(prefix)
    if merged and merged[-1].strip():
        merged.append("")
    merged.append(desired_notify)
    if body and body[0].strip():
        merged.append("")
    merged.extend(body)
    return merged


def _strip_managed_teams_mcp_table(table_lines: list[str]) -> list[str]:
    stripped: list[str] = []
    index = 0
    header = f"[mcp_servers.{SPECIFY_TEAMS_MCP_SERVER_NAME}]"
    while index < len(table_lines):
        line = table_lines[index]
        if line.strip() != header:
            stripped.append(line)
            index += 1
            continue

        index += 1
        while index < len(table_lines) and not re.match(r"^\s*\[[^\]]+\]\s*$", table_lines[index]):
            index += 1
        while stripped and stripped[-1].strip() == "":
            stripped.pop()
        while index < len(table_lines) and table_lines[index].strip() == "":
            index += 1
    return stripped


def _managed_teams_mcp_block() -> list[str]:
    return [
        f"[mcp_servers.{SPECIFY_TEAMS_MCP_SERVER_NAME}]",
        f'command = "{SPECIFY_TEAMS_MCP_COMMAND}"',
        "enabled = true",
        "startup_timeout_sec = 5",
    ]


def _merge_codex_config_toml(
    existing: str,
    *,
    launcher: SpecifyLauncherSpec,
    include_teams_mcp: bool,
) -> str:
    root_lines, table_lines = _split_root_and_tables(existing)
    merged_root = _merge_notify_root_lines(root_lines, launcher)
    merged_tables = _strip_managed_teams_mcp_table(table_lines)

    if include_teams_mcp:
        if merged_tables and merged_tables[-1].strip():
            merged_tables.append("")
        merged_tables.extend(_managed_teams_mcp_block())

    result_lines = list(merged_root)
    if merged_tables:
        if result_lines and result_lines[-1].strip():
            result_lines.append("")
        result_lines.extend(merged_tables)
    return "\n".join(result_lines).rstrip() + "\n"


def _restore_entry(project_root: Path, rel_path: str, content: str) -> Path:
    path = safe_local_state_path(project_root / rel_path, root=project_root)
    atomic_write_text(path, content)
    return path


def restore_codex_team_project_configs(project_root: Path) -> list[Path]:
    """Restore pre-install project config files when backup metadata exists."""
    install_state_path = project_root / CODEX_TEAM_INSTALL_STATE_FILE
    if not install_state_path.exists():
        return []

    payload = _load_json_object(install_state_path)
    restored: list[Path] = []
    for rel_path, content in payload.get("restore_files", {}).items():
        if rel_path not in _TEAM_CONFIG_PATHS or not isinstance(content, str):
            continue
        restored.append(_restore_entry(project_root, rel_path, content))
    return restored


def install_codex_team_assets(
    project_root: Path,
    manifest,
    *,
    integration_key: str,
) -> list[Path]:
    """Install helper/config assets for Codex projects."""
    if not integration_supports_codex_team(integration_key):
        return []

    from specify_cli.integrations.manifest import _matches_recorded_hash

    created: list[Path] = []
    owned = dict(manifest.files)
    restore_files: dict[str, str] = {}
    state_path = project_root / CODEX_TEAM_INSTALL_STATE_FILE
    # Preserve the first pre-install backup. A missing, edited or unowned
    # backup must never be reconstructed from the already-merged config.
    backup_writable = False
    state_text: str | None = None
    try:
        state_text = read_local_state_text(state_path, root=project_root)
    except FileNotFoundError:
        backup_writable = CODEX_TEAM_INSTALL_STATE_FILE not in owned
    except (OSError, ValueError):
        pass
    else:
        try:
            if CODEX_TEAM_INSTALL_STATE_FILE in owned and _matches_recorded_hash(
                state_path, owned[CODEX_TEAM_INSTALL_STATE_FILE]
            ):
                stored = json.loads(state_text).get("restore_files", {})
                if isinstance(stored, dict) and all(
                    key in _TEAM_CONFIG_PATHS and isinstance(value, str)
                    for key, value in stored.items()
                ):
                    restore_files = stored
                    backup_writable = True
        except (OSError, ValueError, AttributeError):
            pass

    teams_mcp_supported = can_configure_specify_teams_mcp()
    launcher = resolve_specify_launcher_spec()

    runtime_payload = {
        "surface": "sp-teams",
        "integration": "codex",
        "tmux_required": True,
        "state_root": codex_team_state_root(project_root).as_posix(),
        "teams_mcp_supported": teams_mcp_supported,
    }
    _record_tracked_file(
        manifest,
        created,
        project_root,
        ".specify/teams/runtime.json",
        _json_text(runtime_payload),
    )
    _record_tracked_file(
        manifest,
        created,
        project_root,
        ".specify/teams/README.md",
        (
            "# Codex Team Runtime\n\n"
            "This project exposes the Codex-only team/runtime surface through `sp-teams`.\n\n"
            "Optional agent-facing MCP facade: install `specify-cli[mcp]` so "
            f"`{SPECIFY_TEAMS_MCP_COMMAND}` can be registered in `.codex/config.toml`.\n"
        ),
    )

    # Merge only unmodified managed configs, keeping their manifest digest
    # synchronized. For existing user-owned files retain the original backup
    # without claiming the entire file as a generated asset.
    pending_user_config_writes: list[tuple[Path, str]] = []
    for relative in _TEAM_CONFIG_PATHS:
        path = project_root / relative
        try:
            existing = read_local_state_text(path, root=project_root)
        except FileNotFoundError:
            existing = None
        except (OSError, ValueError):
            logger.warning("Preserved unreadable team configuration: %s", relative)
            continue
        if relative in owned and existing is not None:
            if not is_managed_team_config(project_root, manifest, relative):
                logger.warning("Preserved modified team configuration: %s", relative)
                continue
        if relative == ".specify/config.json":
            try:
                payload = json.loads(existing) if existing is not None else {}
                if not isinstance(payload, dict):
                    raise ValueError("configuration must be a JSON object")
            except ValueError:
                logger.warning("Preserved invalid team configuration: %s", relative)
                continue
            payload["notify"] = _notify_json_command(launcher)
            rendered = _json_text(payload)
        else:
            codex_text = existing or ""
            if relative in owned:
                # Newly generated managed config has no leading blank lines;
                # exact known legacy drift was checked against its digest above.
                codex_text = codex_text.lstrip("\r\n")
            rendered = _merge_codex_config_toml(
                codex_text,
                launcher=launcher,
                include_teams_mcp=teams_mcp_supported,
            )
        if relative in owned or existing is None:
            if existing != rendered:
                _record_tracked_file(manifest, created, project_root, relative, rendered)
        elif existing != rendered:
            if not backup_writable:
                logger.warning("Preserved team configuration without a trusted backup: %s", relative)
                continue
            # Once merged, an untracked config still belongs to the user.
            # Only retry an interrupted initial merge when its original bytes
            # are unchanged; never treat a previous backup as write ownership.
            if relative in restore_files and existing != restore_files[relative]:
                logger.warning("Preserved user-owned team configuration: %s", relative)
                continue
            restore_files.setdefault(relative, existing)
            pending_user_config_writes.append((path, rendered))

    if restore_files and backup_writable:
        rendered_state = _json_text({"restore_files": restore_files})
        if state_text != rendered_state:
            _record_tracked_file(
                manifest,
                created,
                project_root,
                CODEX_TEAM_INSTALL_STATE_FILE,
                rendered_state,
            )
    for path, rendered in pending_user_config_writes:
        atomic_write_text(path, rendered)

    return created


def upgrade_existing_codex_project(
    project_root: Path,
    manifest,
    *,
    integration_key: str,
) -> list[Path]:
    """Optional upgrade path for existing Codex projects."""
    return install_codex_team_assets(
        project_root,
        manifest,
        integration_key=integration_key,
    )


def missing_codex_team_assets(project_root: Path) -> list[Path]:
    """Return helper files that have not yet been installed."""
    return [
        path for path in codex_team_assets_for_project(project_root) if not path.exists()
    ]
