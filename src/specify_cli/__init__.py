#!/usr/bin/env python3
# /// script
# requires-python = ">=3.11"
# dependencies = [
#     "typer",
#     "rich",
#     "platformdirs",
#     "readchar",
#     "json5",
# ]
# ///
"""
Specify CLI - Setup tool for Specify projects

Usage:
    uvx specify-cli.py init <project-name>
    uvx specify-cli.py init .
    uvx specify-cli.py init --here

Or install globally:
    uv tool install --from specify-cli.py specify-cli
    specify init <project-name>
    specify init .
    specify init --here
"""

import os
import re
import hashlib
import subprocess
import sys
import zipfile
import tempfile
import shutil
import json
import json5
import stat
import yaml
from dataclasses import dataclass
from datetime import date
from enum import Enum

from pathlib import Path
from typing import Any, Callable, Optional, Tuple

import typer
from rich.console import Console, Group
from rich.panel import Panel
from rich.text import Text
from rich.live import Live
from rich.align import Align
from rich.table import Table
from rich.tree import Tree
from typer.core import TyperGroup

# For cross-platform keyboard input
import readchar

from specify_cli.codex_team import (
    codex_team_doctor,
    codex_team_live_probe,
    codex_team_runtime_status,
    runtime_state_summary,
    session_ops,
    team_availability_message,
    team_help_text,
)
from specify_cli.codex_team.watch_tui import run_team_watch
from specify_cli.codex_team.auto_dispatch import (
    AutoDispatchError,
    AutoDispatchUnavailableError,
    complete_dispatched_batch,
    route_ready_parallel_batch,
)
from specify_cli.codex_team.result_template import (
    build_request_result_template,
    normalize_result_submission,
    render_schema_help,
)
from specify_cli.codex_team.sync_back import apply_sync_back, plan_sync_back
from specify_cli.codex_team.runtime_bridge import (
    RuntimeEnvironmentError,
    detect_team_runtime_backend,
    dispatch_runtime_task,
    ensure_tmux_available,
    mark_runtime_failure,
    submit_runtime_result,
)
from specify_cli.cli_output import print_json
from specify_cli.input_transport import (
    MAX_AGENT_INPUT_BYTES,
    resolve_agent_json_object,
    resolve_agent_text_input,
)
from specify_cli.agent_api import (
    AgentApiError,
    capability_schema,
    classify_exit,
    envelope as agent_envelope,
    show_capability,
)
from specify_cli.command_catalog import list_command_catalog, show_catalog_command
from specify_cli.design import (
    DESIGN_DIRECTION_CHECKPOINT_SCHEMA,
    MAX_DESIGN_IMAGE_PROMPT_BYTES,
    DesignDiagnostic,
    DesignLintError,
    adopt_design_change,
    approve_design_image,
    approve_design_preview,
    confirm_design_image_direction,
    confirm_design_preview_direction,
    design_capability_profiles,
    diff_design_changes,
    export_design_system,
    impact_design_adoption,
    import_design_reference,
    lint_design_image_bundle,
    lint_design_preview_file,
    lint_design_file,
    lint_ui_target_file,
    parse_design_capability_profile_ids,
    register_design_change,
    record_design_concept_receipt,
    render_design_image_prompt,
    render_design_preview,
    scaffold_design_change,
    scaffold_design_iteration,
    scaffold_design_preview,
    scaffold_design_preview_manifest,
    scaffold_ui_target,
    resolve_design_adoption,
    resolve_design_changes,
)
from specify_cli.specify_runtime import (
    SpecifyRuntimeError,
    SpecifyRuntimeUnboundError,
    project_runtime_launcher_arg,
    run_specify_runtime,
)
from specify_cli.execution import (
    FEATURE_LANE_RESULT_DIRECTORIES,
    WORKSPACE_LANE_RESULT_COMMANDS,
    build_result_handoff_path,
    uses_stage_owned_result_channel,
    write_normalized_result_handoff,
)
from specify_cli.eval_runner import run_eval_suite
from specify_cli.evals import create_eval_case, eval_status_payload
from specify_cli.learning_aggregate import (
    aggregate_learning_state,
    write_learning_aggregate_report,
)
from specify_cli.learnings import (
    capture_auto_learning,
    capture_learning,
    ensure_learning_files,
    ensure_learning_memory_from_templates,
    learning_status_payload,
    list_learning_summaries,
    parse_learning_task_context,
    promote_learning,
    show_learning_detail,
    start_learning_session,
)
from specify_cli.workflow_runtime import (
    WorkflowRuntimeError,
    show_workflow,
)


def _build_agent_config() -> dict[str, dict[str, Any]]:
    """Derive AGENT_CONFIG from INTEGRATION_REGISTRY."""
    from .integrations import INTEGRATION_REGISTRY

    config: dict[str, dict[str, Any]] = {}
    for key, integration in INTEGRATION_REGISTRY.items():
        if integration.config:
            config[key] = dict(integration.config)
    return config


AGENT_CONFIG = _build_agent_config()

AI_ASSISTANT_ALIASES = {
    "kiro": "kiro-cli",
}

# Agents that use TOML command format (others use Markdown)
_TOML_AGENTS = frozenset({"gemini", "tabnine"})


def _build_ai_assistant_help() -> str:
    """Build the --ai help text from AGENT_CONFIG so it stays in sync with runtime config."""

    non_generic_agents = sorted(agent for agent in AGENT_CONFIG if agent != "generic")
    base_help = (
        f"AI assistant to use: {', '.join(non_generic_agents)}, "
        "or generic (requires --ai-commands-dir)."
    )

    if not AI_ASSISTANT_ALIASES:
        return base_help

    alias_phrases = []
    for alias, target in sorted(AI_ASSISTANT_ALIASES.items()):
        alias_phrases.append(f"'{alias}' as an alias for '{target}'")

    if len(alias_phrases) == 1:
        aliases_text = alias_phrases[0]
    else:
        aliases_text = ", ".join(alias_phrases[:-1]) + " and " + alias_phrases[-1]

    return base_help + " Use " + aliases_text + "."


AI_ASSISTANT_HELP = _build_ai_assistant_help()

SCRIPT_TYPE_CHOICES = {"sh": "POSIX Shell (bash/zsh)", "ps": "PowerShell"}
CONSTITUTION_PROFILE_CHOICES = {
    "product": "Balanced default for application and product repositories",
    "minimal": "Lean default for small repositories and low-ceremony teams",
    "library": "Compatibility-focused default for reusable packages and CLIs",
    "regulated": "Higher-control default for security, compliance, and auditability",
}
CONSTITUTION_PROFILE_ALIASES = {
    "default": "product",
}

CLAUDE_LOCAL_PATH = Path.home() / ".claude" / "local" / "claude"
CLAUDE_NPM_LOCAL_PATH = (
    Path.home() / ".claude" / "local" / "node_modules" / ".bin" / "claude"
)
# Grok Build default installer puts the CLI under ~/.grok/bin without always
# updating every shell profile (especially Conda/miniconda PowerShell sessions).
GROK_LOCAL_PATH = Path.home() / ".grok" / "bin" / "grok"
GROK_LOCAL_PATH_WINDOWS = Path.home() / ".grok" / "bin" / "grok.exe"

BANNER = """
███████╗██████╗ ███████╗ ██████╗██╗███████╗██╗   ██╗
██╔════╝██╔══██╗██╔════╝██╔════╝██║██╔════╝╚██╗ ██╔╝
███████╗██████╔╝█████╗  ██║     ██║█████╗   ╚████╔╝
╚════██║██╔═══╝ ██╔══╝  ██║     ██║██╔══╝    ╚██╔╝
███████║██║     ███████╗╚██████╗██║██║        ██║
╚══════╝╚═╝     ╚══════╝ ╚═════╝╚═╝╚═╝        ╚═╝
"""

APP_NAME = "Spec Kit Plus"
TAGLINE = "Spec Kit Plus - Spec-Driven Development Toolkit"


def _require_spec_kit_plus_project(project_root: Path) -> Path:
    specify_dir = project_root / ".specify"
    if not specify_dir.is_dir():
        console.print(
            "[red]Error:[/red] Not a Spec Kit Plus project (no .specify/ directory)"
        )
        console.print("Run this command from a Spec Kit Plus project root")
        raise typer.Exit(1)
    return specify_dir


class StepTracker:
    """Track and render hierarchical steps without emojis, similar to Claude Code tree output.
    Supports live auto-refresh via an attached refresh callback.
    """

    def __init__(self, title: str):
        self.title = title
        self.steps = []  # list of dicts: {key, label, status, detail}
        self.status_order = {
            "pending": 0,
            "running": 1,
            "done": 2,
            "error": 3,
            "skipped": 4,
        }
        self._refresh_cb = None  # callable to trigger UI refresh

    def attach_refresh(self, cb):
        self._refresh_cb = cb

    def add(self, key: str, label: str):
        if key not in [s["key"] for s in self.steps]:
            self.steps.append(
                {"key": key, "label": label, "status": "pending", "detail": ""}
            )
            self._maybe_refresh()

    def start(self, key: str, detail: str = ""):
        self._update(key, status="running", detail=detail)

    def complete(self, key: str, detail: str = ""):
        self._update(key, status="done", detail=detail)

    def error(self, key: str, detail: str = ""):
        self._update(key, status="error", detail=detail)

    def skip(self, key: str, detail: str = ""):
        self._update(key, status="skipped", detail=detail)

    def _update(self, key: str, status: str, detail: str):
        for s in self.steps:
            if s["key"] == key:
                s["status"] = status
                if detail:
                    s["detail"] = detail
                self._maybe_refresh()
                return

        self.steps.append(
            {"key": key, "label": key, "status": status, "detail": detail}
        )
        self._maybe_refresh()

    def _maybe_refresh(self):
        if self._refresh_cb:
            try:
                self._refresh_cb()
            except Exception:
                pass

    def render(self):
        tree = Tree(f"[cyan]{self.title}[/cyan]", guide_style="grey50")
        for step in self.steps:
            label = step["label"]
            detail_text = step["detail"].strip() if step["detail"] else ""

            status = step["status"]
            if status == "done":
                symbol = "[green]●[/green]"
            elif status == "pending":
                symbol = "[green dim]○[/green dim]"
            elif status == "running":
                symbol = "[cyan]○[/cyan]"
            elif status == "error":
                symbol = "[red]●[/red]"
            elif status == "skipped":
                symbol = "[yellow]○[/yellow]"
            else:
                symbol = " "

            if status == "pending":
                # Entire line light gray (pending)
                if detail_text:
                    line = (
                        f"{symbol} [bright_black]{label} ({detail_text})[/bright_black]"
                    )
                else:
                    line = f"{symbol} [bright_black]{label}[/bright_black]"
            else:
                # Label white, detail (if any) light gray in parentheses
                if detail_text:
                    line = f"{symbol} [white]{label}[/white] [bright_black]({detail_text})[/bright_black]"
                else:
                    line = f"{symbol} [white]{label}[/white]"

            tree.add(line)
        return tree


def get_key():
    """Get a single keypress in a cross-platform way using readchar."""
    key = readchar.readkey()

    if key == readchar.key.UP or key == readchar.key.CTRL_P:
        return "up"
    if key == readchar.key.DOWN or key == readchar.key.CTRL_N:
        return "down"

    if key == readchar.key.ENTER:
        return "enter"

    if key == readchar.key.ESC:
        return "escape"

    if key == readchar.key.CTRL_C:
        raise KeyboardInterrupt

    return key


def select_with_arrows(
    options: dict, prompt_text: str = "Select an option", default_key: str = None
) -> str:
    """
    Interactive selection using arrow keys with Rich Live display.

    Args:
        options: Dict with keys as option keys and values as descriptions
        prompt_text: Text to show above the options
        default_key: Default option key to start with

    Returns:
        Selected option key
    """
    option_keys = list(options.keys())
    if default_key and default_key in option_keys:
        selected_index = option_keys.index(default_key)
    else:
        selected_index = 0

    selected_key = None

    def create_selection_panel():
        """Create the selection panel with current selection highlighted."""
        table = Table.grid(padding=(0, 2))
        table.add_column(style="cyan", justify="left", width=3)
        table.add_column(style="white", justify="left")

        for i, key in enumerate(option_keys):
            if i == selected_index:
                table.add_row("▶", f"[cyan]{key}[/cyan] [dim]({options[key]})[/dim]")
            else:
                table.add_row(" ", f"[cyan]{key}[/cyan] [dim]({options[key]})[/dim]")

        table.add_row("", "")
        table.add_row(
            "", "[dim]Use ↑/↓ to navigate, Enter to select, Esc to cancel[/dim]"
        )

        return Panel(
            table,
            title=f"[bold]{prompt_text}[/bold]",
            border_style="cyan",
            padding=(1, 2),
        )

    console.print()

    def run_selection_loop():
        nonlocal selected_key, selected_index
        with Live(
            create_selection_panel(),
            console=console,
            transient=True,
            auto_refresh=False,
        ) as live:
            while True:
                try:
                    key = get_key()
                    if key == "up":
                        selected_index = (selected_index - 1) % len(option_keys)
                    elif key == "down":
                        selected_index = (selected_index + 1) % len(option_keys)
                    elif key == "enter":
                        selected_key = option_keys[selected_index]
                        break
                    elif key == "escape":
                        console.print("\n[yellow]Selection cancelled[/yellow]")
                        raise typer.Exit(1)

                    live.update(create_selection_panel(), refresh=True)

                except KeyboardInterrupt:
                    console.print("\n[yellow]Selection cancelled[/yellow]")
                    raise typer.Exit(1)

    run_selection_loop()

    if selected_key is None:
        console.print("\n[red]Selection failed.[/red]")
        raise typer.Exit(1)

    return selected_key


console = Console()


def _cli_panel(
    renderable,
    *,
    title: str,
    border_style: str,
    padding: tuple[int, int] = (0, 1),
    expand: bool = False,
) -> Panel:
    """Standardize panel hierarchy with short titles and tighter framing."""
    return Panel(
        renderable,
        title=f"[bold]{title}[/bold]",
        title_align="left",
        border_style=border_style,
        padding=padding,
        expand=expand,
    )


def _labeled_grid(rows: list[tuple[str, str]]) -> Table:
    """Render short status/detail rows with consistent label emphasis."""
    table = Table.grid(expand=False, padding=(0, 2))
    table.add_column(style="bold bright_black", justify="right", no_wrap=True)
    table.add_column(style="white")
    for label, value in rows:
        table.add_row(label, value)
    return table


def _command_grid(rows: list[tuple[str, str]]) -> Table:
    """Render command-oriented rows for next steps and enhancement surfaces."""
    table = Table.grid(expand=False, padding=(0, 2))
    table.add_column(style="bold cyan", no_wrap=True)
    table.add_column(style="white")
    for label, value in rows:
        table.add_row(label, value)
    return table


class BannerGroup(TyperGroup):
    """Custom group that shows banner before help."""

    def format_help(self, ctx, formatter):
        # Show banner before help
        show_banner()
        super().format_help(ctx, formatter)


app = typer.Typer(
    name="specify",
    help="Setup tool for Specify spec-driven development projects",
    add_completion=False,
    invoke_without_command=True,
    cls=BannerGroup,
)

api_app = typer.Typer(
    name="api",
    help="Discover compact, versioned Agent API capabilities and schemas",
    add_completion=False,
)
app.add_typer(api_app, name="api")

teams_app = typer.Typer(
    name="sp-teams",
    help="Codex-only team/runtime surface",
    invoke_without_command=True,
    no_args_is_help=False,
)
app.add_typer(teams_app, name="sp-teams")

discussion_app = typer.Typer(
    name="discussion",
    help="Use when a rough idea or requirement needs a resumable senior product-engineering discussion before direct Quick delivery or formal specification.",
    add_completion=False,
    invoke_without_command=True,
    no_args_is_help=False,
)
app.add_typer(discussion_app, name="discussion")

quick_app = typer.Typer(
    name="quick",
    help="Inspect and manage tracked quick tasks",
    add_completion=False,
)
app.add_typer(quick_app, name="quick")

tasks_app = typer.Typer(
    name="tasks",
    help="Build and mutate canonical task packages without direct file writes",
    add_completion=False,
)
app.add_typer(tasks_app, name="tasks")

implement_app = typer.Typer(
    name="implement",
    help="Inspect and finalize tracked implementation execution state",
    add_completion=False,
)
app.add_typer(implement_app, name="implement")

review_app = typer.Typer(
    help="Prepare, validate, and close the mandatory post-implementation system review."
)
app.add_typer(review_app, name="review")

accept_app = typer.Typer(
    name="accept",
    help="Prepare, validate, and close resumable human product acceptance",
    add_completion=False,
)
app.add_typer(accept_app, name="accept")

result_app = typer.Typer(
    name="result",
    help="Inspect and submit subagent result handoffs",
    add_completion=False,
)
app.add_typer(result_app, name="result")

hook_app = typer.Typer(
    name="hook",
    help="Run first-party workflow quality hooks, including cognition baseline refresh finalizers",
    add_completion=False,
)
app.add_typer(hook_app, name="hook")

learning_app = typer.Typer(
    name="learning",
    help="Low-level helper surface for passive project learning files",
    add_completion=False,
)
app.add_typer(learning_app, name="learning")
eval_app = typer.Typer(
    name="eval",
    help="Durable eval case helper commands",
    add_completion=False,
)
app.add_typer(eval_app, name="eval")
design_app = typer.Typer(
    name="design",
    help="Create previews and lint, export, or import Spec Kit Plus design assets",
    add_completion=False,
)
app.add_typer(design_app, name="design")

workflow_artifacts_app = typer.Typer(
    name="workflow-artifacts",
    help="Audit CLI ownership of generated workflow artifacts.",
    no_args_is_help=True,
)
app.add_typer(workflow_artifacts_app, name="workflow-artifacts")


def _diagnostics_payload(diagnostics: list[DesignDiagnostic]) -> dict[str, Any]:
    return {
        "ok": not diagnostics,
        "diagnostics": [
            {
                "level": d.level,
                "code": d.code,
                "message": d.message,
                "path": d.path,
                **(
                    {"layer": d.layer}
                    if getattr(d, "layer", None)
                    else {}
                ),
                **(
                    {"why": d.why}
                    if getattr(d, "why", None)
                    else {}
                ),
                **(
                    {"recovery": list(d.recovery)}
                    if getattr(d, "recovery", ())
                    else {}
                ),
                **(
                    {"agent_action": list(d.agent_action)}
                    if getattr(d, "agent_action", ())
                    else {}
                ),
            }
            for d in diagnostics
        ],
    }


def _print_design_diagnostics(diagnostics: list[DesignDiagnostic]) -> None:
    """Human/agent-readable lint failure output with recovery layers."""

    for diagnostic in diagnostics:
        layer = getattr(diagnostic, "layer", None) or "unknown"
        console.print(
            f"[bold]{diagnostic.code}[/bold] "
            f"(layer={layer}, severity={diagnostic.level})"
        )
        console.print(f"  path: {diagnostic.path}")
        console.print(f"  message: {diagnostic.message}")
        why = getattr(diagnostic, "why", None)
        if why:
            console.print(f"  why: {why}")
        recovery = getattr(diagnostic, "recovery", ()) or ()
        if recovery:
            console.print("  recovery:")
            for item in recovery:
                console.print(f"    - {item}")
        actions = getattr(diagnostic, "agent_action", ()) or ()
        if actions:
            console.print("  agent_action:")
            for item in actions:
                console.print(f"    - {item}")


def _display_path(path: Path) -> str:
    return path.as_posix()


AGENT_JSON_FORMAT_OPTION = typer.Option(
    "json", "--format", help="Machine output format; only json is supported"
)


class TextJsonFormat(str, Enum):
    text = "text"
    json = "json"


def _emit_agent_payload(payload: dict[str, Any]) -> None:
    """Emit one compact envelope and preserve stable Agent API exit semantics."""

    print_json(payload)
    exit_code = classify_exit(payload)
    if exit_code:
        raise typer.Exit(exit_code)


def _require_agent_json_format(output_format: str) -> None:
    if str(output_format or "").strip().lower() != "json":
        _emit_agent_payload(
            agent_envelope(
                "invalid",
                "Agent-facing commands only support --format json.",
                data={"error_code": "unsupported-output-format"},
            )
        )


def _run_agent_operation(operation: Any) -> None:
    try:
        payload = operation()
    except WorkflowRuntimeError as exc:
        payload = exc.to_envelope()
    except (AgentApiError, ValueError, json.JSONDecodeError) as exc:
        payload = agent_envelope(
            "invalid",
            str(exc),
            data={"error_code": "invalid-agent-request"},
        )
    except OSError as exc:
        payload = agent_envelope(
            "error",
            f"Agent operation failed: {exc}",
            data={"error_code": "agent-operation-failed"},
        )
    _emit_agent_payload(payload)


def _resolve_workflow_feature_dir(raw_value: str) -> Path:
    project_root = Path.cwd().resolve()
    if not (project_root / ".specify").is_dir():
        raise AgentApiError(
            "run workflow commands from a Spec Kit Plus project root containing .specify"
        )
    raw_path = Path(str(raw_value or "").strip())
    if not str(raw_path):
        raise AgentApiError("feature_dir is required")
    feature_dir = (
        raw_path.resolve()
        if raw_path.is_absolute()
        else (project_root / raw_path).resolve()
    )
    features_root = (project_root / ".specify" / "features").resolve()
    try:
        relative = feature_dir.relative_to(features_root)
    except ValueError as exc:
        raise AgentApiError(
            "feature_dir must be inside the current project's .specify/features directory"
        ) from exc
    if not relative.parts:
        raise AgentApiError(
            "feature_dir must identify one feature below .specify/features"
        )
    return feature_dir


@api_app.command("show")
def api_show_command(
    capability_id: str = typer.Argument(..., help="Stable capability ID"),
    output_format: str = AGENT_JSON_FORMAT_OPTION,
) -> None:
    """Expand one capability record."""

    _require_agent_json_format(output_format)
    _run_agent_operation(lambda: show_capability(capability_id))


@api_app.command("schema")
def api_schema_command(
    schema_id: str = typer.Argument(..., help="Schema ID returned by api show"),
    output_format: str = AGENT_JSON_FORMAT_OPTION,
) -> None:
    """Expand one machine-readable JSON schema."""

    _require_agent_json_format(output_format)
    _run_agent_operation(lambda: capability_schema(schema_id))


@api_app.command("commands")
def api_commands_command(
    cursor: int = typer.Option(0, "--cursor", help="Zero-based result cursor"),
    limit: int = typer.Option(20, "--limit", help="Maximum summary records"),
    query: str = typer.Option("", "--query", help="ID/help substring filter"),
    output_format: str = AGENT_JSON_FORMAT_OPTION,
) -> None:
    """List every installed CLI operation without expanding its parameters."""

    _require_agent_json_format(output_format)
    _run_agent_operation(
        lambda: list_command_catalog(
            app,
            cursor=cursor,
            limit=limit,
            query=query,
        )
    )


@api_app.command("command")
def api_command_command(
    command_id: str = typer.Argument(..., help="Dot-separated CLI operation ID"),
    output_format: str = AGENT_JSON_FORMAT_OPTION,
) -> None:
    """Expand parameters and machine-output metadata for one CLI operation."""

    _require_agent_json_format(output_format)
    _run_agent_operation(lambda: show_catalog_command(app, command_id))


@design_app.command("lint")
def design_lint(
    path: Path = typer.Argument(
        ...,
        help="Path to a change-local design-change.md",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
    level: str = typer.Option(
        "structural",
        "--level",
        help="Validation level: structural or ready",
    ),
) -> None:
    """Validate a change-local design contract or approval readiness."""

    output_format = output_format.lower()
    if output_format not in {"text", "json"}:
        console.print(f"[red]Error:[/red] unsupported output format: {output_format}")
        raise typer.Exit(2)

    level = level.lower()
    if level not in {"structural", "ready"}:
        console.print(f"[red]Error:[/red] unsupported design lint level: {level}")
        raise typer.Exit(2)

    diagnostics = lint_design_file(path, level=level)
    if output_format == "json":
        print_json(_diagnostics_payload(diagnostics))
        if diagnostics:
            raise typer.Exit(1)
        return

    if not diagnostics:
        console.print(f"{_display_path(path)} is valid at {level} level")
        return

    for diagnostic in diagnostics:
        console.print(f"{diagnostic.code}: {diagnostic.message}")
    raise typer.Exit(1)


@design_app.command("change")
def design_change(
    change_id: str = typer.Argument(
        ...,
        help="Stable UI design change ID in UD-0001 form",
    ),
    title: str = typer.Option(..., "--title", help="Human-readable change title"),
    change_type: str = typer.Option(
        "extension",
        "--type",
        help="Change type: greenfield, preserve, overhaul, or extension",
    ),
    scope: list[str] = typer.Option(
        ...,
        "--scope",
        help="Repeatable affected surface identifier, for example web:orders/list",
    ),
    profiles: str = typer.Option(
        "web",
        "--profiles",
        help="Comma-separated design capability profiles",
    ),
    baseline_ref: list[str] = typer.Option(
        [],
        "--baseline-ref",
        help="Repeatable live or accepted design baseline reference",
    ),
    supersedes: list[str] = typer.Option(
        [],
        "--supersedes",
        help="Repeatable prior UD-* change replaced by this change",
    ),
) -> None:
    """Create one iteration-scoped UI design workspace."""

    try:
        profile_ids = parse_design_capability_profile_ids(profiles)
        design_path = scaffold_design_change(
            Path.cwd(),
            change_id=change_id,
            title=title,
            change_type=change_type,
            scopes=scope,
            profile_ids=profile_ids,
            baseline_refs=baseline_ref,
            supersedes=supersedes,
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    console.print(f"Wrote {_display_path(design_path)}")


@design_app.command("iterate")
def design_iterate(
    source_id: str = typer.Argument(
        ...,
        help="Registered source UI design change ID",
    ),
    change_id: str = typer.Argument(
        ...,
        help="New successor UI design change ID",
    ),
    title: str = typer.Option(..., "--title", help="Human-readable change title"),
    change_type: str = typer.Option(
        "preserve",
        "--type",
        help="Change type: preserve, overhaul, or extension",
    ),
    scope: list[str] = typer.Option(
        [],
        "--scope",
        help="Repeatable successor scope; omit only for a fully active source",
    ),
    profiles: Optional[str] = typer.Option(
        None,
        "--profiles",
        help="Optional comma-separated profiles; defaults to the source change",
    ),
) -> None:
    """Create a digest-pinned successor without mutating its source contract."""

    try:
        profile_ids = (
            parse_design_capability_profile_ids(profiles)
            if profiles is not None
            else None
        )
        design_path = scaffold_design_iteration(
            Path.cwd(),
            source_id=source_id,
            change_id=change_id,
            title=title,
            change_type=change_type,
            scopes=scope,
            profile_ids=profile_ids,
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    console.print(
        f"Wrote {_display_path(design_path)} as an iteration of "
        f"{source_id.strip().upper()}"
    )


@design_app.command("resolve")
def design_resolve(
    scope: str = typer.Option(
        ...,
        "--scope",
        help="Exact consumer surface to resolve",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Discover active design candidates without changing consumer bindings."""

    try:
        candidates = resolve_design_changes(Path.cwd(), scope)
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    payload = {
        "ok": True,
        "scope": scope,
        "candidate_count": len(candidates),
        "composite": len(candidates) > 1,
        "requires_explicit_adoption": True,
        "candidates": candidates,
    }
    if output_format.lower() == "json":
        print_json(payload)
        return
    if not candidates:
        console.print(f"No active UI design change covers {scope}")
        return
    for candidate in candidates:
        console.print(
            f"{candidate['id']}  {candidate['matched_scope']}  "
            f"{candidate['design_ref']}"
        )
    if len(candidates) > 1:
        console.print("Composite result: split the consumer scope before adoption")


@design_app.command("diff")
def design_diff(
    from_id: str = typer.Argument(..., help="Registered source change ID"),
    to_id: str = typer.Argument(..., help="Registered target change ID"),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Compare two immutable UI design changes semantically."""

    try:
        diff = diff_design_changes(Path.cwd(), from_id, to_id)
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "diff": diff})
        return
    console.print(
        f"Compared {diff['from']['id']} -> {diff['to']['id']}; "
        f"changed sections: {', '.join(diff['changed_sections']) or 'none'}"
    )
    decisions = diff["decisions"]
    console.print(
        "Decisions: "
        f"+{len(decisions['added'])} "
        f"~{len(decisions['changed'])} "
        f"-{len(decisions['removed'])}"
    )


@design_app.command("impact")
def design_impact(
    consumer_ref: str = typer.Argument(
        ...,
        help="Stable feature or checkpoint consumer reference",
    ),
    change_id: str = typer.Option(..., "--change", help="Registered UD-* change"),
    scope: str = typer.Option(..., "--scope", help="Exact consumer surface"),
    mode: str = typer.Option(
        ...,
        "--mode",
        help="Adoption mode: formal, formal-post-specify, or quick",
    ),
    expected_change: str = typer.Option(
        ...,
        "--expected-change",
        help="Current adopted UD-* ID, or none for first adoption",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Preview scope-bounded reconciliation before changing a binding."""

    try:
        impact = impact_design_adoption(
            Path.cwd(),
            consumer_ref=consumer_ref,
            change_id=change_id,
            scope=scope,
            mode=mode,
            expected_change=expected_change,
        )
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "impact": impact})
        return
    console.print(
        f"Impact {impact['current_change_id'] or 'none'} -> "
        f"{impact['candidate_change_id']} for {impact['scope']}; "
        f"reconcile from {impact['reconcile_from']}"
    )
    console.print(
        "Invalidated bindings: "
        + (", ".join(impact["invalidated_bindings"]) or "none")
    )


@design_app.command("adopt")
def design_adopt(
    consumer_ref: str = typer.Argument(
        ...,
        help="Stable feature or checkpoint consumer reference",
    ),
    change_id: str = typer.Option(..., "--change", help="Registered UD-* change"),
    scope: str = typer.Option(..., "--scope", help="Exact adopted surface"),
    mode: str = typer.Option(
        ...,
        "--mode",
        help="Adoption mode: formal, formal-post-specify, or quick",
    ),
    binding_ref: Path = typer.Option(
        ...,
        "--binding-ref",
        help="Consumer artifact already bound to the requested change",
    ),
    binding_sha256: str = typer.Option(
        ...,
        "--binding-sha256",
        help="Exact SHA-256 of the consumer binding artifact",
    ),
    expected_change: str = typer.Option(
        ...,
        "--expected-change",
        help="Current adopted UD-* ID, or none for first adoption",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Record an explicit compare-and-swap consumer adoption receipt."""

    try:
        receipt = adopt_design_change(
            Path.cwd(),
            consumer_ref=consumer_ref,
            change_id=change_id,
            scope=scope,
            mode=mode,
            binding_ref=binding_ref,
            binding_sha256=binding_sha256,
            expected_change=expected_change,
        )
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "adoption": receipt})
        return
    console.print(
        f"Adopted {receipt['change_id']} for {receipt['consumer_ref']} "
        f"at {receipt['scope']} (revision {receipt['revision']})"
    )


@design_app.command("adoption")
def design_adoption(
    consumer_ref: str = typer.Argument(
        ...,
        help="Stable feature consumer reference",
    ),
    scope: str = typer.Option(..., "--scope", help="Exact adopted surface"),
    binding_ref: Path = typer.Option(
        ...,
        "--binding-ref",
        help="Unchanged source spec-contract.json",
    ),
    binding_sha256: str = typer.Option(
        ...,
        "--binding-sha256",
        help="Exact SHA-256 of the source specification",
    ),
    expected_change: str | None = typer.Option(
        None,
        "--expected-change",
        help="Optional expected current UD-* design change",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Verify a late design overlay without rewriting the source spec."""

    try:
        receipt = resolve_design_adoption(
            Path.cwd(),
            consumer_ref=consumer_ref,
            scope=scope,
            binding_ref=binding_ref,
            binding_sha256=binding_sha256,
            expected_change=expected_change,
        )
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "adoption": receipt})
        return
    console.print(
        f"Verified {receipt['change_id']} for {receipt['consumer_ref']} "
        f"against source spec {receipt['source_spec_ref']}"
    )


@design_app.command("register")
def design_register(
    path: Path = typer.Argument(
        ...,
        help="Path to an approved change-local design-change.md",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Pin an approved UI design change and enforce scope relationships."""

    try:
        record = register_design_change(Path.cwd(), path)
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "change": record})
        return
    console.print(
        f"Registered {record['id']} at {record['design_ref']} "
        f"({record['approval_sha256']})"
    )


@design_app.command("preview-manifest")
def design_preview_manifest(
    out: Path = typer.Option(
        Path(".specify/design/previews/round-01.manifest.json"),
        "--out",
        help="Write the compact editable preview manifest to this path",
    ),
    force: bool = typer.Option(
        False,
        "--force",
        help="Replace an existing preview manifest scaffold",
    ),
    profiles: str = typer.Option(
        "web",
        "--profiles",
        help=(
            "Comma-separated capability profiles: web, mobile, desktop, cli, "
            "tui, content, or no-ui"
        ),
    ),
) -> None:
    """Create the compact source manifest for one preview round."""

    try:
        profile_ids = parse_design_capability_profile_ids(profiles)
        out_path = scaffold_design_preview_manifest(
            out,
            force=force,
            profile_ids=profile_ids,
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    print(f"Wrote {_display_path(out_path)}")


@design_app.command("profiles")
def design_profiles(
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """List deterministic design capability profiles and no-UI routing."""

    try:
        profiles = design_capability_profiles()
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json(
            {
                "schema": "spec-kit-design-capability-profiles-v1",
                "profiles": profiles,
            }
        )
        return
    for profile in profiles:
        status = (
            "preview + handoff"
            if profile.get("preview_required") is True
            else "not-applicable route"
        )
        console.print(
            f"{profile.get('id')}: {profile.get('label')} — {status}\n"
            f"  {profile.get('summary')}"
        )


@design_app.command("preview")
def design_preview(
    out: Path = typer.Option(
        Path(".specify/design/previews/round-01.html"),
        "--out",
        help="Write the single-concept design preview scaffold to this path",
    ),
    force: bool = typer.Option(
        False,
        "--force",
        help="Replace an existing unapproved preview scaffold",
    ),
    manifest: Optional[Path] = typer.Option(
        None,
        "--manifest",
        help="Render an unfinished structural draft from this compact preview manifest",
    ),
) -> None:
    """Create or deterministically render a single-concept design review round."""

    try:
        out_path = (
            render_design_preview(manifest, out, force=force)
            if manifest is not None
            else scaffold_design_preview(out, force=force)
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    print(f"Wrote {_display_path(out_path)}")


@design_app.command("prompt")
def design_prompt(
    source: Path = typer.Argument(
        ...,
        help="Path to an image-primary round manifest or image file",
    ),
    out: Optional[Path] = typer.Option(
        None,
        "--out",
        help="Must name the canonical adjacent round-NN.prompt.md when supplied",
    ),
    content: str = typer.Option(
        ...,
        "--content",
        help="Exact professional ImageGen prompt: inline, @project-path, or - for stdin",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Create the runtime-owned exact prompt and generation binding for an image round."""

    try:
        prompt_text = resolve_agent_text_input(
            content,
            project_root=Path.cwd(),
            label="design prompt --content",
            max_bytes=MAX_DESIGN_IMAGE_PROMPT_BYTES,
        )
        out_path = render_design_image_prompt(
            source,
            prompt_text=prompt_text,
            out_path=out,
        )
    except (DesignLintError, ValueError) as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    generation_path = out_path.with_name(
        out_path.name.removesuffix(".prompt.md") + ".generation.json"
    )
    generation = json.loads(generation_path.read_text(encoding="utf-8"))
    payload = {
        "status": "ok",
        "path": str(out_path.resolve()),
        "sha256": generation["prompt_sha256"],
        "generation_path": str(generation_path.resolve()),
        "generation_sha256": hashlib.sha256(generation_path.read_bytes()).hexdigest(),
        "receipt": generation,
    }
    if output_format == TextJsonFormat.json:
        print_json(payload)
        return
    print(
        f"Wrote {_display_path(out_path)} ({payload['sha256']}) and "
        f"{_display_path(generation_path)} ({payload['generation_sha256']})"
    )


@design_app.command("preview-lint")
def design_preview_lint(
    path: Path = typer.Argument(
        ...,
        help="Path to an HTML preview or approved image-primary round",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
    level: str = typer.Option(
        "structural",
        "--level",
        help="Validation level: structural, concept, or ready",
    ),
    inspection_json: Optional[str] = typer.Option(
        None,
        "--inspection-json",
        help=(
            "Concept visual inspection object as inline JSON, @project-path, or - "
            "for stdin; required for inspectable inherit-existing rounds"
        ),
    ),
) -> None:
    """Validate a visual round and bind a concept receipt at concept level."""

    normalized_format = output_format.lower()
    normalized_level = level.lower()
    if normalized_level not in {"structural", "concept", "ready"}:
        console.print(
            "[red]Error:[/red] unsupported design preview lint level: "
            f"{normalized_level}"
        )
        raise typer.Exit(2)

    diagnostics = (
        lint_design_preview_file(path, level=normalized_level)
        if path.suffix.lower() == ".html"
        else lint_design_image_bundle(path, level=normalized_level)
    )
    concept_receipt: dict[str, object] | None = None
    if not diagnostics and normalized_level == "concept":
        try:
            visual_review = (
                resolve_agent_json_object(
                    inspection_json,
                    project_root=Path.cwd(),
                    label="design preview-lint --inspection-json",
                )
                if inspection_json is not None
                else None
            )
            concept_receipt = record_design_concept_receipt(
                path,
                visual_review=visual_review,
            )
        except (DesignLintError, ValueError) as exc:
            diagnostics = [
                DesignDiagnostic(
                    code="concept-receipt-blocked",
                    message=str(exc),
                    path=str(path.with_suffix(".concept.json")),
                    layer="concept",
                )
            ]
    if normalized_format == "json":
        payload = _diagnostics_payload(diagnostics)
        if concept_receipt is not None:
            payload["concept_receipt"] = concept_receipt
        print_json(payload)
        if diagnostics:
            raise typer.Exit(1)
        return
    if not diagnostics:
        console.print(f"{_display_path(path)} is valid at {normalized_level} level")
        return

    console.print(
        "[red]READY FAILED[/red]"
        if normalized_level == "ready"
        else f"[red]LINT FAILED[/red] ({normalized_level})"
    )
    _print_design_diagnostics(diagnostics)
    raise typer.Exit(1)


@design_app.command("ui-target")
def design_ui_target(
    out: Path = typer.Option(
        Path("ui-target.html"),
        "--out",
        help="Write the feature-level UI target scaffold to this path",
    ),
    force: bool = typer.Option(
        False,
        "--force",
        help="Replace an existing UI target scaffold",
    ),
) -> None:
    """Create a self-contained feature composition and state target."""

    try:
        out_path = scaffold_ui_target(out, force=force)
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    print(f"Wrote {_display_path(out_path)}")


@design_app.command("ui-target-lint")
def design_ui_target_lint(
    path: Path = typer.Argument(..., help="Path to a feature UI target HTML file"),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
    level: str = typer.Option(
        "structural",
        "--level",
        help="Validation level: structural or ready",
    ),
) -> None:
    """Validate a self-contained feature UI target."""

    normalized_level = level.lower()
    if normalized_level not in {"structural", "ready"}:
        console.print(
            f"[red]Error:[/red] unsupported UI target lint level: {normalized_level}"
        )
        raise typer.Exit(2)
    diagnostics = lint_ui_target_file(path, level=normalized_level)
    if output_format.lower() == "json":
        print_json(_diagnostics_payload(diagnostics))
        if diagnostics:
            raise typer.Exit(1)
        return
    if not diagnostics:
        console.print(f"{_display_path(path)} is valid at {normalized_level} level")
        return
    for diagnostic in diagnostics:
        console.print(f"{diagnostic.code}: {diagnostic.message}")
    raise typer.Exit(1)


@design_app.command("approve")
def design_approve(
    path: Path = typer.Argument(
        ...,
        help="Path to a ready HTML preview or image-primary visual round",
    ),
    direction: str = typer.Option(
        ...,
        "--direction",
        help="Exact direction ID approved by the user",
    ),
    manifest: Optional[Path] = typer.Option(
        None,
        "--manifest",
        help="Adjacent round-NN.manifest.json required for image-primary approval",
    ),
    prompt: Optional[Path] = typer.Option(
        None,
        "--prompt",
        help="Adjacent round-NN.prompt.md required for image-primary approval",
    ),
    image_inspection: Optional[str] = typer.Option(
        None,
        "--image-inspection",
        help="Live image-inspection capability: available or unavailable",
    ),
    image_editing: Optional[str] = typer.Option(
        None,
        "--image-editing",
        help="Live image-editing capability: available or unavailable",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Freeze one user-approved visual round and write immutable sidecars."""

    try:
        if path.suffix.lower() == ".html":
            if any(
                value is not None
                for value in (manifest, prompt, image_inspection, image_editing)
            ):
                raise DesignLintError(
                    "HTML approval does not accept image manifest, prompt, or capability flags"
                )
            payload = approve_design_preview(path, direction_id=direction)
        else:
            if manifest is None or prompt is None:
                raise DesignLintError(
                    "image approval requires --manifest and --prompt"
                )
            if image_inspection is None or image_editing is None:
                raise DesignLintError(
                    "image approval requires --image-inspection and --image-editing"
                )
            payload = approve_design_image(
                path,
                manifest_path=manifest,
                prompt_path=prompt,
                direction_id=direction,
                image_inspection=image_inspection,
                image_editing=image_editing,
            )
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "approval": payload})
        return
    approval_path = path.with_suffix(".approval.json")
    console.print(
        f"Approved {_display_path(path)}#{direction}; "
        f"wrote {_display_path(approval_path)}"
    )


@design_app.command("direction-confirm")
def design_direction_confirm(
    path: Path = typer.Argument(
        ...,
        help="Path to a candidate HTML preview or image-primary visual round",
    ),
    direction: str = typer.Option(
        ...,
        "--direction",
        help="Exact direction ID confirmed by the user",
    ),
    manifest: Optional[Path] = typer.Option(
        None,
        "--manifest",
        help="Adjacent round-NN.manifest.json required for image-primary direction confirmation",
    ),
    prompt: Optional[Path] = typer.Option(
        None,
        "--prompt",
        help="Adjacent round-NN.prompt.md required for image-primary direction confirmation",
    ),
    image_inspection: Optional[str] = typer.Option(
        None,
        "--image-inspection",
        help="Live image-inspection capability: available or unavailable",
    ),
    image_editing: Optional[str] = typer.Option(
        None,
        "--image-editing",
        help="Live image-editing capability: available or unavailable",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text or json",
    ),
) -> None:
    """Record a non-consumable visual direction checkpoint for one candidate round."""

    try:
        if path.suffix.lower() == ".html":
            if any(
                value is not None
                for value in (manifest, prompt, image_inspection, image_editing)
            ):
                raise DesignLintError(
                    "HTML direction confirmation does not accept image manifest, prompt, or capability flags"
                )
            payload = confirm_design_preview_direction(path, direction_id=direction)
        else:
            if manifest is None or prompt is None:
                raise DesignLintError(
                    "image direction confirmation requires --manifest and --prompt"
                )
            if image_inspection is None or image_editing is None:
                raise DesignLintError(
                    "image direction confirmation requires --image-inspection and --image-editing"
                )
            payload = confirm_design_image_direction(
                path,
                manifest_path=manifest,
                prompt_path=prompt,
                direction_id=direction,
                image_inspection=image_inspection,
                image_editing=image_editing,
            )
    except DesignLintError as exc:
        if output_format.lower() == "json":
            print_json({"ok": False, "error": str(exc)})
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    if output_format.lower() == "json":
        print_json({"ok": True, "direction_checkpoint": payload})
        return
    checkpoint_path = path.with_suffix(".direction.json")
    console.print(
        f"Confirmed {_display_path(path)}#{direction}; "
        f"wrote {_display_path(checkpoint_path)} ({DESIGN_DIRECTION_CHECKPOINT_SCHEMA})"
    )


@design_app.command("export")
def design_export(
    path: Path = typer.Argument(
        ...,
        help="Path to a change-local design-change.md",
    ),
    output_format: str = typer.Option(
        "json", "--format", help="Output format: json or tailwind"
    ),
    out: Optional[Path] = typer.Option(
        None, "--out", help="Write rendered design system to a file"
    ),
    allow_unapproved: bool = typer.Option(
        False,
        "--allow-unapproved",
        help="Compatibility escape hatch: export a structurally valid unapproved change without ready approval",
    ),
) -> None:
    """Render an approved design system as JSON or Tailwind data."""

    output_format = output_format.lower()
    if output_format not in {"json", "tailwind"}:
        print("Error: --format must be json or tailwind")
        raise typer.Exit(2)

    try:
        rendered = export_design_system(
            path,
            export_format=output_format,
            require_ready=not allow_unapproved,
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)

    if out is not None:
        out.parent.mkdir(parents=True, exist_ok=True)
        out.write_text(rendered, encoding="utf-8")
        print(f"Wrote {_display_path(out)}")
        return

    print(rendered, end="")


@design_app.command("import")
def design_import(
    source: str = typer.Argument(..., help="Design reference source URL or path"),
    notes: str = typer.Option(
        "", "--notes", help="Notes to store with the imported reference"
    ),
    out_dir: Path = typer.Option(
        Path(".specify/design"), "--out-dir", help="Directory for design references"
    ),
    change: Optional[str] = typer.Option(
        None,
        "--change",
        help="Draft UD-* change that owns an imported image round",
    ),
    round_id: Optional[str] = typer.Option(
        None,
        "--round",
        help="Positive numbered image round to create under the change previews directory",
    ),
) -> None:
    """Store a design reference or import an external image into a draft round."""

    try:
        out_path = import_design_reference(
            source,
            out_dir=out_dir,
            notes=notes,
            change_id=change,
            round_id=round_id,
        )
    except DesignLintError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)
    print(f"Wrote {_display_path(out_path)}")


def show_banner():
    """Display the ASCII art banner."""
    banner_lines = BANNER.strip().split("\n")
    colors = ["bright_blue", "blue", "cyan", "bright_cyan", "white", "bright_white"]

    styled_banner = Text()
    for i, line in enumerate(banner_lines):
        color = colors[i % len(colors)]
        styled_banner.append(line + "\n", style=color)

    console.print(Align.center(styled_banner))
    console.print(Align.center(Text(TAGLINE, style="italic bright_yellow")))
    console.print()


def _open_block(
    title: str,
    lines: list[str],
    *,
    accent: str = "cyan",
    subtitle: str | None = None,
) -> Group:
    """Render an open, single-side-emphasis block without a right border."""

    header = Text()
    header.append(title, style=f"bold {accent}")
    if subtitle:
        header.append(" ")
        header.append(subtitle, style="bright_black")

    renderables = [header]
    for line in lines:
        if not line:
            renderables.append(Text(""))
            continue
        row = Text("▌ ", style=accent)
        row.append_text(Text.from_markup(line))
        renderables.append(row)

    return Group(*renderables)


@app.callback()
def callback(
    ctx: typer.Context,
    runtime_id: bool = typer.Option(
        False,
        "--runtime-id",
        hidden=True,
        is_eager=True,
        help="Print the stable Spec Kit Plus runtime identity and exit.",
    ),
):
    """Show banner when no subcommand is provided."""
    if runtime_id:
        from .launcher import SPECIFY_RUNTIME_ID

        typer.echo(SPECIFY_RUNTIME_ID)
        raise typer.Exit(0)
    if (
        ctx.invoked_subcommand is None
        and "--help" not in sys.argv
        and "-h" not in sys.argv
    ):
        show_banner()
        console.print(
            Align.center("[dim]Run 'specify --help' for usage information[/dim]")
        )
        console.print()


def run_command(
    cmd: list[str],
    check_return: bool = True,
    capture: bool = False,
    shell: bool = False,
) -> Optional[str]:
    """Run a shell command and optionally capture output."""
    try:
        if capture:
            result = subprocess.run(
                cmd,
                check=check_return,
                capture_output=True,
                text=True,
                encoding="utf-8",
                errors="replace",
                shell=shell,
            )
            return result.stdout.strip()
        else:
            subprocess.run(cmd, check=check_return, shell=shell)
            return None
    except subprocess.CalledProcessError as e:
        if check_return:
            console.print(f"[red]Error running command:[/red] {' '.join(cmd)}")
            console.print(f"[red]Exit code:[/red] {e.returncode}")
            if hasattr(e, "stderr") and e.stderr:
                console.print(f"[red]Error output:[/red] {e.stderr}")
            raise
        return None


def _command_path_candidates(command_name: str) -> list[str]:
    """Return every executable candidate for a command found on PATH."""
    candidates: list[str] = []
    seen: set[str] = set()

    path_exts = [""]
    if os.name == "nt":
        raw_exts = os.environ.get("PATHEXT", ".COM;.EXE;.BAT;.CMD")
        path_exts = [ext.lower() for ext in raw_exts.split(os.pathsep) if ext]
        if "" not in path_exts:
            path_exts.insert(0, "")

    command_path = Path(command_name)
    names = [command_name]
    if os.name == "nt" and not command_path.suffix:
        names.extend(f"{command_name}{ext}" for ext in path_exts if ext)

    for path_entry in os.environ.get("PATH", "").split(os.pathsep):
        if not path_entry:
            continue
        path_dir = Path(path_entry)
        for name in names:
            candidate = path_dir / name
            try:
                resolved = str(candidate.resolve())
            except OSError:
                resolved = str(candidate)
            if resolved in seen or not candidate.is_file():
                continue
            seen.add(resolved)
            candidates.append(resolved)

    return candidates


def _current_specify_entrypoint() -> str:
    """Best-effort path for the specify executable that launched this process."""
    argv0 = Path(sys.argv[0])
    if argv0.name.lower().startswith("specify"):
        try:
            if argv0.exists():
                return str(argv0.resolve())
        except OSError:
            return str(argv0)

    first_on_path = shutil.which("specify")
    if first_on_path:
        return first_on_path

    return sys.executable


def _render_project_map_freshness(result: dict[str, Any]) -> None:
    rows = [
        ("Cognition Freshness", f"[cyan]{result['freshness']}[/cyan]"),
        ("Readiness", f"[cyan]{result.get('readiness', 'unknown')}[/cyan]"),
        (
            "Next Action",
            f"[cyan]{result.get('recommended_next_action', 'unknown')}[/cyan]",
        ),
        ("Status File", f"[dim]{result['status_path']}[/dim]"),
    ]
    if result.get("head_commit"):
        rows.append(("HEAD", f"[dim]{result['head_commit']}[/dim]"))
    if result.get("last_mapped_commit"):
        rows.append(("Mapped Commit", f"[dim]{result['last_mapped_commit']}[/dim]"))
    if result.get("dirty"):
        rows.append(("Dirty", "[yellow]true[/yellow]"))

    console.print(
        _cli_panel(_labeled_grid(rows), title="Project Cognition", border_style="cyan")
    )

    reasons = result.get("reasons") or []
    if reasons:
        console.print("[bold]Reasons[/bold]")
        for reason in reasons:
            console.print(f"- {reason}")

    must_refresh_topics = result.get("must_refresh_topics") or []
    if must_refresh_topics:
        console.print("[bold]Must Refresh Topics[/bold]")
        for topic in must_refresh_topics:
            console.print(f"- {topic}")

    review_topics = result.get("review_topics") or []
    if review_topics:
        console.print("[bold]Review Topics[/bold]")
        for topic in review_topics:
            console.print(f"- {topic}")


def _render_project_map_preflight_guidance(
    result: dict[str, Any], *, command_name: str
) -> None:
    state = str(result.get("state", result.get("freshness", ""))).strip().lower()
    console.print(
        f"[yellow]Warning:[/yellow] Project cognition freshness is {state or 'unknown'} for [cyan]{command_name}[/cyan]."
    )
    console.print(
        "[yellow]Project cognition output is advisory; continue with live evidence and refresh the map only when the workflow requires it.[/yellow]"
    )
    recommended_next_action = str(result.get("recommended_next_action", "")).strip()
    if recommended_next_action:
        console.print(
            f"[yellow]Recommended next action:[/yellow] {recommended_next_action}"
        )
    reasons = result.get("reasons") or []
    if reasons:
        console.print("[bold]Reasons[/bold]")
        for reason in reasons:
            console.print(f"- {reason}")
    if state == "missing_baseline":
        console.print(
            "Run [cyan]/sp-map-scan[/cyan], then [cyan]/sp-map-build[/cyan] to create the graph-native project cognition baseline before relying on map output."
        )
    elif state == "support_drift":
        console.print(
            "Resolve, commit, or intentionally ignore the support-surface drift before relying on refreshed map output."
        )
    elif state == "partial_refresh":
        console.print(
            "Refresh data was recorded, but the current map remains partial for the touched area."
        )
    elif (
        str(result.get("recommended_next_action", "")).strip().lower()
        == "run_map_scan_build"
    ):
        console.print(
            "Run [cyan]/sp-map-scan[/cyan], then [cyan]/sp-map-build[/cyan] only when the project cognition "
            "baseline is missing or unusable, or when freshness reasons include "
            "active_generation_has_no_path_index_rows, path_not_safely_adoptable_by_project_cognition_index, "
            "explicit_rebuild_requested, or baseline_identity_invalid."
        )
    else:
        console.print(
            "Run [cyan]/sp-map-update[/cyan] to refresh the stale graph-native project cognition baseline for the touched area when you need an updated map."
        )
        console.print(
            "Ordinary changed-path gaps should receive provisional coverage, review state, known unknowns, and minimal live reads through map update before any rebuild is considered."
        )


def _project_map_preflight(
    project_root: Path,
    *,
    command_name: str,
) -> dict[str, Any]:
    try:
        result = run_specify_runtime(
            ["cognition", "check", "--format", "json"], cwd=project_root
        )
    except SpecifyRuntimeError as exc:
        result = {
            "freshness": "missing_baseline",
            "state": "missing_baseline",
            "readiness": "blocked",
            "recommended_next_action": "install_specify_runtime",
            "status_path": str(
                project_root / ".specify" / "project-cognition" / "status.json"
            ),
            "reasons": [str(exc)],
        }
    freshness = str(result.get("state", result["freshness"])).strip().lower()
    readiness = str(result.get("readiness", "")).strip().lower()

    if freshness != "fresh":
        _render_project_map_freshness(result)
        _render_project_map_preflight_guidance(result, command_name=command_name)
        if freshness == "runtime_stale" and readiness == "review":
            console.print(
                "[yellow]Warning:[/yellow] Runtime stale state is review-only here; continue only if the current task is still local and the live evidence supports it."
            )

    return result


def _require_fresh_project_map_for_execution(
    project_root: Path, *, command_name: str
) -> dict[str, Any]:
    return _project_map_preflight(
        project_root,
        command_name=command_name,
    )


def _project_root_from_source() -> Path:
    return Path(__file__).resolve().parents[2]


def _quick_helper_script() -> tuple[list[str], Path]:
    project_root = _project_root_from_source()
    core_pack = _locate_core_pack()
    if os.name == "nt":
        script_path = (
            core_pack / "scripts" / "powershell" / "quick-state.ps1"
            if core_pack is not None
            else project_root / "scripts" / "powershell" / "quick-state.ps1"
        )
        if shutil.which("pwsh"):
            return ["pwsh", "-NoProfile", "-File"], script_path
        if shutil.which("powershell"):
            return [
                "powershell",
                "-NoProfile",
                "-ExecutionPolicy",
                "Bypass",
                "-File",
            ], script_path
        console.print("[red]Error:[/red] Neither 'pwsh' nor 'powershell' is available")
        raise typer.Exit(1)
    script_path = (
        core_pack / "scripts" / "bash" / "quick-state.sh"
        if core_pack is not None
        else project_root / "scripts" / "bash" / "quick-state.sh"
    )
    return ["bash"], script_path


def _run_quick_helper(
    mode: str,
    quick_id: str = "",
    status: str = "",
    include_all: bool = False,
) -> dict[str, Any]:
    project_root = Path.cwd()
    args = ["quick", mode]
    if quick_id:
        args.append(quick_id)
    if status:
        args.extend(("--status", status))
    if include_all:
        args.append("--all")
    args.extend(("--project-root", str(project_root), "--format", "json"))

    try:
        payload = run_specify_runtime(args, cwd=project_root, project_runtime_only=True)
    except SpecifyRuntimeUnboundError:
        # Legacy, unbound projects still use the bundled compatibility helper.
        return _run_legacy_quick_helper(project_root, mode, quick_id, status, include_all)
    except (SpecifyRuntimeError, OSError) as exc:
        console.print(Text.assemble(("Error: ", "red"), str(exc)))
        raise typer.Exit(1) from exc

    if payload.get("status") != "ok":
        from specify_cli.launcher import render_command

        console.print(
            str(payload.get("summary") or "Quick runtime command failed"),
            markup=False,
        )
        blockers = payload.get("blockers")
        if isinstance(blockers, list):
            for blocker in blockers:
                detail = (
                    json.dumps(blocker, ensure_ascii=False)
                    if isinstance(blocker, dict)
                    else str(blocker)
                )
                console.print(detail, markup=False)
        for key, label in (("show_argv", "Inspect"), ("next_argv", "Recovery")):
            argv = payload.get(key)
            if isinstance(argv, list) and argv and all(isinstance(arg, str) for arg in argv):
                if argv[0] == "specify-runtime":
                    argv = [project_runtime_launcher_arg(), *argv[1:]]
                console.print(f"{label}: {render_command(tuple(argv))}", markup=False)
        raise typer.Exit(1)

    data = payload.get("data")
    if not isinstance(data, dict):
        console.print("[red]Error:[/red] Quick runtime returned an invalid data payload")
        raise typer.Exit(1)
    return data


def _run_legacy_quick_helper(
    project_root: Path,
    mode: str,
    quick_id: str,
    status: str,
    include_all: bool,
) -> dict[str, Any]:
    interpreter, script_path = _quick_helper_script()
    if not script_path.exists():
        console.print(f"[red]Error:[/red] Quick helper script not found: {script_path}")
        raise typer.Exit(1)

    cmd = [
        *interpreter,
        str(script_path),
        str(project_root),
        mode,
        quick_id,
        status,
        "true" if include_all else "false",
    ]

    result = subprocess.run(
        cmd,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if result.returncode != 0:
        error_output = (
            result.stderr or result.stdout or ""
        ).strip() or "quick helper failed"
        console.print(f"[red]Error:[/red] {error_output}")
        raise typer.Exit(1)

    raw = (result.stdout or "").strip()
    if not raw:
        return {}
    try:
        payload = json.loads(raw)
    except json.JSONDecodeError as exc:
        console.print(f"[red]Error:[/red] Failed to parse quick helper output: {exc}")
        raise typer.Exit(1) from exc
    if not isinstance(payload, dict):
        console.print("[red]Error:[/red] Quick helper returned an invalid payload")
        raise typer.Exit(1)
    return payload


def _discussion_helper_script() -> tuple[list[str], Path]:
    project_root = _project_root_from_source()
    core_pack = _locate_core_pack()
    script_path = (
        core_pack / "scripts" / "shared" / "discussion-state.py"
        if core_pack is not None
        else project_root / "scripts" / "shared" / "discussion-state.py"
    )
    return [sys.executable, "-X", "utf8"], script_path


def _run_discussion_helper(
    mode: str,
    slug: str = "",
    status: str = "",
    include_all: bool = False,
    expected_state_sha256: str = "",
) -> dict[str, Any]:
    interpreter, script_path = _discussion_helper_script()
    if not script_path.exists():
        console.print(
            f"[red]Error:[/red] Discussion helper script not found: {script_path}"
        )
        raise typer.Exit(1)

    cmd = [
        *interpreter,
        str(script_path),
        str(Path.cwd()),
        mode,
        slug,
        status,
        "true" if include_all else "false",
        expected_state_sha256.strip(),
    ]

    env = os.environ.copy()
    env["PYTHONUTF8"] = "1"
    env["PYTHONIOENCODING"] = "utf-8"

    result = subprocess.run(
        cmd,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="strict",
        check=False,
        env=env,
    )
    if result.returncode != 0:
        error_output = (
            result.stderr or result.stdout or ""
        ).strip() or "discussion helper failed"
        console.print(f"[red]Error:[/red] {error_output}")
        raise typer.Exit(1)

    raw = (result.stdout or "").strip()
    if not raw:
        return {}
    try:
        payload = json.loads(raw)
    except json.JSONDecodeError as exc:
        console.print(
            f"[red]Error:[/red] Failed to parse discussion helper output: {exc}"
        )
        raise typer.Exit(1) from exc
    if not isinstance(payload, dict):
        console.print("[red]Error:[/red] Discussion helper returned an invalid payload")
        raise typer.Exit(1)
    return payload


def _run_prd_helper(
    mode: str,
    run_slug: str = "",
) -> dict[str, Any]:
    normalized_mode = mode.strip().lower()
    project_root = Path.cwd()
    prd_scan_modes = {
        "init",
        "status",
        "init-scan",
        "status-scan",
        "finalize",
        "finalize-scan",
    }
    if normalized_mode != "status-build" and normalized_mode not in prd_scan_modes:
        console.print(f"[red]Error:[/red] Unknown PRD mode: {mode}")
        raise typer.Exit(1)

    try:
        if normalized_mode == "status-build":
            payload = run_specify_runtime(
                [
                    "prd-build",
                    "status-build",
                    run_slug,
                    "--project-root",
                    str(project_root),
                    "--format",
                    "json",
                ],
                cwd=project_root,
                check=False,
                install_if_missing=True,
            )
        else:
            payload = run_specify_runtime(
                [
                    "prd-scan",
                    normalized_mode,
                    run_slug,
                    "--project-root",
                    str(project_root),
                    "--format",
                    "json",
                ],
                cwd=project_root,
                check=False,
                install_if_missing=True,
            )
    except SpecifyRuntimeError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    status = str(payload.get("status") or "ok").strip().lower()
    if status not in {"ok", "warn", "repaired"}:
        blockers = payload.get("blockers")
        if isinstance(blockers, list) and blockers:
            detail = "; ".join(str(item) for item in blockers)
        else:
            detail = str(payload.get("summary") or "PRD runtime command failed")
        console.print(f"[red]Error:[/red] {detail}")
        raise typer.Exit(1)

    data = payload.get("data")
    if not isinstance(data, dict):
        console.print("[red]Error:[/red] PRD runtime returned an invalid data payload")
        raise typer.Exit(1)
    return data


SPEC_KIT_BLOCK_START = "<!-- SPEC-KIT:BEGIN -->"
SPEC_KIT_BLOCK_END = "<!-- SPEC-KIT:END -->"


def _preferred_newline(text: str) -> str:
    if "\r\n" in text:
        return "\r\n"
    if "\n" in text:
        return "\n"
    if "\r" in text:
        return "\r"
    return "\n"


def _render_spec_kit_managed_block(*, project_root: Path, newline: str) -> str:
    from .integrations.base import IMPLEMENTATION_RESTRAINT_PATH, USER_FACING_CONCLUSION_PATH
    from .launcher import render_project_launcher_placeholders

    guidance_lines = []
    for relative in (IMPLEMENTATION_RESTRAINT_PATH, USER_FACING_CONCLUSION_PATH):
        path = project_root / ".specify" / "templates" / relative
        if path.is_file():
            guidance_lines.extend(path.read_text(encoding="utf-8").strip().splitlines() + [""])
    template = newline.join(
        [
            SPEC_KIT_BLOCK_START,
            "## Spec Kit Plus Managed Rules",
            "",
            "- `[AGENT]` marks an action the AI must explicitly execute.",
            "- `[AGENT]` is independent from `[P]`.",
            "",
            "## Always-On Context",
            "",
            "- Project cognition and Project Learning are always available, even without an active `sp-*` workflow.",
            "- When existing-system truth matters, use project cognition before broad source inspection and use its results to narrow live reads.",
            "- Run `{{specify-subcmd:specify-runtime learning start --command <workflow> --format json}}` before non-trivial decisions that depend on local conventions, constraints, or past lessons; expand only selected matching Learning through `show_argv`.",
            "",
            *guidance_lines,
            "## Workflow Invocation Boundary",
            "",
            "- All `sp-*` and `spx-*` workflow skills are user-invoked only.",
            "- No passive workflow router is installed; natural-language similarity must not select, load, enter, or hand off into a workflow indirectly.",
            "- If the user invokes an `sp-*` or `spx-*` workflow, follow that workflow's own contract.",
            "",
            "## Command Surface Rules",
            "",
            "- Treat `{{specify-subcmd:specify-runtime api list --format json}}` as the authoritative agent-facing CLI surface; use `{{specify-subcmd:specify-runtime api show workflow.block --format json}}` and `{{specify-subcmd:specify-runtime api schema workflow-block-input --format json}}` only for the blocked-exit contract.",
            "- Every agent-run helper command must use the project-local `specify-runtime`; Python `specify` is human-only for bootstrap, init, upgrade, repair, and legacy operator maintenance.",
            "- Do not invent unsupported CLI names such as `specify-runtime create-feature`.",
            "- Feature creation uses the generated create-feature script at `.specify/scripts/bash/create-new-feature.sh` or `.specify/scripts/powershell/create-new-feature.ps1`; default feature workspace names use `YYYY-MM-DD-<slug>`.",
            "",
            "## Durable State",
            "",
            "- When resuming generated work, prefer durable workflow state and explicit feature paths over branch name or chat memory.",
            "- For `sp-discussion` and `spx-discussion`, default ordinary replies and acknowledgements to frontstage-only deferred persistence: do not write discussion files, counters, dirty markers, receipts, or status summaries for every user reply; flush only at semantic checkpoints, user-triggered checkpoints/saves, compaction risk, or lifecycle transitions. Show the reminder about the optional leading `checkpoint` prefix only on active discussion turns whose next user message may continue ordinary discussion. Suppress the reminder during handoff assessment or consumer-route selection, draft handoff review or exact digest confirmation, handoff confirmation or mark-ready, and `handoff-ready` closeout or downstream invocation. No `continue` keyword or extra confirmation is required. Separate the prefix from the discussion body, save prior pending progress first, then answer the body normally; the prompt does not write files by itself.",
            "- Keep project cognition freshness truthful after changes to architecture, ownership, workflow names, integration contracts, or verification entry points.",
            "- Store reusable lessons through Project Learning, not only in chat or task artifacts.",
            "",
            "- Preserve content outside this managed block.",
            SPEC_KIT_BLOCK_END,
        ]
    )
    return render_project_launcher_placeholders(project_root, template)


def _upsert_spec_kit_managed_block(target_path: Path, *, project_root: Path) -> bool:
    from .atomic_io import atomic_write_bytes, read_local_state_bytes

    try:
        content = read_local_state_bytes(target_path, root=project_root).decode("utf-8")
    except FileNotFoundError:
        content = ""
    raw_start_count = content.count(SPEC_KIT_BLOCK_START)
    raw_end_count = content.count(SPEC_KIT_BLOCK_END)
    complete_blocks = list(
        re.finditer(
            rf"{re.escape(SPEC_KIT_BLOCK_START)}.*?{re.escape(SPEC_KIT_BLOCK_END)}",
            content,
            flags=re.S,
        )
    )

    if raw_start_count == 1 and raw_end_count == 1 and len(complete_blocks) == 1:
        match = complete_blocks[0]
        newline = _preferred_newline(match.group(0) or content)
        block = _render_spec_kit_managed_block(
            project_root=project_root,
            newline=newline,
        )
        updated = content[: match.start()] + block + content[match.end() :]
    elif content:
        newline = _preferred_newline(content)
        block = _render_spec_kit_managed_block(
            project_root=project_root,
            newline=newline,
        )
        if block in content:
            updated = content
        else:
            if content.endswith(newline + newline):
                separator = ""
            elif content.endswith(newline):
                separator = newline
            else:
                separator = newline + newline
            updated = content + separator + block
    else:
        updated = _render_spec_kit_managed_block(
            project_root=project_root,
            newline="\n",
        )

    if updated == content and target_path.exists():
        return False

    target_path.parent.mkdir(parents=True, exist_ok=True)
    atomic_write_bytes(target_path, updated.encode("utf-8"))
    return True


def _render_bootstrap_context_content(project_root: Path, context_path: Path) -> str:
    template_path = project_root / ".specify" / "templates" / "agent-file-template.md"
    if template_path.exists():
        content = template_path.read_text(encoding="utf-8")
    else:
        content = (
            "# [PROJECT NAME] Development Guidelines\n\n"
            "Auto-generated from Spec Kit Plus. Last updated: [DATE]\n\n"
            "## Active Technologies\n\n"
            "[EXTRACTED FROM ALL PLAN.MD FILES]\n\n"
            "## Project Structure\n\n"
            "```text\n"
            "[ACTUAL STRUCTURE FROM PLANS]\n"
            "```\n\n"
            "## Commands\n\n"
            "[ONLY COMMANDS FOR ACTIVE TECHNOLOGIES]\n\n"
            "## Code Style\n\n"
            "[LANGUAGE-SPECIFIC, ONLY FOR LANGUAGES IN USE]\n\n"
            "## Recent Changes\n\n"
            "[LAST 3 FEATURES AND WHAT THEY ADDED]\n"
        )

    replacements = {
        "[PROJECT NAME]": project_root.resolve().name,
        "[DATE]": date.today().isoformat(),
        "[EXTRACTED FROM ALL PLAN.MD FILES]": "- Bootstrap context only; run specify -> plan to capture active technologies",
        "[ACTUAL STRUCTURE FROM PLANS]": ".specify/\nfeatures/",
        "[ONLY COMMANDS FOR ACTIVE TECHNOLOGIES]": "{{specify-cli}} check\n{{specify-cli}} --help",
        "[LANGUAGE-SPECIFIC, ONLY FOR LANGUAGES IN USE]": "General: Follow existing repository conventions and refresh this file after the first plan.",
        "[LAST 3 FEATURES AND WHAT THEY ADDED]": "- Initial Spec Kit Plus scaffolding",
    }
    for token, value in replacements.items():
        content = content.replace(token, value)

    if context_path.suffix == ".mdc":
        frontmatter = (
            "---\n"
            "description: Project Development Guidelines\n"
            'globs: ["**/*"]\n'
            "alwaysApply: true\n"
            "---\n\n"
        )
        content = frontmatter + content

    from .launcher import render_project_launcher_placeholders

    return render_project_launcher_placeholders(project_root, content)


def _bootstrap_integration_context_file(
    project_root: Path,
    integration: Any,
    manifest: Any,
) -> Path | None:
    context_file = getattr(integration, "context_file", None)
    if not context_file:
        return None

    project_root_resolved = project_root.resolve()
    target_path = (project_root / context_file).resolve()
    try:
        rel = target_path.relative_to(project_root_resolved)
    except ValueError as exc:
        raise ValueError(
            f"context file {target_path} escapes project root {project_root_resolved}"
        ) from exc

    existed = target_path.exists()

    if not existed:
        content = _render_bootstrap_context_content(project_root, target_path)
        target_path.parent.mkdir(parents=True, exist_ok=True)
        target_path.write_bytes(content.encode("utf-8"))

    _upsert_spec_kit_managed_block(target_path, project_root=project_root)
    if not existed:
        manifest.record_existing(rel)
    return target_path


def _repair_integration_context_launcher_guidance(
    project_root: Path,
    integration: Any,
    manifest: Any,
) -> tuple[Path | None, str | None]:
    """Refresh managed context safely and report block-external user conflicts."""

    context_file = getattr(integration, "context_file", None)
    if not context_file:
        return None, None
    relative = Path(context_file).as_posix()
    target = project_root / context_file
    if not target.exists():
        return _bootstrap_integration_context_file(
            project_root,
            integration,
            manifest,
        ), None

    from .launcher import (
        load_project_specify_launcher,
        rebind_source_bound_specify_launchers,
        rebind_unbound_specify_runtime_calls,
    )

    modified = set(manifest.check_modified())
    manifest_owned = relative in manifest.files
    original = target.read_text(encoding="utf-8")
    launcher = load_project_specify_launcher(project_root)
    transformed = original
    change_count = 0
    if launcher is not None:
        transformed, source_count = rebind_source_bound_specify_launchers(
            transformed,
            launcher,
        )
        transformed, bare_count = rebind_unbound_specify_runtime_calls(
            transformed,
            launcher.command,
        )
        change_count = source_count + bare_count

    safe_whole_file = manifest_owned and relative not in modified
    if safe_whole_file and transformed != original:
        target.write_bytes(transformed.encode("utf-8"))
    _upsert_spec_kit_managed_block(target, project_root=project_root)
    if safe_whole_file:
        manifest.record_existing(relative)
        return target, None
    return target, relative if change_count else None


def _render_quick_task_table(tasks: list[dict[str, Any]]) -> None:
    table = Table(title="Quick Tasks")
    table.add_column("ID", style="cyan")
    table.add_column("Title")
    table.add_column("Status", style="yellow")
    table.add_column("Next Action")
    for task in tasks:
        table.add_row(
            str(task.get("id", "")),
            str(task.get("title", "")),
            str(task.get("status", "")),
            str(task.get("next_action", "")),
        )
    console.print(table)


def _render_discussion_table(discussions: list[dict[str, Any]]) -> None:
    console.print("[bold]Discussions[/bold]")
    table = Table.grid(expand=False, padding=(0, 2))
    table.add_column("Slug", style="cyan", no_wrap=True)
    table.add_column("Status", style="yellow", no_wrap=True)
    table.add_column("Summary")
    for discussion in discussions:
        table.add_row(
            str(discussion.get("slug", "")),
            str(discussion.get("status", "")),
            str(discussion.get("summary", "")),
        )
    console.print(table)


def _normalize_prd_payload(payload: dict[str, Any]) -> dict[str, Any]:
    normalized = dict(payload)
    mode = str(payload.get("mode") or "")
    surfaces = (
        payload.get("surfaces") if isinstance(payload.get("surfaces"), dict) else {}
    )
    if mode in {"init-scan", "status", "status-scan", "init"}:
        relevant_surfaces = {
            "workflow_state",
            "prd_scan",
            "coverage_ledger",
            "coverage_ledger_json",
            "capability_ledger_json",
            "artifact_contracts_json",
            "reconstruction_checklist_json",
            "scan_packets",
            "evidence",
            "worker_results",
        }
    elif mode == "status-build":
        relevant_surfaces = {
            "workflow_state",
            "prd_scan",
            "coverage_ledger_json",
            "capability_ledger_json",
            "artifact_contracts_json",
            "reconstruction_checklist_json",
            "scan_packets",
            "evidence",
            "worker_results",
            "master_pack",
            "package_readme",
            "prd_export",
            "reconstruction_appendix",
            "data_model",
            "integration_contracts",
            "runtime_behaviors",
            "config_contracts",
            "protocol_contracts",
            "state_machines",
            "error_semantics",
            "verification_surface",
            "reconstruction_risks",
        }
    else:
        relevant_surfaces = set(surfaces)

    relevant_present = {
        name: bool(present)
        for name, present in surfaces.items()
        if name in relevant_surfaces
    }
    surface_complete = bool(relevant_present) and all(relevant_present.values())
    normalized["surface_complete"] = surface_complete
    semantic_status = str(normalized.get("status") or "").strip()
    semantic_readiness = str(normalized.get("readiness") or "").strip()
    if mode == "status-build" and semantic_status in {"ready", "blocked"}:
        normalized["complete"] = (
            surface_complete
            and semantic_status == "ready"
            and semantic_readiness == "complete"
        )
    else:
        normalized["complete"] = surface_complete
    normalized["missing"] = sorted(
        name for name, present in relevant_present.items() if not present
    )
    return normalized


def _render_prd_payload(payload: dict[str, Any], *, json_output: bool = False) -> None:
    normalized = _normalize_prd_payload(payload)
    if json_output:
        print_json(normalized)
        return

    mode = str(normalized.get("mode") or "")
    if mode in {"status-build"}:
        title = "PRD Build Status"
    elif mode in {"status", "status-scan"}:
        title = "PRD Scan Status"
    elif mode == "init-scan":
        title = "PRD Scan Initialized"
    else:
        title = "PRD Run Status"

    rows = [
        ("Workspace", str(normalized.get("workspace", ""))),
        ("Path", str(normalized.get("workspace_path", ""))),
        ("Complete", "yes" if normalized.get("complete") else "no"),
    ]
    if normalized.get("status"):
        rows.append(("Status", str(normalized["status"])))
    if normalized.get("readiness"):
        rows.append(("Readiness", str(normalized["readiness"])))
    missing = normalized.get("missing")
    if isinstance(missing, list) and missing:
        rows.append(("Missing", ", ".join(str(item) for item in missing)))
    errors = normalized.get("errors")
    if isinstance(errors, list) and errors:
        rows.append(("Errors", "; ".join(str(item) for item in errors)))
    recovery = normalized.get("recovery")
    if isinstance(recovery, dict) and recovery.get("action"):
        rows.append(("Recovery", str(recovery["action"])))
    console.print(_cli_panel(_labeled_grid(rows), title=title, border_style="cyan"))


@app.command("prd-scan")
def prd_scan_command(
    run_slug: str = typer.Argument(
        "prd-run",
        help="Run slug to initialize, or run ID when using --status",
    ),
    status: bool = typer.Option(
        False, "--status", help="Show an existing PRD scan run surface status"
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print the helper payload as JSON"
    ),
):
    """Initialize or inspect a heavy reconstruction PRD scan run with subagent-mandatory L4 Reconstruction-Ready evidence and config-contracts.json."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_prd_helper(
        "status-scan" if status else "init-scan", run_slug=run_slug
    )
    _render_prd_payload(payload, json_output=json_output)


@app.command("prd-build")
def prd_build_command(
    run_slug: str = typer.Argument(
        ...,
        help="Run ID for an existing PRD scan/build workspace",
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print the helper payload as JSON"
    ),
):
    """Inspect a validated heavy reconstruction PRD build workspace; compile exports from the scan package without a second repository scan and block when critical-evidence gaps remain."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_prd_helper("status-build", run_slug=run_slug)
    _render_prd_payload(payload, json_output=json_output)


@discussion_app.command("list")
def discussion_list(
    all_discussions: bool = typer.Option(
        False, "--all", help="Include closed and archived discussions"
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print discussion records as JSON"
    ),
):
    """List tracked discussion sessions."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("list", include_all=all_discussions)
    discussions = payload.get("discussions", [])
    if json_output:
        print_json(payload, indent=2)
        return
    if not discussions:
        console.print("No discussions found.")
        return
    _render_discussion_table(discussions)


@discussion_app.command("init")
def discussion_init(
    topic: str = typer.Argument(..., help="Human-readable discussion topic"),
    slug: str = typer.Option("", "--slug", help="Optional stable discussion slug"),
    json_output: bool = typer.Option(
        False, "--json", help="Print initialized state as JSON"
    ),
):
    """Initialize a minimal typed discussion session."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("init", slug=slug.strip() or topic, status=topic)
    if json_output:
        print_json(payload, indent=2)
        return
    discussion = payload.get("discussion", {})
    console.print(
        f"Started discussion {payload.get('slug')}: {discussion.get('summary', topic)}\n"
        f"Workspace: {payload.get('workspace_path')}"
    )


@discussion_app.command("status")
def discussion_status(
    slug: str = typer.Argument(..., help="Discussion slug or workspace directory name"),
    json_output: bool = typer.Option(
        False, "--json", help="Print typed discussion state as JSON"
    ),
):
    """Show typed discussion state and its compatibility projection."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("status", slug=slug)
    discussion = payload.get("discussion")
    if not isinstance(discussion, dict):
        console.print("[red]Error:[/red] Discussion not found")
        raise typer.Exit(1)
    if json_output:
        print_json(payload, indent=2)
        return

    details = _labeled_grid(
        [
            ("Slug", str(discussion.get("slug", ""))),
            ("Status", str(discussion.get("status", ""))),
            ("Summary", str(discussion.get("summary", ""))),
            (
                "Phase",
                str(
                    discussion.get(
                        "lifecycle_phase", discussion.get("current_stage", "")
                    )
                ),
            ),
            ("Next", str(discussion.get("next_command", ""))),
            ("Workspace", str(discussion.get("workspace_path", ""))),
        ]
    )
    console.print(_cli_panel(details, title="Discussion Status", border_style="cyan"))


@discussion_app.command("resume")
def discussion_resume(
    slug: str = typer.Argument(..., help="Discussion slug or workspace directory name"),
    json_output: bool = typer.Option(
        False, "--json", help="Print the compact DiscussionTurnPacket as JSON"
    ),
):
    """Return compact state and post-checkpoint events for agent resume."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("resume-context", slug=slug)
    discussion = payload.get("discussion")
    if not isinstance(discussion, dict):
        console.print("[red]Error:[/red] Discussion not found")
        raise typer.Exit(1)
    if json_output:
        print_json(payload, indent=2)
        return

    packet = payload.get("turn_packet", {})
    console.print(f"Resume {discussion.get('slug')}: {discussion.get('summary')}")
    console.print(
        f"Recommended direction: {packet.get('current_recommendation', 'Continue shaping the discussion.')}"
    )
    console.print(f"Next decision gate: {packet.get('next_gate', 'none')}")


@discussion_app.command("resolve")
def discussion_resolve(
    intent: str = typer.Option(
        ...,
        "--intent",
        help="Resolution intent: continue, sp-specify, or sp-quick",
    ),
    slug: str = typer.Option(
        "",
        "--slug",
        help="Optional explicit discussion slug; without it ambiguous matches are reported, not guessed",
    ),
):
    """Resolve the exact discussion focus binding for a workflow handoff or resume."""
    _require_spec_kit_plus_project(Path.cwd())
    normalized_intent = intent.strip().lower()
    if normalized_intent in {"resume", "continue_current"}:
        normalized_intent = "continue"
    elif normalized_intent == "specify":
        normalized_intent = "sp-specify"
    elif normalized_intent == "quick":
        normalized_intent = "sp-quick"
    if normalized_intent not in {"continue", "sp-specify", "sp-quick"}:
        console.print(
            "[red]Error:[/red] --intent must be continue, sp-specify, or sp-quick"
        )
        raise typer.Exit(2)
    payload = _run_discussion_helper(
        "resolve",
        slug=slug.strip(),
        status=normalized_intent,
    )
    print_json(payload, indent=2)


@discussion_app.command("checkpoint")
def discussion_checkpoint(
    slug: str = typer.Argument(..., help="Discussion slug"),
    summary: str = typer.Option(
        ..., "--summary", help="Durable decision-level checkpoint summary"
    ),
    phase: str = typer.Option(
        "", "--phase", help="Optional lifecycle phase after the checkpoint"
    ),
    decision: list[str] = typer.Option(
        [], "--decision", help="Confirmed decision; repeat for multiple values"
    ),
    recommendation: str = typer.Option(
        "", "--recommendation", help="Current recommended direction"
    ),
    expected_state_sha256: str = typer.Option(
        "",
        "--expected-state-sha256",
        help="State digest returned by discussion resolve; required when multiple discussions are active",
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print checkpoint state as JSON"
    ),
):
    """Persist a compact semantic checkpoint without writing a transcript."""
    _require_spec_kit_plus_project(Path.cwd())
    changes: dict[str, Any] = {"summary": summary}
    if phase.strip():
        changes["lifecycle_phase"] = phase.strip().lower()
    if decision:
        changes["confirmed_decisions"] = decision
    if recommendation.strip():
        changes["current_recommendation"] = recommendation.strip()
    payload = _run_discussion_helper(
        "checkpoint",
        slug=slug,
        status=json.dumps(changes, ensure_ascii=False),
        expected_state_sha256=expected_state_sha256,
    )
    if json_output:
        print_json(payload, indent=2)
        return
    discussion = payload.get("discussion", {})
    console.print(
        f"Saved checkpoint for {discussion.get('slug')}: {discussion.get('summary')}"
    )


@discussion_app.command("validate-handoff")
def discussion_validate_handoff(
    slug: str = typer.Argument(..., help="Discussion slug"),
    mode: str = typer.Option(
        "ready",
        "--mode",
        help="Validation gate: draft checks reviewable content; ready also requires exact user confirmation",
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print field-level validation as JSON"
    ),
):
    """Validate the canonical discussion handoff without changing lifecycle state."""
    _require_spec_kit_plus_project(Path.cwd())
    normalized_mode = mode.strip().lower()
    if normalized_mode not in {"draft", "ready"}:
        console.print("[red]Error:[/red] --mode must be draft or ready")
        raise typer.Exit(2)
    payload = _run_discussion_helper(
        "validate-handoff",
        slug=slug,
        status=normalized_mode,
    )
    if json_output:
        print_json(payload, indent=2)
    elif payload.get("valid"):
        console.print(
            f"Discussion {slug} handoff passed the {normalized_mode} validation gate."
        )
    else:
        messages = [
            str(item.get("message", ""))
            for item in payload.get("errors", [])
            if isinstance(item, dict)
        ]
        console.print("[red]Handoff validation failed:[/red] " + "; ".join(messages))
    if not payload.get("valid"):
        raise typer.Exit(1)


@discussion_app.command("write-handoff")
def discussion_write_handoff(
    slug: str = typer.Argument(..., help="Discussion slug"),
    input_json: str | None = typer.Option(
        None,
        "--input-json",
        help="Canonical handoff JSON draft: inline, @path, or - for stdin",
    ),
    expected_state_sha256: str = typer.Option(
        "",
        "--expected-state-sha256",
        help="State digest returned by discussion resolve; required when multiple discussions are active",
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print agent contract path and digest as JSON"
    ),
):
    """Write the canonical agent-only discussion contract."""
    project_root = Path.cwd().resolve(strict=False)
    _require_spec_kit_plus_project(project_root)
    try:
        draft = _agent_json_object_input(
            input_json=input_json,
            label="handoff draft",
            project_root=project_root,
        )
        payload = _run_discussion_helper(
            "write-handoff-json",
            slug=slug,
            status=json.dumps(draft, ensure_ascii=False, separators=(",", ":")),
            expected_state_sha256=expected_state_sha256,
        )
    except (OSError, UnicodeError, ValueError, json.JSONDecodeError) as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc
    if json_output:
        print_json(payload, indent=2)
        return
    console.print(
        f"Prepared handoff for {slug}. Review digest: {payload.get('review_digest')}\n"
        f"Contract: {payload.get('json_path')}"
    )


@discussion_app.command("confirm-handoff")
def discussion_confirm_handoff(
    slug: str = typer.Argument(..., help="Discussion slug"),
    digest: str = typer.Option(
        ...,
        "--digest",
        help="Exact review digest confirmed by the user",
    ),
    json_output: bool = typer.Option(
        False,
        "--json",
        help="Print confirmation state as JSON",
    ),
):
    """Bind explicit user confirmation to the current reviewed handoff digest."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper(
        "confirm-handoff",
        slug=slug,
        status=digest.strip(),
    )
    if json_output:
        print_json(payload, indent=2)
        return
    console.print(
        f"Confirmed handoff revision for {slug}: {payload.get('review_digest')}"
    )


@discussion_app.command("mark-ready")
def discussion_mark_ready(
    slug: str = typer.Argument(..., help="Discussion slug"),
    json_output: bool = typer.Option(False, "--json", help="Print ready state as JSON"),
):
    """Mark only an exact, user-confirmed, validated handoff ready."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("mark-ready", slug=slug)
    if json_output:
        print_json(payload, indent=2)
        return
    discussion = payload.get("discussion", {})
    console.print(
        f"Discussion {discussion.get('slug')} is handoff-ready for "
        f"{discussion.get('handoff', {}).get('recommended_consumer', 'an eligible consumer')}."
    )


@discussion_app.command("close")
def discussion_close(
    slug: str = typer.Argument(..., help="Discussion slug or workspace directory name"),
    status: str = typer.Option(
        ...,
        "--status",
        help="Terminal discussion status (completed or abandoned)",
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print closed state as JSON"
    ),
):
    """Mark a discussion as closed in discussion-state.md."""
    status_value = status.strip().lower()
    if status_value not in {"completed", "abandoned"}:
        console.print("[red]Error:[/red] --status must be 'completed' or 'abandoned'")
        raise typer.Exit(1)

    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("close", slug=slug, status=status_value)
    discussion = payload.get("discussion", {})
    if json_output:
        print_json(payload, indent=2)
        return
    console.print(
        f"Closed discussion {discussion.get('slug')} with status {discussion.get('status')}."
    )


@discussion_app.command("mark-consumed")
def discussion_mark_consumed(
    slug: str = typer.Argument(..., help="Discussion slug or workspace directory name"),
    feature_dir: str = typer.Option(
        ...,
        "--feature-dir",
        help="Consumer workspace that bound the discussion handoff (legacy option name)",
    ),
    archive: bool = typer.Option(
        False, "--archive", help="Archive the consumed discussion after closing it"
    ),
    json_output: bool = typer.Option(
        False, "--json", help="Print consumption state as JSON"
    ),
):
    """Mark a handoff-ready discussion as consumed by its Quick or feature workspace."""
    consumed_by = feature_dir.strip()
    if not consumed_by:
        console.print("[red]Error:[/red] --feature-dir is required")
        raise typer.Exit(1)

    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("mark-consumed", slug=slug, status=consumed_by)
    discussion = payload.get("discussion", {})
    if archive:
        payload = _run_discussion_helper("archive", slug=slug)
        discussion = payload.get("discussion", {})
        if json_output:
            print_json(payload, indent=2)
            return
        console.print(
            f"Marked discussion {discussion.get('slug')} consumed by {consumed_by} and archived it."
        )
        return
    if json_output:
        print_json(payload, indent=2)
        return
    console.print(
        f"Marked discussion {discussion.get('slug')} consumed by {consumed_by}."
    )


@discussion_app.command("archive")
def discussion_archive(
    slug: str = typer.Argument(..., help="Discussion slug or workspace directory name"),
    json_output: bool = typer.Option(
        False, "--json", help="Print archived state as JSON"
    ),
):
    """Archive a closed discussion workspace."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_discussion_helper("archive", slug=slug)
    discussion = payload.get("discussion", {})
    if json_output:
        print_json(payload, indent=2)
        return
    console.print(
        f"Archived discussion {discussion.get('slug')} to {discussion.get('workspace_path')}."
    )


@quick_app.command("list")
def quick_list(
    all_tasks: bool = typer.Option(
        False, "--all", help="Include closed and archived quick tasks"
    ),
):
    """List tracked quick tasks."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_quick_helper("list", include_all=all_tasks)
    tasks = payload.get("tasks", [])
    if not tasks:
        console.print("No quick tasks found.")
        return
    _render_quick_task_table(tasks)


@quick_app.command("status")
def quick_status(
    quick_id: str = typer.Argument(
        ..., help="Quick task ID or workspace directory name"
    ),
):
    """Show STATUS.md-backed details for a quick task."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_quick_helper("status", quick_id=quick_id)
    task = payload.get("task")
    if not isinstance(task, dict):
        console.print("[red]Error:[/red] Quick task not found")
        raise typer.Exit(1)

    details = _labeled_grid(
        [
            ("ID", str(task.get("id", ""))),
            ("Title", str(task.get("title", ""))),
            ("Status", str(task.get("status", ""))),
            ("Current Focus", str(task.get("current_focus", ""))),
            ("Next Action", str(task.get("next_action", ""))),
            ("Workspace", str(task.get("workspace_path", ""))),
        ]
    )
    console.print(_cli_panel(details, title="Quick Status", border_style="cyan"))


@quick_app.command("resume")
def quick_resume(
    quick_id: str = typer.Argument(
        ..., help="Quick task ID or workspace directory name"
    ),
):
    """Print the current next action for a quick task."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_quick_helper("status", quick_id=quick_id)
    task = payload.get("task")
    if not isinstance(task, dict):
        console.print("[red]Error:[/red] Quick task not found")
        raise typer.Exit(1)

    console.print(f"Resume quick task {task.get('id')}: {task.get('next_action')}")
    console.print(f"Workspace: {task.get('workspace_path')}")


@quick_app.command("close")
def quick_close(
    quick_id: str = typer.Argument(
        ..., help="Quick task ID or workspace directory name"
    ),
    status: str = typer.Option(
        ...,
        "--status",
        help="Terminal quick task status (resolved or blocked)",
    ),
):
    """Mark a quick task as closed in STATUS.md."""
    status_value = status.strip().lower()
    if status_value not in {"resolved", "blocked"}:
        console.print("[red]Error:[/red] --status must be 'resolved' or 'blocked'")
        raise typer.Exit(1)

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = _run_quick_helper("close", quick_id=quick_id, status=status_value)
    task = payload.get("task", {})
    workspace_path = str(task.get("workspace_path", "")).strip()
    if workspace_path:
        auto_payload = capture_auto_learning(
            project_root,
            command_name="quick",
            workspace=Path(workspace_path),
        )
        if auto_payload["status"] == "captured":
            console.print(
                f"Auto-captured {len(auto_payload['captured'])} quick-task learning candidate(s)."
            )
    console.print(
        f"Closed quick task {task.get('id')} with status {task.get('status')}."
    )


@quick_app.command("archive")
def quick_archive(
    quick_id: str = typer.Argument(
        ..., help="Quick task ID or workspace directory name"
    ),
):
    """Archive a closed quick task workspace."""
    _require_spec_kit_plus_project(Path.cwd())
    payload = _run_quick_helper("archive", quick_id=quick_id)
    task = payload.get("task", {})
    console.print(
        f"Archived quick task {task.get('id')} to {task.get('workspace_path')}."
    )


@implement_app.command("validation-start")
def implement_validation_start(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    stage: str = typer.Option(..., "--stage", help="implement or review"),
    purpose: str = typer.Option(
        ..., "--purpose", help="baseline, convergence, or delivery"
    ),
    command: list[str] = typer.Option(
        ...,
        "--command",
        help="Validation command; repeat to record bounded shards in this gate attempt",
    ),
    task_id: list[str] = typer.Option(
        [], "--task-id", help="Covered task ID; repeat as needed"
    ),
    fingerprint: str | None = typer.Option(
        None,
        "--fingerprint",
        help="Implementation fingerprint; defaults to the current snapshot",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Reserve one attempt inside a shared Implement/Review validation gate."""
    from .review_runtime import implementation_snapshot_sha256
    from .validation_budget import ValidationBudgetError, reserve_validation_epoch

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    resolved_fingerprint = fingerprint or implementation_snapshot_sha256(
        project_root, resolved_feature_dir
    )
    try:
        payload = reserve_validation_epoch(
            project_root,
            resolved_feature_dir,
            stage=stage,
            purpose=purpose,
            fingerprint=resolved_fingerprint,
            commands=command,
            covered_task_ids=task_id,
        )
    except ValidationBudgetError as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Reserved shared validation {payload['run_id']} "
            f"attempt {payload['attempt_id']} "
            f"({payload['purpose']}, {payload['status']})."
        )


@implement_app.command("validation-finish")
def implement_validation_finish(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    run_id: str = typer.Option(..., "--run-id"),
    status: str = typer.Option(..., "--status", help="passed, failed, or interrupted"),
    failure_kind: str | None = typer.Option(
        None,
        "--failure-kind",
        help=(
            "For failed/interrupted attempts: assertion, verification, harness, "
            "environment, runner_timeout, runner_terminated, cancelled, or unknown"
        ),
    ),
    evidence_ref: list[str] = typer.Option(
        ..., "--evidence-ref", help="Evidence reference; repeat as needed"
    ),
    summary: str = typer.Option(..., "--summary"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Finish the active attempt in a shared logical validation gate."""
    from .validation_budget import ValidationBudgetError, complete_validation_epoch

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        payload = complete_validation_epoch(
            project_root,
            resolved_feature_dir,
            run_id=run_id,
            status=status,
            failure_kind=failure_kind,
            evidence_refs=evidence_ref,
            summary=summary,
        )
    except ValidationBudgetError as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Finished shared validation {payload['run_id']} "
            f"attempt {payload['attempt_id']}: {payload['status']}."
        )


@implement_app.command("validation-status")
def implement_validation_status(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Show the shared implement-to-review validation budget."""
    from .validation_budget import ValidationBudgetError, validation_budget_status

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        payload = validation_budget_status(project_root, resolved_feature_dir)
    except ValidationBudgetError as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Logical validation gates: {payload['used_epochs']}/{payload['max_epochs']} "
            f"opened ({payload['remaining_gate_slots']} unopened slots); "
            f"{payload['used_attempts']} attempt(s) recorded."
        )
        decision = payload.get("attempt_decision") or {}
        console.print(
            "Attempt decision: "
            f"{decision.get('action', 'unknown')} "
            f"({decision.get('reason_code', 'no-reason')})."
        )
        console.print(f"Next action: {payload['next_action']}")


def _emit_implement_task_payload(
    payload: dict[str, Any], output_format: TextJsonFormat, *, summary: str
) -> None:
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(summary)


@workflow_artifacts_app.command("lint")
def workflow_artifacts_lint(
    paths: list[Path] | None = typer.Option(
        None,
        "--path",
        help="Prompt/template path to scan; repeat for multiple paths",
    ),
    registry_path: Path = typer.Option(
        Path("templates/workflow-artifact-registry.json"),
        "--registry",
        help="Workflow artifact ownership registry",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Fail when a workflow prompt instructs direct artifact CRUD."""
    from .workflow_artifact_lint import (
        WorkflowArtifactRegistryError,
        default_workflow_artifact_scan_paths,
        load_workflow_artifact_registry,
        scan_workflow_artifact_instructions,
    )

    root = Path.cwd()
    selected = paths or default_workflow_artifact_scan_paths(root)
    resolved_registry = (
        registry_path if registry_path.is_absolute() else root / registry_path
    )
    try:
        registry = load_workflow_artifact_registry(resolved_registry)
        report = scan_workflow_artifact_instructions(selected, registry)
    except (WorkflowArtifactRegistryError, OSError, UnicodeError) as exc:
        payload = {"ok": False, "status": "error", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1)

    payload = report.to_payload()
    payload["registry"] = str(resolved_registry)
    payload["allowlist_count"] = len(registry.allowlist)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    elif report.ok:
        console.print(
            f"Workflow artifact ownership lint passed ({report.scanned_files} files, no exceptions)."
        )
    else:
        console.print(
            f"[red]Workflow artifact ownership lint failed:[/red] {len(report.violations)} violation(s)."
        )
        for item in report.violations:
            console.print(
                f"- {item.path}:{item.line_number} {item.operation} {item.artifact_hint}"
            )
    if not report.ok:
        raise typer.Exit(1)


def _fail_implement_task_runtime(exc: Exception, output_format: TextJsonFormat) -> None:
    payload = {"status": "blocked", "errors": [str(exc)]}
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(f"[red]Error:[/red] {exc}")
    raise typer.Exit(10)


def _task_authoring_object(
    raw: str, *, label: str, project_root: Path
) -> dict[str, Any]:
    """Load task authoring JSON from inline text, @path, or stdin '-'."""
    return resolve_agent_json_object(raw, project_root=project_root, label=label)


def _agent_json_object_input(
    *,
    input_json: str | None,
    label: str,
    project_root: Path,
) -> dict[str, Any]:
    """Load one bounded JSON object from inline text, @path, or stdin."""

    if input_json is None:
        raise ValueError(f"provide --input-json for {label}")
    return resolve_agent_json_object(
        input_json,
        project_root=project_root,
        label=label,
        max_bytes=MAX_AGENT_INPUT_BYTES,
    )


def _run_task_authoring(
    operation: Callable[[], dict[str, Any]],
    output_format: TextJsonFormat,
    *,
    summary: str,
) -> None:
    from .task_authoring import TaskAuthoringError

    try:
        payload = operation()
    except (TaskAuthoringError, OSError, UnicodeError, ValueError) as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(payload, output_format, summary=summary)


@tasks_app.command("build")
def tasks_build(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    definition_json: str = typer.Option(
        ...,
        "--definition-json",
        help="Semantic task-package JSON: inline, @path, or - for stdin",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Expand the fixed task schema and create task-index.json plus tasks.md."""
    from .task_authoring import build_task_package

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: build_task_package(
            project_root,
            feature_dir,
            _task_authoring_object(
                definition_json,
                label="definition_json",
                project_root=project_root,
            ),
        ),
        output_format,
        summary="Created a draft canonical task package.",
    )


@tasks_app.command("upsert")
def tasks_upsert(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_json: str = typer.Option(
        ...,
        "--task-json",
        help="Semantic task JSON: inline, @path, or - for stdin",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Add or replace one non-terminal task and rerender tasks.md atomically."""
    from .task_authoring import upsert_task

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: upsert_task(
            project_root,
            feature_dir,
            _task_authoring_object(
                task_json,
                label="task_json",
                project_root=project_root,
            ),
        ),
        output_format,
        summary="Updated the canonical task package.",
    )


@tasks_app.command("set-root")
def tasks_set_root(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    patch_json: str = typer.Option(
        ...,
        "--patch-json",
        help="Root-field patch JSON: inline, @path, or - for stdin (transition is CLI-owned)",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Patch registered task-index root fields and rerender tasks.md atomically."""
    from .task_authoring import set_task_root_fields

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: set_task_root_fields(
            project_root,
            feature_dir,
            _task_authoring_object(
                patch_json,
                label="patch_json",
                project_root=project_root,
            ),
        ),
        output_format,
        summary="Updated task-package root fields.",
    )


@tasks_app.command("remove")
def tasks_remove(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Remove one non-terminal, unreferenced task through the control plane."""
    from .task_authoring import remove_task

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: remove_task(project_root, feature_dir, task_id),
        output_format,
        summary=f"Removed {task_id.upper()} from the canonical task package.",
    )


@tasks_app.command("finalize")
def tasks_finalize(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Validate the task graph and atomically mark both projections ready."""
    from .task_authoring import finalize_task_package

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: finalize_task_package(project_root, feature_dir),
        output_format,
        summary="Finalized the canonical task package.",
    )


@tasks_app.command("handoff")
def tasks_handoff(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    target: str = typer.Option(..., "--target", help="tasks or implement"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Materialize a compact pointer-only handoff from a finalized task package."""
    from .task_authoring import write_task_handoff

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_task_authoring(
        lambda: write_task_handoff(
            project_root,
            feature_dir,
            target=target,
        ),
        output_format,
        summary=f"Created the task handoff for {target.strip().lower()}.",
    )


@implement_app.command("task-next")
def implement_task_next(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Return the next dependency-ready task without reading the full task index."""
    from .execution.task_runtime import TaskRuntimeError, next_task_decision

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = next_task_decision(project_root, feature_dir)
    except TaskRuntimeError as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=str(
            payload.get("recommended_next_action")
            or (
                f"Next task: {payload['task']['task_id']}"
                if payload.get("task") is not None
                else "No dependency-ready task remains."
            )
        ),
    )
    if payload.get("status") == "blocked":
        raise typer.Exit(10)


@implement_app.command("packet-compile")
def implement_packet_compile(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Compile and persist one canonical just-in-time worker packet."""
    from .execution.task_runtime import TaskRuntimeError, compile_task_packet

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = compile_task_packet(project_root, feature_dir, task_id)
    except (TaskRuntimeError, ValueError) as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=f"Compiled {payload['task_id']} packet at {payload['path']}.",
    )


@implement_app.command("task-start")
def implement_task_start(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    execution_mode: str = typer.Option(
        "leader-direct",
        "--execution-mode",
        help="leader-direct, delegated, or managed-team",
    ),
    packet_ref: str | None = typer.Option(None, "--packet-ref"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Start one task and atomically align lifecycle and compatibility state."""
    from .execution.task_runtime import TaskRuntimeError, start_task

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = start_task(
            project_root,
            feature_dir,
            task_id,
            execution_mode=execution_mode,
            packet_ref=packet_ref,
        )
    except TaskRuntimeError as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=f"Started {payload['task_id']} ({payload['task_status']}).",
    )


@implement_app.command("result-merge")
def implement_result_merge(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    result_json: str | None = typer.Option(
        None, "--result-json", help="WorkerTaskResult JSON: inline, @path, or - for stdin"
    ),
    result_file: Path | None = typer.Option(
        None,
        "--result-file",
        help="Compatibility input for an existing CLI-owned canonical result only",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Normalize one worker result and merge it into canonical task state."""
    from .execution.task_runtime import TaskRuntimeError, record_task_result

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    if (result_json is None) == (result_file is None):
        _fail_implement_task_runtime(
            ValueError("provide exactly one of --result-json or --result-file"),
            output_format,
        )
    try:
        raw_result: object = result_json
        if result_json is not None:
            raw_result = resolve_agent_text_input(
                result_json,
                project_root=project_root,
                label="result_json",
            )
        if result_file is not None:
            source = (
                result_file if result_file.is_absolute() else project_root / result_file
            ).resolve()
            feature = Path(feature_dir)
            if not feature.is_absolute():
                feature = project_root / feature
            feature = feature.resolve()
            managed_exact = feature / "worker-results" / f"{task_id.upper()}.json"
            managed_roots = (
                project_root / ".specify" / "teams" / "state" / "results",
                project_root / ".specify" / "worker-results",
            )
            if source != managed_exact and not any(
                source.suffix.lower() == ".json"
                and source.is_relative_to(root.resolve())
                for root in managed_roots
            ):
                _fail_implement_task_runtime(
                    ValueError(
                        "--result-file may reference only a CLI-owned canonical "
                        "worker-result artifact; pass new results inline with --result-json"
                    ),
                    output_format,
                )
            raw_result = source.read_text(encoding="utf-8")
        payload = record_task_result(project_root, feature_dir, task_id, raw_result)
    except (TaskRuntimeError, OSError, UnicodeError, ValueError) as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=f"Merged {payload['task_id']} result ({payload['worker_status']}).",
    )


@implement_app.command("task-accept")
def implement_task_accept(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Accept one validated task and atomically update every task projection."""
    from .execution.task_runtime import TaskRuntimeError, accept_task

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = accept_task(project_root, feature_dir, task_id)
    except TaskRuntimeError as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=f"Accepted {payload['task_id']}.",
    )


@implement_app.command("task-reopen")
def implement_task_reopen(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    task_id: str = typer.Option(..., "--task-id"),
    expected_task_revision: int = typer.Option(..., "--expected-task-revision"),
    expected_workflow_revision: int = typer.Option(
        ..., "--expected-workflow-revision"
    ),
    reason: str = typer.Option(..., "--reason"),
    evidence: list[str] = typer.Option(
        ..., "--evidence", help="Sanitized recovery evidence; repeat as needed"
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Reopen one stuck implemented task without mutating accepted siblings."""
    from .execution.task_runtime import TaskRuntimeError, reopen_task

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = reopen_task(
            project_root,
            feature_dir,
            task_id,
            expected_task_revision=expected_task_revision,
            expected_workflow_revision=expected_workflow_revision,
            reason=reason,
            evidence=evidence,
        )
    except (TaskRuntimeError, OSError, UnicodeError) as exc:
        _fail_implement_task_runtime(exc, output_format)
    _emit_implement_task_payload(
        payload,
        output_format,
        summary=f"Reopened {payload['task_id']} with immutable recovery history.",
    )


@implement_app.command("deferral-propose")
def implement_deferral_propose(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    input_json: str | None = typer.Option(
        None,
        "--input-json",
        help="JSON deferral proposal: inline, @path, or - for stdin",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Propose a scoped Implement-to-Review deferral without activating it."""
    from .implementation_deferrals import (
        ImplementationDeferralError,
        propose_implementation_deferral,
    )

    project_root = Path.cwd().resolve(strict=False)
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        proposal = _agent_json_object_input(
            input_json=input_json,
            label="deferral proposal",
            project_root=project_root,
        )
        payload = propose_implementation_deferral(
            project_root, resolved_feature_dir, proposal
        )
    except (
        ImplementationDeferralError,
        OSError,
        UnicodeError,
        json.JSONDecodeError,
        ValueError,
    ) as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Prepared {payload['deferral_id']} ({payload['proposal_sha256']}). "
            "It has no effect until the human confirms this exact digest."
        )


@implement_app.command("deferral-confirm")
def implement_deferral_confirm(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    deferral_id: str = typer.Option(..., "--deferral-id"),
    proposal_sha256: str = typer.Option(..., "--proposal-sha256"),
    confirmation_source: str = typer.Option(..., "--confirmation-source"),
    statement: str = typer.Option(
        ..., "--statement", help="Exact human confirmation statement"
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Confirm an exact deferral and transfer its unresolved scope to Review."""
    from .implementation_deferrals import (
        ImplementationDeferralError,
        confirm_implementation_deferral,
    )

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        payload = confirm_implementation_deferral(
            project_root,
            resolved_feature_dir,
            deferral_id=deferral_id,
            proposal_sha256=proposal_sha256,
            confirmation_source=confirmation_source,
            statement=statement,
        )
    except ImplementationDeferralError as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Confirmed {payload['deferral_id']} and transferred it to Review. "
            "No deferred check was marked passed."
        )


@implement_app.command("closeout")
def implement_closeout(
    feature_dir: str = typer.Option(
        ...,
        "--feature-dir",
        help="Feature directory containing workflow-state.md and implement-tracker.md",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Validate implementation closeout state and auto-capture learnings."""
    from .hooks.engine import run_quality_hook
    from .implement_audit import audit_implement_resume
    from .implementation_summary import (
        build_implementation_summary,
        implementation_closeout_blockers,
    )
    from .review_runtime import build_implementation_handoff
    from .workflow_runtime import show_workflow

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)

    hook_result = run_quality_hook(
        project_root,
        "workflow.session_state.validate",
        {"command_name": "implement", "feature_dir": str(resolved_feature_dir)},
    )
    if hook_result.status in {"blocked", "repairable-block"}:
        blockers = implementation_closeout_blockers(
            resolved_feature_dir,
            hook_errors=list(hook_result.errors),
        )
        payload = {
            "status": hook_result.status,
            "hook_result": hook_result.to_dict(),
            "feature_dir": str(resolved_feature_dir),
            "blockers": blockers,
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(
                "[red]Error:[/red] Implement closeout blocked by invalid session state."
            )
            for error in hook_result.errors:
                console.print(f"- {error}")
        raise typer.Exit(10)
    if hook_result.status == "error":
        payload = {
            "status": "error",
            "hook_result": hook_result.to_dict(),
            "feature_dir": str(resolved_feature_dir),
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(
                "[red]Error:[/red] Implement closeout validation failed unexpectedly."
            )
            for error in hook_result.errors:
                console.print(f"- {error}")
        raise typer.Exit(1)

    resume_audit = audit_implement_resume(project_root, resolved_feature_dir)
    if resume_audit["status"] in {"fail", "conflict"} or not resume_audit.get(
        "trusted_terminal_state", False
    ):
        blockers = implementation_closeout_blockers(
            resolved_feature_dir,
            resume_audit=resume_audit,
        )
        payload = {
            "status": "blocked",
            "feature_dir": str(resolved_feature_dir),
            "hook_result": hook_result.to_dict(),
            "resume_audit": resume_audit,
            "blockers": blockers,
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(
                "[red]Error:[/red] Implement closeout blocked by resume audit."
            )
            console.print(str(resume_audit["recommended_next_action"]))
            for gap in resume_audit.get("open_gaps", []):
                console.print(f"- {gap}")
        raise typer.Exit(10)

    def stop_for_workflow(payload: dict[str, Any]) -> None:
        data = payload.get("data")
        payload["data"] = {
            **(data if isinstance(data, dict) else {}),
            "feature_dir": str(resolved_feature_dir),
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {payload.get('summary')}")
        raise typer.Exit(10)

    try:
        workflow = show_workflow(resolved_feature_dir)["data"]
        workflow_revision = int(workflow["revision"])
        review_revision = workflow_revision + (
            2
            if workflow.get("stage") == "implement"
            and workflow.get("status") == "active"
            else 1
        )
    except WorkflowRuntimeError as exc:
        stop_for_workflow(exc.to_envelope())
    except (OSError, ValueError, KeyError, TypeError) as exc:
        stop_for_workflow(
            agent_envelope(
                "blocked",
                "Implementation closeout requires valid workflow runtime state.",
                data={
                    "error_code": "invalid-workflow-runtime",
                    "details": [f"{type(exc).__name__}: {exc}"],
                },
                blockers=[
                    {
                        "code": "invalid-workflow-runtime",
                        "owner": "agent",
                        "exact_next_action": (
                            "Repair workflow runtime state through specify-runtime, then "
                            "rerun implement closeout."
                        ),
                    }
                ],
                show_argv=[
                    "specify-runtime",
                    "workflow",
                    "show",
                    "--feature-dir",
                    str(resolved_feature_dir),
                    "--format",
                    "json",
                ],
            )
        )
    auto_payload = capture_auto_learning(
        project_root,
        command_name="implement",
        feature_dir=resolved_feature_dir,
    )
    summary_payload = build_implementation_summary(project_root, resolved_feature_dir)
    try:
        handoff_payload = build_implementation_handoff(
            project_root,
            resolved_feature_dir,
            source_revision=review_revision,
        )
    except WorkflowRuntimeError as exc:
        stop_for_workflow(exc.to_envelope())
    except ValueError as exc:
        payload = {
            "status": "blocked",
            "feature_dir": str(resolved_feature_dir),
            "hook_result": hook_result.to_dict(),
            "resume_audit": resume_audit,
            "auto_capture": auto_payload,
            "implementation_summary": summary_payload,
            "errors": [str(exc)],
            "next_command": "sp-tasks or spx-tasks",
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    payload = {
        "status": "ok",
        "feature_dir": str(resolved_feature_dir),
        "hook_result": hook_result.to_dict(),
        "resume_audit": resume_audit,
        "auto_capture": auto_payload,
        "implementation_summary": summary_payload,
        "implementation_handoff": handoff_payload,
        "next_command": "sp-review (Classic) or spx-review (Advanced)",
    }
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Feature Dir", str(resolved_feature_dir)),
        ("Session State", hook_result.status),
        ("Summary Report", str(summary_payload["report_path"])),
        ("Review Handoff", str(handoff_payload["path"])),
        ("Next Workflow", str(payload["next_command"])),
        ("Auto-Capture", auto_payload["status"]),
        ("Captured", str(len(auto_payload.get("captured", [])))),
    ]
    if auto_payload.get("reason"):
        rows.append(("Reason", str(auto_payload["reason"])))
    console.print(
        _cli_panel(_labeled_grid(rows), title="Implement Closeout", border_style="cyan")
    )


def _current_review_revision(feature_dir: Path, expected_revision: int | None) -> int:
    if expected_revision is not None:
        return expected_revision
    from .workflow_runtime import show_workflow

    workflow = show_workflow(feature_dir)["data"]
    return int(workflow["revision"])


@review_app.command("prepare")
def review_prepare(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    expected_revision: int | None = typer.Option(None, "--expected-revision"),
    restart_stale: bool = typer.Option(
        False,
        "--restart-stale",
        help="Archive stale Review state and start a fresh evidence cycle",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Prepare resumable system-review state from the implementation handoff."""
    from .review_runtime import ReviewRuntimeError, prepare_review

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    revision = _current_review_revision(resolved_feature_dir, expected_revision)
    try:
        payload = prepare_review(
            project_root,
            resolved_feature_dir,
            expected_revision=revision,
            restart_stale=restart_stale,
        )
    except ReviewRuntimeError as exc:
        payload = {
            "status": "blocked",
            "feature_dir": str(resolved_feature_dir),
            "errors": [str(exc)],
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            _cli_panel(
                _labeled_grid(
                    [
                        ("Feature Dir", str(resolved_feature_dir)),
                        (
                            "Review State",
                            str(resolved_feature_dir / "review-state.json"),
                        ),
                        ("Status", str(payload["data"]["status"])),
                    ]
                ),
                title="System Review Prepared",
                border_style="cyan",
            )
        )


@review_app.command("validate")
def review_validate(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    require_approved: bool = typer.Option(False, "--require-approved"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Validate review freshness, required journeys, findings, and evidence."""
    from .review_runtime import validate_review

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    payload = validate_review(project_root, resolved_feature_dir)
    if require_approved and (
        not isinstance(payload.get("state"), dict)
        or payload["state"].get("status") != "approved"
    ):
        payload["valid"] = False
        payload.setdefault("errors", []).append(
            "review status must be approved before closeout"
        )
    payload["status"] = "ok" if payload["valid"] else "blocked"
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    elif payload["valid"]:
        console.print("[green]System review state is valid and fresh.[/green]")
    else:
        console.print("[red]System review validation is blocked.[/red]")
        for error in payload["errors"]:
            console.print(f"- {error}")
    if not payload["valid"]:
        raise typer.Exit(10)


@review_app.command("exception-propose")
def review_exception_propose(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    input_json: str | None = typer.Option(
        None,
        "--input-json",
        help="JSON hardware exception proposal: inline, @path, or - for stdin",
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Propose a hardware-only Review exception without activating it."""
    from .review_runtime import ReviewRuntimeError, propose_review_exception

    project_root = Path.cwd().resolve(strict=False)
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        proposal = _agent_json_object_input(
            input_json=input_json,
            label="Review exception proposal",
            project_root=project_root,
        )
        payload = propose_review_exception(project_root, resolved_feature_dir, proposal)
    except (
        ReviewRuntimeError,
        OSError,
        UnicodeError,
        json.JSONDecodeError,
        ValueError,
    ) as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Prepared {payload['exception_id']} ({payload['proposal_sha256']}). "
            "It cannot waive a scenario until a human confirms this exact digest."
        )


@review_app.command("exception-confirm")
def review_exception_confirm(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    exception_id: str = typer.Option(..., "--exception-id"),
    proposal_sha256: str = typer.Option(..., "--proposal-sha256"),
    confirmation_source: str = typer.Option(..., "--confirmation-source"),
    statement: str = typer.Option(
        ..., "--statement", help="Exact human confirmation statement"
    ),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Confirm a hardware exception without claiming the skipped check passed."""
    from .review_runtime import ReviewRuntimeError, confirm_review_exception

    project_root = Path.cwd().resolve(strict=False)
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    try:
        payload = confirm_review_exception(
            project_root,
            resolved_feature_dir,
            exception_id=exception_id,
            proposal_sha256=proposal_sha256,
            confirmation_source=confirmation_source,
            statement=statement,
        )
    except ReviewRuntimeError as exc:
        payload = {"status": "blocked", "errors": [str(exc)]}
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            f"Confirmed {payload['exception_id']} as an explicit Review waiver. "
            "The affected check remains waived, never passed."
        )


@review_app.command("resume-audit")
def review_resume_audit(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Report the exact current review cursor and any stale or open gates."""
    from .review_runtime import validate_review

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    payload = validate_review(project_root, resolved_feature_dir)
    state = payload.get("state") if isinstance(payload.get("state"), dict) else {}
    result = {
        "status": "pass" if payload["valid"] else "continue",
        "feature_dir": str(resolved_feature_dir),
        "fresh": payload["fresh"],
        "cursor": state.get("cursor"),
        "review_status": state.get("status"),
        "open_gaps": payload["errors"],
    }
    if output_format.lower() == "json":
        print_json(result, indent=2)
    else:
        console.print(
            _cli_panel(
                _labeled_grid(
                    [
                        ("Status", str(result["status"])),
                        ("Fresh", str(result["fresh"])),
                        ("Cursor", str(result["cursor"] or "not recorded")),
                    ]
                ),
                title="System Review Resume Audit",
                border_style="cyan",
            )
        )


@review_app.command("closeout")
def review_closeout(
    feature_dir: str = typer.Option(..., "--feature-dir"),
    expected_revision: int | None = typer.Option(None, "--expected-revision"),
    output_format: TextJsonFormat = typer.Option(TextJsonFormat.text, "--format"),
):
    """Close fresh approved review evidence and prepare human acceptance."""
    import hashlib
    import json

    from .atomic_io import atomic_write_text
    from .human_acceptance import prepare_human_acceptance
    from .implementation_summary import build_implementation_summary
    from .review_runtime import ReviewRuntimeError, closeout_review, review_state_path

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    revision = _current_review_revision(resolved_feature_dir, expected_revision)
    try:
        runtime_payload = closeout_review(
            project_root,
            resolved_feature_dir,
            expected_revision=revision,
        )
    except ReviewRuntimeError as exc:
        payload = {
            "status": "blocked",
            "feature_dir": str(resolved_feature_dir),
            "errors": [str(exc)],
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(10)

    summary_payload = build_implementation_summary(project_root, resolved_feature_dir)
    summary_path = resolved_feature_dir / "implementation-summary.md"
    summary_digest = hashlib.sha256(summary_path.read_bytes()).hexdigest()
    state_path = review_state_path(resolved_feature_dir)
    state = json.loads(state_path.read_text(encoding="utf-8"))
    state.setdefault("final", {})["implementation_summary_sha256"] = summary_digest
    atomic_write_text(
        state_path, json.dumps(state, ensure_ascii=False, indent=2) + "\n"
    )
    acceptance_payload = prepare_human_acceptance(project_root, resolved_feature_dir)
    if acceptance_payload.get("status") in {"blocked", "conflict", "stale"}:
        payload = {
            "status": "blocked",
            "feature_dir": str(resolved_feature_dir),
            "review": runtime_payload,
            "implementation_summary": summary_payload,
            "human_acceptance": acceptance_payload,
        }
        if output_format.lower() == "json":
            print_json(payload, indent=2)
        else:
            console.print("[red]Human acceptance preparation is blocked.[/red]")
        raise typer.Exit(10)
    payload = {
        **runtime_payload,
        "implementation_summary": summary_payload,
        "human_acceptance": acceptance_payload,
    }
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            _cli_panel(
                _labeled_grid(
                    [
                        ("Review State", str(state_path)),
                        ("Summary", str(summary_path)),
                        ("Acceptance", str(acceptance_payload["state_path"])),
                        ("Next Workflow", "sp-accept or spx-accept"),
                    ]
                ),
                title="System Review Closeout",
                border_style="cyan",
            )
        )


def _resolve_feature_dir(project_root: Path, feature_dir: str) -> Path:
    root = project_root.resolve(strict=False)
    candidate = Path(feature_dir)
    resolved = (
        candidate.resolve(strict=False)
        if candidate.is_absolute()
        else (root / candidate).resolve(strict=False)
    )
    try:
        relative = resolved.relative_to(root)
    except ValueError as exc:
        raise typer.BadParameter(
            "must stay inside the current project", param_hint="--feature-dir"
        ) from exc
    if not relative.parts:
        raise typer.BadParameter(
            "must identify a directory below the project root",
            param_hint="--feature-dir",
        )
    return resolved


@accept_app.command("prepare")
def accept_prepare(
    feature_dir: str = typer.Option(
        ..., "--feature-dir", help="Completed feature directory"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Create or freshness-check the durable human acceptance state."""
    from .human_acceptance import (
        acceptance_closeout_blockers,
        prepare_human_acceptance,
    )

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    payload = prepare_human_acceptance(project_root, resolved_feature_dir)
    if payload["status"] in {"blocked", "conflict"}:
        payload["blockers"] = acceptance_closeout_blockers(
            resolved_feature_dir,
            acceptance=payload,
        )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    else:
        console.print(
            _cli_panel(
                _labeled_grid(
                    [
                        ("Status", str(payload["status"])),
                        ("Acceptance State", str(payload["state_path"])),
                        ("Next Workflow", str(payload["next_command"])),
                    ]
                ),
                title="Human Acceptance",
                border_style="cyan",
            )
        )
    if payload["status"] in {"blocked", "conflict"}:
        raise typer.Exit(10)


@accept_app.command("route-repair")
def accept_route_repair(
    feature_dir: str = typer.Option(..., "--feature-dir", help="Feature directory"),
    finding_id: str = typer.Option(
        ..., "--finding-id", help="Open acceptance finding ID"
    ),
    route: str = typer.Option(
        ...,
        "--route",
        help="Recorded Review-first repair route: sp-review or spx-review",
    ),
    expected_revision: int = typer.Option(
        ..., "--expected-revision", help="Current accept workflow revision"
    ),
    evidence: list[str] = typer.Option(
        ...,
        "--evidence",
        help="Sanitized evidence authorizing this repair handoff; repeat as needed",
    ),
    output_format: str = AGENT_JSON_FORMAT_OPTION,
) -> None:
    """Invalidate a failed verdict and reopen its deterministic repair stage."""

    from .human_acceptance import route_human_acceptance_repair

    _require_agent_json_format(output_format)
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _run_agent_operation(
        lambda: route_human_acceptance_repair(
            project_root,
            _resolve_workflow_feature_dir(feature_dir),
            route=route,
            finding_id=finding_id,
            expected_revision=expected_revision,
            evidence=evidence,
        )
    )


@accept_app.command("validate")
def accept_validate(
    feature_dir: str = typer.Option(
        ..., "--feature-dir", help="Feature directory containing human-acceptance.json"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Validate human acceptance shape, freshness, cursor, and verdict rules."""
    from .human_acceptance import validate_human_acceptance

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = validate_human_acceptance(
        project_root, _resolve_feature_dir(project_root, feature_dir)
    )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    elif payload["valid"]:
        console.print(
            f"Human acceptance state is valid with status {payload['status']}: "
            f"{payload['state_path']}"
        )
    else:
        console.print("[red]Human acceptance validation failed:[/red]")
        for error in payload["errors"]:
            console.print(f"- {error}")
    if not payload["valid"]:
        raise typer.Exit(1)


@accept_app.command("closeout")
def accept_closeout(
    feature_dir: str = typer.Option(
        ...,
        "--feature-dir",
        help="Feature directory containing accepted human-acceptance.json",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Require explicit, fresh human acceptance and valid acceptance phase state."""
    from .hooks.engine import run_quality_hook
    from .human_acceptance import (
        acceptance_closeout_blockers,
        validate_human_acceptance,
    )

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)
    exact_show_argv = [
        "specify-runtime",
        "workflow",
        "show",
        "--feature-dir",
        str(resolved_feature_dir),
        "--format",
        "json",
    ]
    acceptance: dict[str, Any] | None = None
    hook_result = None
    try:
        shown = show_workflow(resolved_feature_dir)
    except WorkflowRuntimeError as exc:
        # Runtime blockers and terminal-evidence drift are authoritative. Do not
        # reinterpret their owner from the mutable acceptance artifact.
        payload = exc.to_envelope()
    else:
        workflow = shown["data"]
        workflow_stage = workflow.get("stage")
        workflow_status = workflow.get("status")
        if shown["status"] == "blocked" or workflow_status == "blocked":
            payload = shown
        elif workflow_stage == "accept" and workflow_status == "completed":
            payload = agent_envelope(
                "ok",
                "Human acceptance and terminal workflow closeout are already complete.",
                data={
                    "feature_dir": str(resolved_feature_dir),
                    "workflow": workflow,
                    "already_completed": True,
                },
                show_argv=exact_show_argv,
                next_argv=[],
            )
        elif workflow_stage != "accept" or workflow_status != "active":
            payload = agent_envelope(
                "blocked",
                "The workflow runtime is not active at accept.",
                data={
                    "error_code": "invalid-acceptance-runtime",
                    "feature_dir": str(resolved_feature_dir),
                    "workflow": workflow,
                },
                blockers=acceptance_closeout_blockers(
                    resolved_feature_dir,
                    runtime=shown,
                ),
                show_argv=shown["show_argv"] or exact_show_argv,
                next_argv=[],
            )
        else:
            acceptance = validate_human_acceptance(
                project_root,
                resolved_feature_dir,
                require_accepted=True,
            )
            hook_result = run_quality_hook(
                project_root,
                "workflow.state.validate",
                {"command_name": "accept", "feature_dir": str(resolved_feature_dir)},
            )
            hook_passed = hook_result.status in {"ok", "warn", "repaired"}
            common_data = {
                "feature_dir": str(resolved_feature_dir),
                "human_acceptance": acceptance,
                "hook_result": hook_result.to_dict(),
            }
            if acceptance["valid"] and hook_passed:
                revision = int(workflow["revision"])
                payload = agent_envelope(
                    "ok",
                    "Human product acceptance is complete and ready for terminal workflow closeout.",
                    data=common_data,
                    show_argv=exact_show_argv,
                    next_argv=[
                        "specify-runtime",
                        "workflow",
                        "closeout",
                        "--feature-dir",
                        str(resolved_feature_dir),
                        "--expected-revision",
                        str(revision),
                        "--format",
                        "json",
                    ],
                )
            else:
                status = "error" if hook_result.status == "error" else "blocked"
                payload = agent_envelope(
                    status,
                    (
                        "Human acceptance closeout validation failed unexpectedly."
                        if status == "error"
                        else "Human product acceptance is not ready for closeout."
                    ),
                    data=common_data,
                    blockers=acceptance_closeout_blockers(
                        resolved_feature_dir,
                        acceptance=acceptance,
                        hook_errors=(
                            list(hook_result.errors)
                            if hook_result.status in {"blocked", "repairable-block"}
                            else []
                        ),
                    ),
                    next_argv=[],
                )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
    elif payload["status"] == "ok":
        state_path = (
            acceptance.get("state_path")
            if isinstance(acceptance, dict)
            else resolved_feature_dir / "human-acceptance.json"
        )
        console.print(f"Human product acceptance is complete: {state_path}")
    else:
        console.print("[red]Human acceptance closeout is blocked.[/red]")
        errors = [
            *(
                list(acceptance.get("errors") or [])
                if isinstance(acceptance, dict)
                else []
            ),
            *(list(hook_result.errors) if hook_result is not None else []),
        ]
        for error in errors:
            console.print(f"- {error}")
    exit_code = classify_exit(payload)
    if exit_code:
        raise typer.Exit(exit_code)


@implement_app.command("resume-audit")
def implement_resume_audit(
    feature_dir: str = typer.Option(
        ...,
        "--feature-dir",
        help="Feature directory containing tasks.md and implement-tracker.md",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Audit terminal-looking implementation state before trusting resume completion."""
    from .implement_audit import audit_implement_resume
    from .implementation_summary import implementation_closeout_blockers

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    resolved_feature_dir = _resolve_feature_dir(project_root, feature_dir)

    payload = audit_implement_resume(project_root, resolved_feature_dir)
    audit_failed = payload["status"] in {"fail", "conflict"}
    if audit_failed:
        payload["blockers"] = implementation_closeout_blockers(
            resolved_feature_dir,
            resume_audit=payload,
        )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        if audit_failed:
            raise typer.Exit(10)
        return

    rows = [
        ("Feature Dir", str(resolved_feature_dir)),
        ("Audit Status", str(payload["status"])),
        ("Classification", str(payload["resume_classification"])),
        ("Trusted Terminal State", str(payload["trusted_terminal_state"]).lower()),
        ("Recommended Status", str(payload["recommended_tracker_status"])),
        ("Next Action", str(payload["recommended_next_action"])),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Implement Resume Audit", border_style="cyan"
        )
    )
    for gap in payload.get("open_gaps", []):
        console.print(f"- {gap}")
    if audit_failed:
        raise typer.Exit(10)


@learning_app.command("ensure")
def learning_ensure_command(
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
    include_runtime: bool = typer.Option(
        True,
        "--runtime/--no-runtime",
        help="Also create runtime learning files under .planning/learnings/",
    ),
):
    """Ensure passive project learning files exist."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    paths = ensure_learning_files(project_root, include_runtime=include_runtime)
    payload = learning_status_payload(project_root, include_runtime=include_runtime)
    payload["paths"] = paths.to_dict()
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Project Rules", f"[dim]{payload['paths']['project_rules']}[/dim]"),
        ("Confirmed Learning", f"[dim]{payload['paths']['confirmed_learnings']}[/dim]"),
        ("Learning Index", f"[dim]{payload['paths']['learning_index']}[/dim]"),
    ]
    if include_runtime:
        rows.extend(
            [
                ("Candidates", f"[dim]{payload['paths']['candidates']}[/dim]"),
                ("Review", f"[dim]{payload['paths']['review']}[/dim]"),
            ]
        )
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Files", border_style="cyan"
        )
    )


@learning_app.command("status")
def learning_status_command(
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Inspect passive project learning file state without mutating it."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = learning_status_payload(project_root)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        (
            "Project Rules",
            "present" if payload["exists"]["project_rules"] else "missing",
        ),
        (
            "Confirmed Learning",
            "present" if payload["exists"]["confirmed_learnings"] else "missing",
        ),
        (
            "Learning Index",
            "present" if payload["exists"]["learning_index"] else "missing",
        ),
        ("Candidates", "present" if payload["exists"]["candidates"] else "missing"),
        ("Review", "present" if payload["exists"]["review"] else "missing"),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Status", border_style="cyan"
        )
    )


@learning_app.command("start")
def learning_start_command(
    command_name: str = typer.Option(
        ...,
        "--command",
        help="Workflow command name, for example specify or sp-implement",
    ),
    context: list[str] | None = typer.Option(
        None,
        "--context",
        help="Repeatable live task facet, for example operation_owner=ArchiveFlow",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Read compact relevant Learning context for a workflow start."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        task_context = parse_learning_task_context(context)
        payload = start_learning_session(
            project_root,
            command_name=command_name,
            task_context=task_context,
        )
    except ValueError as exc:
        raise typer.BadParameter(str(exc), param_hint="--context") from exc
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Command", payload["command"]),
        ("Policy", payload["policy"]),
        ("Relevant Summaries", str(len(payload["items"]))),
        ("Promotion Ready", str(len(payload["promotion_ready"]))),
        ("Needs Confirmation", str(len(payload["needs_confirmation"]))),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Start", border_style="cyan"
        )
    )
    for item in payload["items"]:
        console.print(f"- [bold]{item['ref']}[/bold]: {item['summary']}")


@learning_app.command("list")
def learning_list_command(
    command_name: str | None = typer.Option(
        None, "--command", help="Optional SP or SPX workflow relevance filter"
    ),
    learning_type: str | None = typer.Option(
        None, "--type", help="Optional learning type filter"
    ),
    status: str | None = typer.Option(
        None, "--status", help="Optional lifecycle status filter"
    ),
    query: str | None = typer.Option(
        None, "--query", help="Optional case-insensitive summary/trigger search"
    ),
    context: list[str] | None = typer.Option(
        None,
        "--context",
        help="Repeatable live task facet, for example operation_owner=ArchiveFlow",
    ),
    cursor: int = typer.Option(
        0, "--cursor", min=0, help="Zero-based pagination cursor"
    ),
    limit: int = typer.Option(
        50, "--limit", min=1, max=200, help="Maximum compact summaries to return"
    ),
    all_items: bool = typer.Option(
        False, "--all", help="Return all matching summaries without pagination"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """List compact Learning summaries; use show to expand one record."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        task_context = parse_learning_task_context(context)
        payload = list_learning_summaries(
            project_root,
            command_name=command_name,
            learning_type=learning_type,
            status=status,
            query=query,
            task_context=task_context,
            cursor=cursor,
            limit=limit,
            include_all=all_items,
        )
    except ValueError as exc:
        raise typer.BadParameter(str(exc)) from exc
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    page = payload["pagination"]
    rows = [
        ("Matched", str(page["total"])),
        ("Returned", str(page["returned"])),
        ("Next Cursor", str(page["next_cursor"] or "none")),
    ]
    if payload.get("command"):
        rows.insert(0, ("Command", str(payload["command"])))
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Summaries", border_style="cyan"
        )
    )
    for item in payload["items"]:
        console.print(f"- [bold]{item['ref']}[/bold]: {item['summary']}")


@learning_app.command("show")
def learning_show_command(
    learning_ref: str = typer.Option(
        ..., "--ref", help="Learning recurrence key or stable learning id"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Expand one Learning into agent-oriented guidance and evidence."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        payload = show_learning_detail(project_root, learning_ref=learning_ref)
    except ValueError as exc:
        raise typer.BadParameter(str(exc), param_hint="--ref") from exc
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Ref", payload["ref"]),
        ("Status", payload["status"]),
        ("Type", payload["type"]),
        ("Summary", payload["summary"]),
        ("Action", payload["guidance"]["action"]),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Detail", border_style="cyan"
        )
    )


@learning_app.command("capture")
def learning_capture_command(
    command_name: str = typer.Option(
        ...,
        "--command",
        help="Workflow command name, for example specify or sp-implement",
    ),
    learning_type: str = typer.Option(..., "--type", help="Learning type"),
    summary: str = typer.Option(..., "--summary", help="One-line learning summary"),
    evidence: str = typer.Option(
        ..., "--evidence", help="Supporting evidence or context"
    ),
    recurrence_key: str | None = typer.Option(
        None, "--recurrence-key", help="Stable deduplication key"
    ),
    signal_strength: str = typer.Option(
        "medium", "--signal", help="Signal strength: low, medium, or high"
    ),
    applies_to: list[str] | None = typer.Option(
        None, "--applies-to", help="Commands this learning should influence"
    ),
    default_scope: str | None = typer.Option(
        None, "--scope", help="Default sharing scope label"
    ),
    confirm: bool = typer.Option(
        False,
        "--confirm",
        help="Promote directly into project learnings instead of leaving as a candidate",
    ),
    pain_score: int | None = typer.Option(
        None, "--pain-score", help="Workflow friction score that triggered capture"
    ),
    false_starts: list[str] | None = typer.Option(
        None, "--false-start", help="Misleading first attempts or false leads"
    ),
    rejected_paths: list[str] | None = typer.Option(
        None, "--rejected-path", help="Rejected diagnosis or implementation paths"
    ),
    decisive_signal: str | None = typer.Option(
        None, "--decisive-signal", help="Evidence that made the learning clear"
    ),
    root_cause_family: str | None = typer.Option(
        None, "--root-cause-family", help="Stable root-cause family label"
    ),
    injection_targets: list[str] | None = typer.Option(
        None,
        "--injection-target",
        help="Workflow, document, or rule surface that should receive the learning",
    ),
    promotion_hint: str | None = typer.Option(
        None, "--promotion-hint", help="When or how this candidate should be promoted"
    ),
    problem: str | None = typer.Option(
        None, "--problem", help="Failure mode or situation this learning addresses"
    ),
    recommended_action: str | None = typer.Option(
        None, "--action", help="Imperative action a future agent should take"
    ),
    avoid: list[str] | None = typer.Option(
        None, "--avoid", help="Action or path a future agent should avoid"
    ),
    trigger_signals: list[str] | None = typer.Option(
        None, "--trigger", help="Observable signal that should activate this learning"
    ),
    success_criteria: list[str] | None = typer.Option(
        None, "--success", help="Observable condition proving the guidance worked"
    ),
    exceptions: list[str] | None = typer.Option(
        None, "--exception", help="Condition where this learning should not be applied"
    ),
    context: list[str] | None = typer.Option(
        None,
        "--context",
        help="Repeatable structured facet, for example operation_owner=ArchiveFlow",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Capture a passive learning observation for the current workflow."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    try:
        learning_facets = parse_learning_task_context(context)
    except ValueError as exc:
        raise typer.BadParameter(str(exc), param_hint="--context") from exc
    payload = capture_learning(
        project_root,
        command_name=command_name,
        learning_type=learning_type,
        summary=summary,
        evidence=evidence,
        recurrence_key=recurrence_key,
        signal_strength=signal_strength,
        applies_to=applies_to,
        default_scope=default_scope,
        confirm=confirm,
        pain_score=pain_score,
        false_starts=false_starts,
        rejected_paths=rejected_paths,
        decisive_signal=decisive_signal,
        root_cause_family=root_cause_family,
        injection_targets=injection_targets,
        promotion_hint=promotion_hint,
        problem=problem,
        recommended_action=recommended_action,
        avoid=avoid,
        trigger_signals=trigger_signals,
        success_criteria=success_criteria,
        exceptions=exceptions,
        facets=learning_facets,
    )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    entry = payload["entry"]
    rows = [
        ("Status", payload["status"]),
        ("Summary", entry["summary"]),
        ("Recurrence Key", entry["recurrence_key"]),
        ("Signal", entry["signal_strength"]),
        ("Needs Confirmation", "true" if payload["needs_confirmation"] else "false"),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Capture", border_style="cyan"
        )
    )


def _run_learning_capture_auto(
    *,
    command_name: str,
    feature_dir: str | None,
    workspace: str | None,
    session_file: str | None,
    dry_run: bool,
    output_format: str,
) -> None:
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = capture_auto_learning(
        project_root,
        command_name=command_name,
        feature_dir=Path(feature_dir) if feature_dir else None,
        workspace=Path(workspace) if workspace else None,
        session_file=Path(session_file) if session_file else None,
        dry_run=dry_run,
    )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Status", payload["status"]),
        ("Command", payload["command"]),
        ("Mode", "dry-run" if dry_run else "capture"),
        ("Captured", str(len(payload.get("captured", [])))),
        ("Source", str(payload.get("source_path", ""))),
    ]
    if payload.get("reason"):
        rows.append(("Reason", str(payload["reason"])))
    console.print(
        _cli_panel(
            _labeled_grid(rows),
            title="Project Learning Auto-Capture",
            border_style="cyan",
        )
    )


def learning_capture_auto_cli_command(
    command_name: str = typer.Option(
        ...,
        "--command",
        help="Workflow command name, for example plan, test, implement, quick, or debug",
    ),
    feature_dir: str | None = typer.Option(
        None,
        "--feature-dir",
        help="Feature directory containing workflow-state.md and/or implement-tracker.md",
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace containing STATUS.md"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session markdown file"
    ),
    dry_run: bool = typer.Option(
        False,
        "--dry-run",
        help="Preview sanitized capture decisions without writing Learning state",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Auto-capture learning candidates from workflow state files."""
    _run_learning_capture_auto(
        command_name=command_name,
        feature_dir=feature_dir,
        workspace=workspace,
        session_file=session_file,
        dry_run=dry_run,
        output_format=output_format,
    )


learning_app.command(name="capture-auto")(learning_capture_auto_cli_command)


@learning_app.command("promote")
def learning_promote_command(
    recurrence_key: str = typer.Option(
        ..., "--recurrence-key", help="Stable learning recurrence key"
    ),
    target: str = typer.Option(
        ..., "--target", help="Promotion target: learning or rule"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Promote a passive learning into shared project memory."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = promote_learning(
        project_root,
        recurrence_key=recurrence_key,
        target=target,
    )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    entry = payload["entry"]
    rows = [
        ("Status", payload["status"]),
        ("Summary", entry["summary"]),
        ("Recurrence Key", entry["recurrence_key"]),
        ("Applies To", ", ".join(entry["applies_to"])),
    ]
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Promotion", border_style="cyan"
        )
    )


@learning_app.command("aggregate")
def learning_aggregate_command(
    command_name: str | None = typer.Option(
        None,
        "--command",
        help="Optional workflow command filter, for example plan or sp-implement",
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
    write_report: bool = typer.Option(
        False,
        "--write-report",
        help="Also write a markdown report under .planning/learnings/reports/",
    ),
    stale_after_days: int = typer.Option(
        90,
        "--stale-after-days",
        help="Mark inactive patterns as stale after this many days",
    ),
):
    """Aggregate passive project learnings into a promotion-oriented report."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = aggregate_learning_state(
        project_root,
        command_name=command_name,
        stale_after_days=stale_after_days,
    )
    if write_report:
        payload["report_path"] = str(
            write_learning_aggregate_report(project_root, payload)
        )
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return

    rows = [
        ("Patterns", str(payload["counts"]["patterns"])),
        ("Promotion Ready", str(payload["counts"]["promotion_ready"])),
        ("Approaching", str(payload["counts"]["approaching_threshold"])),
        ("Stale", str(payload["counts"]["stale"])),
    ]
    if "report_path" in payload:
        rows.append(("Report", f"[dim]{payload['report_path']}[/dim]"))
    console.print(
        _cli_panel(
            _labeled_grid(rows), title="Project Learning Aggregate", border_style="cyan"
        )
    )


@eval_app.command("create")
def eval_create_command(
    recurrence_key: str = typer.Option(
        ..., "--recurrence-key", help="Stable recurrence key or eval subject id"
    ),
    summary: str | None = typer.Option(None, "--summary", help="One-line eval summary"),
    verification_method: str | None = typer.Option(
        None,
        "--verification-method",
        help="Verification method: file-check, rule-check, grep-check, or command-check",
    ),
    target: str | None = typer.Option(
        None, "--target", help="Target file path or glob"
    ),
    contains: str | None = typer.Option(
        None, "--contains", help="String that must exist for rule-check"
    ),
    pattern: str | None = typer.Option(
        None, "--pattern", help="Regex pattern for grep-check"
    ),
    command: str | None = typer.Option(
        None, "--command", help="Command for command-check"
    ),
    expect: str | None = typer.Option(
        None, "--expect", help="Expected result such as found, exists, pass, or fail"
    ),
    recovery_action: str = typer.Option(
        "", "--recovery-action", help="What to do if the eval fails"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Create a durable eval case under .specify/evals/."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = create_eval_case(
        project_root,
        recurrence_key=recurrence_key,
        summary=summary,
        verification_method=verification_method,
        target=target,
        contains=contains,
        pattern=pattern,
        command=command,
        expect=expect,
        recovery_action=recovery_action,
    )
    response = {
        "case": payload["case"].to_payload(),
        "case_path": str(payload["case_path"]),
        "paths": payload["paths"].to_dict(),
    }
    if output_format.lower() == "json":
        print_json(response, indent=2)
        return
    rows = [
        ("Eval Id", response["case"]["id"]),
        ("Recurrence Key", response["case"]["recurrence_key"]),
        ("Method", response["case"]["verification_method"]),
        ("Case File", f"[dim]{response['case_path']}[/dim]"),
    ]
    console.print(
        _cli_panel(_labeled_grid(rows), title="Eval Created", border_style="cyan")
    )


@eval_app.command("status")
def eval_status_command(
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Inspect the durable eval store without mutating it."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = eval_status_payload(project_root)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return
    rows = [
        ("Cases", str(payload["counts"]["cases"])),
        ("Passed", str(payload["counts"]["passed"])),
        ("Failed", str(payload["counts"]["failed"])),
        ("Skipped", str(payload["counts"]["skipped"])),
        ("Pending", str(payload["counts"]["pending"])),
    ]
    console.print(
        _cli_panel(_labeled_grid(rows), title="Eval Status", border_style="cyan")
    )


@eval_app.command("run")
def eval_run_command(
    recurrence_key: str | None = typer.Option(
        None, "--recurrence-key", help="Optional recurrence key filter"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text, "--format", help="Output format: text or json"
    ),
):
    """Run durable eval cases and update their last_result state."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    payload = run_eval_suite(project_root, recurrence_key=recurrence_key)
    if output_format.lower() == "json":
        print_json(payload, indent=2)
        return
    rows = [
        ("Total", str(payload["counts"]["total"])),
        ("Passed", str(payload["counts"]["passed"])),
        ("Failed", str(payload["counts"]["failed"])),
        ("Skipped", str(payload["counts"]["skipped"])),
    ]
    console.print(
        _cli_panel(_labeled_grid(rows), title="Eval Run", border_style="cyan")
    )


def check_tool(tool: str, tracker: StepTracker = None) -> bool:
    """Check if a tool is installed. Optionally update tracker.

    Args:
        tool: Name of the tool to check
        tracker: Optional StepTracker to update with results

    Returns:
        True if tool is found, False otherwise
    """
    # Special handling for Claude CLI local installs
    # See: https://github.com/github/spec-kit/issues/123
    # See: https://github.com/github/spec-kit/issues/550
    # Claude Code can be installed in two local paths:
    #   1. ~/.claude/local/claude          (after `claude migrate-installer`)
    #   2. ~/.claude/local/node_modules/.bin/claude  (npm-local install, e.g. via nvm)
    # Neither path may be on the system PATH, so we check them explicitly.
    if tool == "claude":
        if CLAUDE_LOCAL_PATH.is_file() or CLAUDE_NPM_LOCAL_PATH.is_file():
            if tracker:
                tracker.complete(tool, "available")
            return True

    if tool == "grok":
        if GROK_LOCAL_PATH.is_file() or GROK_LOCAL_PATH_WINDOWS.is_file():
            if tracker:
                tracker.complete(tool, "available")
            return True

    if tool == "kiro-cli":
        # Kiro currently supports both executable names. Prefer kiro-cli and
        # accept kiro as a compatibility fallback.
        found = shutil.which("kiro-cli") is not None or shutil.which("kiro") is not None
    else:
        found = shutil.which(tool) is not None

    if tracker:
        if found:
            tracker.complete(tool, "available")
        else:
            tracker.error(tool, "not found")

    return found


def is_git_repo(path: Path = None) -> bool:
    """Check if the specified path is inside a git repository."""
    if path is None:
        path = Path.cwd()

    if not path.is_dir():
        return False

    try:
        # Use git command to check if inside a work tree
        subprocess.run(
            ["git", "rev-parse", "--is-inside-work-tree"],
            check=True,
            capture_output=True,
            cwd=path,
        )
        return True
    except (subprocess.CalledProcessError, FileNotFoundError):
        return False


def init_git_repo(
    project_path: Path, quiet: bool = False
) -> Tuple[bool, Optional[str]]:
    """Initialize a git repository in the specified path.

    Args:
        project_path: Path to initialize git repository in
        quiet: if True suppress console output (tracker handles status)

    Returns:
        Tuple of (success: bool, error_message: Optional[str])
    """
    try:
        original_cwd = Path.cwd()
        os.chdir(project_path)
        if not quiet:
            console.print("[cyan]Initializing git repository...[/cyan]")
        subprocess.run(
            ["git", "init"],
            check=True,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        subprocess.run(
            ["git", "add", "."],
            check=True,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        subprocess.run(
            ["git", "commit", "-m", "Initial commit from Specify template"],
            check=True,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        if not quiet:
            console.print("[green]✓[/green] Git repository initialized")
        return True, None

    except subprocess.CalledProcessError as e:
        error_msg = f"Command: {' '.join(e.cmd)}\nExit code: {e.returncode}"
        if e.stderr:
            error_msg += f"\nError: {e.stderr.strip()}"
        elif e.stdout:
            error_msg += f"\nOutput: {e.stdout.strip()}"

        if not quiet:
            console.print(f"[red]Error initializing git repository:[/red] {e}")
        return False, error_msg
    finally:
        os.chdir(original_cwd)


def handle_vscode_settings(
    sub_item, dest_file, rel_path, verbose=False, tracker=None
) -> None:
    """Handle merging or copying of .vscode/settings.json files.

    Note: when merge produces changes, rewritten output is normalized JSON and
    existing JSONC comments/trailing commas are not preserved.
    """

    def log(message, color="green"):
        if verbose and not tracker:
            console.print(f"[{color}]{message}[/] {rel_path}")

    def atomic_write_json(target_file: Path, payload: dict[str, Any]) -> None:
        """Atomically write JSON while preserving existing mode bits when possible."""
        temp_path: Optional[Path] = None
        try:
            with tempfile.NamedTemporaryFile(
                mode="w",
                encoding="utf-8",
                dir=target_file.parent,
                prefix=f"{target_file.name}.",
                suffix=".tmp",
                delete=False,
            ) as f:
                temp_path = Path(f.name)
                json.dump(payload, f, indent=4)
                f.write("\n")

            if target_file.exists():
                try:
                    existing_stat = target_file.stat()
                    os.chmod(temp_path, stat.S_IMODE(existing_stat.st_mode))
                    if hasattr(os, "chown"):
                        try:
                            os.chown(
                                temp_path, existing_stat.st_uid, existing_stat.st_gid
                            )
                        except PermissionError:
                            # Best-effort owner/group preservation without requiring elevated privileges.
                            pass
                except OSError:
                    # Best-effort metadata preservation; data safety is prioritized.
                    pass

            os.replace(temp_path, target_file)
        except Exception:
            if temp_path and temp_path.exists():
                temp_path.unlink()
            raise

    try:
        with open(sub_item, "r", encoding="utf-8") as f:
            # json5 natively supports comments and trailing commas (JSONC)
            new_settings = json5.load(f)

        if dest_file.exists():
            merged = merge_json_files(
                dest_file, new_settings, verbose=verbose and not tracker
            )
            if merged is not None:
                atomic_write_json(dest_file, merged)
                log("Merged:", "green")
                log(
                    "Note: comments/trailing commas are normalized when rewritten",
                    "yellow",
                )
            else:
                log("Skipped merge (preserved existing settings)", "yellow")
        else:
            shutil.copy2(sub_item, dest_file)
            log("Copied (no existing settings.json):", "blue")

    except Exception as e:
        log(f"Warning: Could not merge settings: {e}", "yellow")
        if not dest_file.exists():
            shutil.copy2(sub_item, dest_file)


def merge_json_files(
    existing_path: Path, new_content: Any, verbose: bool = False
) -> Optional[dict[str, Any]]:
    """Merge new JSON content into existing JSON file.

    Performs a polite deep merge where:
    - New keys are added
    - Existing keys are preserved (not overwritten) unless both values are dictionaries
    - Nested dictionaries are merged recursively only when both sides are dictionaries
    - Lists and other values are preserved from base if they exist

    Args:
        existing_path: Path to existing JSON file
        new_content: New JSON content to merge in
        verbose: Whether to print merge details

    Returns:
        Merged JSON content as dict, or None if the existing file should be left untouched.
    """
    # Load existing content first to have a safe fallback
    existing_content = None
    exists = existing_path.exists()

    if exists:
        try:
            with open(existing_path, "r", encoding="utf-8") as f:
                # Handle comments (JSONC) natively with json5
                # Note: json5 handles BOM automatically
                existing_content = json5.load(f)
        except FileNotFoundError:
            # Handle race condition where file is deleted after exists() check
            exists = False
        except Exception as e:
            if verbose:
                console.print(
                    f"[yellow]Warning: Could not read or parse existing JSON in {existing_path.name} ({e}).[/yellow]"
                )
            # Skip merge to preserve existing file if unparseable or inaccessible (e.g. PermissionError)
            return None

    # Validate template content
    if not isinstance(new_content, dict):
        if verbose:
            console.print(
                f"[yellow]Warning: Template content for {existing_path.name} is not a dictionary. Preserving existing settings.[/yellow]"
            )
        return None

    if not exists:
        return new_content

    # If existing content parsed but is not a dict, skip merge to avoid data loss
    if not isinstance(existing_content, dict):
        if verbose:
            console.print(
                f"[yellow]Warning: Existing JSON in {existing_path.name} is not an object. Skipping merge to avoid data loss.[/yellow]"
            )
        return None

    def deep_merge_polite(
        base: dict[str, Any], update: dict[str, Any]
    ) -> dict[str, Any]:
        """Recursively merge update dict into base dict, preserving base values."""
        result = base.copy()
        for key, value in update.items():
            if key not in result:
                # Add new key
                result[key] = value
            elif isinstance(result[key], dict) and isinstance(value, dict):
                # Recursively merge nested dictionaries
                result[key] = deep_merge_polite(result[key], value)
            else:
                # Key already exists and values are not both dicts; preserve existing value.
                # This ensures user settings aren't overwritten by template defaults.
                pass
        return result

    merged = deep_merge_polite(existing_content, new_content)

    # Detect if anything actually changed. If not, return None so the caller
    # can skip rewriting the file (preserving user's comments/formatting).
    if merged == existing_content:
        return None

    if verbose:
        console.print(f"[cyan]Merged JSON file:[/cyan] {existing_path.name}")

    return merged


def _locate_core_pack() -> Path | None:
    """Return the filesystem path to the bundled core_pack directory, or None.

    Only present in wheel installs: hatchling's force-include copies
    templates/, scripts/ etc. into specify_cli/core_pack/ at build time.

    Source-checkout and editable installs do NOT have this directory.
    Callers that need to work in both environments must check the repo-root
    trees (templates/, scripts/) as a fallback when this returns None.
    """
    # Wheel install: core_pack is a sibling directory of this file
    candidate = Path(__file__).parent / "core_pack"
    if candidate.is_dir():
        return candidate
    return None


def _bundled_extension_roots() -> list[Path]:
    """Return candidate directories that may contain bundled extensions."""
    roots: list[Path] = []
    seen: set[Path] = set()

    core = _locate_core_pack()
    if core:
        bundled_root = (core / "extensions").resolve()
        if bundled_root.is_dir() and bundled_root not in seen:
            roots.append(bundled_root)
            seen.add(bundled_root)

    repo_root = _project_root_from_source()
    source_root = (repo_root / "extensions").resolve()
    if source_root.is_dir() and source_root not in seen:
        roots.append(source_root)
        seen.add(source_root)

    return roots


def _locate_bundled_extension_source(extension: str) -> Path | None:
    """Return a bundled extension source directory by ID or display name."""
    normalized = extension.strip()
    if not normalized:
        return None

    from .extensions import ExtensionManifest, ValidationError

    for root in _bundled_extension_roots():
        direct = root / normalized
        if (direct / "extension.yml").is_file():
            return direct

    normalized_folded = normalized.casefold()
    for root in _bundled_extension_roots():
        for child in root.iterdir():
            if not child.is_dir():
                continue
            manifest_path = child / "extension.yml"
            if not manifest_path.is_file():
                continue
            try:
                manifest = ExtensionManifest(manifest_path)
            except ValidationError:
                continue
            if (
                manifest.id == normalized
                or manifest.name.casefold() == normalized_folded
            ):
                return child
    return None


def _install_bundled_extension(
    project_root: Path,
    extension: str,
    *,
    priority: int = 10,
    skip_if_installed: bool = False,
):
    """Install a bundled extension into the current project when available."""
    from .extensions import ExtensionManager, ExtensionManifest

    source_dir = _locate_bundled_extension_source(extension)
    if source_dir is None:
        return None

    manager = ExtensionManager(project_root)
    manifest = ExtensionManifest(source_dir / "extension.yml")
    if skip_if_installed and manager.registry.is_installed(manifest.id):
        return manifest

    installed_manifest = manager.install_from_directory(
        source_dir,
        get_speckit_version(),
        priority=priority,
    )
    manager.registry.update(installed_manifest.id, {"source": "bundled"})
    return installed_manifest


WINDOWS_PSMUX_WINGET_ID = "marlocarlo.psmux"
WINDOWS_PSMUX_INSTALL_CMD = [
    "winget",
    "install",
    "--id",
    WINDOWS_PSMUX_WINGET_ID,
    "--exact",
    "--accept-package-agreements",
    "--accept-source-agreements",
]
CODEX_TEAMS_INITIAL_COMMIT_MESSAGE = "chore: bootstrap codex teams workspace"


def _install_psmux_for_codex_teams() -> tuple[bool, str]:
    """Attempt to install psmux via winget on native Windows."""
    if detect_team_runtime_backend().get("name") == "psmux":
        return True, "psmux is already installed"

    if not shutil.which("winget"):
        return False, "winget is not available in this shell"

    result = subprocess.run(
        WINDOWS_PSMUX_INSTALL_CMD,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if result.returncode == 0:
        return True, "Installed psmux via winget"

    detail = (result.stderr or result.stdout or "").strip() or "winget install failed"
    return False, detail


def _git_identity_configured(project_root: Path) -> bool:
    """Return whether git user identity is configured for the repository."""
    for key in ("user.name", "user.email"):
        probe = subprocess.run(
            ["git", "config", "--get", key],
            cwd=project_root,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            check=False,
        )
        if probe.returncode != 0 or not probe.stdout.strip():
            return False
    return True


def _ensure_codex_teams_bootstrap_excludes(project_root: Path) -> None:
    """Write local git excludes for files that should not block a bootstrap commit."""
    exclude_path = project_root / ".git" / "info" / "exclude"
    exclude_path.parent.mkdir(parents=True, exist_ok=True)

    existing = exclude_path.read_text(encoding="utf-8") if exclude_path.exists() else ""
    existing_lines = {line.strip() for line in existing.splitlines() if line.strip()}
    required = [
        ".vs/",
        ".svn/",
    ]
    missing = [entry for entry in required if entry not in existing_lines]
    if not missing:
        return

    prefix = "" if not existing or existing.endswith(("\n", "\r")) else "\n"
    payload = prefix + "\n".join(missing) + "\n"
    with open(exclude_path, "a", encoding="utf-8") as handle:
        handle.write(payload)


def _create_codex_teams_initial_commit(project_root: Path) -> tuple[bool, str]:
    """Create the first git commit so teams worktrees can be based on HEAD."""
    if not _git_identity_configured(project_root):
        return (
            False,
            "git user.name and user.email must be configured before an automatic bootstrap commit can be created",
        )

    _ensure_codex_teams_bootstrap_excludes(project_root)

    add_result = subprocess.run(
        ["git", "add", "-A"],
        cwd=project_root,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if add_result.returncode != 0:
        detail = (
            add_result.stderr or add_result.stdout or ""
        ).strip() or "git add failed"
        return False, detail

    commit_result = subprocess.run(
        ["git", "commit", "-m", CODEX_TEAMS_INITIAL_COMMIT_MESSAGE],
        cwd=project_root,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if commit_result.returncode == 0:
        return True, "Created an initial git commit for Codex teams"

    detail = (
        commit_result.stderr or commit_result.stdout or ""
    ).strip() or "git commit failed"
    return False, detail


def _maybe_bootstrap_codex_teams_environment(
    project_root: Path,
    *,
    team_status: dict[str, Any],
) -> dict[str, Any]:
    """Offer best-effort Codex teams bootstrap steps in interactive sessions."""
    if not sys.stdin.isatty():
        return team_status

    status = team_status

    if (
        status["native_windows"]
        and not status["runtime_backend_available"]
        and shutil.which("winget")
    ):
        if typer.confirm(
            "Install psmux now so Codex teams can run on Windows?", default=True
        ):
            ok, detail = _install_psmux_for_codex_teams()
            if ok:
                console.print(f"[green]✓[/green] {detail}")
            else:
                console.print(f"[yellow]Warning:[/yellow] {detail}")
            status = codex_team_runtime_status(project_root, integration_key="codex")

    if status["git_repo_detected"] and not status["git_head_available"]:
        prompt = (
            "Create an initial git commit now so Codex teams can create worker worktrees? "
            "This stages and commits the current working tree."
        )
        if typer.confirm(prompt, default=True):
            ok, detail = _create_codex_teams_initial_commit(project_root)
            if ok:
                console.print(f"[green]✓[/green] {detail}")
            else:
                console.print(f"[yellow]Warning:[/yellow] {detail}")
            status = codex_team_runtime_status(project_root, integration_key="codex")

    return status


def _install_shared_infra(
    project_path: Path,
    script_type: str,
    tracker: StepTracker | None = None,
    *,
    overwrite_existing: bool = False,
    preserve_conflicting_launcher: bool = False,
    preserve_modified_tracked: bool = False,
    skipped_modified: list[str] | None = None,
    launcher_conflicts: list[str] | None = None,
) -> bool:
    """Install shared infrastructure files into *project_path*.

    Copies ``.specify/scripts/`` and ``.specify/templates/`` from the
    bundled core_pack or source checkout.  Tracks all installed files
    in ``speckit.manifest.json``.
    Returns ``True`` on success.
    """
    from .atomic_io import atomic_write_text, safe_local_state_path
    from .integrations.manifest import IntegrationManifest, copy_managed_file
    from .launcher import (
        load_project_specify_launcher,
        render_project_launcher_placeholders,
        write_project_specify_launcher_config,
    )

    core = _locate_core_pack()
    try:
        manifest = IntegrationManifest.load("speckit", project_path)
        manifest.version = get_speckit_version()
    except (FileNotFoundError, ValueError):
        manifest = IntegrationManifest(
            "speckit", project_path, version=get_speckit_version()
        )
    previously_modified = (
        set(manifest.check_modified()) if preserve_modified_tracked else set()
    )
    preexisting_config = project_path / ".specify" / "config.json"
    config_existed = preexisting_config.exists()

    # Scripts
    if core and (core / "scripts").is_dir():
        scripts_src = core / "scripts"
    else:
        repo_root = Path(__file__).parent.parent.parent
        scripts_src = repo_root / "scripts"

    skipped_files: list[str] = []
    launcher_guidance_paths: list[Path] = []

    def should_write(destination: Path) -> bool:
        relative = destination.relative_to(project_path).as_posix()
        present = destination.exists() or destination.is_symlink()
        if not present:
            safe_local_state_path(destination, root=project_path)
            return True
        if not overwrite_existing:
            skipped_files.append(relative)
            return False
        if not preserve_modified_tracked:
            return True
        if (
            relative in manifest.files
            and relative not in previously_modified
            and not destination.is_symlink()
        ):
            return True
        skipped_files.append(relative)
        if skipped_modified is not None:
            skipped_modified.append(relative)
        return False

    if scripts_src.is_dir():
        dest_scripts = safe_local_state_path(project_path / ".specify" / "scripts", root=project_path)
        dest_scripts.mkdir(parents=True, exist_ok=True)
        variant_dir = "bash" if script_type == "sh" else "powershell"
        variant_src = scripts_src / variant_dir
        if variant_src.is_dir():
            dest_variant = safe_local_state_path(dest_scripts / variant_dir, root=project_path)
            dest_variant.mkdir(parents=True, exist_ok=True)
            # Merge without overwriting — only add files that don't exist yet
            for src_path in variant_src.rglob("*"):
                if src_path.is_file():
                    rel_path = _generated_script_relative_path(src_path, variant_src)
                    if rel_path is None:
                        continue
                    dst_path = dest_variant / rel_path
                    if should_write(dst_path):
                        dst_path.parent.mkdir(parents=True, exist_ok=True)
                        copy_managed_file(src_path, dst_path)
                        rel = dst_path.relative_to(project_path).as_posix()
                        manifest.record_existing(rel)
        shared_src = scripts_src / "shared"
        if shared_src.is_dir():
            dest_shared = safe_local_state_path(dest_scripts / "shared", root=project_path)
            dest_shared.mkdir(parents=True, exist_ok=True)
            for src_path in shared_src.rglob("*"):
                if "__pycache__" in src_path.parts or src_path.suffix == ".pyc":
                    continue
                if src_path.is_file():
                    rel_path = src_path.relative_to(shared_src)
                    if rel_path.as_posix() in {
                        "specify-launcher.sh.template",
                        "specify-launcher.ps1.template",
                    }:
                        continue
                    dst_path = dest_shared / rel_path
                    if should_write(dst_path):
                        dst_path.parent.mkdir(parents=True, exist_ok=True)
                        copy_managed_file(src_path, dst_path)
                        rel = dst_path.relative_to(project_path).as_posix()
                        manifest.record_existing(rel)

    # Page templates (not command templates, not vscode-settings.json)
    if core and (core / "templates").is_dir():
        templates_src = core / "templates"
    else:
        repo_root = Path(__file__).parent.parent.parent
        templates_src = repo_root / "templates"

    if templates_src.is_dir():
        dest_templates = safe_local_state_path(project_path / ".specify" / "templates", root=project_path)
        dest_templates.mkdir(parents=True, exist_ok=True)

        for src_path in templates_src.rglob("*"):
            if src_path.is_dir():
                continue
            if src_path.name == "vscode-settings.json":
                continue

            rel_path = src_path.relative_to(templates_src)
            # The integration installer owns this opt-in example and its
            # preservation rules. A second shared owner would misclassify a
            # canonical copy as untracked during repair in either init order.
            if rel_path == Path("asset-policy.json"):
                continue
            if rel_path.parts and rel_path.parts[0] == "project-map":
                continue
            dst = dest_templates / rel_path
            if not should_write(dst):
                continue

            dst.parent.mkdir(parents=True, exist_ok=True)
            copy_managed_file(src_path, dst)
            rel = dst.relative_to(project_path).as_posix()
            manifest.record_existing(rel)
            if rel_path.as_posix() == "project-handbook-template.md":
                launcher_guidance_paths.append(dst)

        # Wheel installs split several template directories out of
        # ``core_pack/templates`` into sibling directories. Mirror them back
        # into ``.specify/templates`` so runtime behavior matches source checkouts.
        if core:
            extra_template_dirs = (
                "command-partials",
                "command-references",
                "passive-skills",
                "worker-prompts",
            )
            for extra_name in extra_template_dirs:
                extra_src = core / extra_name
                if not extra_src.is_dir():
                    continue

                extra_dest = safe_local_state_path(dest_templates / extra_name, root=project_path)
                extra_dest.mkdir(parents=True, exist_ok=True)
                for src_path in extra_src.rglob("*"):
                    if src_path.is_dir():
                        continue
                    rel_path = src_path.relative_to(extra_src)
                    dst = extra_dest / rel_path
                    if not should_write(dst):
                        continue

                    dst.parent.mkdir(parents=True, exist_ok=True)
                    copy_managed_file(src_path, dst)
                    rel = dst.relative_to(project_path).as_posix()
                    manifest.record_existing(rel)

    cognition_dir = project_path / ".specify" / "project-cognition"
    cognition_dir.mkdir(parents=True, exist_ok=True)

    if skipped_files:
        import logging

        logging.getLogger(__name__).warning(
            "The following shared files already exist and were not overwritten:\n%s",
            "\n".join(f"  {f}" for f in skipped_files),
        )

    try:
        launcher_config = write_project_specify_launcher_config(
            project_path,
            preserve_conflicting_wrapper=preserve_conflicting_launcher,
        )
    except RuntimeError as exc:
        if not preserve_conflicting_launcher:
            raise
        launcher_config = None
        if launcher_conflicts is not None:
            launcher_conflicts.append(str(exc))
    if launcher_config is not None and not config_existed:
        manifest.record_existing(launcher_config.relative_to(project_path).as_posix())
    if load_project_specify_launcher(project_path) is not None:
        for guidance_path in launcher_guidance_paths:
            rendered = render_project_launcher_placeholders(
                project_path,
                guidance_path.read_text(encoding="utf-8"),
            )
            atomic_write_text(guidance_path, rendered)
            manifest.record_existing(guidance_path.relative_to(project_path).as_posix())
    if launcher_config is not None:
        from .launcher import (
            SPECIFY_PROJECT_LAUNCHER_POSIX,
            SPECIFY_PROJECT_LAUNCHER_WINDOWS,
            project_specify_launcher_is_available,
        )

        configured_launcher = load_project_specify_launcher(project_path)
        if (
            configured_launcher is not None
            and configured_launcher.kind == "machine_binding"
            and project_specify_launcher_is_available(
                project_path,
                configured_launcher,
            )
        ):
            launcher_rel = (
                SPECIFY_PROJECT_LAUNCHER_WINDOWS
                if os.name == "nt"
                else SPECIFY_PROJECT_LAUNCHER_POSIX
            )
            launcher_path = project_path / launcher_rel
            if launcher_path.is_file():
                manifest.record_existing(launcher_rel)

    manifest.save()
    return True


def _generated_script_relative_path(src_path: Path, variant_src: Path) -> Path | None:
    """Return the generated-project script path for a source helper file."""
    rel_path = src_path.relative_to(variant_src)
    legacy_helpers = {
        Path("project-map-freshness.sh"),
        Path("project-map-freshness.ps1"),
    }
    if rel_path in legacy_helpers:
        return None
    return rel_path


def ensure_executable_scripts(
    project_path: Path, tracker: StepTracker | None = None
) -> None:
    """Ensure POSIX .sh scripts under .specify/scripts (recursively) have execute bits (no-op on Windows)."""
    if os.name == "nt":
        return  # Windows: skip silently
    scripts_root = project_path / ".specify" / "scripts"
    if not scripts_root.is_dir():
        return
    failures: list[str] = []
    updated = 0
    for script in scripts_root.rglob("*.sh"):
        try:
            if script.is_symlink() or not script.is_file():
                continue
            try:
                with script.open("rb") as f:
                    if f.read(2) != b"#!":
                        continue
            except Exception:
                continue
            st = script.stat()
            mode = st.st_mode
            if mode & 0o111:
                continue
            new_mode = mode
            if mode & 0o400:
                new_mode |= 0o100
            if mode & 0o040:
                new_mode |= 0o010
            if mode & 0o004:
                new_mode |= 0o001
            if not (new_mode & 0o100):
                new_mode |= 0o100
            os.chmod(script, new_mode)
            updated += 1
        except Exception as e:
            failures.append(f"{script.relative_to(scripts_root)}: {e}")
    if tracker:
        detail = f"{updated} updated" + (
            f", {len(failures)} failed" if failures else ""
        )
        tracker.add("chmod", "Set script permissions recursively")
        (tracker.error if failures else tracker.complete)("chmod", detail)
    else:
        if updated:
            console.print(
                f"[cyan]Updated execute permissions on {updated} script(s) recursively[/cyan]"
            )
        if failures:
            console.print("[yellow]Some scripts could not be updated:[/yellow]")
            for f in failures:
                console.print(f"  - {f}")


def _run_project_cognition_init_empty(
    project_path: Path, binary: Path
) -> tuple[bool, str]:
    runtime = ".\\.specify\\bin\\specify-runtime.exe" if os.name == "nt" else "./.specify/bin/specify-runtime"
    status_query = f"{runtime} cognition status --format json"

    def invoke(command: str) -> tuple[int, dict]:
        result = subprocess.run(
            [str(binary), "cognition", command, "--format", "json"],
            cwd=project_path,
            capture_output=True,
            check=False,
            encoding="utf-8",
            errors="replace",
            text=True,
            timeout=30,
        )
        try:
            payload = json.loads(result.stdout)
        except json.JSONDecodeError:
            payload = {}
        if not isinstance(payload, dict):
            payload = {}
        if not payload and result.returncode != 0:
            # Keep a bounded plain-text tool diagnostic, not an undecoded
            # JSON envelope or a long stderr dump.
            diagnostic = (result.stderr or result.stdout or "").strip()
            if diagnostic and not diagnostic.startswith(("{", "[")):
                payload["errors"] = [diagnostic.splitlines()[0][:400]]
        # The public runtime wraps its original typed response in data. In
        # particular a legitimate brownfield decline has outer status=ok.
        data = payload.get("data")
        return result.returncode, data if isinstance(data, dict) and "status" in data else payload

    def blocked(data: dict, code: int) -> str:
        errors = data.get("errors")
        reasons = [str(error) for error in errors[:2] if isinstance(error, str)] if isinstance(errors, list) else []
        cause = data.get("cause_code")
        detail = "; ".join(reasons) or (str(cause) if cause else f"Runtime readiness could not be verified (exit {code}).")
        action = data.get("recovery_action") or data.get("recommended_next_action")
        if action in ("run_map_scan_build", "project_cognition.rebuild"):
            next_step = "Ask your agent to run sp-map-scan, then sp-map-build, to rebuild the unusable cognition baseline."
        elif action == "project_cognition.resolve_status_access":
            next_step = "Restore normal access to the reported status file, then rerun the same init command."
        elif action == "project_cognition.repair_status":
            next_step = "Inspect the current cognition status before retrying the repair; do not repeatedly retry unchanged failures."
        elif action == "project_cognition.validate_and_complete_refresh":
            next_step = "Ask your agent to resume the pending cognition refresh with sp-map-update."
        else:
            next_step = "Inspect the current cognition status, then follow the runtime's recovery guidance."
        return "\n".join((
            detail,
            next_step,
            f"Read-only diagnosis: {status_query}",
            "Keep existing cognition state; do not delete status.json or the graph database to retry init.",
        ))

    try:
        code, data = invoke("init-empty")
        repaired = False
        if (
            (code != 0 or data.get("status") == "blocked")
            and data.get("cause_owner") in (None, "status")
            and data.get("recovery_action") == "project_cognition.repair_status"
        ):
            # The runtime validates graph ownership and reconstructs only the
            # derived status. Never repair a graph-owned issue or clear state
            # here. An owner-authorized repair gets at most one attempt.
            repair_code, repair_data = invoke("repair-status")
            if repair_code != 0 or repair_data.get("status") not in ("ok", "repaired"):
                return False, blocked(repair_data, repair_code)
            repaired = True
            code, data = invoke("init-empty")
    except (OSError, subprocess.SubprocessError) as exc:
        return False, f"Could not complete cognition initialization: {exc}. Inspect with {status_query}."

    status = data.get("status")
    if code == 0 and status == "declined":
        return True, "existing code; empty baseline intentionally skipped; use sp-map-scan then sp-map-build when needed"
    if code == 0 and status == "ok" and data.get("readiness") != "blocked":
        if data.get("baseline_kind") == "greenfield_empty":
            return True, "greenfield baseline"
        if data.get("already_initialized") is True:
            detail = "existing status repaired and verified" if repaired else "already initialized"
            if readiness := data.get("readiness"):
                if readiness != "query_ready":
                    detail += f"; cognition {readiness}; inspect status before relying on the map"
            return True, detail
    return False, blocked(data, code)


def _materialize_constitution_template(template_text: str, project_path: Path) -> str:
    """Replace basic constitution template tokens with init-time defaults."""
    replacements = {
        "[PROJECT_NAME]": project_path.resolve().name,
    }

    for token, value in replacements.items():
        template_text = template_text.replace(token, value)

    return template_text


def _normalize_constitution_profile(profile: str | None) -> str:
    normalized = (profile or "product").strip().lower()
    normalized = CONSTITUTION_PROFILE_ALIASES.get(normalized, normalized)
    if normalized not in CONSTITUTION_PROFILE_CHOICES:
        raise ValueError(
            f"Invalid constitution profile '{profile}'. Expected one of: "
            f"{', '.join(sorted(CONSTITUTION_PROFILE_CHOICES))}."
        )
    return normalized


def _constitution_asset_root(project_path: Path | None = None) -> Path:
    candidates: list[Path] = []
    if project_path is not None:
        candidates.append(project_path / ".specify" / "templates" / "constitution")

    core = _locate_core_pack()
    if core:
        candidates.append(core / "templates" / "constitution")

    repo_root = Path(__file__).parent.parent.parent
    candidates.append(repo_root / "templates" / "constitution")

    for candidate in candidates:
        if candidate.is_dir():
            return candidate

    raise FileNotFoundError("Built-in constitution assets are missing")


def _load_constitution_profile_definition(
    constitution_profile: str,
    project_path: Path | None = None,
) -> dict[str, Any]:
    profile_id = _normalize_constitution_profile(constitution_profile)
    assets_root = _constitution_asset_root(project_path)
    profile_path = assets_root / "profiles" / f"{profile_id}.yml"
    profile_data = yaml.safe_load(profile_path.read_text(encoding="utf-8")) or {}
    if not isinstance(profile_data, dict):
        raise ValueError(f"Invalid constitution profile data in {profile_path}")
    return profile_data


def build_constitution_template_for_profile(
    constitution_profile: str,
    project_path: Path | None = None,
) -> tuple[str, dict[str, Any]]:
    profile_id = _normalize_constitution_profile(constitution_profile)
    assets_root = _constitution_asset_root(project_path)
    base_template = (assets_root / "base.md").read_text(encoding="utf-8")
    profile_data = _load_constitution_profile_definition(profile_id, project_path)

    replacements = {
        "{{CORE_PRINCIPLES}}": str(profile_data.get("core_principles", "")).strip(),
        "{{CONDITIONAL_GUIDANCE}}": str(
            profile_data.get("conditional_guidance", "")
        ).strip(),
        "{{ENGINEERING_STANDARDS}}": str(
            profile_data.get("engineering_standards", "")
        ).strip(),
        "{{WORKFLOW_AND_QUALITY_GATES}}": str(
            profile_data.get("workflow_and_quality_gates", "")
        ).strip(),
    }

    rendered = base_template
    for token, value in replacements.items():
        rendered = rendered.replace(token, value)

    rendered = re.sub(r"\n{3,}", "\n\n", rendered).strip() + "\n"
    return rendered, profile_data


def _is_builtin_constitution_template(
    template_text: str,
    project_path: Path | None = None,
) -> bool:
    for profile_id in CONSTITUTION_PROFILE_CHOICES:
        built_text, _ = build_constitution_template_for_profile(
            profile_id, project_path
        )
        if template_text == built_text:
            return True
    return False


def ensure_constitution_template_for_profile(
    project_path: Path,
    constitution_profile: str = "product",
) -> dict[str, Any]:
    target_template = (
        project_path / ".specify" / "templates" / "constitution-template.md"
    )
    built_text, profile_data = build_constitution_template_for_profile(
        constitution_profile,
        project_path,
    )

    if target_template.exists():
        existing_text = target_template.read_text(encoding="utf-8")
        if existing_text == built_text:
            return {
                "applied": False,
                "reason": "already_selected",
                "profile": profile_data,
            }
        if not _is_builtin_constitution_template(existing_text, project_path):
            return {
                "applied": False,
                "reason": "custom_template_preserved",
                "profile": profile_data,
            }

    target_template.parent.mkdir(parents=True, exist_ok=True)
    target_template.write_text(built_text, encoding="utf-8")
    return {"applied": True, "reason": "profile_applied", "profile": profile_data}


def ensure_constitution_from_template(
    project_path: Path,
    tracker: StepTracker | None = None,
    constitution_profile: str = "product",
) -> None:
    """Copy constitution template to memory if it doesn't exist (preserves existing constitution on reinitialization)."""
    memory_constitution = project_path / ".specify" / "memory" / "constitution.md"
    template_constitution = (
        project_path / ".specify" / "templates" / "constitution-template.md"
    )

    profile_result = ensure_constitution_template_for_profile(
        project_path,
        constitution_profile=constitution_profile,
    )
    profile_data = profile_result["profile"]

    # If constitution already exists in memory, preserve it
    if memory_constitution.exists():
        if tracker:
            tracker.add("constitution", "Constitution setup")
            tracker.skip("constitution", "existing file preserved")
        return

    # If template doesn't exist, something went wrong with extraction
    if not template_constitution.exists():
        if tracker:
            tracker.add("constitution", "Constitution setup")
            tracker.error("constitution", "template not found")
        return

    # Copy a materialized version of the template to memory directory
    try:
        memory_constitution.parent.mkdir(parents=True, exist_ok=True)
        template_text = template_constitution.read_text(encoding="utf-8")
        today = date.today().isoformat()
        template_text = template_text.replace(
            "[CONSTITUTION_VERSION]",
            str(profile_data.get("version", "1.0.0")),
        )
        template_text = template_text.replace("[RATIFICATION_DATE]", today)
        template_text = template_text.replace("[LAST_AMENDED_DATE]", today)
        memory_constitution.write_text(
            _materialize_constitution_template(template_text, project_path),
            encoding="utf-8",
        )
        if tracker:
            tracker.add("constitution", "Constitution setup")
            tracker.complete("constitution", "initialized from template defaults")
        else:
            console.print(
                "[cyan]Initialized constitution from template defaults[/cyan]"
            )
    except Exception as e:
        if tracker:
            tracker.add("constitution", "Constitution setup")
            tracker.error("constitution", str(e))
        else:
            console.print(
                f"[yellow]Warning: Could not initialize constitution: {e}[/yellow]"
            )


INIT_OPTIONS_FILE = ".specify/init-options.json"


def save_init_options(project_path: Path, options: dict[str, Any]) -> None:
    """Persist the CLI options used during ``specify init``.

    Writes a small JSON file to ``.specify/init-options.json`` so that
    later operations (e.g. preset install) can adapt their behaviour
    without scanning the filesystem.
    """
    from .atomic_io import atomic_write_text, safe_local_state_path

    dest = safe_local_state_path(project_path / INIT_OPTIONS_FILE, root=project_path)
    dest.parent.mkdir(parents=True, exist_ok=True)
    atomic_write_text(dest, json.dumps(options, indent=2, sort_keys=True))


def load_init_options(project_path: Path) -> dict[str, Any]:
    """Load the init options previously saved by ``specify init``.

    Returns an empty dict if the file does not exist or cannot be parsed.
    """
    path = project_path / INIT_OPTIONS_FILE
    if not path.exists():
        return {}
    try:
        return json.loads(path.read_text())
    except (json.JSONDecodeError, OSError):
        return {}


def _get_skills_dir(project_path: Path, selected_ai: str) -> Path:
    """Resolve the installed skill location for preset and extension commands."""
    from .integrations import get_integration
    from .integrations.base import SkillsIntegration

    integration = get_integration(selected_ai)
    if isinstance(integration, SkillsIntegration):
        return integration.skills_dest(project_path)
    agent_config = AGENT_CONFIG.get(selected_ai, {})
    agent_folder = agent_config.get("folder", "")
    if agent_folder:
        return project_path / agent_folder.rstrip("/") / "skills"
    return project_path / ".agents" / "skills"


def _validate_skills_layout(value: str, *, migration: bool = False) -> str:
    choices = ("shared", "native") if migration else ("auto", "native")
    normalized = value.strip().lower()
    if normalized not in choices:
        raise typer.BadParameter(
            f"Choose one of: {', '.join(choices)}.",
            param_hint="--skills-layout",
        )
    return normalized


# Constants kept for backward compatibility with presets and extensions.
DEFAULT_SKILLS_DIR = ".agents/skills"
NATIVE_SKILLS_AGENTS = {"codex", "kimi"}
SKILL_DESCRIPTIONS = {
    "do": "Use when an explicitly requested build, package, test, or repeatable project operation should reuse verified project methods and preserve a resumable execution receipt.",
    "design": "Use when product or UI visual direction needs a prompt-routed create, refine, or audit of one bounded UI design change; local UI inherits existing style, design-first adoption flows through Specify, post-Specify adoption returns directly to Plan when requirements stay unchanged, and direct delivery flows through Quick.",
    "discussion": "Use when a rough idea or requirement needs a resumable senior product-engineering discussion before direct Quick delivery or formal specification.",
    "specify": "Use when a new or changed feature request needs guided requirement discovery and a planning-ready specification package.",
    "prd-scan": "Use when an existing repository needs read-only heavy reconstruction scan outputs before final PRD synthesis; execution is subagent-mandatory and critical claims target L4 Reconstruction-Ready.",
    "prd-build": "Use when a validated PRD scan package exists and the final PRD suite must be compiled from it without a second repository scan.",
    "deep-research": "Use when a planning-ready spec still has feasibility risk and needs coordinated research, evidence packets, a Planning Handoff, or a disposable demo before implementation planning.",
    "explain": "Use when the user needs the current stage artifact or project cognition/runtime artifact explained in plain language without changing the underlying files.",
    "fast": "Use when a truly trivial, local, low-risk change can be completed leader-direct with consume-only Learning, Project Cognition, targeted verification, and a lightweight review.",
    "quick": "Use when a non-trivial task needs tracked direct delivery, scalable task-local planning, validation, or resumable execution without first creating a formal feature specification.",
    "plan": "Use when the current specification package is ready for implementation planning and you need design artifacts before task breakdown or coding.",
    "test-design": "Use when a project or planned feature needs an evidence-backed test universe, professional test-case catalog, test-data/material pack, explicit gaps, and a pointer-only handoff before task generation.",
    "tasks": "Use when plan artifacts exist and execution needs dependency-aware tasks, guardrails, and parallelization guidance before implementation; clean task packages hand off directly to implement.",
    "implement": "Use when tasks.md exists and workflow state records /sp.implement for the tracked implementation workflow.",
    "review": "Use when implementation is complete and the real product must be started, exercised, repaired, and proven usable before human acceptance.",
    "analyze": "Use when explicitly requested or legacy state records a need for optional read-only diagnostic and boundary-guardrail analysis across spec, plan, and tasks artifacts.",
    "constitution": "Use when project principles or development rules need to be created, revised, or realigned before further specification or planning work.",
    "checklist": "Use when you need an optional requirements-quality checklist aid for validating requirements or planning completeness before implementation.",
    "map-scan": "Use when a brownfield workflow needs a fresh graph-native cognition baseline and you must inventory the repository, classify file value, and scan high-value evidence before graph reconstruction.",
    "map-build": "Use when map-scan has produced a value-weighted evidence baseline and you need to reconstruct the schema v5 project cognition graph, typed graph claims, path and alias indexes, and query-backed runtime outputs.",
    "map-update": "Use when a graph-native project cognition baseline exists and diff-based evidence refresh or user-supplied corrections must update the cognition runtime incrementally.",
    "taskstoissues": "Use when tasks.md is ready and you want actionable, dependency-aware GitHub issues generated from it.",
}


def _workflow_entrypoint_surface_only(command_name: str) -> None:
    """Report that the workflow entrypoint is currently a CLI discovery surface."""
    console.print(
        f"[yellow]Info:[/yellow] `{command_name}` is exposed here as a workflow entrypoint and help surface."
    )
    console.print(
        "Run the generated integration command or skill inside a Spec Kit Plus project to execute the workflow."
    )
    raise typer.Exit(0)


@app.command("map-scan", help=SKILL_DESCRIPTIONS["map-scan"])
def map_scan_command() -> None:
    """Workflow entrypoint surface for graph-native cognition baseline scanning."""
    _workflow_entrypoint_surface_only("map-scan")


@app.command("map-build", help=SKILL_DESCRIPTIONS["map-build"])
def map_build_command() -> None:
    """Workflow entrypoint surface for graph-native cognition graph reconstruction."""
    _workflow_entrypoint_surface_only("map-build")


@app.command("map-update", help=SKILL_DESCRIPTIONS["map-update"])
def map_update_command() -> None:
    """Workflow entrypoint surface for incremental cognition runtime refresh."""
    _workflow_entrypoint_surface_only("map-update")


@app.command("test-design", help=SKILL_DESCRIPTIONS["test-design"])
def test_design_command() -> None:
    """Workflow entrypoint surface for planning-only test design."""
    _workflow_entrypoint_surface_only("test-design")


@discussion_app.callback(invoke_without_command=True)
def discussion_command(ctx: typer.Context) -> None:
    """Workflow entrypoint surface for resumable pre-specification discussion."""
    if ctx.invoked_subcommand is None:
        _workflow_entrypoint_surface_only("discussion")


def _install_codex_team_assets_if_needed(
    project_root: Path,
    manifest: Any,
    integration_key: str,
) -> list[Path]:
    """Install Codex-only helper assets when the active integration is codex."""
    from .codex_team import install_codex_team_assets

    return install_codex_team_assets(
        project_root,
        manifest,
        integration_key=integration_key,
    )


def _print_claude_skill_shadow_warning(project_root: Path) -> bool:
    """Show the non-destructive recovery boundary for Claude skill precedence."""

    from .launcher import diagnose_claude_personal_skill_shadows

    issues = diagnose_claude_personal_skill_shadows(project_root)
    if not issues:
        return False
    lines = [
        "[red]Action required before running project-installed Claude skills.[/red]",
    ]
    for issue in issues:
        lines.extend([issue["summary"], "", issue["repair"]])
    console.print()
    console.print(_open_block("Claude Skill Conflict", lines, accent="red"))
    return True


def _read_init_project_state(project_root: Path, relative: str) -> dict[str, Any]:
    """Read existing setup state without treating damaged state as a fresh install."""
    from .atomic_io import read_local_state_bytes

    try:
        raw = read_local_state_bytes(project_root / relative, root=project_root)
    except FileNotFoundError:
        return {}
    try:
        state = json.loads(raw)
    except (UnicodeError, ValueError) as exc:
        raise ValueError(f"{relative} contains invalid JSON; restore it and rerun init.") from exc
    if not isinstance(state, dict):
        raise ValueError(f"{relative} must contain a JSON object; restore it and rerun init.")
    return state


@app.command()
def init(
    project_name: str = typer.Argument(
        None,
        help="Name for your new project directory (optional if using --here, or use '.' for current directory)",
    ),
    ai_assistant: str = typer.Option(None, "--ai", help=AI_ASSISTANT_HELP),
    ai_commands_dir: str = typer.Option(
        None,
        "--ai-commands-dir",
        help="Directory for agent command files (required with --ai generic, e.g. .myagent/commands/)",
    ),
    script_type: str = typer.Option(
        None, "--script", help="Script type to use: sh or ps"
    ),
    constitution_profile: str = typer.Option(
        None,
        "--constitution-profile",
        help="Built-in constitution profile: product, minimal, library, or regulated",
    ),
    ignore_agent_tools: bool = typer.Option(
        False,
        "--ignore-agent-tools",
        help="Skip checks for AI agent tools like Claude Code",
    ),
    no_git: bool = typer.Option(
        False, "--no-git", help="Skip git repository initialization"
    ),
    here: bool = typer.Option(
        False,
        "--here",
        help="Initialize project in the current directory instead of creating a new one",
    ),
    force: bool = typer.Option(
        False,
        "--force",
        help="Skip the in-place confirmation; does not override file ownership",
    ),
    skip_tls: bool = typer.Option(
        False,
        "--skip-tls",
        help="Deprecated (no-op). Previously: skip SSL/TLS verification.",
        hidden=True,
    ),
    debug: bool = typer.Option(
        False,
        "--debug",
        help="Deprecated (no-op). Previously: show verbose diagnostic output.",
        hidden=True,
    ),
    github_token: str = typer.Option(
        None,
        "--github-token",
        help="Deprecated (no-op). Previously: GitHub token for API requests.",
        hidden=True,
    ),
    ai_skills: bool = typer.Option(
        False,
        "--ai-skills",
        help="Install Prompt.MD templates as agent skills (requires --ai)",
    ),
    offline: bool = typer.Option(
        False,
        "--offline",
        help="Deprecated (no-op). All scaffolding now uses bundled assets.",
        hidden=True,
    ),
    preset: str = typer.Option(
        None, "--preset", help="Install a preset during initialization (by preset ID)"
    ),
    branch_numbering: str = typer.Option(
        None,
        "--branch-numbering",
        help="Branch prefix strategy: 'date' (YYYY-MM-DD, default), 'sequential' (001, 002, …, 1000, …), or 'timestamp' (YYYYMMDD-HHMMSS)",
    ),
    integration: str = typer.Option(
        None,
        "--integration",
        help="Use the new integration system (e.g. --integration copilot). Mutually exclusive with --ai.",
    ),
    integration_options: str = typer.Option(
        None,
        "--integration-options",
        help='Options for the integration (e.g. --integration-options="--commands-dir .myagent/cmds")',
    ),
    workflow_profile: str = typer.Option(
        None,
        "--workflow-profile",
        help="Workflow prompt profile for skills integrations: classic or advanced",
    ),
    skills_layout: str = typer.Option(
        "auto", "--skills-layout", help="Project skill location: auto (shared when supported) or native.",
    ),
):
    """
    Install or update Spec Kit Plus in a project.

    In an existing project, `specify init . --ai codex` refreshes managed
    assets without prompting, retains the saved script and profiles, and
    preserves custom skills and the user-owned parts of AGENTS.md.

    By default, project files are downloaded from the latest GitHub release.
    Use --offline to scaffold from assets bundled inside the specify-cli
    package instead (no internet access required, ideal for air-gapped or
    enterprise environments).

    NOTE: Starting with v0.6.0, bundled assets will be used by default and
    the --offline flag will be removed. The GitHub download path will be
    retired because bundled assets eliminate the need for network access,
    avoid proxy/firewall issues, and guarantee that templates always match
    the installed CLI version.

    This command will:
    1. Check that required tools are installed (git is optional)
    2. Let you choose your AI assistant
    3. Download template from GitHub (or use bundled assets with --offline)
    4. Initialize a fresh git repository (if not --no-git and no existing repo)
    5. Optionally set up AI assistant commands

    Examples:
        specify init my-project
        specify init my-project --ai claude
        specify init my-project --ai copilot --no-git
        specify init --ignore-agent-tools my-project
        specify init . --ai claude         # Initialize in current directory
        specify init .                     # Initialize in current directory (interactive AI selection)
        specify init --here --ai claude    # Alternative syntax for current directory
        specify init --here --ai codex --ai-skills
        specify init --here --ai codebuddy
        specify init --here --ai vibe      # Initialize with Mistral Vibe support
        specify init --here --ai zcode     # Initialize with ZCode support
        specify init --here --ai grok      # Initialize with Grok Build support
        specify init --here --ai mimo      # Initialize with MiMo Code support
        specify init --here
        specify init --here --force  # Skip confirmation when current directory not empty
        specify init my-project --ai claude   # Claude installs skills by default
        specify init my-project --ai codex --workflow-profile advanced
        specify init my-project --constitution-profile library
        specify init --here --ai gemini --ai-skills
        specify init my-project --ai generic --ai-commands-dir .myagent/commands/  # Unsupported agent
        specify init my-project --offline  # Use bundled assets (no network access)
        specify init my-project --ai claude --preset healthcare-compliance  # With preset
    """

    show_banner()

    # Detect when option values are likely misinterpreted flags (parameter ordering issue)
    if ai_assistant and ai_assistant.startswith("--"):
        console.print(f"[red]Error:[/red] Invalid value for --ai: '{ai_assistant}'")
        console.print(
            "[yellow]Hint:[/yellow] Did you forget to provide a value for --ai?"
        )
        console.print("[yellow]Example:[/yellow] specify init --ai claude --here")
        console.print(
            f"[yellow]Available agents:[/yellow] {', '.join(AGENT_CONFIG.keys())}"
        )
        raise typer.Exit(1)

    if ai_commands_dir and ai_commands_dir.startswith("--"):
        console.print(
            f"[red]Error:[/red] Invalid value for --ai-commands-dir: '{ai_commands_dir}'"
        )
        console.print(
            "[yellow]Hint:[/yellow] Did you forget to provide a value for --ai-commands-dir?"
        )
        console.print(
            "[yellow]Example:[/yellow] specify init --ai generic --ai-commands-dir .myagent/commands/"
        )
        raise typer.Exit(1)

    explicit_constitution = constitution_profile is not None
    try:
        constitution_profile = _normalize_constitution_profile(constitution_profile)
    except ValueError:
        console.print(
            f"[red]Error:[/red] Invalid --constitution-profile value '{constitution_profile}'. "
            f"Choose from: {', '.join(sorted(CONSTITUTION_PROFILE_CHOICES))}"
        )
        raise typer.Exit(1)

    if ai_assistant:
        ai_assistant = AI_ASSISTANT_ALIASES.get(ai_assistant, ai_assistant)

    # --integration and --ai are mutually exclusive
    if integration and ai_assistant:
        console.print("[red]Error:[/red] --integration and --ai are mutually exclusive")
        raise typer.Exit(1)

    # Resolve the integration — either from --integration or --ai
    from .integrations import INTEGRATION_REGISTRY, get_integration

    if integration:
        resolved_integration = get_integration(integration)
        if not resolved_integration:
            console.print(f"[red]Error:[/red] Unknown integration: '{integration}'")
            available = ", ".join(sorted(INTEGRATION_REGISTRY))
            console.print(f"[yellow]Available integrations:[/yellow] {available}")
            raise typer.Exit(1)
        ai_assistant = integration
    elif ai_assistant:
        resolved_integration = get_integration(ai_assistant)
        if not resolved_integration:
            console.print(
                f"[red]Error:[/red] Unknown agent '{ai_assistant}'. Choose from: {', '.join(sorted(INTEGRATION_REGISTRY))}"
            )
            raise typer.Exit(1)

    # Deprecation warnings for --ai-skills and --ai-commands-dir (only when
    # an integration has been resolved from --ai or --integration)
    if ai_assistant or integration:
        if ai_skills:
            from .integrations.base import SkillsIntegration as _SkillsCheck

            if isinstance(resolved_integration, _SkillsCheck):
                console.print(
                    "[dim]Note: --ai-skills is not needed; "
                    "skills are the default for this integration.[/dim]"
                )
            else:
                console.print(
                    "[dim]Note: --ai-skills has no effect with "
                    f"{resolved_integration.key}; this integration uses commands, not skills.[/dim]"
                )
        if ai_commands_dir and resolved_integration.key != "generic":
            console.print(
                "[dim]Note: --ai-commands-dir is deprecated; "
                'use [bold]--integration generic --integration-options="--commands-dir <dir>"[/bold] instead.[/dim]'
            )

    if project_name == ".":
        here = True
        project_name = None  # Clear project_name to use existing validation logic

    if here and project_name:
        console.print(
            "[red]Error:[/red] Cannot specify both project name and --here flag"
        )
        raise typer.Exit(1)

    if not here and not project_name:
        console.print(
            "[red]Error:[/red] Must specify either a project name, use '.' for current directory, or use --here flag"
        )
        raise typer.Exit(1)

    if ai_skills and not ai_assistant:
        console.print("[red]Error:[/red] --ai-skills requires --ai to be specified")
        console.print(
            "[yellow]Usage:[/yellow] specify init <project> --ai <agent> --ai-skills"
        )
        raise typer.Exit(1)

    BRANCH_NUMBERING_CHOICES = {"date", "sequential", "timestamp"}
    if branch_numbering and branch_numbering not in BRANCH_NUMBERING_CHOICES:
        console.print(
            f"[red]Error:[/red] Invalid --branch-numbering value '{branch_numbering}'. Choose from: {', '.join(sorted(BRANCH_NUMBERING_CHOICES))}"
        )
        raise typer.Exit(1)

    from .integrations.base import SkillsIntegration as _WorkflowProfileSkills

    upsert = (
        here
        and bool(ai_assistant)
        and isinstance(resolved_integration, _WorkflowProfileSkills)
        and resolved_integration.reads_shared_project_skills
    )
    occupied_directory = False
    if here:
        project_name = Path.cwd().name
        project_path = Path.cwd()

        existing_items = list(project_path.iterdir())
        occupied_directory = bool(existing_items)
        if occupied_directory and upsert:
            console.print("[cyan]Refreshing managed assets in this directory; keeping user files.[/cyan]")
        elif occupied_directory:
            console.print(
                f"[yellow]Warning:[/yellow] Current directory is not empty ({len(existing_items)} items)"
            )
            console.print(
                "[yellow]Template files will be merged with existing content and may overwrite existing files[/yellow]"
            )
            if force:
                console.print(
                    "[cyan]--force supplied: skipping confirmation and proceeding with merge[/cyan]"
                )
            else:
                response = typer.confirm("Do you want to continue?")
                if not response:
                    console.print("[yellow]Operation cancelled[/yellow]")
                    raise typer.Exit(0)
    else:
        project_path = Path(project_name).resolve()
        if project_path.exists():
            console.print()
            console.print(
                _open_block(
                    "Directory conflict",
                    [
                        f"Directory '[cyan]{project_name}[/cyan]' already exists",
                        "Please choose a different project name or remove the existing directory.",
                        "",
                        "Next: choose a different project name or remove the existing directory.",
                    ],
                    accent="red",
                )
            )
            raise typer.Exit(1)

    if ai_assistant:
        if ai_assistant not in AGENT_CONFIG:
            console.print(
                f"[red]Error:[/red] Invalid AI assistant '{ai_assistant}'. Choose from: {', '.join(AGENT_CONFIG.keys())}"
            )
            raise typer.Exit(1)
        selected_ai = ai_assistant
    else:
        # Create options dict for selection (agent_key: display_name)
        ai_choices = {key: config["name"] for key, config in AGENT_CONFIG.items()}
        selected_ai = select_with_arrows(
            ai_choices, "Choose your AI assistant:", "copilot"
        )

    # Auto-promote interactively selected agents to the integration path
    if not ai_assistant:
        resolved_integration = get_integration(selected_ai)
        if not resolved_integration:
            console.print(f"[red]Error:[/red] Unknown agent '{selected_ai}'")
            raise typer.Exit(1)

    skills_layout = _validate_skills_layout(skills_layout)

    saved_options: dict[str, Any] = {}
    recorded_profiles: list[str] = []
    previous_manifest = None
    preserve_team_config = False
    if upsert:
        from .atomic_io import safe_local_state_path
        from .integrations.manifest import IntegrationManifest, ManifestConflictError

        try:
            saved_options = _read_init_project_state(project_path, INIT_OPTIONS_FILE)
            state = _read_init_project_state(project_path, INTEGRATION_JSON)
            existing_config = _read_init_project_state(project_path, ".specify/config.json")
            saved_constitution = saved_options.get("constitution_profile")
            if not explicit_constitution and isinstance(saved_constitution, str):
                constitution_profile = _normalize_constitution_profile(saved_constitution)
            for relative in (
                resolved_integration.context_file, ".specify/templates",
                ".specify/scripts", ".specify/memory", ".specify/project-cognition",
                ".specify/integrations",
            ):
                if relative:
                    safe_local_state_path(project_path / relative, root=project_path)
            for key in ("speckit", resolved_integration.key):
                try:
                    existing = IntegrationManifest.load(key, project_path)
                except FileNotFoundError:
                    continue
                if key == resolved_integration.key:
                    previous_manifest = existing
            if resolved_integration.key == "codex":
                relative = ".codex/config.toml"
                try:
                    codex_config = safe_local_state_path(project_path / relative, root=project_path)
                except ValueError:
                    preserve_team_config = True
                else:
                    from .codex_team.installer import is_managed_team_config

                    managed = is_managed_team_config(
                        project_path, previous_manifest, relative
                    )
                    notify = existing_config.get("notify")
                    preserve_team_config = (codex_config.exists() and not managed) or (
                        "notify" in existing_config
                        and not (isinstance(notify, str) and notify.endswith(" sp-teams notify-hook"))
                    )
            recorded_profiles = _installed_workflow_profiles(
                project_path, integration_key=resolved_integration.key, default=None,
            )
            if not recorded_profiles and state.get("integration") == resolved_integration.key:
                profiles = state.get("workflow_profiles")
                if isinstance(profiles, list):
                    recorded_profiles = [
                        item for item in WORKFLOW_PROFILE_ORDER if item in profiles
                    ]
            if not recorded_profiles and previous_manifest is not None:
                names = {
                    Path(path).parent.name for path in previous_manifest.files
                    if Path(path).name == "SKILL.md"
                }
                advanced = any(name.startswith("spx-") for name in names)
                companions = {
                    f"sp-{name}" for name in resolved_integration.ADVANCED_CLASSIC_COMPANION_COMMANDS
                }
                if any(name.startswith("sp-") and (not advanced or name not in companions) for name in names):
                    recorded_profiles.append("classic")
                if advanced:
                    recorded_profiles.append("advanced")
        except (OSError, ValueError) as exc:
            console.print(Text(f"Cannot safely read the existing project setup: {exc}", style="red"))
            raise typer.Exit(1) from exc

    explicit_profile = workflow_profile is not None
    workflow_profile_choices = {
        "classic": "Classic - current full Spec Kit workflow skills",
        "advanced": "Advanced - concise SPX skills for advanced models",
    }
    if workflow_profile is not None:
        workflow_profile = workflow_profile.strip().lower()
        if workflow_profile not in workflow_profile_choices:
            console.print(
                f"[red]Error:[/red] Invalid --workflow-profile value '{workflow_profile}'. "
                f"Choose from: {', '.join(workflow_profile_choices)}"
            )
            raise typer.Exit(1)

    if isinstance(resolved_integration, _WorkflowProfileSkills):
        if workflow_profile is None:
            if upsert:
                active = saved_options.get("workflow_profile")
                workflow_profile = (
                    active if active in recorded_profiles else
                    recorded_profiles[-1] if recorded_profiles else "classic"
                )
            elif sys.stdin.isatty():
                workflow_profile = select_with_arrows(
                    workflow_profile_choices,
                    "Choose workflow prompt profile:",
                    "classic",
                )
            else:
                workflow_profile = "classic"
    else:
        if workflow_profile == "advanced":
            console.print(
                "[red]Error:[/red] Advanced workflow profile requires a skills-based integration"
            )
            raise typer.Exit(1)
        workflow_profile = "classic"

    refresh_profiles = (
        [profile for profile in recorded_profiles if profile != workflow_profile] + [workflow_profile]
        if upsert and not explicit_profile else [workflow_profile]
    )
    if upsert:
        from .integrations.skill_layout import SkillInstallConflict

        active_key = state.get("integration")
        if isinstance(active_key, str) and active_key != resolved_integration.key:
            active = get_integration(active_key)
            if isinstance(active, _WorkflowProfileSkills) and active.reads_shared_project_skills:
                try:
                    try:
                        active_manifest = IntegrationManifest.load(active_key, project_path)
                    except FileNotFoundError:
                        active_manifest = None
                    if active_manifest is not None and active.installed_skill_layout(active_manifest) == "shared":
                        prospective = previous_manifest or IntegrationManifest(
                            resolved_integration.key, project_path,
                        )
                        for profile in refresh_profiles:
                            resolved_integration.prepare_skill_install(
                                project_path, prospective,
                                {"workflow_profile": profile, "skills_layout": skills_layout},
                            )
                except SkillInstallConflict as exc:
                    console.print(Text(
                        f"Cannot refresh skills while '{active_key}' owns the active shared layout: {exc}\n"
                        "No files were changed. To intentionally change the active agent, run:\n"
                        f"  specify integration switch {resolved_integration.key}",
                        style="red",
                    ))
                    raise typer.Exit(1) from exc
                except (OSError, ValueError, ManifestConflictError) as exc:
                    console.print(Text(f"Cannot safely inspect shared skills: {exc}", style="red"))
                    raise typer.Exit(1) from exc
    # Validate --ai-commands-dir usage.
    # Skip validation when --integration-options is provided — the integration
    # will validate its own options in setup().
    if selected_ai == "generic" and not integration_options:
        if not ai_commands_dir:
            console.print(
                "[red]Error:[/red] --ai-commands-dir is required when using --ai generic or --integration generic"
            )
            console.print(
                '[dim]Example: specify init my-project --integration generic --integration-options="--commands-dir .myagent/commands/"[/dim]'
            )
            raise typer.Exit(1)

    current_dir = Path.cwd()

    setup_lines = [
        f"{'Project':<15} [green]{project_path.name}[/green]",
        f"{'Working Path':<15} [dim]{current_dir}[/dim]",
        f"{'Constitution':<15} [cyan]{constitution_profile}[/cyan]",
        f"{'Workflow':<15} [cyan]{workflow_profile}[/cyan]",
    ]

    if not here:
        setup_lines.append(f"{'Target Path':<15} [dim]{project_path}[/dim]")

    console.print(
        _open_block("Initialize Spec Kit Plus Project", setup_lines, accent="cyan")
    )

    should_init_git = False
    if not no_git and not (upsert and occupied_directory):
        should_init_git = check_tool("git")
        if not should_init_git:
            console.print(
                "[yellow]Git not found - will skip repository initialization[/yellow]"
            )

    if not ignore_agent_tools:
        agent_config = AGENT_CONFIG.get(selected_ai)
        if agent_config and agent_config["requires_cli"]:
            install_url = agent_config["install_url"]
            if not check_tool(selected_ai):
                if upsert:
                    console.print(Text(
                        f"{selected_ai} not found; installing project files anyway. "
                        f"Install the agent before running workflows: {install_url}",
                        style="yellow",
                    ))
                else:
                    console.print()
                    console.print(
                        _open_block(
                            "Agent Detection Error",
                            [
                                f"[cyan]{selected_ai}[/cyan] not found",
                                f"Install from: [cyan]{install_url}[/cyan]",
                                f"{agent_config['name']} is required to continue with this project type.",
                                "",
                                "Tip: Use [cyan]--ignore-agent-tools[/cyan] to skip this check",
                            ],
                            accent="red",
                        )
                    )
                    raise typer.Exit(1)

    if script_type:
        if script_type not in SCRIPT_TYPE_CHOICES:
            console.print(
                f"[red]Error:[/red] Invalid script type '{script_type}'. Choose from: {', '.join(SCRIPT_TYPE_CHOICES.keys())}"
            )
            raise typer.Exit(1)
        selected_script = script_type
    elif upsert:
        saved_script = saved_options.get("script")
        if not isinstance(saved_script, str) or not saved_script.strip():
            scripts = state.get("scripts")
            context_script = (
                scripts.get("update-context")
                if state.get("integration") == resolved_integration.key and isinstance(scripts, dict)
                else None
            )
            saved_script = (
                {".ps1": "ps", ".sh": "sh"}.get(Path(context_script).suffix)
                if isinstance(context_script, str) else None
            )
        selected_script = (
            _normalize_script_type(saved_script, ".specify/init-options.json")
            if saved_script else ("ps" if os.name == "nt" else "sh")
        )
    else:
        default_script = "ps" if os.name == "nt" else "sh"

        if sys.stdin.isatty():
            selected_script = select_with_arrows(
                SCRIPT_TYPE_CHOICES,
                "Choose script type (or press Enter)",
                default_script,
            )
        else:
            selected_script = default_script

    console.print(f"[cyan]Selected AI assistant:[/cyan] {selected_ai}")
    console.print(f"[cyan]Selected script type:[/cyan] {selected_script}")
    console.print(f"[cyan]Selected workflow profile:[/cyan] {workflow_profile}")
    if len(refresh_profiles) > 1:
        console.print(f"[cyan]Refreshing installed profiles:[/cyan] {', '.join(refresh_profiles)}")

    tracker = StepTracker("Initialize Spec Kit Plus Project")

    sys._specify_tracker_active = True

    tracker.add("precheck", "Check required tools")
    tracker.complete("precheck", "ok")
    tracker.add("ai-select", "Select AI assistant")
    tracker.complete("ai-select", f"{selected_ai}")
    tracker.add("workflow-profile", "Select workflow prompt profile")
    tracker.complete("workflow-profile", workflow_profile)
    tracker.add("script-select", "Select script type")
    tracker.complete("script-select", selected_script)

    tracker.add("integration", "Install integration")
    tracker.add("shared-infra", "Install shared infrastructure")

    for key, label in [
        ("launcher", "Bind Specify launcher"),
        ("project-cognition", "Install project cognition runtime"),
        ("chmod", "Ensure scripts executable"),
        ("constitution", "Constitution setup"),
        ("learning-memory", "Project learning memory"),
        ("git", "Initialize git repository"),
        ("final", "Finalize"),
    ]:
        tracker.add(key, label)

    # Track git error message outside Live context so it persists
    git_error_message = None
    project_cognition_install_warning = None
    project_cognition_baseline_warning = None
    deferred_profiles: dict[str, str] = {}
    launcher_conflicts: list[str] = []
    with Live(
        tracker.render(), console=console, refresh_per_second=8, transient=True
    ) as live:
        tracker.attach_refresh(lambda: live.update(tracker.render()))
        try:
            # Integration-based scaffolding
            from .integrations.manifest import IntegrationManifest
            from .integrations.skill_layout import SkillInstallConflict
            from .launcher import write_project_specify_launcher_config

            # Integration templates resolve launcher placeholders while they are
            # rendered. Persist a source-bound launcher before setup so a fresh
            # project cannot accidentally bake the PATH-level `specify` command
            # into generated workflow guidance.
            tracker.start("launcher")
            write_project_specify_launcher_config(project_path, preserve_conflicting_wrapper=upsert)
            tracker.complete("launcher")

            tracker.start("project-cognition")
            try:
                from specify_cli.specify_runtime import (
                    ensure_binary as _ensure_runtime,
                    write_project_launcher_config as _write_runtime_launcher,
                )

                project_cognition_binary = _ensure_runtime()
                _write_runtime_launcher(project_path, project_cognition_binary)
                init_ok, init_detail = _run_project_cognition_init_empty(
                    project_path, project_cognition_binary
                )
                if init_ok:
                    tracker.complete("project-cognition", init_detail)
                else:
                    project_cognition_baseline_warning = init_detail or "Cognition readiness could not be verified."
                    tracker.error(
                        "project-cognition", "runtime available; cognition blocked"
                    )
            except Exception as exc:
                project_cognition_install_warning = str(exc).strip() or type(exc).__name__
                tracker.error("project-cognition", "required runtime not installed")

            tracker.start("integration")
            manifest = previous_manifest or IntegrationManifest(
                resolved_integration.key, project_path, version=get_speckit_version()
            )
            existing_manifest = manifest.manifest_path.exists()
            if existing_manifest and previous_manifest is None:
                manifest = IntegrationManifest.load(
                    resolved_integration.key,
                    project_path,
                )
            manifest.version = get_speckit_version()

            installed_profiles: list[str] = []
            if isinstance(resolved_integration, _WorkflowProfileSkills):
                installed_profiles = list(recorded_profiles) if upsert else _installed_workflow_profiles(
                    project_path,
                    integration_key=resolved_integration.key,
                    default="classic" if existing_manifest else None,
                )

            # Forward all legacy CLI flags to the integration as parsed_options.
            # Integrations receive every option and decide what to use;
            # irrelevant keys are simply ignored by the integration's setup().
            integration_parsed_options: dict[str, Any] = {}
            if ai_commands_dir:
                integration_parsed_options["commands_dir"] = ai_commands_dir
            if ai_skills:
                integration_parsed_options["skills"] = True
            integration_parsed_options["skills_layout"] = skills_layout

            installed_this_run = False
            for profile in refresh_profiles:
                integration_parsed_options["workflow_profile"] = profile
                try:
                    resolved_integration.setup(
                        project_path,
                        manifest,
                        parsed_options=integration_parsed_options,
                        script_type=selected_script,
                        raw_options=integration_options,
                        **({"reconcile_install": True} if upsert else {}),
                    )
                except SkillInstallConflict as exc:
                    if not upsert:
                        raise
                    deferred_profiles[profile] = str(exc)
                    continue
                installed_this_run = True
                if isinstance(resolved_integration, _WorkflowProfileSkills) and profile not in installed_profiles:
                    installed_profiles.append(profile)
            if not deferred_profiles:
                if preserve_team_config:
                    console.print(Text(
                        "Kept custom Codex configuration; skipped optional team configuration.",
                        style="yellow",
                    ))
                else:
                    _install_codex_team_assets_if_needed(
                        project_path,
                        manifest,
                        resolved_integration.key,
                    )
                _write_integration_json(
                    project_path,
                    resolved_integration.key,
                    selected_script,
                    workflow_profiles=(
                        installed_profiles
                        if isinstance(resolved_integration, _WorkflowProfileSkills)
                        else None
                    ),
                    include_team=(
                        not preserve_team_config
                        or (project_path / ".specify/teams/runtime.json").is_file()
                    ),
                )

            tracker.complete(
                "integration",
                "conflicting profiles preserved" if deferred_profiles else
                resolved_integration.config.get("name", resolved_integration.key),
            )

            # Install shared infrastructure (scripts, templates)
            tracker.start("shared-infra")
            _install_shared_infra(
                project_path,
                selected_script,
                tracker=tracker,
                overwrite_existing=True,
                preserve_modified_tracked=True,
                preserve_conflicting_launcher=upsert,
                launcher_conflicts=launcher_conflicts,
            )
            _bootstrap_integration_context_file(
                project_path,
                resolved_integration,
                manifest,
            )
            if not deferred_profiles:
                resolved_integration.post_init_bootstrap(project_path, manifest)
            if installed_this_run or not deferred_profiles:
                manifest.save()
            tracker.complete("shared-infra", f"scripts ({selected_script}) + templates")

            ensure_executable_scripts(project_path, tracker=tracker)

            ensure_constitution_from_template(
                project_path,
                tracker=tracker,
                constitution_profile=constitution_profile,
            )
            ensure_learning_memory_from_templates(project_path, tracker=tracker)

            if not no_git:
                tracker.start("git")
                if is_git_repo(project_path):
                    tracker.complete("git", "existing repo detected")
                elif should_init_git:
                    success, error_msg = init_git_repo(project_path, quiet=True)
                    if success:
                        tracker.complete("git", "initialized")
                    else:
                        tracker.error("git", "init failed")
                        git_error_message = error_msg
                elif upsert and occupied_directory:
                    tracker.skip("git", "existing directory; Git left unchanged")
                else:
                    tracker.skip("git", "git not available")
            else:
                tracker.skip("git", "--no-git flag")

            # Persist the CLI options so later operations (e.g. preset add)
            # can adapt their behaviour without re-scanning the filesystem.
            # Must be saved BEFORE preset install so _get_skills_dir() works.
            previous_init_opts = load_init_options(project_path)
            init_opts = {
                **saved_options,
                "ai": selected_ai,
                "integration": resolved_integration.key,
                "branch_numbering": branch_numbering or saved_options.get("branch_numbering") or "date",
                "here": here,
                "preset": preset if preset is not None else saved_options.get("preset"),
                "script": selected_script,
                "speckit_version": get_speckit_version(),
                "constitution_profile": constitution_profile,
            }
            previous_profile_map = previous_init_opts.get(
                "workflow_profiles_by_integration",
                {},
            )
            if isinstance(previous_profile_map, dict) and previous_profile_map:
                init_opts["workflow_profiles_by_integration"] = dict(
                    previous_profile_map
                )
            # Ensure ai_skills is set for SkillsIntegration so downstream
            # tools (extensions, presets) emit SKILL.md overrides correctly.
            from .integrations.base import SkillsIntegration as _SkillsPersist

            if isinstance(resolved_integration, _SkillsPersist):
                init_opts["ai_skills"] = True
                init_opts["workflow_profile"] = workflow_profile
                init_opts["installed_workflow_profiles"] = installed_profiles
                profiles_by_integration = init_opts.get(
                    "workflow_profiles_by_integration", {}
                )
                if not isinstance(profiles_by_integration, dict):
                    profiles_by_integration = {}
                else:
                    profiles_by_integration = dict(profiles_by_integration)
                profiles_by_integration[resolved_integration.key] = installed_profiles
                init_opts["workflow_profiles_by_integration"] = profiles_by_integration
            if not deferred_profiles:
                save_init_options(project_path, init_opts)

            # Install preset if specified
            if preset and not deferred_profiles:
                try:
                    from .presets import PresetManager, PresetCatalog, PresetError

                    preset_manager = PresetManager(project_path)
                    speckit_ver = get_speckit_version()

                    # Try local directory first, then catalog
                    local_path = Path(preset).resolve()
                    if local_path.is_dir() and (local_path / "preset.yml").exists():
                        preset_manager.install_from_directory(local_path, speckit_ver)
                    else:
                        preset_catalog = PresetCatalog(project_path)
                        pack_info = preset_catalog.get_pack_info(preset)
                        if not pack_info:
                            console.print(
                                f"[yellow]Warning:[/yellow] Preset '{preset}' not found in catalog. Skipping."
                            )
                        else:
                            try:
                                zip_path = preset_catalog.download_pack(preset)
                                preset_manager.install_from_zip(zip_path, speckit_ver)
                                # Clean up downloaded ZIP to avoid cache accumulation
                                try:
                                    zip_path.unlink(missing_ok=True)
                                except OSError:
                                    # Best-effort cleanup; failure to delete is non-fatal
                                    pass
                            except PresetError as preset_err:
                                console.print(
                                    f"[yellow]Warning:[/yellow] Failed to install preset '{preset}': {preset_err}"
                                )
                except Exception as preset_err:
                    console.print(
                        f"[yellow]Warning:[/yellow] Failed to install preset: {preset_err}"
                    )

            partial = bool(
                deferred_profiles
                or launcher_conflicts
                or project_cognition_install_warning
                or project_cognition_baseline_warning
            )
            tracker.complete("final", "partial" if partial else "project ready")
        except (typer.Exit, SystemExit):
            raise
        except Exception as e:
            phase = next(
                (step["label"] for step in tracker.steps if step["status"] == "running"),
                "Finalize project",
            )
            tracker.error("final", str(e))
            failure_lines = [f"Initialization failed: {e}", f"Step: {phase}"]
            if project_path.is_dir():
                # A project directory can gain files from another writer during
                # setup. Do not recursively delete it after an install conflict.
                failure_lines.append("Partial files were kept. Fix the error, then rerun init . from the project directory.")
            console.print(
                _open_block("Failure", failure_lines, accent="red")
            )
            if debug:
                _env_pairs = [
                    ("Python", sys.version.split()[0]),
                    ("Platform", sys.platform),
                    ("CWD", str(Path.cwd())),
                ]
                _label_width = max(len(k) for k, _ in _env_pairs)
                env_lines = [
                    f"{k.ljust(_label_width)} → [bright_black]{v}[/bright_black]"
                    for k, v in _env_pairs
                ]
                console.print(
                    _open_block("Debug Environment", env_lines, accent="magenta")
                )
            raise typer.Exit(1)
        finally:
            pass

    console.print(tracker.render())
    if partial:
        console.print("\n[yellow]PARTIAL[/yellow] Updated what could be installed safely.")
    else:
        console.print("\n[bold green]Spec Kit Plus project ready.[/bold green]")
    if deferred_profiles:
        for profile, conflict in deferred_profiles.items():
            console.print(Text(f"Kept {profile} unchanged: {conflict}"))
        console.print(Text(
            "Existing integration settings were kept. Review the conflicting path and its "
            "owner, back up any customizations, then rerun the same init command."
        ))
    for conflict in launcher_conflicts:
        console.print(Text(f"Launcher was not refreshed: {conflict}. Fix it and rerun the same init command."))

    if project_cognition_install_warning:
        retry = (
            "Rerun the same init command from this project directory."
            if here
            else "Open the newly created project directory and rerun your installer using init . with the same AI and options."
        )
        console.print()
        console.print(
            _open_block(
                "Project Cognition Runtime",
                [
                    "[yellow]Incomplete:[/yellow] the required project runtime could not be installed or refreshed.",
                    project_cognition_install_warning,
                    "Managed workflow assets were installed where safe; runtime-backed Skills are not confirmed usable.",
                    "",
                    f"[dim]Resolve the reported download or installation error. {retry} If necessary, provide the matching prebuilt specify-runtime binary using SPECIFY_RUNTIME_BIN as a one-time bootstrap seed.[/dim]",
                ],
                accent="yellow",
            )
        )
    if project_cognition_baseline_warning:
        console.print()
        console.print(
            _open_block(
                "Project Cognition Baseline",
                [
                    "[yellow]Incomplete:[/yellow] specify-runtime was installed, but project cognition could not be made ready.",
                    "The installed Skills and project files are retained; do not treat the cognition baseline as ready.",
                    *project_cognition_baseline_warning.splitlines(),
                ],
                accent="yellow",
            )
        )
    if partial:
        raise typer.Exit(10)

    # Show git error details if initialization failed
    if git_error_message:
        console.print()
        console.print(
            _open_block(
                "Git Initialization Failed",
                [
                    "[yellow]Warning:[/yellow] Git repository initialization failed",
                    "",
                    git_error_message,
                    "",
                    "[dim]You can initialize git manually later with:[/dim]",
                    f"[cyan]cd {project_path if not here else '.'}[/cyan]",
                    "[cyan]git init[/cyan]",
                    "[cyan]git add .[/cyan]",
                    '[cyan]git commit -m "Initial commit"[/cyan]',
                ],
                accent="red",
            )
        )

    # Agent folder security notice
    agent_config = AGENT_CONFIG.get(selected_ai)
    if agent_config:
        agent_folder = (
            ai_commands_dir if selected_ai == "generic" else agent_config["folder"]
        )
        if agent_folder:
            console.print()
            console.print(
                _open_block(
                    "Security note",
                    [
                        "Some agents may store credentials, auth tokens, or other identifying and private artifacts in the agent folder within your project.",
                        f"Consider adding [cyan]{agent_folder}[/cyan] (or parts of it) to [cyan].gitignore[/cyan] to prevent accidental credential leakage.",
                    ],
                    accent="yellow",
                )
            )

    claude_skill_conflict = (
        resolved_integration.key == "claude"
        and _print_claude_skill_shadow_warning(project_path)
    )

    steps_lines = []
    if not here:
        steps_lines.append(
            f"1. Go to the project folder: [cyan]cd {project_name}[/cyan]"
        )
        step_num = 2
    else:
        steps_lines.append("1. You're already in the project directory!")
        step_num = 2
    if claude_skill_conflict:
        steps_lines.append(
            f"{step_num}. Resolve the Claude personal-skill conflict shown above, "
            "fully restart Claude Code, and run [cyan]specify check[/cyan]"
        )
        step_num += 1

    # Determine skill display mode for the next-steps panel.
    # Skills integrations should advertise the installed skills directory and
    # render skills-oriented next-step copy, even when their invocation syntax
    # differs across agents.
    from .integrations.base import SkillsIntegration as _SkillsInt

    _is_skills_integration = isinstance(resolved_integration, _SkillsInt)

    codex_skill_mode = selected_ai == "codex" and (ai_skills or _is_skills_integration)
    claude_skill_mode = selected_ai == "claude" and (
        ai_skills or _is_skills_integration
    )
    kimi_skill_mode = selected_ai == "kimi"
    dollar_skill_mode = selected_ai in {"codex", "trae", "zcode"}
    native_skill_mode = _is_skills_integration

    if native_skill_mode and not ai_skills:
        agent_start_labels = {
            "codex": "Codex",
            "claude": "Claude",
            "kimi": "Kimi",
            "agy": "Antigravity",
            "cursor-agent": "Cursor Agent",
            "trae": "Trae",
            "vibe": "Mistral Vibe",
            "zcode": "ZCode",
            "grok": "Grok",
        }
        agent_label = agent_start_labels.get(
            selected_ai,
            resolved_integration.config.get("name", selected_ai).strip(),
        )
        skills_path = resolved_integration.skills_dest(project_path).relative_to(project_path).as_posix()
        steps_lines.append(
            f"{step_num}. Start {agent_label} in this project directory; Spec Kit Plus skills were installed to [cyan]{skills_path}[/cyan]"
        )
        step_num += 1

    if codex_skill_mode:
        team_status = codex_team_runtime_status(project_path, integration_key="codex")
        team_status = _maybe_bootstrap_codex_teams_environment(
            project_path,
            team_status=team_status,
        )
        readiness_lines = [
            f"runtime backend available: [cyan]{team_status['runtime_backend_available']}[/cyan]",
            f"git repo detected: [cyan]{team_status['git_repo_detected']}[/cyan]",
            f"git HEAD available: [cyan]{team_status['git_head_available']}[/cyan]",
            f"leader workspace clean: [cyan]{team_status['leader_workspace_clean']}[/cyan]",
            f"worktree-ready: [cyan]{team_status['worktree_ready']}[/cyan]",
        ]
        if team_status["next_steps"]:
            readiness_lines.append("")
            readiness_lines.append("Next steps")
            readiness_lines.extend(f"- {step}" for step in team_status["next_steps"])
        console.print()
        console.print(
            _open_block("Codex Teams Readiness", readiness_lines, accent="cyan")
        )

    usage_label = "skills" if native_skill_mode else "slash commands"

    def _display_cmd(name: str) -> str:
        if dollar_skill_mode:
            return f"$sp-{name}"
        if kimi_skill_mode:
            return f"/skill:sp-{name}"
        if native_skill_mode:
            return f"/sp-{name}"
        return f"/sp.{name}"

    if workflow_profile == "advanced":

        def _spx_invocation(name: str) -> str:
            skill_name = f"spx-{name}"
            if dollar_skill_mode:
                return f"${skill_name}"
            if kimi_skill_mode:
                return f"/skill:{skill_name}"
            return f"/{skill_name}"

        steps_lines.append(f"{step_num}. Use the independent advanced workflow skills:")
        steps_lines.append(
            "   All spx-* workflow skills and Classic map companions are user-invoked only; invoke each workflow skill explicitly."
        )
        steps_lines.append("   ")
        for name, purpose in (
            ("accept", "guided human product acceptance"),
            ("analyze", "read-only cross-artifact consistency gate"),
            ("ask", "read-only project questions"),
            ("auto", "resume the safest next workflow"),
            ("checklist", "requirements-quality checklist"),
            ("constitution", "project principles and governance"),
            ("debug", "evidence-driven diagnosis and repair"),
            ("deep-research", "pre-plan feasibility evidence"),
            (
                "design",
                "create, refine, or audit one prompt-routed design system; design-first formal adoption through spx-specify, post-Specify return to spx-plan without a second Specify, direct delivery through spx-quick",
            ),
            ("discussion", "resumable product and technical discussion"),
            ("do", "execute project operations and improve verified reusable methods"),
            ("e2e", "scenario-first E2E with explicit coverage and gap accounting"),
            ("explain", "plain-language workflow artifact explanation"),
            ("fast", "trivial leader-direct changes with lightweight review"),
            ("implement", "planned implementation"),
            ("review", "integrated system validation and bounded repair"),
            ("implement-teams", "supported durable-team implementation"),
            ("map-build", "build cognition from a validated scan and prove exact catalog binding"),
            ("map-rebuild", "orchestrate a full cognition rebuild"),
            ("map-scan", "low-cost cognition evidence scan"),
            ("map-update", "incremental cognition maintenance"),
            ("plan", "technical design from a ready specification"),
            ("prd-build", "compile a PRD suite from scan evidence"),
            ("prd-scan", "collect reconstruction-grade PRD evidence"),
            ("quick", "resumable direct delivery at any size"),
            ("specify", "requirements and acceptance"),
            ("test-design", "optional test universe and data pack before tasks"),
            ("tasks", "dependency-aware execution task graph"),
            ("taskstoissues", "explicit GitHub issue export"),
        ):
            steps_lines.append(f"   [cyan]{_spx_invocation(name)}[/cyan] — {purpose}")
        if codex_skill_mode:
            steps_lines.append(
                f"   [cyan]{_spx_invocation('team')}[/cyan] — inspect and manage the Codex team runtime"
            )
            steps_lines.append(
                "   [cyan]sp-teams[/cyan] — optional durable Codex team runtime for work that must outlive one delegated wave"
            )
        steps_lines.append("   ")
        steps_lines.append(
            "   Original Classic map companions for lower-cost model execution (user-invoked only):"
        )
        for name in ("map-scan", "map-build", "map-update"):
            steps_lines.append(f"   [cyan]{_display_cmd(name)}[/cyan]")
        console.print()
        console.print(_open_block("Start Here", steps_lines, accent="cyan"))
        return

    steps_lines.append(f"{step_num}. Start using {usage_label} with your AI agent:")
    steps_lines.append("   ")
    if native_skill_mode:
        steps_lines.append(
            "   All Classic sp-* workflow skills are user-invoked only; invoke each workflow skill explicitly."
        )
        steps_lines.append("   ")
    steps_lines.append("   Core workflow skills")
    constitution_review_text = "Review the seeded default constitution and apply project-specific changes when needed"
    if constitution_profile != "product":
        constitution_review_text = f"Review the seeded {constitution_profile} constitution profile and apply project-specific changes when needed"
    steps_lines.append(
        f"   {step_num}.1 [cyan]{_display_cmd('constitution')}[/] - {constitution_review_text}"
    )
    steps_lines.append(
        f"   {step_num}.2 [cyan]{_display_cmd('specify')}[/] - Create the aligned requirement package"
    )
    steps_lines.append(
        f"   {step_num}.3 [cyan]{_display_cmd('plan')}[/] - Generate the implementation design artifacts"
    )
    steps_lines.append(
        f"   {step_num}.4 [cyan]{_display_cmd('tasks')}[/] - Generate actionable tasks"
    )
    steps_lines.append(
        f"   {step_num}.5 [cyan]{_display_cmd('implement')}[/] - Execute implementation"
    )
    steps_lines.append(
        f"   {step_num}.6 [cyan]{_display_cmd('review')}[/] - Start the integrated product, repair broken paths, and prove required user journeys"
    )
    steps_lines.append(
        f"   {step_num}.7 [cyan]{_display_cmd('accept')}[/] - Guide a human through product acceptance after system review"
    )
    steps_lines.append("   ")
    steps_lines.append("   Support skills")
    steps_lines.append(
        f"   - [cyan]{_display_cmd('do')}[/] - Execute a build, package, test, or repeatable project operation using verified project methods and a resumable DoSession"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('map-scan')}[/] - Inventory the project tree, classify file value, and produce the high-value graph-native evidence baseline for brownfield cognition"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('map-build')}[/] - Reconstruct the schema v5 cognition graph, typed graph claims, path and alias indexes, query-backed runtime outputs, and exact catalog binding from the value-weighted scan baseline"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('map-update')}[/] - Refresh the cognition runtime incrementally after the baseline exists"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('auto')}[/] - Resume the recommended next workflow step from current repository state without naming the exact command manually"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('discussion')}[/] - Mature a rough idea through resumable senior product-engineering discussion before direct Quick delivery or formal specification"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('design')}[/] - Use one prompt-routed collaborative studio to create, refine, or audit a bounded UI change, asking one high-impact question at a time and iterating one concept to explicit approval; local work inherits existing UI style, design-first formal adoption through [cyan]{_display_cmd('specify')}[/], post-Specify adoption returns to [cyan]{_display_cmd('plan')}[/] without a second Specify when requirements stay unchanged, and direct delivery through [cyan]{_display_cmd('quick')}[/]"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('prd-scan')}[/] - Produce heavy reconstruction PRD scan outputs with subagent-mandatory L4 Reconstruction-Ready evidence and config-contracts.json"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('prd-build')}[/] - Compile the final PRD suite from a validated PRD scan package without a second repository scan"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('deep-research')}[/] - Coordinate research, evidence packets, and disposable demos into a traceable Planning Handoff before planning"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('test-design')}[/] - Optionally compile a complete-against-scope test universe, professional cases, and test-data/material pack after [cyan]{_display_cmd('plan')}[/] and before [cyan]{_display_cmd('tasks')}[/]"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('checklist')}[/] - Optional requirements-quality checklist aid after [cyan]{_display_cmd('plan')}[/]"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('analyze')}[/] - Optional read-only diagnostic and legacy revalidation for spec, context, plan, and tasks"
    )
    steps_lines.append(
        f"   - [cyan]{_display_cmd('explain')}[/] - Explain the current spec, plan, tasks, implement, or project cognition/runtime state in plain language"
    )
    if codex_skill_mode:
        steps_lines.append("   ")
        steps_lines.append("   Codex-only runtime")
        steps_lines.append(
            "   - [cyan]sp-teams[/] - Inspect the official Codex team/runtime surface and environment status"
        )
        steps_lines.append(
            "   - [cyan]$sp-teams[/] - Reach the same Codex-only runtime surface from the skills layer"
        )
        steps_lines.append(
            "   - [cyan]$sp-implement-teams[/] - Run implementation through the Codex-only teams execution surface"
        )
    if claude_skill_mode:
        steps_lines.append("   ")
        steps_lines.append("   Claude Agent Teams")
        steps_lines.append(
            "   - [cyan]/sp-implement-teams[/] - Run implementation through Claude Code's native Agent Teams surface"
        )

    console.print()
    console.print(_open_block("Start Here", steps_lines, accent="cyan"))

    enhancement_intro = (
        "Support and gate skills that improve safety and confidence around your specs"
        if native_skill_mode
        else "Support and gate commands that improve safety and confidence around your specs"
    )
    enhancement_lines = [enhancement_intro, ""]
    if codex_skill_mode:
        enhancement_lines.append(
            "○ [cyan]sp-teams[/] [bright_black](codex-only)[/bright_black] - Inspect the official Codex team/runtime surface and environment status"
        )
    enhancement_lines.extend(
        [
            f"○ [cyan]{_display_cmd('map-scan')}[/] [bright_black](required for existing code)[/bright_black] - Inventory the project tree, classify file value, and produce the high-value graph-native evidence baseline before deeper brownfield specification, planning, task generation, or implementation resumes",
            f"○ [cyan]{_display_cmd('map-build')}[/] [bright_black](after map-scan)[/bright_black] - Reconstruct the schema v5 cognition graph, typed graph claims, path and alias indexes, query-backed runtime outputs, and exact catalog binding from the value-weighted scan baseline",
            f"○ [cyan]{_display_cmd('map-update')}[/] [bright_black](after baseline)[/bright_black] - Refresh the project cognition runtime incrementally when changed areas or user supplements land",
            f"○ [cyan]{_display_cmd('auto')}[/] [bright_black](state-driven resume)[/bright_black] - Continue from the recommended next workflow step already recorded in repository state without renaming the canonical downstream command",
            f"○ [cyan]{_display_cmd('discussion')}[/] [bright_black](pre-spec discussion)[/bright_black] - Preserve senior product-engineering discussion state before explicit handoff to [cyan]{_display_cmd('specify')}[/]",
            f"○ [cyan]{_display_cmd('prd-scan')}[/] [bright_black](existing-project PRD scan)[/bright_black] - Produce the heavy reconstruction scan package for reverse-PRD work before final synthesis, including subagent-mandatory evidence and config-contracts.json",
            f"○ [cyan]{_display_cmd('prd-build')}[/] [bright_black](after prd-scan)[/bright_black] - Compile the final PRD suite from a validated scan package without turning build back into an ad hoc scan",
            f"○ [cyan]{_display_cmd('deep-research')}[/] [bright_black](optional feasibility gate)[/bright_black] - Bind the current spec, verify unproven capability chains through evidence or disposable spikes, independently audit them, and publish a digest-bound handoff for [cyan]{_display_cmd('plan')}[/]",
            f"○ [cyan]{_display_cmd('test-design')}[/] [bright_black](optional after plan)[/bright_black] - Compile an evidence-backed test universe, professional case catalog, data/material decisions, gaps, and a pointer-only handoff before [cyan]{_display_cmd('tasks')}[/]",
            f"○ [cyan]{_display_cmd('e2e')}[/] [bright_black](scenario-first E2E)[/bright_black] - Derive abnormal, boundary, state-change and timing scenarios for desktop/mobile, web, CLI and services; execute with available visual-model tools or runners and report every gap",
            f"○ [cyan]{_display_cmd('analyze')}[/] [bright_black](optional diagnostic / legacy revalidation)[/bright_black] - Cross-artifact consistency & alignment report, including boundary guardrail drift when explicitly requested or recorded in existing state",
            f"○ [cyan]{_display_cmd('explain')}[/] [bright_black](optional)[/bright_black] - Explain the current spec, plan, task, implement, or project cognition/runtime artifact in plain language before moving forward",
            f"○ [cyan]{_display_cmd('checklist')}[/] [bright_black](optional)[/bright_black] - Generate quality checklists to validate requirements completeness, clarity, and consistency (after [cyan]{_display_cmd('plan')}[/])",
        ]
    )
    enhancements_title = (
        "Support and gate skills" if native_skill_mode else "Support and gate commands"
    )
    console.print()
    console.print(_open_block(enhancements_title, enhancement_lines, accent="cyan"))


def _require_codex_team_project(project_root: Path) -> str:
    _require_spec_kit_plus_project(project_root)
    current = _read_integration_json(project_root)
    integration_key = current.get("integration")
    if integration_key != "codex":
        console.print(
            "[red]Error:[/red] Codex team runtime is only available for Codex integration projects."
        )
        raise typer.Exit(1)
    return integration_key


def _require_result_project(project_root: Path) -> str:
    _require_spec_kit_plus_project(project_root)
    current = _read_integration_json(project_root)
    integration_key = str(current.get("integration") or "").strip()
    if not integration_key:
        console.print(
            f"[red]Error:[/red] {INTEGRATION_JSON} is missing the integration key."
        )
        raise typer.Exit(1)
    return integration_key


def _run_hook_and_print(
    project_root: Path, event_name: str, payload: dict[str, Any]
) -> None:
    from .hooks.engine import run_quality_hook

    result = run_quality_hook(project_root, event_name, payload)
    print_json(result.to_dict())
    if result.status in {"blocked", "repairable-block"}:
        raise typer.Exit(10)
    if result.status == "error":
        raise typer.Exit(1)


def _validate_hook_output_format(output_format: str) -> None:
    normalized = str(output_format or "").strip().lower()
    if normalized != "json":
        console.print("[red]Error:[/red] Hook commands only support --format json.")
        raise typer.Exit(2)


HOOK_JSON_FORMAT_OPTION = typer.Option("json", "--format", help="Output format: json")


def _normalize_optional_repo_path(
    project_root: Path, raw_value: str | None
) -> str | None:
    if not raw_value:
        return None
    path = Path(raw_value)
    if not path.is_absolute():
        path = (project_root / path).resolve()
    return str(path)


def _resolve_result_context(
    project_root: Path,
    *,
    command_name: str,
    integration_key: str,
    request_id: str | None,
    feature_dir: str | None,
    task_id: str | None,
    workspace: str | None,
    session_slug: str | None,
    lane_id: str | None,
) -> dict[str, Any]:
    normalized_command = command_name.strip().lower()

    resolved_feature_dir: Path | None = None
    resolved_workspace: Path | None = None
    resolved_lane_id = lane_id

    if feature_dir:
        resolved_feature_dir = Path(feature_dir)
        if not resolved_feature_dir.is_absolute():
            resolved_feature_dir = (project_root / resolved_feature_dir).resolve()
    if workspace:
        resolved_workspace = Path(workspace)
        if not resolved_workspace.is_absolute():
            resolved_workspace = (project_root / resolved_workspace).resolve()

    if normalized_command in FEATURE_LANE_RESULT_DIRECTORIES:
        if resolved_feature_dir is None or not resolved_lane_id:
            console.print(
                "[red]Error:[/red] --feature-dir and --lane-id are required for "
                f"{normalized_command} result handoff."
            )
            raise typer.Exit(1)
        return {
            "request_id": None,
            "feature_dir": resolved_feature_dir,
            "task_id": None,
            "quick_workspace": None,
            "debug_session_slug": None,
            "lane_id": resolved_lane_id,
        }

    if normalized_command in WORKSPACE_LANE_RESULT_COMMANDS:
        if resolved_workspace is None or not resolved_lane_id:
            console.print(
                "[red]Error:[/red] --workspace and --lane-id are required for "
                f"{normalized_command} result handoff."
            )
            raise typer.Exit(1)
        return {
            "request_id": None,
            "feature_dir": None,
            "task_id": None,
            "quick_workspace": resolved_workspace,
            "debug_session_slug": None,
            "lane_id": resolved_lane_id,
        }

    if normalized_command == "debug":
        if not session_slug or not resolved_lane_id:
            console.print(
                "[red]Error:[/red] --session-slug and --lane-id are required for debug result handoff."
            )
            raise typer.Exit(1)
        return {
            "request_id": None,
            "feature_dir": None,
            "task_id": None,
            "quick_workspace": None,
            "debug_session_slug": session_slug,
            "lane_id": resolved_lane_id,
        }

    if integration_key == "codex":
        if not request_id:
            console.print(
                "[red]Error:[/red] Codex result handoff paths are runtime-managed "
                "for durable-team requests; pass --request-id <id> or use `sp-teams "
                "submit-result --request-id <id> --result-json <inline-json|@path|->`."
            )
            raise typer.Exit(1)
        return {
            "request_id": request_id,
            "feature_dir": None,
            "task_id": None,
            "quick_workspace": None,
            "debug_session_slug": None,
            "lane_id": None,
        }

    if normalized_command == "implement":
        if resolved_feature_dir is None or not task_id:
            console.print(
                "[red]Error:[/red] --feature-dir and --task-id are required for implement result handoff."
            )
            raise typer.Exit(1)
        return {
            "request_id": None,
            "feature_dir": resolved_feature_dir,
            "task_id": task_id,
            "quick_workspace": None,
            "debug_session_slug": None,
            "lane_id": None,
        }

    console.print(f"[red]Error:[/red] Unsupported result command '{command_name}'.")
    raise typer.Exit(1)


@teams_app.callback(invoke_without_command=True)
def _team_root(
    ctx: typer.Context,
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
    bootstrap: bool = typer.Option(
        False, "--bootstrap", help="Bootstrap a runtime session"
    ),
    dispatch: str | None = typer.Option(
        None, "--dispatch", help="Dispatch request identifier"
    ),
    worker: str = typer.Option(
        "worker-1", "--worker", help="Target worker name for dispatched work"
    ),
    fail: bool = typer.Option(
        False, "--fail", help="Mark a dispatched request as failed"
    ),
    reason: str = typer.Option(
        "synthetic failure", "--reason", help="Failure reason for --fail"
    ),
    cleanup: bool = typer.Option(
        False, "--cleanup", help="Clean up the runtime session"
    ),
):
    if ctx.invoked_subcommand is None:
        if bootstrap or dispatch or fail or cleanup:
            _handle_legacy_team_flags(
                session_id=session_id,
                bootstrap=bootstrap,
                dispatch=dispatch,
                worker=worker,
                fail=fail,
                reason=reason,
                cleanup=cleanup,
            )
            return
        ctx.invoke(team_status, session_id=session_id)


def _handle_legacy_team_flags(
    *,
    session_id: str,
    bootstrap: bool,
    dispatch: str | None,
    worker: str,
    fail: bool,
    reason: str,
    cleanup: bool,
) -> None:
    project_root = Path.cwd()
    _require_codex_team_project(project_root)

    if bootstrap:
        session = session_ops.bootstrap_session(project_root, session_id=session_id)
        console.print(
            f"Bootstrapped session [cyan]{session.session_id}[/cyan] with status [green]{session.status}[/green]."
        )
        return

    if dispatch:
        _require_fresh_project_map_for_execution(
            project_root, command_name="team dispatch"
        )
        record = dispatch_runtime_task(
            project_root,
            session_id=session_id,
            request_id=dispatch,
            target_worker=worker,
        )
        console.print(
            f"Dispatched [cyan]{record.request_id}[/cyan] to [cyan]{record.target_worker}[/cyan]."
        )
        if fail:
            session, failed_record = mark_runtime_failure(
                project_root,
                session_id=session_id,
                request_id=dispatch,
                reason=reason,
            )
            console.print(
                f"Marked request [cyan]{failed_record.request_id}[/cyan] failed; session is now [yellow]{session.status}[/yellow]."
            )
        return

    if cleanup:
        session = session_ops.cleanup_session(project_root, session_id=session_id)
        console.print(f"Cleaned session [cyan]{session.session_id}[/cyan].")
        return

    if fail:
        console.print("[red]Error:[/red] --fail requires --dispatch <request-id>.")
        raise typer.Exit(1)


@teams_app.command("status")
def team_status(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Inspect the Codex-only team/runtime surface for the current project."""
    project_root = Path.cwd()
    integration_key = _require_codex_team_project(project_root)

    console.print(team_help_text())
    console.print(team_availability_message(integration_key))

    status = codex_team_runtime_status(
        project_root, integration_key=integration_key, session_id=session_id
    )
    console.print(runtime_state_summary(project_root))
    console.print(f"runtime backend: {status['runtime_backend'] or 'unavailable'}")
    console.print(f"runtime backend available: {status['runtime_backend_available']}")
    console.print(f"runtime backend source: {status['runtime_backend_source']}")
    console.print(f"executor available: {status['executor_available']}")
    console.print(f"executor mode: {status['executor_mode']}")
    console.print(
        f"native build shell: {status['native_build_shell']['source']} (ready={status['native_build_shell']['ready']})"
    )
    if status["native_build_shell"].get("target_arch"):
        console.print(
            f"native build target arch: {status['native_build_shell']['target_arch']}"
        )
    console.print(f"baseline build: {status['baseline_build']['status']}")
    if status["baseline_build"].get("reason"):
        console.print(f"baseline build reason: {status['baseline_build']['reason']}")
    console.print(f"git repo detected: {status['git_repo_detected']}")
    console.print(f"git HEAD available: {status['git_head_available']}")
    console.print(f"leader workspace clean: {status['leader_workspace_clean']}")
    console.print(f"worktree-ready: {status['worktree_ready']}")
    console.print(f"teams ready: {status['teams_ready']}")
    if status["runtime_state"] is not None:
        console.print(
            f"live session: {status['runtime_state']['session']['session_id']} "
            f"({status['runtime_state']['session']['status']})"
        )
    else:
        console.print("live session: none")
    console.print("runtime config: [cyan].specify/teams/runtime.json[/cyan]")
    if not status["runtime_backend_available"]:
        try:
            ensure_tmux_available()
        except RuntimeEnvironmentError as exc:
            console.print(f"[yellow]Warning:[/yellow] {exc}")
    if status["next_steps"]:
        console.print("[bold]Next steps[/bold]")
        for step in status["next_steps"]:
            console.print(f"- {step}")


@teams_app.command("watch")
def team_watch(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
    refresh_interval: float = typer.Option(
        1.0, "--refresh-interval", help="Refresh interval in seconds"
    ),
    focus: str = typer.Option("", "--focus", help="Initial focused worker or leader"),
    view: str = typer.Option(
        "split", "--view", help="Initial watch view: members, flow, or split"
    ),
):
    """Open the full-screen observer over team members and flow."""
    project_root = Path.cwd()
    _require_codex_team_project(project_root)

    normalized_view = view.strip().lower()
    if normalized_view not in {"members", "flow", "split"}:
        console.print("[red]Error:[/red] --view must be one of: members, flow, split.")
        raise typer.Exit(1)
    if refresh_interval <= 0:
        console.print("[red]Error:[/red] --refresh-interval must be greater than 0.")
        raise typer.Exit(1)

    run_team_watch(
        project_root,
        session_id=session_id,
        refresh_interval=refresh_interval,
        focus=focus.strip(),
        view=normalized_view,
    )


@teams_app.command("await")
def team_await(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Print one non-blocking team monitor snapshot."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    snapshot = session_ops.monitor_summary(project_root, session_id=session_id)
    console.print(f"Monitor snapshot: {snapshot.snapshot_id}")
    console.print(f"Task count: {snapshot.task_count}")
    console.print(f"Worker count: {snapshot.worker_count}")


@teams_app.command("doctor")
def team_doctor_command(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Diagnose team runtime readiness, failures, and recent batches."""

    project_root = Path.cwd()
    integration_key = _require_codex_team_project(project_root)
    report = codex_team_doctor(
        project_root, session_id=session_id, integration_key=integration_key
    )

    status = report["status"]
    transcript = report["transcript"]
    console.print(f"executor available: {status['executor_available']}")
    console.print(f"executor mode: {status['executor_mode']}")
    console.print(f"teams ready: {status['teams_ready']}")
    console.print(
        f"native build shell: {report['native_build_shell']['source']} "
        f"(ready={report['native_build_shell']['ready']})"
    )
    if report["native_build_shell"].get("target_arch"):
        console.print(
            f"native build target arch: {report['native_build_shell']['target_arch']}"
        )
    console.print(f"baseline build: {report['baseline_build']['status']}")
    if report["baseline_build"].get("reason"):
        console.print(f"baseline build reason: {report['baseline_build']['reason']}")
    if status["runtime_state"] is not None:
        console.print(
            f"live session: {status['runtime_state']['session']['session_id']} "
            f"({status['runtime_state']['session']['status']})"
        )
    else:
        console.print("live session: none")

    console.print("[bold]Latest Transcript[/bold]")
    if transcript is None:
        console.print("- none")
    else:
        console.print(f"- path: {transcript.get('path', '')}")
        console.print(f"- returncode: {transcript.get('returncode', 'unknown')}")
        if transcript.get("state_probe"):
            probe = transcript["state_probe"]
            console.print(f"- team: {probe.get('team_name', '')}")
            console.print(f"- phase: {probe.get('phase', 'unknown')}")
        if transcript.get("stderr_tail"):
            console.print(f"- stderr: {transcript['stderr_tail']}")

    console.print("[bold]Failed Dispatches[/bold]")
    failed_dispatches = report["failed_dispatches"]
    if not failed_dispatches:
        console.print("- none")
    else:
        for item in failed_dispatches:
            console.print(
                f"- {item['request_id']} -> {item['target_worker']}: {item['reason']}"
            )

    console.print("[bold]Recent Batches[/bold]")
    recent_batches = report["recent_batches"]
    if not recent_batches:
        console.print("- none")
    else:
        for item in recent_batches:
            console.print(
                f"- {item['batch_name']} ({item['batch_id']}): lane={item['lane_status']} "
                f"repo={item['repo_verification_status']}"
            )


@teams_app.command("live-probe")
def team_live_probe_command(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Run a live Codex team dispatch probe and report its evidence."""

    project_root = Path.cwd()
    integration_key = _require_codex_team_project(project_root)
    try:
        payload = codex_team_live_probe(
            project_root, session_id=session_id, integration_key=integration_key
        )
    except RuntimeEnvironmentError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    console.print(f"probe status: {'passed' if payload['ok'] else 'failed'}")
    console.print(f"probe request: {payload['request_id']}")
    console.print(f"transcript path: {payload['transcript_path']}")
    dispatch = payload.get("dispatch") or {}
    if dispatch.get("reason"):
        console.print(f"dispatch reason: {dispatch['reason']}")


@teams_app.command("sync-back")
def team_sync_back(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
    dry_run: bool = typer.Option(
        False, "--dry-run", help="Show candidate files without copying them"
    ),
    allow_dirty: bool = typer.Option(
        False, "--allow-dirty", help="Allow sync-back when the main workspace is dirty"
    ),
):
    """Preview or copy completed worker changes into the leader workspace."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    if dry_run:
        plan = plan_sync_back(
            project_root, session_id=session_id, allow_dirty=allow_dirty
        )
        console.print("[bold]Sync-back candidates[/bold]")
        if not plan["candidates"]:
            console.print("- none")
            return
        for candidate in plan["candidates"]:
            console.print(f"- {candidate['relative_path']} ({candidate['worker_id']})")
        return

    try:
        result = apply_sync_back(
            project_root, session_id=session_id, allow_dirty=allow_dirty
        )
    except RuntimeError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    console.print(f"Copied {result['copied_count']} file(s) from worker worktrees.")
    for candidate in result["copied"]:
        console.print(f"- {candidate['relative_path']} ({candidate['worker_id']})")


@teams_app.command("resume")
def team_resume(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Resume an existing team session or bootstrap it when absent."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    session, resumed_existing = session_ops.resume_session(
        project_root, session_id=session_id
    )
    if resumed_existing:
        console.print(
            f"Resumed existing session [cyan]{session.session_id}[/cyan] with status [green]{session.status}[/green]."
        )
    else:
        console.print(
            f"Bootstrapped session [cyan]{session.session_id}[/cyan] with status [green]{session.status}[/green]."
        )


@teams_app.command("shutdown")
def team_shutdown(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
    reason: str | None = typer.Option(
        None, "--reason", help="Failure reason for shutdown"
    ),
    requested_by: str | None = typer.Option(
        None, "--requested-by", help="Identity requesting shutdown"
    ),
    acknowledge: bool = typer.Option(
        False, "--acknowledge", help="Acknowledge a pending shutdown"
    ),
    acknowledged_by: str | None = typer.Option(
        None, "--acknowledged-by", help="Identity acknowledging shutdown"
    ),
):
    """Request or acknowledge a coordinated team shutdown."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    if acknowledge:
        if not acknowledged_by:
            console.print("[red]Error:[/red] --acknowledge requires --acknowledged-by.")
            raise typer.Exit(1)
        session_ops.acknowledge_shutdown(
            project_root, session_id=session_id, acknowledged_by=acknowledged_by
        )
        console.print(f"Shutdown acknowledged for session [cyan]{session_id}[/cyan].")
        return
    if not reason or not requested_by:
        console.print(
            "[red]Error:[/red] --reason and --requested-by are required to request a shutdown."
        )
        raise typer.Exit(1)
    session_ops.request_shutdown(
        project_root,
        session_id=session_id,
        reason=reason,
        requested_by=requested_by,
    )
    console.print(f"Shutdown requested for session [cyan]{session_id}[/cyan].")


@teams_app.command("cleanup")
def team_cleanup(
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Clean up a completed team runtime session."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    session = session_ops.cleanup_session(project_root, session_id=session_id)
    console.print(f"Cleaned session [cyan]{session.session_id}[/cyan].")


@teams_app.command("notify-hook", hidden=True)
def team_notify_hook(
    payload_json: str = typer.Argument(..., help="JSON payload from Codex CLI"),
):
    """Internal hook for Codex turn notifications."""
    try:
        payload = json.loads(payload_json)
    except json.JSONDecodeError:
        # Silently ignore invalid JSON
        return

    from .codex_team.auto_dispatch import run_notify_hook

    run_notify_hook(payload)


@teams_app.command("auto-dispatch")
def team_auto_dispatch(
    feature_dir: str = typer.Option(
        ...,
        "--feature-dir",
        help="Feature directory that contains the active implementation state artifacts",
    ),
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Dispatch the next ready parallel implementation batch."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    _require_fresh_project_map_for_execution(
        project_root, command_name="team auto-dispatch"
    )
    try:
        result = route_ready_parallel_batch(
            project_root,
            feature_dir=(project_root / feature_dir).resolve(),
            session_id=session_id,
        )
    except AutoDispatchUnavailableError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc
    except AutoDispatchError as exc:
        console.print(f"[yellow]No auto-dispatch:[/yellow] {exc}")
        raise typer.Exit(1) from exc

    console.print(
        f"Auto-dispatched [cyan]{result.batch_name}[/cyan] from [cyan]{result.feature_dir}[/cyan]: "
        f"{', '.join(result.dispatched_task_ids)}"
    )


@teams_app.command("complete-batch")
def team_complete_batch(
    batch_id: str = typer.Option(..., "--batch-id", help="Dispatched batch identifier"),
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Complete a dispatched batch and release its next ready batch."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)
    try:
        result = complete_dispatched_batch(
            project_root,
            batch_id=batch_id,
            session_id=session_id,
        )
    except AutoDispatchError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    console.print(
        f"Completed batch [cyan]{result.batch_name}[/cyan] ({result.batch_id}) with status "
        f"[green]{result.status}[/green]."
    )
    if result.next_batch_id:
        console.print(
            f"Auto-dispatched next batch [cyan]{result.next_batch_name}[/cyan] ({result.next_batch_id}): "
            f"{', '.join(result.next_dispatched_task_ids or [])}"
        )


@teams_app.command("submit-result")
def team_submit_result(
    request_id: str | None = typer.Option(
        None, "--request-id", help="Dispatch request identifier"
    ),
    result_json: str | None = typer.Option(
        None,
        "--result-json",
        help="Structured WorkerTaskResult JSON: inline, @path, or - for stdin",
    ),
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
    print_schema: bool = typer.Option(
        False, "--print-schema", help="Print the worker result schema and exit"
    ),
):
    """Validate and submit a worker result to its runtime request."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)

    if print_schema:
        console.print(render_schema_help())
        return
    if not request_id:
        console.print(
            "[red]Error:[/red] --request-id is required unless --print-schema is used."
        )
        raise typer.Exit(1)
    if result_json is None:
        console.print(
            "[red]Error:[/red] --result-json is required unless --print-schema is used."
        )
        raise typer.Exit(1)

    try:
        result = normalize_result_submission(
            project_root,
            request_id,
            resolve_agent_text_input(
                result_json,
                project_root=project_root,
                label="result_json",
            ),
        )
        record = submit_runtime_result(
            project_root,
            session_id=session_id,
            request_id=request_id,
            result=result,
        )
    except Exception as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    console.print(
        f"Submitted result for [cyan]{record.request_id}[/cyan] with status "
        f"[green]{record.status}[/green]."
    )


@teams_app.command("result-template")
def team_result_template(
    request_id: str = typer.Option(
        ..., "--request-id", help="Dispatch request identifier"
    ),
):
    """Print the canonical result template without materializing a scratch file."""

    project_root = Path.cwd()
    _require_codex_team_project(project_root)

    try:
        payload = build_request_result_template(project_root, request_id)
    except Exception as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc

    print_json(payload, indent=2)


@teams_app.command("api")
def team_api(
    operation: str = typer.Argument(
        ...,
        help="API operation (status|doctor|live-probe|tasks|auto-dispatch|complete-batch|submit-result)",
    ),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory for auto-dispatch"
    ),
    batch_id: str | None = typer.Option(
        None, "--batch-id", help="Batch identifier for completion"
    ),
    request_id: str | None = typer.Option(
        None, "--request-id", help="Dispatch request identifier for result submission"
    ),
    result_json: str | None = typer.Option(
        None,
        "--result-json",
        help="Worker result JSON for submission: inline, @path, or - for stdin",
    ),
    session_id: str = typer.Option(
        "default", "--session-id", help="Runtime session identifier"
    ),
):
    """Run one machine-readable Codex team API operation."""

    from specify_cli.codex_team.api_surface import TeamApiError, run_team_api_operation

    project_root = Path.cwd()
    try:
        envelope = run_team_api_operation(
            project_root,
            operation,
            feature_dir=feature_dir,
            batch_id=batch_id,
            request_id=request_id,
            result_json=result_json,
            session_id=session_id,
        )
    except TeamApiError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc
    print_json(envelope, default=str)


@result_app.command("path")
def result_path_command(
    command_name: str = typer.Option(
        ...,
        "--command",
        help="Workflow command owning the delegated result",
    ),
    request_id: str | None = typer.Option(
        None, "--request-id", help="Dispatch request id (Codex/runtime-managed paths)"
    ),
    feature_dir: str | None = typer.Option(
        None,
        "--feature-dir",
        help="Feature directory for feature-owned result handoff",
    ),
    task_id: str | None = typer.Option(
        None, "--task-id", help="Task id for implement result handoff"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task or PRD-scan workspace path"
    ),
    session_slug: str | None = typer.Option(
        None, "--session-slug", help="Debug session slug"
    ),
    lane_id: str | None = typer.Option(None, "--lane-id", help="Delegated lane id"),
):
    """Print the canonical delegated-result handoff path."""
    project_root = Path.cwd()
    integration_key = _require_result_project(project_root)
    context = _resolve_result_context(
        project_root,
        command_name=command_name,
        integration_key=integration_key,
        request_id=request_id,
        feature_dir=feature_dir,
        task_id=task_id,
        workspace=workspace,
        session_slug=session_slug,
        lane_id=lane_id,
    )
    try:
        path = build_result_handoff_path(
            project_root,
            command_name=command_name,
            integration_key=integration_key,
            request_id=context["request_id"],
            feature_dir=context["feature_dir"],
            task_id=context["task_id"],
            quick_workspace=context["quick_workspace"],
            debug_session_slug=context["debug_session_slug"],
            lane_id=context["lane_id"],
        )
    except ValueError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc
    print_json(
        {
            "command": command_name,
            "integration": integration_key,
            "path": str(path),
        }
    )


@result_app.command("submit")
def result_submit_command(
    command_name: str = typer.Option(
        ...,
        "--command",
        help="Workflow command owning the delegated result",
    ),
    result_json: str | None = typer.Option(
        None,
        "--result-json",
        help="Structured WorkerTaskResult JSON: inline, @path, or - for stdin",
    ),
    request_id: str | None = typer.Option(
        None, "--request-id", help="Dispatch request id (Codex/runtime-managed paths)"
    ),
    feature_dir: str | None = typer.Option(
        None,
        "--feature-dir",
        help="Feature directory for feature-owned result handoff",
    ),
    task_id: str | None = typer.Option(
        None, "--task-id", help="Task id for implement result handoff"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task or PRD-scan workspace path"
    ),
    session_slug: str | None = typer.Option(
        None, "--session-slug", help="Debug session slug"
    ),
    lane_id: str | None = typer.Option(None, "--lane-id", help="Delegated lane id"),
):
    """Normalize and write a subagent result to the canonical handoff path."""
    project_root = Path.cwd()
    integration_key = _require_result_project(project_root)
    if integration_key == "codex" and not uses_stage_owned_result_channel(command_name):
        console.print(
            "[red]Error:[/red] Codex `result submit` is reserved for stage-owned "
            "native-lane results. Native implement workers return their result "
            "inline for `implement result-merge`; durable team requests use "
            "`sp-teams submit-result`."
        )
        raise typer.Exit(1)

    if result_json is None:
        console.print("[red]Error:[/red] --result-json is required.")
        raise typer.Exit(1)

    context = _resolve_result_context(
        project_root,
        command_name=command_name,
        integration_key=integration_key,
        request_id=request_id,
        feature_dir=feature_dir,
        task_id=task_id,
        workspace=workspace,
        session_slug=session_slug,
        lane_id=lane_id,
    )
    try:
        path, normalized = write_normalized_result_handoff(
            project_root,
            command_name=command_name,
            integration_key=integration_key,
            raw_result=result_json,
            request_id=context["request_id"],
            feature_dir=context["feature_dir"],
            task_id=context["task_id"],
            quick_workspace=context["quick_workspace"],
            debug_session_slug=context["debug_session_slug"],
            lane_id=context["lane_id"],
        )
    except Exception as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(1) from exc
    print_json(
        {
            "status": "ok",
            "command": command_name,
            "integration": integration_key,
            "path": str(path),
            "worker_status": normalized.status,
            "reported_status": normalized.reported_status,
        }
    )


@hook_app.command("preflight")
def hook_preflight_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    task_packet: str | None = typer.Option(
        None, "--task-packet", help="Exact current project-relative canonical task packet"
    ),
    availability_json: str | None = typer.Option(
        None, "--availability-json", help="Previous native scope availability binding JSON"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Run the shared workflow preflight hook and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    if task_packet is not None and (not task_packet or task_packet != task_packet.strip()):
        raise typer.BadParameter("must name an exact non-blank canonical packet", param_hint="--task-packet")
    availability_binding = None
    if availability_json is not None:
        if task_packet is None:
            raise typer.BadParameter("requires --task-packet", param_hint="--availability-json")
        try:
            availability_binding = json.loads(availability_json)
        except (ValueError, TypeError) as exc:
            raise typer.BadParameter("must be a native binding JSON object", param_hint="--availability-json") from exc
        if not isinstance(availability_binding, dict):
            raise typer.BadParameter("must be a native binding JSON object", param_hint="--availability-json")
    _run_hook_and_print(
        project_root,
        "workflow.preflight",
        {
            "command_name": command_name,
            "task_packet": task_packet,
            "availability_binding": availability_binding,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
        },
    )


@hook_app.command("validate-state")
def hook_validate_state_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    autofix: bool = typer.Option(
        False,
        "--autofix",
        help="Append missing required workflow-state contract sections",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate the current workflow source-of-truth state and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.state.validate",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
            "autofix": autofix,
        },
    )


@hook_app.command("validate-artifacts")
def hook_validate_artifacts_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str = typer.Option(
        ..., "--feature-dir", help="Feature directory path"
    ),
    require_accepted: bool = typer.Option(
        False,
        "--require-accepted",
        help="Require terminal human acceptance when validating accept",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate required workflow artifacts and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.artifacts.validate",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "require_accepted": require_accepted,
        },
    )


@hook_app.command("checkpoint")
def hook_checkpoint_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Build a recovery checkpoint payload from the workflow source of truth."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.checkpoint",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
        },
    )


@hook_app.command("validate-packet")
def hook_validate_packet_command(
    packet_file: str = typer.Option(
        ..., "--packet-file", help="Path to WorkerTaskPacket JSON"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate a subagent execution packet and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "delegation.packet.validate",
        {"packet_file": _normalize_optional_repo_path(project_root, packet_file)},
    )


@hook_app.command("validate-result")
def hook_validate_result_command(
    packet_file: str = typer.Option(
        ..., "--packet-file", help="Path to WorkerTaskPacket JSON"
    ),
    result_file: str = typer.Option(
        ..., "--result-file", help="Path to subagent result JSON"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate a subagent result against its packet and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "delegation.join.validate",
        {
            "packet_file": _normalize_optional_repo_path(project_root, packet_file),
            "result_file": _normalize_optional_repo_path(project_root, result_file),
        },
    )


@hook_app.command("monitor-context")
def hook_monitor_context_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    trigger: str = typer.Option(
        "turn-progress", "--trigger", help="Structural context-monitor trigger"
    ),
    context_usage: int | None = typer.Option(
        None, "--context-usage", help="Optional context usage percentage"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Monitor context pressure and emit checkpoint recommendations as JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.context.monitor",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
            "trigger": trigger,
            "context_usage_percent": context_usage,
        },
    )


@hook_app.command("validate-session-state")
def hook_validate_session_state_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate cross-file session state consistency and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.session_state.validate",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
        },
    )


@hook_app.command("render-statusline")
def hook_render_statusline_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Render a compact workflow statusline summary and return JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.statusline.render",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
        },
    )


@hook_app.command("validate-read-path")
def hook_validate_read_path_command(
    target_path: str = typer.Option(
        ..., "--target-path", help="Path the workflow wants to read"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate whether a read target stays inside workflow-safe path boundaries."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.read_guard.validate",
        {"target_path": _normalize_optional_repo_path(project_root, target_path)},
    )


@hook_app.command("validate-prompt")
def hook_validate_prompt_command(
    prompt_text: str | None = typer.Option(
        None, "--prompt-text", help="Prompt text to validate"
    ),
    prompt_stdin: bool = typer.Option(
        False, "--prompt-stdin", help="Read prompt text from stdin"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate prompt text for explicit workflow-bypass or override language."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    if prompt_stdin:
        resolved_prompt_text = sys.stdin.read()
    else:
        resolved_prompt_text = prompt_text or ""
    if not resolved_prompt_text.strip():
        raise typer.BadParameter(
            "prompt text is required; pass --prompt-text or --prompt-stdin"
        )
    _run_hook_and_print(
        project_root,
        "workflow.prompt_guard.validate",
        {"prompt_text": resolved_prompt_text},
    )


@hook_app.command("validate-boundary")
def hook_validate_boundary_command(
    from_command: str = typer.Option(
        ..., "--from-command", help="Current workflow command"
    ),
    to_command: str = typer.Option(
        ..., "--to-command", help="Requested next workflow command"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate whether a workflow command transition is allowed."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.boundary.validate",
        {"from_command": from_command, "to_command": to_command},
    )


@hook_app.command("validate-phase-boundary")
def hook_validate_phase_boundary_command(
    from_phase_mode: str = typer.Option(
        ..., "--from-phase-mode", help="Current phase mode"
    ),
    to_phase_mode: str = typer.Option(
        ..., "--to-phase-mode", help="Requested next phase mode"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate whether a workflow phase transition is allowed."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.phase_boundary.validate",
        {"from_phase_mode": from_phase_mode, "to_phase_mode": to_phase_mode},
    )


@hook_app.command("validate-commit")
def hook_validate_commit_command(
    commit_message: str = typer.Option(
        ..., "--commit-message", help="Commit message to validate"
    ),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Optional feature directory for tracker validation"
    ),
    commit_intent: str = typer.Option(
        "finalize",
        "--commit-intent",
        help="Commit intent: finalize or external-evidence-checkpoint",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Validate commit message and workflow state for final or evidence commits."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.commit.validate",
        {
            "commit_message": commit_message,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "commit_intent": commit_intent,
        },
    )


@hook_app.command("workflow-policy")
def hook_workflow_policy_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    trigger: str = typer.Option(
        "manual", "--trigger", help="Native or workflow trigger name"
    ),
    requested_action: str | None = typer.Option(
        None, "--requested-action", help="Requested high-level action"
    ),
    prior_redirect_count: int | None = typer.Option(
        None,
        "--prior-redirect-count",
        help="Number of prior redirect outcomes for this active workflow",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Evaluate workflow policy and return normalized enforcement JSON."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    payload = {
        "command_name": command_name,
        "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
        "workspace": _normalize_optional_repo_path(project_root, workspace),
        "session_file": _normalize_optional_repo_path(project_root, session_file),
        "trigger": trigger,
        "requested_action": requested_action or "",
    }
    if prior_redirect_count is not None:
        payload["prior_redirect_count"] = prior_redirect_count
    _run_hook_and_print(
        project_root,
        "workflow.policy.evaluate",
        payload,
    )


@hook_app.command("build-compaction")
def hook_build_compaction_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    trigger: str = typer.Option("manual", "--trigger", help="Compaction trigger name"),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Build a structured compaction artifact for resumable workflow recovery."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.compaction.build",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
            "trigger": trigger,
        },
    )


@hook_app.command("read-compaction")
def hook_read_compaction_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    feature_dir: str | None = typer.Option(
        None, "--feature-dir", help="Feature directory path"
    ),
    workspace: str | None = typer.Option(
        None, "--workspace", help="Quick-task workspace path"
    ),
    session_file: str | None = typer.Option(
        None, "--session-file", help="Debug session file path"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Read the latest structured compaction artifact for a workflow scope."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.compaction.read",
        {
            "command_name": command_name,
            "feature_dir": _normalize_optional_repo_path(project_root, feature_dir),
            "workspace": _normalize_optional_repo_path(project_root, workspace),
            "session_file": _normalize_optional_repo_path(project_root, session_file),
        },
    )


@hook_app.command("signal-learning")
def hook_signal_learning_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    retry_attempts: int = typer.Option(
        0, "--retry-attempts", help="Retry or recovery attempts observed"
    ),
    hypothesis_changes: int = typer.Option(
        0, "--hypothesis-changes", help="Major hypothesis changes observed"
    ),
    validation_failures: int = typer.Option(
        0, "--validation-failures", help="Validation failures observed"
    ),
    artifact_rewrites: int = typer.Option(
        0, "--artifact-rewrites", help="Artifact rewrites observed"
    ),
    command_failures: int = typer.Option(
        0, "--command-failures", help="Failed command attempts observed"
    ),
    user_corrections: int = typer.Option(
        0, "--user-corrections", help="User corrections observed"
    ),
    route_changes: int = typer.Option(
        0, "--route-changes", help="Workflow routing changes observed"
    ),
    scope_changes: int = typer.Option(
        0, "--scope-changes", help="Scope changes observed"
    ),
    false_starts: list[str] | None = typer.Option(
        None, "--false-start", help="Misleading first attempts or false leads"
    ),
    hidden_dependencies: list[str] | None = typer.Option(
        None, "--hidden-dependency", help="Hidden dependencies discovered"
    ),
    trigger_signals: list[str] | None = typer.Option(
        None,
        "--trigger-signal",
        help="Explicit reusable-learning trigger, for example user_correction, blocker_recovery, state_loss, or cognition_gap",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Detect workflow friction that should trigger a learning review."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.learning.signal",
        {
            "command_name": command_name,
            "retry_attempts": retry_attempts,
            "hypothesis_changes": hypothesis_changes,
            "validation_failures": validation_failures,
            "artifact_rewrites": artifact_rewrites,
            "command_failures": command_failures,
            "user_corrections": user_corrections,
            "route_changes": route_changes,
            "scope_changes": scope_changes,
            "false_starts": false_starts or [],
            "hidden_dependencies": hidden_dependencies or [],
            "trigger_signals": trigger_signals or [],
        },
    )


@hook_app.command("review-learning")
def hook_review_learning_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    terminal_status: str = typer.Option(
        ...,
        "--terminal-status",
        help="Terminal workflow status, for example resolved or blocked",
    ),
    decision: str | None = typer.Option(
        None,
        "--decision",
        help="Learning review decision: none, captured, deferred, auto-captured, or manual-capture-needed",
    ),
    rationale: str | None = typer.Option(
        None,
        "--rationale",
        help="Why no reusable learning exists or why capture was deferred",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Enforce a learning review before terminal workflow closeout."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    learning_review = None
    if decision is not None or rationale is not None:
        learning_review = {"decision": decision or "", "rationale": rationale or ""}
    _run_hook_and_print(
        project_root,
        "workflow.learning.review",
        {
            "command_name": command_name,
            "terminal_status": terminal_status,
            "learning_review": learning_review,
        },
    )


@hook_app.command("capture-learning")
def hook_capture_learning_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    learning_type: str = typer.Option(..., "--type", help="Learning type"),
    summary: str = typer.Option(..., "--summary", help="One-line learning summary"),
    evidence: str = typer.Option(
        ..., "--evidence", help="Supporting evidence or context"
    ),
    recurrence_key: str | None = typer.Option(
        None, "--recurrence-key", help="Stable deduplication key"
    ),
    signal_strength: str = typer.Option(
        "medium", "--signal", help="Signal strength: low, medium, or high"
    ),
    applies_to: list[str] | None = typer.Option(
        None, "--applies-to", help="Commands this learning should influence"
    ),
    default_scope: str | None = typer.Option(
        None, "--scope", help="Default sharing scope label"
    ),
    confirm: bool = typer.Option(
        False,
        "--confirm",
        help="Promote directly into project learnings instead of leaving as a candidate",
    ),
    pain_score: int | None = typer.Option(
        None, "--pain-score", help="Workflow friction score that triggered capture"
    ),
    false_starts: list[str] | None = typer.Option(
        None, "--false-start", help="Misleading first attempts or false leads"
    ),
    rejected_paths: list[str] | None = typer.Option(
        None, "--rejected-path", help="Rejected diagnosis or implementation paths"
    ),
    decisive_signal: str | None = typer.Option(
        None, "--decisive-signal", help="Evidence that made the learning clear"
    ),
    root_cause_family: str | None = typer.Option(
        None, "--root-cause-family", help="Stable root-cause family label"
    ),
    injection_targets: list[str] | None = typer.Option(
        None,
        "--injection-target",
        help="Workflow, document, or rule surface that should receive the learning",
    ),
    promotion_hint: str | None = typer.Option(
        None, "--promotion-hint", help="When or how this candidate should be promoted"
    ),
    problem: str | None = typer.Option(
        None, "--problem", help="Failure mode or situation this learning addresses"
    ),
    recommended_action: str | None = typer.Option(
        None, "--action", help="Imperative action a future agent should take"
    ),
    avoid: list[str] | None = typer.Option(
        None, "--avoid", help="Action or path a future agent should avoid"
    ),
    trigger_signals: list[str] | None = typer.Option(
        None, "--trigger", help="Observable signal that should activate this learning"
    ),
    success_criteria: list[str] | None = typer.Option(
        None, "--success", help="Observable condition proving the guidance worked"
    ),
    exceptions: list[str] | None = typer.Option(
        None, "--exception", help="Condition where this learning should not be applied"
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Capture a structured learning candidate through the hook surface."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.learning.capture",
        {
            "command_name": command_name,
            "learning_type": learning_type,
            "summary": summary,
            "evidence": evidence,
            "recurrence_key": recurrence_key,
            "signal_strength": signal_strength,
            "applies_to": applies_to or [],
            "default_scope": default_scope,
            "confirm": confirm,
            "pain_score": pain_score,
            "false_starts": false_starts or [],
            "rejected_paths": rejected_paths or [],
            "decisive_signal": decisive_signal,
            "root_cause_family": root_cause_family,
            "injection_targets": injection_targets or [],
            "promotion_hint": promotion_hint,
            "problem": problem,
            "recommended_action": recommended_action,
            "avoid": avoid or [],
            "trigger_signals": trigger_signals or [],
            "success_criteria": success_criteria or [],
            "exceptions": exceptions or [],
        },
    )


@hook_app.command("inject-learning")
def hook_inject_learning_command(
    command_name: str = typer.Option(..., "--command", help="Workflow command name"),
    learning_type: str = typer.Option(..., "--type", help="Learning type"),
    summary: str = typer.Option("", "--summary", help="One-line learning summary"),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Derive prevention targets for a captured learning."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "workflow.learning.inject",
        {
            "command_name": command_name,
            "learning_type": learning_type,
            "summary": summary,
        },
    )


@hook_app.command("mark-dirty")
def hook_mark_dirty_command(
    reason: str = typer.Option(
        ...,
        "--reason",
        help="Why the current work needs a manual dirty override/fallback",
    ),
    origin_command: str = typer.Option(
        "",
        "--origin-command",
        help="Optional workflow command that created the dirty fallback",
    ),
    origin_feature_dir: str = typer.Option(
        "",
        "--origin-feature-dir",
        help="Optional feature directory that created the dirty fallback",
    ),
    origin_lane_id: str = typer.Option(
        "", "--origin-lane-id", help="Optional lane id that created the dirty fallback"
    ),
    packet_file: str = typer.Option(
        "",
        "--packet-file",
        help="Optional WorkerTaskPacket JSON used to derive dirty scope paths",
    ),
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Mark the project map dirty as the shared manual override/fallback."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "project_cognition.mark_dirty",
        {
            "reason": reason,
            "origin_command": origin_command.strip(),
            "origin_feature_dir": origin_feature_dir.strip(),
            "origin_lane_id": origin_lane_id.strip(),
            "packet_file": _normalize_optional_repo_path(project_root, packet_file),
        },
    )


@hook_app.command("complete-refresh")
def hook_complete_refresh_command(
    output_format: str = HOOK_JSON_FORMAT_OPTION,
):
    """Finalize a successful project cognition refresh through the shared hook surface."""
    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    _validate_hook_output_format(output_format)
    _run_hook_and_print(
        project_root,
        "project_cognition.complete_refresh",
        {},
    )


@app.command()
def check():
    """Check that all required tools are installed."""
    show_banner()
    console.print("[bold]Checking for installed tools...[/bold]\n")

    tracker = StepTracker("Check Available Tools")

    tracker.add("git", "Git version control")
    git_ok = check_tool("git", tracker=tracker)

    agent_results = {}
    for agent_key, agent_config in AGENT_CONFIG.items():
        if agent_key == "generic":
            continue  # Generic is not a real agent to check
        agent_name = agent_config["name"]
        requires_cli = agent_config["requires_cli"]

        tracker.add(agent_key, agent_name)

        if requires_cli:
            agent_results[agent_key] = check_tool(agent_key, tracker=tracker)
        else:
            # IDE-based agent - skip CLI check and mark as optional
            tracker.skip(agent_key, "IDE-based, no CLI check")
            agent_results[agent_key] = False  # Don't count IDE agents as "found"

    # Check VS Code variants (not in agent config)
    tracker.add("code", "Visual Studio Code")
    check_tool("code", tracker=tracker)

    tracker.add("code-insiders", "Visual Studio Code Insiders")
    check_tool("code-insiders", tracker=tracker)

    console.print(tracker.render())

    specify_candidates = _command_path_candidates("specify")
    if specify_candidates:
        console.print()
        rows = [("Active", f"[dim]{_current_specify_entrypoint()}[/dim]")]
        rows.append(("Module", f"[dim]{Path(__file__).resolve()}[/dim]"))
        if len(specify_candidates) > 1:
            rows.append(
                ("PATH Entries", f"[yellow]{len(specify_candidates)} found[/yellow]")
            )
        else:
            rows.append(("PATH Entries", "1 found"))
        console.print(
            _cli_panel(
                _labeled_grid(rows), title="Specify CLI Path", border_style="cyan"
            )
        )

        if len(specify_candidates) > 1:
            console.print(
                "[yellow]Warning:[/yellow] Multiple `specify` executables are on PATH. A stale copy can shadow the latest install."
            )
            for candidate in specify_candidates:
                console.print(f"- [dim]{candidate}[/dim]")
            console.print(
                "[dim]Clean old pip/conda installs or reorder PATH, then verify `specify --help` shows the expected commands.[/dim]"
            )

    project_root = Path.cwd()
    blocking_compatibility_issues: list[dict[str, str]] = []
    project_config = project_root / ".specify" / "config.json"
    if project_config.exists():
        try:
            loaded = json.loads(project_config.read_text(encoding="utf-8"))
        except (json.JSONDecodeError, OSError):
            loaded = None

        console.print()
        if isinstance(loaded, dict) and isinstance(
            loaded.get("specify_launcher"), dict
        ):
            launcher = loaded["specify_launcher"]
            argv = launcher.get("argv")
            command = launcher.get("command")
            rows = [
                ("Project", f"[dim]{project_root}[/dim]"),
                ("Launcher", "[green]configured[/green]"),
            ]
            if isinstance(command, str) and command.strip():
                rows.append(("Command", f"[dim]{command}[/dim]"))
            elif isinstance(argv, list) and argv:
                rows.append(
                    ("Command", f"[dim]{' '.join(str(item) for item in argv)}[/dim]")
                )
            console.print(
                _cli_panel(
                    _labeled_grid(rows), title="Project Launcher", border_style="green"
                )
            )
        else:
            rows = [
                ("Project", f"[dim]{project_root}[/dim]"),
                ("Launcher", "[yellow]missing[/yellow]"),
                ("Mode", "[yellow]compatibility mode[/yellow]"),
            ]
            console.print(
                _cli_panel(
                    _labeled_grid(rows), title="Project Launcher", border_style="yellow"
                )
            )
            console.print(
                "[yellow]Warning:[/yellow] This project has Spec Kit state but no persisted project launcher. "
                "Runtime helper commands may fall back to PATH `specify` compatibility mode."
            )
            console.print(
                "[dim]Re-run `uvx --refresh --from git+https://github.com/chenziyang110/spec-kit-plus.git specify init --here --force --ai <agent>` from the project root to persist a trusted launcher.[/dim]"
            )

    if (project_root / ".specify").exists():
        from .launcher import diagnose_project_runtime_compatibility

        compatibility_issues = diagnose_project_runtime_compatibility(project_root)
        if compatibility_issues:
            blocking_compatibility_issues = [
                issue
                for issue in compatibility_issues
                if issue.get("severity") == "repairable-block"
            ]
            console.print()
            rows = [
                ("Project", f"[dim]{project_root}[/dim]"),
                ("Issues", f"[yellow]{len(compatibility_issues)} detected[/yellow]"),
            ]
            console.print(
                _cli_panel(
                    _labeled_grid(rows),
                    title="Project Compatibility",
                    border_style="yellow",
                )
            )
            for issue in compatibility_issues:
                console.print(f"- [yellow]{issue['summary']}[/yellow]")
                console.print(f"  [dim]{issue['repair']}[/dim]")

    if blocking_compatibility_issues:
        console.print(
            "\n[bold yellow]Specify CLI is installed, but this project is not ready "
            "until the repairable compatibility block above is resolved.[/bold yellow]"
        )
        raise typer.Exit(10)

    console.print("\n[bold green]Specify CLI is ready to use![/bold green]")

    if not git_ok:
        console.print("[dim]Tip: Install git for repository management[/dim]")

    if not any(agent_results.values()):
        console.print("[dim]Tip: Install an AI assistant for the best experience[/dim]")


@app.command()
def version():
    """Display version and system information."""
    import platform
    import importlib.metadata

    show_banner()

    # Get CLI version from package metadata
    cli_version = "unknown"
    try:
        cli_version = importlib.metadata.version("specify-cli")
    except Exception:
        # Fallback: try reading from pyproject.toml if running from source
        try:
            import tomllib

            pyproject_path = Path(__file__).parent.parent.parent / "pyproject.toml"
            if pyproject_path.exists():
                with open(pyproject_path, "rb") as f:
                    data = tomllib.load(f)
                    cli_version = data.get("project", {}).get("version", "unknown")
        except Exception:
            pass

    info_table = Table(show_header=False, box=None, padding=(0, 2))
    info_table.add_column("Key", style="cyan", justify="right")
    info_table.add_column("Value", style="white")

    info_table.add_row("CLI Version", cli_version)
    info_table.add_row("", "")
    info_table.add_row("Python", platform.python_version())
    info_table.add_row("Platform", platform.system())
    info_table.add_row("Architecture", platform.machine())
    info_table.add_row("OS Version", platform.version())
    info_table.add_row("", "")
    info_table.add_row("Executable", _current_specify_entrypoint())
    info_table.add_row("Module Path", str(Path(__file__).resolve()))

    specify_candidates = _command_path_candidates("specify")
    if specify_candidates:
        info_table.add_row("PATH Entries", str(len(specify_candidates)))

    panel = Panel(
        info_table,
        title="[bold cyan]Specify CLI Information[/bold cyan]",
        border_style="cyan",
        padding=(1, 2),
    )

    console.print(panel)
    if len(specify_candidates) > 1:
        console.print(
            "[yellow]Warning:[/yellow] Multiple `specify` executables are on PATH:"
        )
        for candidate in specify_candidates:
            console.print(f"- [dim]{candidate}[/dim]")
        console.print(
            "[dim]If a new workflow command is missing, remove stale pip/conda/uv tool installs or move the latest entry earlier on PATH.[/dim]"
        )
    console.print()


class LintTier(str, Enum):
    light = "light"
    standard = "standard"
    deep = "deep"


@app.command()
def lint(
    dir: str = typer.Option(
        ".",
        "--dir",
        "--feature-dir",
        help="Feature directory path (containing spec.md, alignment.md, etc.). --feature-dir is an alias for --dir.",
    ),
    tier: LintTier = typer.Option(
        LintTier.standard, "--tier", help="Check tier: light, standard, deep"
    ),
    output_format: TextJsonFormat = typer.Option(
        TextJsonFormat.text,
        "--format",
        help="Output format: text for humans, compact JSON for agents",
    ),
    show_passes: bool = typer.Option(
        False,
        "--show-passes",
        help="Include passing check names in JSON output",
    ),
    show_version: bool = typer.Option(
        False, "--version", help="Print specify-runtime version and exit"
    ),
    force_download: bool = typer.Option(
        False,
        "--force-download",
        help="Re-download specify-runtime binary even if cached",
    ),
):
    """Run spec quality gate checks on a feature directory.

    Downloads the unified specify-runtime binary on first run when needed.
    """
    if force_download:
        from specify_cli.specify_runtime import ensure_binary

        ensure_binary(force=True)
    if show_version:
        from specify_cli.specify_runtime import ensure_binary

        binary = ensure_binary()
        version_args = [str(binary), "version"]
        if output_format == TextJsonFormat.json:
            version_args.extend(["--format", "json"])
        raise typer.Exit(code=subprocess.run(version_args, check=False).returncode)

    # Prefer --feature-dir when talking to specify-runtime (matches the rest of the CLI).
    validate_args = [
        "--feature-dir",
        dir,
        "--tier",
        tier.value,
        "--format",
        output_format.value,
    ]
    if show_passes:
        validate_args.append("--show-passes")
    try:
        payload = run_specify_runtime(
            ["validate", "spec", *validate_args],
            cwd=Path.cwd(),
            check=False,
            install_if_missing=True,
        )
    except SpecifyRuntimeError as exc:
        console.print(f"[red]Error:[/red] {exc}")
        raise typer.Exit(code=1)

    if output_format == TextJsonFormat.json:
        print_json(payload, indent=2)
    else:
        summary = str(payload.get("summary") or payload.get("status") or "").strip()
        if summary:
            console.print(summary)

    status = str(payload.get("status") or "error")
    if status in {"ok", "warn", "repaired"}:
        raise typer.Exit(code=0)
    if status in {"blocked", "repairable-block"}:
        raise typer.Exit(code=10)
    if status in {"invalid", "usage-error"}:
        raise typer.Exit(code=2)
    raise typer.Exit(code=1)


# ===== Extension Commands =====

extension_app = typer.Typer(
    name="extension",
    help="Manage spec-kit extensions",
    add_completion=False,
)
app.add_typer(extension_app, name="extension")

catalog_app = typer.Typer(
    name="catalog",
    help="Manage extension catalogs",
    add_completion=False,
)
extension_app.add_typer(catalog_app, name="catalog")

preset_app = typer.Typer(
    name="preset",
    help="Manage spec-kit presets",
    add_completion=False,
)
app.add_typer(preset_app, name="preset")

preset_catalog_app = typer.Typer(
    name="catalog",
    help="Manage preset catalogs",
    add_completion=False,
)
preset_app.add_typer(preset_catalog_app, name="catalog")


def get_speckit_version() -> str:
    """Get current spec-kit version."""
    import importlib.metadata

    try:
        return importlib.metadata.version("specify-cli")
    except Exception:
        # Fallback: try reading from pyproject.toml
        try:
            import tomllib

            pyproject_path = Path(__file__).parent.parent.parent / "pyproject.toml"
            if pyproject_path.exists():
                with open(pyproject_path, "rb") as f:
                    data = tomllib.load(f)
                    return data.get("project", {}).get("version", "unknown")
        except Exception:
            # Intentionally ignore any errors while reading/parsing pyproject.toml.
            # If this lookup fails for any reason, we fall back to returning "unknown" below.
            pass
    return "unknown"


# ===== Integration Commands =====

integration_app = typer.Typer(
    name="integration",
    help="Manage AI agent integrations",
    add_completion=False,
)
app.add_typer(integration_app, name="integration")

# ===== Debug Commands =====

try:
    from .debug.cli import debug_app
except ModuleNotFoundError as exc:
    missing_debug_dependency = exc.name or "required debug dependency"
    debug_app = typer.Typer(
        name="debug",
        help="Systematic and resumable bug investigation and fixing (debug runtime dependency missing)",
        add_completion=False,
    )

    @debug_app.callback(invoke_without_command=True)
    def _debug_unavailable_callback(ctx: typer.Context) -> None:
        if ctx.invoked_subcommand is not None:
            return
        console.print(
            f"[red]Error:[/red] Debug command is unavailable because '{missing_debug_dependency}' is not installed."
        )
        console.print(
            "Install the missing dependency and retry, or use a non-debug workflow command."
        )
        raise typer.Exit(1)


app.add_typer(debug_app, name="debug")
# Register sp-debug as an alias per TOL-03
app.add_typer(debug_app, name="sp-debug")


INTEGRATION_JSON = ".specify/integration.json"
WORKFLOW_PROFILE_ORDER = ("classic", "advanced")
WORKFLOW_PROFILE_CHOICES = frozenset(WORKFLOW_PROFILE_ORDER)


def _installed_workflow_profiles(
    project_root: Path,
    *,
    integration_key: str | None = None,
    default: str | None = "classic",
) -> list[str]:
    """Return valid profiles owned by one integration in install order."""
    opts = load_init_options(project_root)
    profiles: list[str] = []
    profiles_by_integration = opts.get("workflow_profiles_by_integration")
    raw_profiles: Any = None
    if integration_key and isinstance(profiles_by_integration, dict):
        raw_profiles = profiles_by_integration.get(integration_key)

    legacy_owner = opts.get("integration") or opts.get("ai")
    may_read_legacy = integration_key is None or legacy_owner is None or legacy_owner == integration_key
    if raw_profiles is None and may_read_legacy:
        raw_profiles = opts.get("installed_workflow_profiles")
    if isinstance(raw_profiles, list):
        for profile in raw_profiles:
            if isinstance(profile, str) and profile in WORKFLOW_PROFILE_CHOICES and profile not in profiles:
                profiles.append(profile)

    if may_read_legacy:
        current = opts.get("workflow_profile")
        if isinstance(current, str) and current in WORKFLOW_PROFILE_CHOICES and current not in profiles:
            profiles.append(current)
    if not profiles and default in WORKFLOW_PROFILE_CHOICES:
        profiles.append(default)
    return profiles


def _remove_workflow_profile_ownership(
    opts: dict[str, Any],
    integration_key: str,
) -> None:
    """Remove one integration's profile history without erasing other owners."""
    profiles_by_integration = opts.get("workflow_profiles_by_integration")
    if isinstance(profiles_by_integration, dict):
        updated = dict(profiles_by_integration)
        updated.pop(integration_key, None)
        if updated:
            opts["workflow_profiles_by_integration"] = updated
        else:
            opts.pop("workflow_profiles_by_integration", None)


def _read_integration_json(project_root: Path) -> dict[str, Any]:
    """Load ``.specify/integration.json``.  Returns ``{}`` when missing."""
    path = project_root / INTEGRATION_JSON
    if not path.exists():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        console.print(f"[red]Error:[/red] {path} contains invalid JSON.")
        console.print(f"Please fix or delete {INTEGRATION_JSON} and retry.")
        console.print(f"[dim]Details:[/dim] {exc}")
        raise typer.Exit(1)
    except OSError as exc:
        console.print(f"[red]Error:[/red] Could not read {path}.")
        console.print(
            f"Please fix file permissions or delete {INTEGRATION_JSON} and retry."
        )
        console.print(f"[dim]Details:[/dim] {exc}")
        raise typer.Exit(1)
    if not isinstance(data, dict):
        console.print(
            f"[red]Error:[/red] {path} must contain a JSON object, got {type(data).__name__}."
        )
        console.print(f"Please fix or delete {INTEGRATION_JSON} and retry.")
        raise typer.Exit(1)
    return data


def _write_integration_json(
    project_root: Path,
    integration_key: str,
    script_type: str,
    workflow_profiles: list[str] | None = None,
    *,
    include_team: bool = True,
) -> None:
    """Write ``.specify/integration.json`` for *integration_key*."""
    from .atomic_io import atomic_write_text, safe_local_state_path

    script_ext = "sh" if script_type == "sh" else "ps1"
    dest = safe_local_state_path(project_root / INTEGRATION_JSON, root=project_root)
    dest.parent.mkdir(parents=True, exist_ok=True)
    payload: dict[str, Any] = {
        "integration": integration_key,
        "version": get_speckit_version(),
        "scripts": {
            "update-context": f".specify/integrations/{integration_key}/scripts/update-context.{script_ext}",
        },
    }
    valid_profiles = [
        profile
        for profile in dict.fromkeys(workflow_profiles or [])
        if profile in WORKFLOW_PROFILE_CHOICES
    ]
    if workflow_profiles is not None:
        payload["workflow_profiles"] = valid_profiles
    if integration_key == "codex" and include_team:
        payload["team"] = {
            "surface": "sp-teams",
            "runtime_config": ".specify/teams/runtime.json",
        }
    atomic_write_text(dest, json.dumps(payload, indent=2) + "\n")


def _remove_integration_json(project_root: Path) -> None:
    """Remove ``.specify/integration.json`` if it exists."""
    path = project_root / INTEGRATION_JSON
    if path.exists():
        path.unlink()


def _normalize_script_type(script_type: str, source: str) -> str:
    """Normalize and validate a script type from CLI/config sources."""
    normalized = script_type.strip().lower()
    if normalized in SCRIPT_TYPE_CHOICES:
        return normalized
    console.print(
        f"[red]Error:[/red] Invalid script type {script_type!r} from {source}. "
        f"Expected one of: {', '.join(sorted(SCRIPT_TYPE_CHOICES.keys()))}."
    )
    raise typer.Exit(1)


def _resolve_script_type(project_root: Path, script_type: str | None) -> str:
    """Resolve the script type from the CLI flag or init-options.json."""
    if script_type:
        return _normalize_script_type(script_type, "--script")
    opts = load_init_options(project_root)
    saved = opts.get("script")
    if isinstance(saved, str) and saved.strip():
        return _normalize_script_type(saved, ".specify/init-options.json")
    return "ps" if os.name == "nt" else "sh"


@integration_app.command("list")
def integration_list():
    """List available integrations and installed status."""
    from .integrations import INTEGRATION_REGISTRY
    from .integrations.base import SkillsIntegration

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    current = _read_integration_json(project_root)
    installed_key = current.get("integration")

    table = Table(title="AI Agent Integrations")
    table.add_column("Key", style="cyan")
    table.add_column("Name")
    table.add_column("Status")
    table.add_column("CLI Required")

    for key in sorted(INTEGRATION_REGISTRY.keys()):
        integration = INTEGRATION_REGISTRY[key]
        cfg = integration.config or {}
        name = cfg.get("name", key)
        requires_cli = cfg.get("requires_cli", False)

        if key == installed_key:
            status = "[green]installed[/green]"
        else:
            status = ""

        cli_req = "yes" if requires_cli else "no (IDE)"
        table.add_row(key, name, status, cli_req)

    console.print(table)

    if installed_key:
        console.print(f"\n[dim]Current integration:[/dim] [cyan]{installed_key}[/cyan]")
        installed = INTEGRATION_REGISTRY.get(installed_key)
        if isinstance(installed, SkillsIntegration):
            path = installed.skills_dest(project_root).relative_to(project_root)
            console.print(Text(f"Project skills: {path.as_posix()}"))
    else:
        console.print("\n[yellow]No integration currently installed.[/yellow]")
        console.print(
            "Install one with: [cyan]specify integration install <key>[/cyan]"
        )


@integration_app.command("install")
def integration_install(
    key: str = typer.Argument(help="Integration key to install (e.g. claude, copilot)"),
    script: str | None = typer.Option(
        None,
        "--script",
        help="Script type: sh or ps (default: from init-options.json or platform default)",
    ),
    integration_options: str | None = typer.Option(
        None,
        "--integration-options",
        help='Options for the integration (e.g. --integration-options="--commands-dir .myagent/cmds")',
    ),
    skills_layout: str = typer.Option(
        "auto", "--skills-layout", help="Project skill location: auto (shared when supported) or native.",
    ),
):
    """Install an integration into an existing project."""
    from .integrations import INTEGRATION_REGISTRY, get_integration
    from .integrations.manifest import IntegrationManifest

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    integration = get_integration(key)
    if integration is None:
        console.print(f"[red]Error:[/red] Unknown integration '{key}'")
        available = ", ".join(sorted(INTEGRATION_REGISTRY.keys()))
        console.print(f"Available integrations: {available}")
        raise typer.Exit(1)

    current = _read_integration_json(project_root)
    installed_key = current.get("integration")

    if installed_key and installed_key == key:
        console.print(f"[yellow]Integration '{key}' is already installed.[/yellow]")
        console.print(
            "Run [cyan]specify integration uninstall[/cyan] first, then reinstall."
        )
        raise typer.Exit(0)

    if installed_key:
        console.print(
            f"[red]Error:[/red] Integration '{installed_key}' is already installed."
        )
        console.print(
            f"Run [cyan]specify integration uninstall[/cyan] first, or use [cyan]specify integration switch {key}[/cyan]."
        )
        raise typer.Exit(1)

    selected_script = _resolve_script_type(project_root, script)
    skills_layout = _validate_skills_layout(skills_layout)

    # Ensure shared infrastructure is present (safe to run unconditionally;
    # _install_shared_infra merges missing files without overwriting).
    _install_shared_infra(project_root, selected_script)
    if os.name != "nt":
        ensure_executable_scripts(project_root)

    manifest = IntegrationManifest(
        integration.key, project_root, version=get_speckit_version()
    )

    # Build parsed options from --integration-options
    parsed_options: dict[str, Any] = {}
    if integration_options:
        parsed_options = _parse_integration_options(integration, integration_options) or {}
    parsed_options["skills_layout"] = skills_layout

    try:
        integration.setup(
            project_root,
            manifest,
            parsed_options=parsed_options,
            script_type=selected_script,
            raw_options=integration_options,
        )
        _install_codex_team_assets_if_needed(
            project_root,
            manifest,
            integration.key,
        )
        _bootstrap_integration_context_file(
            project_root,
            integration,
            manifest,
        )
        integration.post_init_bootstrap(project_root, manifest)
        manifest.save()
        _write_integration_json(project_root, integration.key, selected_script)
        _update_init_options_for_integration(
            project_root, integration, script_type=selected_script
        )

    except Exception as e:
        # Attempt rollback of any files written by setup
        try:
            integration.teardown(project_root, manifest, force=True)
        except Exception as rollback_err:
            # Suppress so the original setup error remains the primary failure
            console.print(
                f"[yellow]Warning:[/yellow] Failed to roll back integration changes: {rollback_err}"
            )
        _remove_integration_json(project_root)
        console.print(f"[red]Error:[/red] Failed to install integration: {e}")
        raise typer.Exit(1)

    name = (integration.config or {}).get("name", key)
    console.print(f"\n[green]✓[/green] Integration '{name}' installed successfully")
    if integration.key == "claude":
        _print_claude_skill_shadow_warning(project_root)


def _parse_integration_options(
    integration: Any, raw_options: str
) -> dict[str, Any] | None:
    """Parse --integration-options string into a dict matching the integration's declared options.

    Returns ``None`` when no options are provided.
    """
    import shlex

    parsed: dict[str, Any] = {}
    tokens = shlex.split(raw_options)
    declared_options = list(integration.options())
    declared = {opt.name.lstrip("-"): opt for opt in declared_options}
    allowed = ", ".join(sorted(opt.name for opt in declared_options))
    i = 0
    while i < len(tokens):
        token = tokens[i]
        if not token.startswith("-"):
            console.print(
                f"[red]Error:[/red] Unexpected integration option value '{token}'."
            )
            if allowed:
                console.print(f"Allowed options: {allowed}")
            raise typer.Exit(1)
        name = token.lstrip("-")
        value: str | None = None
        # Handle --name=value syntax
        if "=" in name:
            name, value = name.split("=", 1)
        opt = declared.get(name)
        if not opt:
            console.print(f"[red]Error:[/red] Unknown integration option '{token}'.")
            if allowed:
                console.print(f"Allowed options: {allowed}")
            raise typer.Exit(1)
        key = name.replace("-", "_")
        if opt.is_flag:
            if value is not None:
                console.print(
                    f"[red]Error:[/red] Option '{opt.name}' is a flag and does not accept a value."
                )
                raise typer.Exit(1)
            parsed[key] = True
            i += 1
        elif value is not None:
            parsed[key] = value
            i += 1
        elif i + 1 < len(tokens) and not tokens[i + 1].startswith("-"):
            parsed[key] = tokens[i + 1]
            i += 2
        else:
            console.print(f"[red]Error:[/red] Option '{opt.name}' requires a value.")
            raise typer.Exit(1)
    return parsed or None


def _update_init_options_for_integration(
    project_root: Path,
    integration: Any,
    script_type: str | None = None,
) -> None:
    """Update ``init-options.json`` to reflect *integration* as the active one."""
    from .integrations.base import SkillsIntegration

    opts = load_init_options(project_root)
    opts["integration"] = integration.key
    opts["ai"] = integration.key
    if script_type:
        opts["script"] = script_type
    if isinstance(integration, SkillsIntegration):
        opts["ai_skills"] = True
        profiles = _installed_workflow_profiles(
            project_root,
            integration_key=integration.key,
        )
        opts["workflow_profile"] = profiles[-1]
        opts["installed_workflow_profiles"] = profiles
        profiles_by_integration = opts.get("workflow_profiles_by_integration", {})
        if not isinstance(profiles_by_integration, dict):
            profiles_by_integration = {}
        else:
            profiles_by_integration = dict(profiles_by_integration)
        profiles_by_integration[integration.key] = profiles
        opts["workflow_profiles_by_integration"] = profiles_by_integration
    else:
        opts.pop("ai_skills", None)
        opts.pop("workflow_profile", None)
        opts.pop("installed_workflow_profiles", None)
    save_init_options(project_root, opts)


@dataclass(frozen=True)
class IntegrationRepairReport:
    active_key: str | None
    tracked_files: int
    repaired_files: tuple[str, ...] = ()
    skipped_modified: tuple[str, ...] = ()
    remaining_issues: tuple[dict[str, str], ...] = ()


def _repair_active_integration_runtime_assets(
    project_root: Path,
    *,
    script_type: str,
) -> IntegrationRepairReport:
    """Refresh shared infra and the active integration's managed runtime assets.

    This path is intentionally conservative: it refreshes shared/runtime-managed
    assets while leaving user-modified workflow and skill content alone.
    """
    from .integrations import get_integration
    from .integrations.manifest import IntegrationManifest
    from .launcher import (
        SPECIFY_PROJECT_LAUNCHER_POSIX,
        SPECIFY_PROJECT_LAUNCHER_WINDOWS,
        diagnose_project_runtime_compatibility,
        load_runtime_launcher,
        runtime_launcher_is_compatible,
        write_project_specify_launcher_config,
    )
    from .specify_runtime import (
        ensure_binary as ensure_runtime_binary,
        write_project_launcher_config as write_runtime_launcher,
    )

    current = _read_integration_json(project_root)
    installed_key = current.get("integration")

    shared_skipped: list[str] = []
    launcher_conflicts: list[str] = []
    try:
        write_project_specify_launcher_config(project_root)
    except RuntimeError as exc:
        launcher_conflicts.append(str(exc))

    cognition_launcher = load_runtime_launcher(project_root)
    cognition_available = runtime_launcher_is_compatible(
        project_root,
        cognition_launcher,
    )
    if not cognition_available:
        cognition_binary = ensure_runtime_binary()
        written = write_runtime_launcher(project_root, cognition_binary)
        if written is None:
            raise RuntimeError(
                "specify-runtime was recovered, but `.specify/config.json` "
                "could not be updated with the project-pinned launcher"
            )

    _install_shared_infra(
        project_root,
        script_type,
        overwrite_existing=True,
        preserve_conflicting_launcher=True,
        preserve_modified_tracked=True,
        skipped_modified=shared_skipped,
        launcher_conflicts=launcher_conflicts,
    )
    if os.name != "nt":
        ensure_executable_scripts(project_root)

    if not installed_key:
        remaining = [
            issue
            for issue in diagnose_project_runtime_compatibility(project_root)
            if issue.get("code")
            in {
                "broken-project-launcher",
                "stale-generated-specify-launcher",
                "unbound-generated-specify-launcher",
                "unrebound-specify-runtime-launcher",
                "unbound-generated-specify-runtime-launcher",
                "claude-personal-skills-shadow-project",
                "stale-feature-bootstrap-contract",
            }
        ]
        if launcher_conflicts:
            remaining.append(
                {
                    "code": "project-launcher-wrapper-conflict",
                    "summary": "The generated project launcher was user-modified and was preserved; repair must be resumed through the trusted external Spec Kit Plus runtime.",
                    "repair": "Back up and move the conflicting project launcher aside, then rerun integration repair through the current trusted external Python environment.",
                }
            )
            shared_skipped.append(
                SPECIFY_PROJECT_LAUNCHER_WINDOWS
                if os.name == "nt"
                else SPECIFY_PROJECT_LAUNCHER_POSIX
            )
        return IntegrationRepairReport(
            None,
            0,
            skipped_modified=tuple(sorted(set(shared_skipped))),
            remaining_issues=tuple(remaining),
        )

    integration = get_integration(installed_key)
    if integration is None:
        raise ValueError(f"Unknown active integration '{installed_key}'")

    try:
        manifest = IntegrationManifest.load(integration.key, project_root)
        manifest.version = get_speckit_version()
    except (ValueError, FileNotFoundError):
        manifest = IntegrationManifest(
            integration.key, project_root, version=get_speckit_version()
        )

    repaired = integration.repair_runtime_assets(
        project_root,
        manifest,
        script_type=script_type,
    )
    context_path, context_skipped = _repair_integration_context_launcher_guidance(
        project_root,
        integration,
        manifest,
    )
    if context_path is not None:
        repaired.append(context_path)
    skipped_modified = list(shared_skipped)
    skipped_modified.extend(getattr(integration, "_last_repair_skipped_modified", ()))
    if context_skipped:
        skipped_modified.append(context_skipped)
    from .integrations.base import SkillsIntegration

    workflow_profiles = (
        _installed_workflow_profiles(
            project_root,
            integration_key=integration.key,
        )
        if isinstance(integration, SkillsIntegration)
        else None
    )
    _install_codex_team_assets_if_needed(
        project_root,
        manifest,
        integration.key,
    )
    manifest.save()
    _write_integration_json(
        project_root,
        integration.key,
        script_type,
        workflow_profiles=workflow_profiles,
    )
    _update_init_options_for_integration(
        project_root, integration, script_type=script_type
    )
    remaining = [
        issue
        for issue in diagnose_project_runtime_compatibility(project_root)
        if issue.get("code")
        in {
            "broken-project-launcher",
            "stale-generated-specify-launcher",
            "unbound-generated-specify-launcher",
            "unrebound-specify-runtime-launcher",
            "unbound-generated-specify-runtime-launcher",
            "claude-personal-skills-shadow-project",
            "stale-feature-bootstrap-contract",
        }
    ]
    if launcher_conflicts:
        wrapper_relative = (
            SPECIFY_PROJECT_LAUNCHER_WINDOWS
            if os.name == "nt"
            else SPECIFY_PROJECT_LAUNCHER_POSIX
        )
        skipped_modified.append(wrapper_relative)
        remaining.append(
            {
                "code": "project-launcher-wrapper-conflict",
                "summary": f"The generated project launcher `{wrapper_relative}` was user-modified and was preserved; repair must be resumed through the trusted external Spec Kit Plus runtime.",
                "repair": "Back up and move the conflicting launcher aside, then rerun integration repair through the current trusted external Python environment.",
            }
        )
    repaired_relative = tuple(
        sorted(
            {
                path.resolve().relative_to(project_root.resolve()).as_posix()
                for path in repaired
                if path.exists()
            }
        )
    )
    return IntegrationRepairReport(
        active_key=integration.key,
        tracked_files=len(manifest.files),
        repaired_files=repaired_relative,
        skipped_modified=tuple(sorted(set(skipped_modified))),
        remaining_issues=tuple(remaining),
    )


@integration_app.command("uninstall")
def integration_uninstall(
    key: str = typer.Argument(
        None, help="Integration key to uninstall (default: current integration)"
    ),
    force: bool = typer.Option(False, "--force", help="Remove files even if modified"),
):
    """Uninstall an integration, safely preserving modified files."""
    from .integrations import get_integration
    from .integrations.manifest import IntegrationManifest

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    current = _read_integration_json(project_root)
    installed_key = current.get("integration")

    if key is None:
        if not installed_key:
            console.print("[yellow]No integration is currently installed.[/yellow]")
            raise typer.Exit(0)
        key = installed_key

    if installed_key and installed_key != key:
        console.print(
            f"[red]Error:[/red] Integration '{key}' is not the currently installed integration ('{installed_key}')."
        )
        raise typer.Exit(1)

    integration = get_integration(key)

    manifest_path = project_root / ".specify" / "integrations" / f"{key}.manifest.json"
    if not manifest_path.exists():
        console.print(
            f"[yellow]No manifest found for integration '{key}'. Nothing to uninstall.[/yellow]"
        )
        _remove_integration_json(project_root)
        # Clear integration-related keys from init-options.json
        opts = load_init_options(project_root)
        if opts.get("integration") == key or opts.get("ai") == key:
            opts.pop("integration", None)
            opts.pop("ai", None)
            opts.pop("ai_skills", None)
            opts.pop("workflow_profile", None)
            opts.pop("installed_workflow_profiles", None)
            _remove_workflow_profile_ownership(opts, key)
            save_init_options(project_root, opts)
        raise typer.Exit(0)

    try:
        manifest = IntegrationManifest.load(key, project_root)
    except (ValueError, FileNotFoundError) as exc:
        console.print(
            f"[red]Error:[/red] Integration manifest for '{key}' is unreadable."
        )
        console.print(f"Manifest: {manifest_path}")
        console.print(
            f"To recover, delete the unreadable manifest, run "
            f"[cyan]specify integration uninstall {key}[/cyan] to clear stale metadata, "
            f"then run [cyan]specify integration install {key}[/cyan] to regenerate."
        )
        console.print(f"[dim]Details:[/dim] {exc}")
        raise typer.Exit(1)

    if integration is not None:
        removed, skipped = integration.uninstall(project_root, manifest, force=force)
    else:
        removed, skipped = manifest.uninstall(project_root, force=force)

    _remove_integration_json(project_root)

    # Update init-options.json to clear the integration
    opts = load_init_options(project_root)
    if opts.get("integration") == key or opts.get("ai") == key:
        opts.pop("integration", None)
        opts.pop("ai", None)
        opts.pop("ai_skills", None)
        opts.pop("workflow_profile", None)
        opts.pop("installed_workflow_profiles", None)
        _remove_workflow_profile_ownership(opts, key)
        save_init_options(project_root, opts)

    name = (integration.config or {}).get("name", key) if integration else key
    console.print(f"\n[green]✓[/green] Integration '{name}' uninstalled")
    if removed:
        console.print(f"  Removed {len(removed)} file(s)")
    if skipped:
        console.print(
            f"\n[yellow]⚠[/yellow]  {len(skipped)} modified file(s) were preserved:"
        )
        for path in skipped:
            rel = path.relative_to(project_root) if path.is_absolute() else path
            console.print(f"    {rel}")


def _require_installed_skill_assets(integration: Any, manifest: Any, *, dormant: bool) -> None:
    """Check the whole recorded skill inventory, including support files and other profiles."""
    from .atomic_io import safe_local_state_path

    root = manifest.project_root
    layout = integration.installed_skill_layout(manifest)
    skills_dir = (
        root / integration.SHARED_SKILLS_DIR if layout == "shared"
        else integration.native_skills_dest(root)
    )
    prefix = skills_dir.relative_to(root).as_posix() + "/"
    recorded = sorted(path for path in manifest.files if path.startswith(prefix))
    missing: list[str] = []
    for path in recorded:
        asset = safe_local_state_path(root / path, root=skills_dir)
        try:
            metadata = asset.lstat()
        except FileNotFoundError:
            missing.append(path)
            continue
        if not stat.S_ISREG(metadata.st_mode):
            raise ValueError(f"Recorded skill asset is not a regular file: {path}")
    if recorded and not missing:
        return

    detail = (
        f"{len(missing)} of {len(recorded)} recorded skill files are missing.\n"
        f"First missing: {missing[0]}"
        if recorded else "the manifest records no skill files."
    )
    if not dormant:
        repair = (
            f"Regenerate current skills:\n  specify init . --ai {manifest.key}\n"
            "Restore any remaining legacy assets from backup."
        )
    else:
        repair_steps = ["Restore the missing files from backup."] if recorded else []
        if len(missing) == len(recorded):
            manifest_path = manifest.manifest_path.relative_to(root).as_posix()
            repair_steps.append(
                "If the old installation is gone and owns no other live assets, archive\n"
                f"  {manifest_path}\n"
                "outside .specify/integrations."
            )
        repair_steps.append(f"Then retry:\n  specify integration switch {manifest.key}")
        repair = "\n".join(repair_steps)
    raise ValueError(f"Integration '{manifest.key}' is incomplete: {detail}\n{repair}")


@integration_app.command("switch")
def integration_switch(
    target: str = typer.Argument(help="Integration key to switch to"),
    script: str | None = typer.Option(
        None,
        "--script",
        help="Script type: sh or ps (default: from init-options.json or platform default)",
    ),
    force: bool = typer.Option(
        False, "--force", help="Force removal of modified files during uninstall"
    ),
    integration_options: str | None = typer.Option(
        None, "--integration-options", help="Options for the target integration"
    ),
    skills_layout: str = typer.Option(
        "auto", "--skills-layout", help="Project skill location: auto (shared when supported) or native.",
    ),
):
    """Switch from the current integration to a different one."""
    from .integrations import INTEGRATION_REGISTRY, get_integration
    from .integrations.base import SkillsIntegration
    from .integrations.manifest import IntegrationManifest, ManifestConflictError
    from .integrations.skill_layout import preflight_skill_install

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    target_integration = get_integration(target)
    if target_integration is None:
        console.print(f"[red]Error:[/red] Unknown integration '{target}'")
        available = ", ".join(sorted(INTEGRATION_REGISTRY.keys()))
        console.print(f"Available integrations: {available}")
        raise typer.Exit(1)

    current = _read_integration_json(project_root)
    installed_key = current.get("integration")

    if installed_key == target:
        if isinstance(target_integration, SkillsIntegration):
            try:
                active_manifest = IntegrationManifest.load(target, project_root)
                _require_installed_skill_assets(target_integration, active_manifest, dormant=False)
            except FileNotFoundError as exc:
                console.print(Text(
                    f"The active '{target}' integration has no manifest. "
                    f"Inspect its existing files before rerunning specify init . --ai {target}.",
                    style="red",
                ))
                raise typer.Exit(1) from exc
            except (OSError, ValueError) as exc:
                console.print(Text(str(exc), style="red"))
                raise typer.Exit(1) from exc
        console.print(
            f"[yellow]Integration '{target}' is already installed. Nothing to switch.[/yellow]"
        )
        raise typer.Exit(0)

    selected_script = _resolve_script_type(project_root, script)
    skills_layout = _validate_skills_layout(skills_layout)
    parsed_options: dict[str, Any] = {}
    if integration_options:
        parsed_options = _parse_integration_options(target_integration, integration_options) or {}
    parsed_options["skills_layout"] = skills_layout
    manifest = IntegrationManifest(
        target_integration.key, project_root, version=get_speckit_version()
    )
    reactivating = False
    target_profiles = None

    try:
        replacing_manifest = None
        outgoing = get_integration(installed_key) if installed_key else None
        if isinstance(outgoing, SkillsIntegration):
            replacing_manifest = IntegrationManifest.load(installed_key, project_root)
            if outgoing.installed_skill_layout(replacing_manifest) == "shared":
                _require_unregistered_skill_addons(project_root, installed_key)
                shared = outgoing.SHARED_SKILLS_DIR
                prefix = shared.as_posix() + "/"
                names = {
                    path.removeprefix(prefix).split("/", 1)[0]
                    for path in replacing_manifest.files if path.startswith(prefix)
                }
                preflight_skill_install(
                    project_root, replacing_manifest, project_root / shared, names,
                )
        if isinstance(target_integration, SkillsIntegration):
            try:
                manifest = IntegrationManifest.load(target, project_root)
            except FileNotFoundError:
                pass
            else:
                _require_installed_skill_assets(target_integration, manifest, dormant=True)
                if integration_options:
                    raise ValueError(f"Reactivate '{target}' without --integration-options to retain its existing installation.")
                reactivating = True
                target_profiles = _installed_workflow_profiles(project_root, integration_key=target)
                parsed_options["workflow_profile"] = target_profiles[-1]
            if replacing_manifest is None and installed_key:
                replacing_manifest = IntegrationManifest.load(installed_key, project_root)
            target_integration.prepare_skill_install(
                project_root, manifest, parsed_options, replacing_manifest=replacing_manifest
            )
    except (OSError, ValueError, ManifestConflictError) as exc:
        console.print(Text(f"Cannot switch skill layouts: {exc}", style="red"))
        if installed_key:
            console.print("The current integration was left unchanged.")
        raise typer.Exit(1) from exc

    # Phase 1: Uninstall current integration (if any)
    if installed_key:
        current_integration = get_integration(installed_key)
        manifest_path = (
            project_root
            / ".specify"
            / "integrations"
            / f"{installed_key}.manifest.json"
        )

        if current_integration and manifest_path.exists():
            console.print(
                f"Uninstalling current integration: [cyan]{installed_key}[/cyan]"
            )
            try:
                old_manifest = IntegrationManifest.load(installed_key, project_root)
            except (ValueError, FileNotFoundError) as exc:
                console.print(
                    f"[red]Error:[/red] Could not read integration manifest for '{installed_key}': {manifest_path}"
                )
                console.print(f"[dim]{exc}[/dim]")
                console.print(
                    f"To recover, delete the unreadable manifest at {manifest_path}, "
                    f"run [cyan]specify integration uninstall {installed_key}[/cyan], then retry."
                )
                raise typer.Exit(1)
            removed, skipped = current_integration.uninstall(
                project_root, old_manifest, force=force
            )
            if removed:
                console.print(f"  Removed {len(removed)} file(s)")
            if skipped:
                console.print(
                    f"  [yellow]⚠[/yellow]  {len(skipped)} modified file(s) preserved"
                )
        elif not current_integration and manifest_path.exists():
            # Integration removed from registry but manifest exists — use manifest-only uninstall
            console.print(
                f"Uninstalling unknown integration '{installed_key}' via manifest"
            )
            try:
                old_manifest = IntegrationManifest.load(installed_key, project_root)
                removed, skipped = old_manifest.uninstall(project_root, force=force)
                if removed:
                    console.print(f"  Removed {len(removed)} file(s)")
                if skipped:
                    console.print(
                        f"  [yellow]⚠[/yellow]  {len(skipped)} modified file(s) preserved"
                    )
            except (ValueError, FileNotFoundError) as exc:
                console.print(
                    f"[yellow]Warning:[/yellow] Could not read manifest for '{installed_key}': {exc}"
                )
        else:
            console.print(
                f"[red]Error:[/red] Integration '{installed_key}' is installed but has no manifest."
            )
            console.print(
                f"Run [cyan]specify integration uninstall {installed_key}[/cyan] to clear metadata, "
                f"then retry [cyan]specify integration switch {target}[/cyan]."
            )
            raise typer.Exit(1)

        # Clear metadata so a failed Phase 2 doesn't leave stale references
        _remove_integration_json(project_root)
        opts = load_init_options(project_root)
        opts.pop("integration", None)
        opts.pop("ai", None)
        opts.pop("ai_skills", None)
        opts.pop("workflow_profile", None)
        opts.pop("installed_workflow_profiles", None)
        _remove_workflow_profile_ownership(opts, installed_key)
        save_init_options(project_root, opts)

    # Ensure shared infrastructure is present (safe to run unconditionally;
    # _install_shared_infra merges missing files without overwriting).
    _install_shared_infra(project_root, selected_script)
    if os.name != "nt":
        ensure_executable_scripts(project_root)

    # Phase 2: Activate the target, reusing any already installed assets.
    action = "Reactivating" if reactivating else "Installing"
    console.print(f"{action} integration: [cyan]{target}[/cyan]")
    try:
        if not reactivating:
            target_integration.setup(
                project_root,
                manifest,
                parsed_options=parsed_options,
                script_type=selected_script,
                raw_options=integration_options,
            )
            _install_codex_team_assets_if_needed(
                project_root,
                manifest,
                target_integration.key,
            )
            _bootstrap_integration_context_file(
                project_root,
                target_integration,
                manifest,
            )
            target_integration.post_init_bootstrap(project_root, manifest)
            manifest.save()
        else:
            _require_installed_skill_assets(target_integration, manifest, dormant=True)
        _write_integration_json(
            project_root, target_integration.key, selected_script,
            workflow_profiles=target_profiles,
        )
        _update_init_options_for_integration(
            project_root, target_integration, script_type=selected_script
        )

    except Exception as e:
        if not reactivating:
            try:
                target_integration.teardown(project_root, manifest, force=True)
            except Exception as rollback_err:
                console.print(
                    f"[yellow]Warning:[/yellow] Failed to roll back integration '{target}': {rollback_err}"
                )
        _remove_integration_json(project_root)
        console.print(
            f"[red]Error:[/red] Failed to install integration '{target}': {e}"
        )
        raise typer.Exit(1)

    name = (target_integration.config or {}).get("name", target)
    console.print(f"\n[green]✓[/green] Switched to integration '{name}'")
    if target_integration.key == "claude":
        _print_claude_skill_shadow_warning(project_root)


def _require_unregistered_skill_addons(project_root: Path, key: str) -> None:
    from .extensions import ExtensionRegistry
    from .presets import PresetRegistry

    registries = (
        ("extension", ExtensionRegistry(project_root / ".specify/extensions").list()),
        ("preset", PresetRegistry(project_root / ".specify/presets").list()),
    )
    for kind, registry in registries:
        for package, entry in registry.items():
            if not isinstance(entry, dict):
                continue
            commands = entry.get("registered_commands")
            if entry.get("registered_skills") or (
                isinstance(commands, dict) and commands.get(key)
            ):
                raise ValueError(
                    f"Remove the {kind} '{package}' before changing the skill layout "
                    "and reinstall it afterward."
                )


@integration_app.command("migrate-skills")
def integration_migrate_skills(
    skills_layout: str = typer.Option(
        "shared", "--skills-layout", help="Destination for the active integration: shared or native.",
    ),
):
    """Move the active integration's managed skills to another project layout."""
    from .integrations import get_integration
    from .integrations.base import SkillsIntegration
    from .integrations.manifest import IntegrationManifest, ManifestConflictError
    from .integrations.skill_layout import migrate_skill_layout

    project_root = Path.cwd()
    _require_spec_kit_plus_project(project_root)
    layout = _validate_skills_layout(skills_layout, migration=True)
    key = _read_integration_json(project_root).get("integration")
    integration = get_integration(key) if key else None
    if not isinstance(integration, SkillsIntegration):
        console.print("[red]The active integration does not install workflow skills.[/red]")
        raise typer.Exit(1)
    if layout == "shared" and not integration.reads_shared_project_skills:
        console.print(Text(f"{key} requires its native project skills directory.", style="red"))
        raise typer.Exit(1)

    try:
        manifest = IntegrationManifest.load(key, project_root)
        source = integration.skills_dest(project_root, manifest)
        target = (
            project_root / integration.SHARED_SKILLS_DIR
            if layout == "shared"
            else integration.native_skills_dest(project_root)
        )
        if source == target:
            console.print(Text(f"Skills already use {target.relative_to(project_root).as_posix()}."))
            return
        _require_unregistered_skill_addons(project_root, key)
        migrate_skill_layout(
            project_root, manifest, source, target, layout=layout,
            flat_project_skills=bool((integration.config or {}).get("flat_project_skills")),
        )
    except (OSError, ValueError, ManifestConflictError) as exc:
        console.print(Text(f"Skills migration blocked: {exc}", style="red"))
        for note in getattr(exc, "__notes__", ()):
            console.print(Text(note))
        raise typer.Exit(1) from exc
    console.print(Text(f"Moved managed {key} skills to {target.relative_to(project_root).as_posix()}."))


@integration_app.command("repair")
def integration_repair(
    script: str | None = typer.Option(
        None,
        "--script",
        help="Script type: sh or ps (default: from init-options.json or platform default)",
    ),
):
    """Refresh shared/runtime integration assets for the current project."""
    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    selected_script = _resolve_script_type(project_root, script)
    report = _repair_active_integration_runtime_assets(
        project_root,
        script_type=selected_script,
    )

    if report.skipped_modified or report.remaining_issues:
        claude_shadow_issues = [
            issue
            for issue in report.remaining_issues
            if issue.get("code") == "claude-personal-skills-shadow-project"
        ]
        other_remaining_issues = [
            issue
            for issue in report.remaining_issues
            if issue.get("code") != "claude-personal-skills-shadow-project"
        ]
        if (
            claude_shadow_issues
            and not other_remaining_issues
            and not report.skipped_modified
        ):
            console.print(
                "[yellow]PARTIAL[/yellow] Project-managed assets were repaired, but "
                "Claude personal skill precedence still blocks the project skill surface."
            )
            console.print("\n[bold]Human repair tutorial[/bold]")
            for issue in claude_shadow_issues:
                console.print(Text(f"- {issue.get('summary')}"))
                console.print(Text(str(issue.get("repair") or "")))
            raise typer.Exit(10)

        from .launcher import (
            SPECIFY_PROJECT_LAUNCHER_POSIX,
            SPECIFY_PROJECT_LAUNCHER_WINDOWS,
            SPECIFY_RUNTIME_ID,
            resolve_specify_launcher_spec,
        )

        external_command = resolve_specify_launcher_spec().command
        wrapper_relative = (
            SPECIFY_PROJECT_LAUNCHER_WINDOWS
            if os.name == "nt"
            else SPECIFY_PROJECT_LAUNCHER_POSIX
        )
        wrapper_conflict = any(
            issue.get("code") == "project-launcher-wrapper-conflict"
            for issue in report.remaining_issues
        )
        console.print(
            "[yellow]PARTIAL[/yellow] Runtime-owned files were repaired where safe, but user-modified or incompatible launcher surfaces still need a human merge."
        )
        if report.skipped_modified:
            console.print("\n[bold]Files preserved without overwrite[/bold]")
            for path in report.skipped_modified:
                console.print(Text(f"- {path}"))
        if report.remaining_issues:
            console.print("\n[bold]Remaining diagnostics[/bold]")
            for issue in report.remaining_issues:
                console.print(Text(f"- {issue.get('code')}: {issue.get('summary')}"))
                if issue.get(
                    "code"
                ) == "claude-personal-skills-shadow-project" and issue.get("repair"):
                    console.print(Text(f"  {issue.get('repair')}"))
        console.print("\n[bold]Human repair tutorial[/bold]")
        steps = [
            "1. Prerequisite: commit or back up the listed files. Expected: `git status` clearly separates your edits. If not, stop and make a backup first.",
            f"2. Verify the external runtime that is executing this repair: `{external_command} --runtime-id`. Expected: exactly `{SPECIFY_RUNTIME_ID}`. If it differs or the command fails, stop and reinstall/select the trusted Spec Kit Plus environment; do not use the project launcher.",
        ]
        if wrapper_conflict:
            backup_path = f"{wrapper_relative}.user-backup"
            if os.name == "nt":
                move_command = (
                    f"Move-Item -LiteralPath '{wrapper_relative}' "
                    f"-Destination '{backup_path}'"
                )
            else:
                move_command = f"mv -- '{wrapper_relative}' '{backup_path}'"
            steps.extend(
                [
                    f"3. The project launcher is modified. From the project root run `{move_command}`. Expected: `{wrapper_relative}` is absent and `{backup_path}` contains your original file. If the destination already exists, rename that older backup first; never delete either copy.",
                    f"4. Regenerate the launcher through the verified external runtime: `{external_command} integration repair --script {selected_script}`. Expected: a new `{wrapper_relative}` appears. If it does not, return the exact diagnostic code and sanitized error text.",
                ]
            )
            next_step = 5
        else:
            next_step = 3
        steps.extend(
            [
                f"{next_step}. For every other preserved file, run `git diff -- <path>` and compare it with its `.user-backup` or committed version. Keep user prose, but apply only the reported launcher/marker/runtime delta. If the file is wholly runtime-owned and the merge is unclear, move it to `<path>.user-backup` and rerun the external repair so a canonical copy is regenerated.",
                f"{next_step + 1}. Resume with `{external_command} integration repair --script {selected_script}`. Expected: `OK`, or `PARTIAL` naming only intentionally preserved files. If a diagnostic remains, return its code, path/line, and the smallest sanitized diff; never include tokens or secrets.",
                f"{next_step + 2}. Independently verify with `{external_command} check`. Expected: no broken/stale/unbound launcher or unresolved project-cognition marker diagnostic before resuming the interrupted SP/SPX workflow.",
            ]
        )
        for step in steps:
            console.print(Text(step))
        raise typer.Exit(10)

    if report.active_key:
        console.print(
            f"[green]OK[/green] Refreshed shared assets and repaired runtime-managed surfaces for integration "
            f"[cyan]{report.active_key}[/cyan]."
        )
        console.print(f"[dim]Tracked files refreshed: {report.tracked_files}[/dim]")
        console.print(
            f"[dim]Launcher-bound files repaired: {len(report.repaired_files)}[/dim]"
        )
    else:
        console.print(
            "[green]OK[/green] Refreshed shared project assets. No active integration was installed."
        )


# ===== Preset Commands =====


@preset_app.command("list")
def preset_list():
    """List installed presets."""
    from .presets import PresetManager

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    manager = PresetManager(project_root)
    installed = manager.list_installed()

    if not installed:
        console.print("[yellow]No presets installed.[/yellow]")
        console.print("\nInstall a preset with:")
        console.print("  [cyan]specify preset add <pack-name>[/cyan]")
        return

    console.print("\n[bold cyan]Installed Presets:[/bold cyan]\n")
    for pack in installed:
        status = (
            "[green]enabled[/green]"
            if pack.get("enabled", True)
            else "[red]disabled[/red]"
        )
        pri = pack.get("priority", 10)
        console.print(
            f"  [bold]{pack['name']}[/bold] ({pack['id']}) v{pack['version']} — {status} — priority {pri}"
        )
        console.print(f"    {pack['description']}")
        if pack.get("tags"):
            tags_str = ", ".join(pack["tags"])
            console.print(f"    [dim]Tags: {tags_str}[/dim]")
        console.print(f"    [dim]Templates: {pack['template_count']}[/dim]")
        console.print()


@preset_app.command("add")
def preset_add(
    pack_id: str = typer.Argument(None, help="Preset ID to install from catalog"),
    from_url: str = typer.Option(None, "--from", help="Install from a URL (ZIP file)"),
    dev: str = typer.Option(
        None, "--dev", help="Install from local directory (development mode)"
    ),
    priority: int = typer.Option(
        10,
        "--priority",
        help="Resolution priority (lower = higher precedence, default 10)",
    ),
):
    """Install a preset."""
    from .presets import (
        PresetManager,
        PresetCatalog,
        PresetError,
        PresetValidationError,
        PresetCompatibilityError,
    )

    project_root = Path.cwd()

    specify_dir = _require_spec_kit_plus_project(project_root)

    # Validate priority
    if priority < 1:
        console.print(
            "[red]Error:[/red] Priority must be a positive integer (1 or higher)"
        )
        raise typer.Exit(1)

    manager = PresetManager(project_root)
    speckit_version = get_speckit_version()

    try:
        if dev:
            dev_path = Path(dev).resolve()
            if not dev_path.exists():
                console.print(f"[red]Error:[/red] Directory not found: {dev}")
                raise typer.Exit(1)

            console.print(f"Installing preset from [cyan]{dev_path}[/cyan]...")
            manifest = manager.install_from_directory(
                dev_path, speckit_version, priority
            )
            console.print(
                f"[green]✓[/green] Preset '{manifest.name}' v{manifest.version} installed (priority {priority})"
            )

        elif from_url:
            # Validate URL scheme before downloading
            from urllib.parse import urlparse as _urlparse

            _parsed = _urlparse(from_url)
            _is_localhost = _parsed.hostname in ("localhost", "127.0.0.1", "::1")
            if _parsed.scheme != "https" and not (
                _parsed.scheme == "http" and _is_localhost
            ):
                console.print(
                    f"[red]Error:[/red] URL must use HTTPS (got {_parsed.scheme}://). HTTP is only allowed for localhost."
                )
                raise typer.Exit(1)

            console.print(f"Installing preset from [cyan]{from_url}[/cyan]...")
            import urllib.request
            import urllib.error
            import tempfile

            with tempfile.TemporaryDirectory() as tmpdir:
                zip_path = Path(tmpdir) / "preset.zip"
                try:
                    with urllib.request.urlopen(from_url, timeout=60) as response:
                        zip_path.write_bytes(response.read())
                except urllib.error.URLError as e:
                    console.print(f"[red]Error:[/red] Failed to download: {e}")
                    raise typer.Exit(1)

                manifest = manager.install_from_zip(zip_path, speckit_version, priority)

            console.print(
                f"[green]✓[/green] Preset '{manifest.name}' v{manifest.version} installed (priority {priority})"
            )

        elif pack_id:
            catalog = PresetCatalog(project_root)
            pack_info = catalog.get_pack_info(pack_id)

            if not pack_info:
                console.print(
                    f"[red]Error:[/red] Preset '{pack_id}' not found in catalog"
                )
                raise typer.Exit(1)

            if not pack_info.get("_install_allowed", True):
                catalog_name = pack_info.get("_catalog_name", "unknown")
                console.print(
                    f"[red]Error:[/red] Preset '{pack_id}' is from the '{catalog_name}' catalog which is discovery-only (install not allowed)."
                )
                console.print(
                    "Add the catalog with --install-allowed or install from the preset's repository directly with --from."
                )
                raise typer.Exit(1)

            console.print(
                f"Installing preset [cyan]{pack_info.get('name', pack_id)}[/cyan]..."
            )

            try:
                zip_path = catalog.download_pack(pack_id)
                manifest = manager.install_from_zip(zip_path, speckit_version, priority)
                console.print(
                    f"[green]✓[/green] Preset '{manifest.name}' v{manifest.version} installed (priority {priority})"
                )
            finally:
                if "zip_path" in locals() and zip_path.exists():
                    zip_path.unlink(missing_ok=True)
        else:
            console.print(
                "[red]Error:[/red] Specify a preset ID, --from URL, or --dev path"
            )
            raise typer.Exit(1)

    except PresetCompatibilityError as e:
        console.print(f"[red]Compatibility Error:[/red] {e}")
        raise typer.Exit(1)
    except PresetValidationError as e:
        console.print(f"[red]Validation Error:[/red] {e}")
        raise typer.Exit(1)
    except PresetError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)


@preset_app.command("remove")
def preset_remove(
    pack_id: str = typer.Argument(..., help="Preset ID to remove"),
):
    """Remove an installed preset."""
    from .presets import PresetManager

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    manager = PresetManager(project_root)

    if not manager.registry.is_installed(pack_id):
        console.print(f"[red]Error:[/red] Preset '{pack_id}' is not installed")
        raise typer.Exit(1)

    if manager.remove(pack_id):
        console.print(f"[green]✓[/green] Preset '{pack_id}' removed successfully")
    else:
        console.print(f"[red]Error:[/red] Failed to remove preset '{pack_id}'")
        raise typer.Exit(1)


@preset_app.command("search")
def preset_search(
    query: str = typer.Argument(None, help="Search query"),
    tag: str = typer.Option(None, "--tag", help="Filter by tag"),
    author: str = typer.Option(None, "--author", help="Filter by author"),
):
    """Search for presets in the catalog."""
    from .presets import PresetCatalog, PresetError

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    catalog = PresetCatalog(project_root)

    try:
        results = catalog.search(query=query, tag=tag, author=author)
    except PresetError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)

    if not results:
        console.print("[yellow]No presets found matching your criteria.[/yellow]")
        return

    console.print(f"\n[bold cyan]Presets ({len(results)} found):[/bold cyan]\n")
    for pack in results:
        console.print(
            f"  [bold]{pack.get('name', pack['id'])}[/bold] ({pack['id']}) v{pack.get('version', '?')}"
        )
        console.print(f"    {pack.get('description', '')}")
        if pack.get("tags"):
            tags_str = ", ".join(pack["tags"])
            console.print(f"    [dim]Tags: {tags_str}[/dim]")
        console.print()


@preset_app.command("resolve")
def preset_resolve(
    template_name: str = typer.Argument(
        ..., help="Template name to resolve (e.g., spec-template)"
    ),
):
    """Show which template will be resolved for a given name."""
    from .presets import PresetResolver

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    resolver = PresetResolver(project_root)
    result = resolver.resolve_with_source(template_name)

    if result:
        console.print(f"  [bold]{template_name}[/bold]: {result['path']}")
        console.print(f"    [dim](from: {result['source']})[/dim]")
    else:
        console.print(f"  [yellow]{template_name}[/yellow]: not found")
        console.print(
            "    [dim]No template with this name exists in the resolution stack[/dim]"
        )


@preset_app.command("info")
def preset_info(
    pack_id: str = typer.Argument(..., help="Preset ID to get info about"),
):
    """Show detailed information about a preset."""
    from .extensions import normalize_priority
    from .presets import PresetCatalog, PresetManager, PresetError

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    # Check if installed locally first
    manager = PresetManager(project_root)
    local_pack = manager.get_pack(pack_id)

    if local_pack:
        console.print(f"\n[bold cyan]Preset: {local_pack.name}[/bold cyan]\n")
        console.print(f"  ID:          {local_pack.id}")
        console.print(f"  Version:     {local_pack.version}")
        console.print(f"  Description: {local_pack.description}")
        if local_pack.author:
            console.print(f"  Author:      {local_pack.author}")
        if local_pack.tags:
            console.print(f"  Tags:        {', '.join(local_pack.tags)}")
        console.print(f"  Templates:   {len(local_pack.templates)}")
        for tmpl in local_pack.templates:
            console.print(
                f"    - {tmpl['name']} ({tmpl['type']}): {tmpl.get('description', '')}"
            )
        repo = local_pack.data.get("preset", {}).get("repository")
        if repo:
            console.print(f"  Repository:  {repo}")
        license_val = local_pack.data.get("preset", {}).get("license")
        if license_val:
            console.print(f"  License:     {license_val}")
        console.print("\n  [green]Status: installed[/green]")
        # Get priority from registry
        pack_metadata = manager.registry.get(pack_id)
        priority = normalize_priority(
            pack_metadata.get("priority") if isinstance(pack_metadata, dict) else None
        )
        console.print(f"  [dim]Priority:[/dim] {priority}")
        console.print()
        return

    # Fall back to catalog
    catalog = PresetCatalog(project_root)
    try:
        pack_info = catalog.get_pack_info(pack_id)
    except PresetError:
        pack_info = None

    if not pack_info:
        console.print(
            f"[red]Error:[/red] Preset '{pack_id}' not found (not installed and not in catalog)"
        )
        raise typer.Exit(1)

    console.print(
        f"\n[bold cyan]Preset: {pack_info.get('name', pack_id)}[/bold cyan]\n"
    )
    console.print(f"  ID:          {pack_info['id']}")
    console.print(f"  Version:     {pack_info.get('version', '?')}")
    console.print(f"  Description: {pack_info.get('description', '')}")
    if pack_info.get("author"):
        console.print(f"  Author:      {pack_info['author']}")
    if pack_info.get("tags"):
        console.print(f"  Tags:        {', '.join(pack_info['tags'])}")
    if pack_info.get("repository"):
        console.print(f"  Repository:  {pack_info['repository']}")
    if pack_info.get("license"):
        console.print(f"  License:     {pack_info['license']}")
    console.print("\n  [yellow]Status: not installed[/yellow]")
    console.print(f"  Install with: [cyan]specify preset add {pack_id}[/cyan]")
    console.print()


@preset_app.command("set-priority")
def preset_set_priority(
    pack_id: str = typer.Argument(help="Preset ID"),
    priority: int = typer.Argument(help="New priority (lower = higher precedence)"),
):
    """Set the resolution priority of an installed preset."""
    from .presets import PresetManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    # Validate priority
    if priority < 1:
        console.print(
            "[red]Error:[/red] Priority must be a positive integer (1 or higher)"
        )
        raise typer.Exit(1)

    manager = PresetManager(project_root)

    # Check if preset is installed
    if not manager.registry.is_installed(pack_id):
        console.print(f"[red]Error:[/red] Preset '{pack_id}' is not installed")
        raise typer.Exit(1)

    # Get current metadata
    metadata = manager.registry.get(pack_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Preset '{pack_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    from .extensions import normalize_priority

    raw_priority = metadata.get("priority")
    # Only skip if the stored value is already a valid int equal to requested priority
    # This ensures corrupted values (e.g., "high") get repaired even when setting to default (10)
    if isinstance(raw_priority, int) and raw_priority == priority:
        console.print(
            f"[yellow]Preset '{pack_id}' already has priority {priority}[/yellow]"
        )
        raise typer.Exit(0)

    old_priority = normalize_priority(raw_priority)

    # Update priority
    manager.registry.update(pack_id, {"priority": priority})

    console.print(
        f"[green]✓[/green] Preset '{pack_id}' priority changed: {old_priority} → {priority}"
    )
    console.print(
        "\n[dim]Lower priority = higher precedence in template resolution[/dim]"
    )


@preset_app.command("enable")
def preset_enable(
    pack_id: str = typer.Argument(help="Preset ID to enable"),
):
    """Enable a disabled preset."""
    from .presets import PresetManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = PresetManager(project_root)

    # Check if preset is installed
    if not manager.registry.is_installed(pack_id):
        console.print(f"[red]Error:[/red] Preset '{pack_id}' is not installed")
        raise typer.Exit(1)

    # Get current metadata
    metadata = manager.registry.get(pack_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Preset '{pack_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    if metadata.get("enabled", True):
        console.print(f"[yellow]Preset '{pack_id}' is already enabled[/yellow]")
        raise typer.Exit(0)

    # Enable the preset
    manager.registry.update(pack_id, {"enabled": True})

    console.print(f"[green]✓[/green] Preset '{pack_id}' enabled")
    console.print("\nTemplates from this preset will now be included in resolution.")
    console.print(
        "[dim]Note: Previously registered commands/skills remain active.[/dim]"
    )


@preset_app.command("disable")
def preset_disable(
    pack_id: str = typer.Argument(help="Preset ID to disable"),
):
    """Disable a preset without removing it."""
    from .presets import PresetManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = PresetManager(project_root)

    # Check if preset is installed
    if not manager.registry.is_installed(pack_id):
        console.print(f"[red]Error:[/red] Preset '{pack_id}' is not installed")
        raise typer.Exit(1)

    # Get current metadata
    metadata = manager.registry.get(pack_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Preset '{pack_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    if not metadata.get("enabled", True):
        console.print(f"[yellow]Preset '{pack_id}' is already disabled[/yellow]")
        raise typer.Exit(0)

    # Disable the preset
    manager.registry.update(pack_id, {"enabled": False})

    console.print(f"[green]✓[/green] Preset '{pack_id}' disabled")
    console.print("\nTemplates from this preset will be skipped during resolution.")
    console.print(
        "[dim]Note: Previously registered commands/skills remain active until preset removal.[/dim]"
    )
    console.print(f"To re-enable: specify preset enable {pack_id}")


# ===== Preset Catalog Commands =====


@preset_catalog_app.command("list")
def preset_catalog_list():
    """List all active preset catalogs."""
    from .presets import PresetCatalog, PresetValidationError

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    catalog = PresetCatalog(project_root)

    try:
        active_catalogs = catalog.get_active_catalogs()
    except PresetValidationError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)

    console.print("\n[bold cyan]Active Preset Catalogs:[/bold cyan]\n")
    for entry in active_catalogs:
        install_str = (
            "[green]install allowed[/green]"
            if entry.install_allowed
            else "[yellow]discovery only[/yellow]"
        )
        console.print(f"  [bold]{entry.name}[/bold] (priority {entry.priority})")
        if entry.description:
            console.print(f"     {entry.description}")
        console.print(f"     URL: {entry.url}")
        console.print(f"     Install: {install_str}")
        console.print()

    config_path = project_root / ".specify" / "preset-catalogs.yml"
    user_config_path = Path.home() / ".specify" / "preset-catalogs.yml"
    if os.environ.get("SPECKIT_PRESET_CATALOG_URL"):
        console.print(
            "[dim]Catalog configured via SPECKIT_PRESET_CATALOG_URL environment variable.[/dim]"
        )
    else:
        try:
            proj_loaded = (
                config_path.exists()
                and catalog._load_catalog_config(config_path) is not None
            )
        except PresetValidationError:
            proj_loaded = False
        if proj_loaded:
            console.print(f"[dim]Config: {config_path.relative_to(project_root)}[/dim]")
        else:
            try:
                user_loaded = (
                    user_config_path.exists()
                    and catalog._load_catalog_config(user_config_path) is not None
                )
            except PresetValidationError:
                user_loaded = False
            if user_loaded:
                console.print("[dim]Config: ~/.specify/preset-catalogs.yml[/dim]")
            else:
                console.print("[dim]Using built-in default catalog stack.[/dim]")
                console.print(
                    "[dim]Add .specify/preset-catalogs.yml to customize.[/dim]"
                )


@preset_catalog_app.command("add")
def preset_catalog_add(
    url: str = typer.Argument(help="Catalog URL (must use HTTPS)"),
    name: str = typer.Option(..., "--name", help="Catalog name"),
    priority: int = typer.Option(
        10, "--priority", help="Priority (lower = higher priority)"
    ),
    install_allowed: bool = typer.Option(
        False,
        "--install-allowed/--no-install-allowed",
        help="Allow presets from this catalog to be installed",
    ),
    description: str = typer.Option(
        "", "--description", help="Description of the catalog"
    ),
):
    """Add a catalog to .specify/preset-catalogs.yml."""
    from .presets import PresetCatalog, PresetValidationError

    project_root = Path.cwd()

    specify_dir = _require_spec_kit_plus_project(project_root)

    # Validate URL
    tmp_catalog = PresetCatalog(project_root)
    try:
        tmp_catalog._validate_catalog_url(url)
    except PresetValidationError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)

    config_path = specify_dir / "preset-catalogs.yml"

    # Load existing config
    if config_path.exists():
        try:
            config = yaml.safe_load(config_path.read_text(encoding="utf-8")) or {}
        except Exception as e:
            console.print(f"[red]Error:[/red] Failed to read {config_path}: {e}")
            raise typer.Exit(1)
    else:
        config = {}

    catalogs = config.get("catalogs", [])
    if not isinstance(catalogs, list):
        console.print(
            "[red]Error:[/red] Invalid catalog config: 'catalogs' must be a list."
        )
        raise typer.Exit(1)

    # Check for duplicate name
    for existing in catalogs:
        if isinstance(existing, dict) and existing.get("name") == name:
            console.print(
                f"[yellow]Warning:[/yellow] A catalog named '{name}' already exists."
            )
            console.print(
                "Use 'specify preset catalog remove' first, or choose a different name."
            )
            raise typer.Exit(1)

    catalogs.append(
        {
            "name": name,
            "url": url,
            "priority": priority,
            "install_allowed": install_allowed,
            "description": description,
        }
    )

    config["catalogs"] = catalogs
    config_path.write_text(
        yaml.dump(
            config, default_flow_style=False, sort_keys=False, allow_unicode=True
        ),
        encoding="utf-8",
    )

    install_label = "install allowed" if install_allowed else "discovery only"
    console.print(
        f"\n[green]✓[/green] Added catalog '[bold]{name}[/bold]' ({install_label})"
    )
    console.print(f"  URL: {url}")
    console.print(f"  Priority: {priority}")
    console.print(f"\nConfig saved to {config_path.relative_to(project_root)}")


@preset_catalog_app.command("remove")
def preset_catalog_remove(
    name: str = typer.Argument(help="Catalog name to remove"),
):
    """Remove a catalog from .specify/preset-catalogs.yml."""
    project_root = Path.cwd()

    specify_dir = _require_spec_kit_plus_project(project_root)

    config_path = specify_dir / "preset-catalogs.yml"
    if not config_path.exists():
        console.print(
            "[red]Error:[/red] No preset catalog config found. Nothing to remove."
        )
        raise typer.Exit(1)

    try:
        config = yaml.safe_load(config_path.read_text(encoding="utf-8")) or {}
    except Exception:
        console.print("[red]Error:[/red] Failed to read preset catalog config.")
        raise typer.Exit(1)

    catalogs = config.get("catalogs", [])
    if not isinstance(catalogs, list):
        console.print(
            "[red]Error:[/red] Invalid catalog config: 'catalogs' must be a list."
        )
        raise typer.Exit(1)
    original_count = len(catalogs)
    catalogs = [c for c in catalogs if isinstance(c, dict) and c.get("name") != name]

    if len(catalogs) == original_count:
        console.print(f"[red]Error:[/red] Catalog '{name}' not found.")
        raise typer.Exit(1)

    config["catalogs"] = catalogs
    config_path.write_text(
        yaml.dump(
            config, default_flow_style=False, sort_keys=False, allow_unicode=True
        ),
        encoding="utf-8",
    )

    console.print(f"[green]✓[/green] Removed catalog '{name}'")
    if not catalogs:
        console.print(
            "\n[dim]No catalogs remain in config. Built-in defaults will be used.[/dim]"
        )


# ===== Extension Commands =====


def _resolve_installed_extension(
    argument: str,
    installed_extensions: list,
    command_name: str = "command",
    allow_not_found: bool = False,
) -> tuple[Optional[str], Optional[str]]:
    """Resolve an extension argument (ID or display name) to an installed extension.

    Args:
        argument: Extension ID or display name provided by user
        installed_extensions: List of installed extension dicts from manager.list_installed()
        command_name: Name of the command for error messages (e.g., "enable", "disable")
        allow_not_found: If True, return (None, None) when not found instead of raising

    Returns:
        Tuple of (extension_id, display_name), or (None, None) if allow_not_found=True and not found

    Raises:
        typer.Exit: If extension not found (and allow_not_found=False) or name is ambiguous
    """
    from rich.table import Table

    # First, try exact ID match
    for ext in installed_extensions:
        if ext["id"] == argument:
            return (ext["id"], ext["name"])

    # If not found by ID, try display name match
    name_matches = [
        ext for ext in installed_extensions if ext["name"].lower() == argument.lower()
    ]

    if len(name_matches) == 1:
        # Unique display-name match
        return (name_matches[0]["id"], name_matches[0]["name"])
    elif len(name_matches) > 1:
        # Ambiguous display-name match
        console.print(
            f"[red]Error:[/red] Extension name '{argument}' is ambiguous. "
            "Multiple installed extensions share this name:"
        )
        table = Table(title="Matching extensions")
        table.add_column("ID", style="cyan", no_wrap=True)
        table.add_column("Name", style="white")
        table.add_column("Version", style="green")
        for ext in name_matches:
            table.add_row(
                ext.get("id", ""), ext.get("name", ""), str(ext.get("version", ""))
            )
        console.print(table)
        console.print("\nPlease rerun using the extension ID:")
        console.print(f"  [bold]specify extension {command_name} <extension-id>[/bold]")
        raise typer.Exit(1)
    else:
        # No match by ID or display name
        if allow_not_found:
            return (None, None)
        console.print(f"[red]Error:[/red] Extension '{argument}' is not installed")
        raise typer.Exit(1)


def _resolve_catalog_extension(
    argument: str,
    catalog,
    command_name: str = "info",
) -> tuple[Optional[dict], Optional[Exception]]:
    """Resolve an extension argument (ID or display name) from the catalog.

    Args:
        argument: Extension ID or display name provided by user
        catalog: ExtensionCatalog instance
        command_name: Name of the command for error messages

    Returns:
        Tuple of (extension_info, catalog_error)
        - If found: (ext_info_dict, None)
        - If catalog error: (None, error)
        - If not found: (None, None)
    """
    from rich.table import Table
    from .extensions import ExtensionError

    try:
        # First try by ID
        ext_info = catalog.get_extension_info(argument)
        if ext_info:
            return (ext_info, None)

        # Try by display name - search using argument as query, then filter for exact match
        search_results = catalog.search(query=argument)
        name_matches = [
            ext for ext in search_results if ext["name"].lower() == argument.lower()
        ]

        if len(name_matches) == 1:
            return (name_matches[0], None)
        elif len(name_matches) > 1:
            # Ambiguous display-name match in catalog
            console.print(
                f"[red]Error:[/red] Extension name '{argument}' is ambiguous. "
                "Multiple catalog extensions share this name:"
            )
            table = Table(title="Matching extensions")
            table.add_column("ID", style="cyan", no_wrap=True)
            table.add_column("Name", style="white")
            table.add_column("Version", style="green")
            table.add_column("Catalog", style="dim")
            for ext in name_matches:
                table.add_row(
                    ext.get("id", ""),
                    ext.get("name", ""),
                    str(ext.get("version", "")),
                    ext.get("_catalog_name", ""),
                )
            console.print(table)
            console.print("\nPlease rerun using the extension ID:")
            console.print(
                f"  [bold]specify extension {command_name} <extension-id>[/bold]"
            )
            raise typer.Exit(1)

        # Not found
        return (None, None)

    except ExtensionError as e:
        return (None, e)


@extension_app.command("list")
def extension_list(
    available: bool = typer.Option(
        False, "--available", help="Show available extensions from catalog"
    ),
    all_extensions: bool = typer.Option(
        False, "--all", help="Show both installed and available"
    ),
):
    """List installed extensions."""
    from .extensions import ExtensionManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = ExtensionManager(project_root)
    installed = manager.list_installed()

    if not installed and not (available or all_extensions):
        console.print("[yellow]No extensions installed.[/yellow]")
        console.print("\nInstall an extension with:")
        console.print("  specify extension add <extension-name>")
        return

    if installed:
        console.print("\n[bold cyan]Installed Extensions:[/bold cyan]\n")

        for ext in installed:
            status_icon = "✓" if ext["enabled"] else "✗"
            status_color = "green" if ext["enabled"] else "red"

            console.print(
                f"  [{status_color}]{status_icon}[/{status_color}] [bold]{ext['name']}[/bold] (v{ext['version']})"
            )
            console.print(f"     [dim]{ext['id']}[/dim]")
            console.print(f"     {ext['description']}")
            console.print(
                f"     Commands: {ext['command_count']} | Hooks: {ext['hook_count']} | Priority: {ext['priority']} | Status: {'Enabled' if ext['enabled'] else 'Disabled'}"
            )
            console.print()

    if available or all_extensions:
        console.print("\nInstall an extension:")
        console.print("  [cyan]specify extension add <name>[/cyan]")


@catalog_app.command("list")
def catalog_list():
    """List all active extension catalogs."""
    from .extensions import ExtensionCatalog, ValidationError

    project_root = Path.cwd()

    _require_spec_kit_plus_project(project_root)

    catalog = ExtensionCatalog(project_root)

    try:
        active_catalogs = catalog.get_active_catalogs()
    except ValidationError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)

    console.print("\n[bold cyan]Active Extension Catalogs:[/bold cyan]\n")
    for entry in active_catalogs:
        install_str = (
            "[green]install allowed[/green]"
            if entry.install_allowed
            else "[yellow]discovery only[/yellow]"
        )
        console.print(f"  [bold]{entry.name}[/bold] (priority {entry.priority})")
        if entry.description:
            console.print(f"     {entry.description}")
        console.print(f"     URL: {entry.url}")
        console.print(f"     Install: {install_str}")
        console.print()

    config_path = project_root / ".specify" / "extension-catalogs.yml"
    user_config_path = Path.home() / ".specify" / "extension-catalogs.yml"
    if os.environ.get("SPECKIT_CATALOG_URL"):
        console.print(
            "[dim]Catalog configured via SPECKIT_CATALOG_URL environment variable.[/dim]"
        )
    else:
        try:
            proj_loaded = (
                config_path.exists()
                and catalog._load_catalog_config(config_path) is not None
            )
        except ValidationError:
            proj_loaded = False
        if proj_loaded:
            console.print(f"[dim]Config: {config_path.relative_to(project_root)}[/dim]")
        else:
            try:
                user_loaded = (
                    user_config_path.exists()
                    and catalog._load_catalog_config(user_config_path) is not None
                )
            except ValidationError:
                user_loaded = False
            if user_loaded:
                console.print("[dim]Config: ~/.specify/extension-catalogs.yml[/dim]")
            else:
                console.print("[dim]Using built-in default catalog stack.[/dim]")
                console.print(
                    "[dim]Add .specify/extension-catalogs.yml to customize.[/dim]"
                )


@catalog_app.command("add")
def catalog_add(
    url: str = typer.Argument(help="Catalog URL (must use HTTPS)"),
    name: str = typer.Option(..., "--name", help="Catalog name"),
    priority: int = typer.Option(
        10, "--priority", help="Priority (lower = higher priority)"
    ),
    install_allowed: bool = typer.Option(
        False,
        "--install-allowed/--no-install-allowed",
        help="Allow extensions from this catalog to be installed",
    ),
    description: str = typer.Option(
        "", "--description", help="Description of the catalog"
    ),
):
    """Add a catalog to .specify/extension-catalogs.yml."""
    from .extensions import ExtensionCatalog, ValidationError

    project_root = Path.cwd()

    specify_dir = _require_spec_kit_plus_project(project_root)

    # Validate URL
    tmp_catalog = ExtensionCatalog(project_root)
    try:
        tmp_catalog._validate_catalog_url(url)
    except ValidationError as e:
        console.print(f"[red]Error:[/red] {e}")
        raise typer.Exit(1)

    config_path = specify_dir / "extension-catalogs.yml"

    # Load existing config
    if config_path.exists():
        try:
            config = yaml.safe_load(config_path.read_text(encoding="utf-8")) or {}
        except Exception as e:
            console.print(f"[red]Error:[/red] Failed to read {config_path}: {e}")
            raise typer.Exit(1)
    else:
        config = {}

    catalogs = config.get("catalogs", [])
    if not isinstance(catalogs, list):
        console.print(
            "[red]Error:[/red] Invalid catalog config: 'catalogs' must be a list."
        )
        raise typer.Exit(1)

    # Check for duplicate name
    for existing in catalogs:
        if isinstance(existing, dict) and existing.get("name") == name:
            console.print(
                f"[yellow]Warning:[/yellow] A catalog named '{name}' already exists."
            )
            console.print(
                "Use 'specify extension catalog remove' first, or choose a different name."
            )
            raise typer.Exit(1)

    catalogs.append(
        {
            "name": name,
            "url": url,
            "priority": priority,
            "install_allowed": install_allowed,
            "description": description,
        }
    )

    config["catalogs"] = catalogs
    config_path.write_text(
        yaml.dump(
            config, default_flow_style=False, sort_keys=False, allow_unicode=True
        ),
        encoding="utf-8",
    )

    install_label = "install allowed" if install_allowed else "discovery only"
    console.print(
        f"\n[green]✓[/green] Added catalog '[bold]{name}[/bold]' ({install_label})"
    )
    console.print(f"  URL: {url}")
    console.print(f"  Priority: {priority}")
    console.print(f"\nConfig saved to {config_path.relative_to(project_root)}")


@catalog_app.command("remove")
def catalog_remove(
    name: str = typer.Argument(help="Catalog name to remove"),
):
    """Remove a catalog from .specify/extension-catalogs.yml."""
    project_root = Path.cwd()

    specify_dir = _require_spec_kit_plus_project(project_root)

    config_path = specify_dir / "extension-catalogs.yml"
    if not config_path.exists():
        console.print("[red]Error:[/red] No catalog config found. Nothing to remove.")
        raise typer.Exit(1)

    try:
        config = yaml.safe_load(config_path.read_text(encoding="utf-8")) or {}
    except Exception:
        console.print("[red]Error:[/red] Failed to read catalog config.")
        raise typer.Exit(1)

    catalogs = config.get("catalogs", [])
    if not isinstance(catalogs, list):
        console.print(
            "[red]Error:[/red] Invalid catalog config: 'catalogs' must be a list."
        )
        raise typer.Exit(1)
    original_count = len(catalogs)
    catalogs = [c for c in catalogs if isinstance(c, dict) and c.get("name") != name]

    if len(catalogs) == original_count:
        console.print(f"[red]Error:[/red] Catalog '{name}' not found.")
        raise typer.Exit(1)

    config["catalogs"] = catalogs
    config_path.write_text(
        yaml.dump(
            config, default_flow_style=False, sort_keys=False, allow_unicode=True
        ),
        encoding="utf-8",
    )

    console.print(f"[green]✓[/green] Removed catalog '{name}'")
    if not catalogs:
        console.print(
            "\n[dim]No catalogs remain in config. Built-in defaults will be used.[/dim]"
        )


@extension_app.command("add")
def extension_add(
    extension: str = typer.Argument(help="Extension name or path"),
    dev: bool = typer.Option(False, "--dev", help="Install from local directory"),
    from_url: Optional[str] = typer.Option(
        None, "--from", help="Install from custom URL"
    ),
    priority: int = typer.Option(
        10,
        "--priority",
        help="Resolution priority (lower = higher precedence, default 10)",
    ),
):
    """Install an extension."""
    from .extensions import (
        ExtensionManager,
        ExtensionCatalog,
        ExtensionError,
        ValidationError,
        CompatibilityError,
    )

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    # Validate priority
    if priority < 1:
        console.print(
            "[red]Error:[/red] Priority must be a positive integer (1 or higher)"
        )
        raise typer.Exit(1)

    manager = ExtensionManager(project_root)
    speckit_version = get_speckit_version()

    try:
        with console.status(f"[cyan]Installing extension: {extension}[/cyan]"):
            if dev:
                # Install from local directory
                source_path = Path(extension).expanduser().resolve()
                if not source_path.exists():
                    console.print(
                        f"[red]Error:[/red] Directory not found: {source_path}"
                    )
                    raise typer.Exit(1)

                if not (source_path / "extension.yml").exists():
                    console.print(
                        f"[red]Error:[/red] No extension.yml found in {source_path}"
                    )
                    raise typer.Exit(1)

                manifest = manager.install_from_directory(
                    source_path, speckit_version, priority=priority
                )

            elif from_url:
                # Install from URL (ZIP file)
                import urllib.request
                import urllib.error
                from urllib.parse import urlparse

                # Validate URL
                parsed = urlparse(from_url)
                is_localhost = parsed.hostname in ("localhost", "127.0.0.1", "::1")

                if parsed.scheme != "https" and not (
                    parsed.scheme == "http" and is_localhost
                ):
                    console.print("[red]Error:[/red] URL must use HTTPS for security.")
                    console.print("HTTP is only allowed for localhost URLs.")
                    raise typer.Exit(1)

                # Warn about untrusted sources
                console.print("[yellow]Warning:[/yellow] Installing from external URL.")
                console.print("Only install extensions from sources you trust.\n")
                console.print(f"Downloading from {from_url}...")

                # Download ZIP to temp location
                download_dir = (
                    project_root / ".specify" / "extensions" / ".cache" / "downloads"
                )
                download_dir.mkdir(parents=True, exist_ok=True)
                zip_path = download_dir / f"{extension}-url-download.zip"

                try:
                    with urllib.request.urlopen(from_url, timeout=60) as response:
                        zip_data = response.read()
                    zip_path.write_bytes(zip_data)

                    # Install from downloaded ZIP
                    manifest = manager.install_from_zip(
                        zip_path, speckit_version, priority=priority
                    )
                except urllib.error.URLError as e:
                    console.print(
                        f"[red]Error:[/red] Failed to download from {from_url}: {e}"
                    )
                    raise typer.Exit(1)
                finally:
                    # Clean up downloaded ZIP
                    if zip_path.exists():
                        zip_path.unlink()

            else:
                # Prefer extensions bundled with this Spec Kit installation before catalog lookup.
                manifest = _install_bundled_extension(
                    project_root,
                    extension,
                    priority=priority,
                )
                if manifest is None:
                    # Install from catalog
                    catalog = ExtensionCatalog(project_root)

                    # Check if extension exists in catalog (supports both ID and display name)
                    ext_info, catalog_error = _resolve_catalog_extension(
                        extension, catalog, "add"
                    )
                    if catalog_error:
                        console.print(
                            f"[red]Error:[/red] Could not query extension catalog: {catalog_error}"
                        )
                        raise typer.Exit(1)
                    if not ext_info:
                        console.print(
                            f"[red]Error:[/red] Extension '{extension}' not found in catalog"
                        )
                        console.print("\nSearch available extensions:")
                        console.print("  specify extension search")
                        raise typer.Exit(1)

                    # Enforce install_allowed policy
                    if not ext_info.get("_install_allowed", True):
                        catalog_name = ext_info.get("_catalog_name", "community")
                        console.print(
                            f"[red]Error:[/red] '{extension}' is available in the "
                            f"'{catalog_name}' catalog but installation is not allowed from that catalog."
                        )
                        console.print(
                            f"\nTo enable installation, add '{extension}' to an approved catalog "
                            f"(install_allowed: true) in .specify/extension-catalogs.yml."
                        )
                        raise typer.Exit(1)

                    # Download extension ZIP (use resolved ID, not original argument which may be display name)
                    extension_id = ext_info["id"]
                    console.print(
                        f"Downloading {ext_info['name']} v{ext_info.get('version', 'unknown')}..."
                    )
                    zip_path = catalog.download_extension(extension_id)

                    try:
                        # Install from downloaded ZIP
                        manifest = manager.install_from_zip(
                            zip_path, speckit_version, priority=priority
                        )
                    finally:
                        # Clean up downloaded ZIP
                        if zip_path.exists():
                            zip_path.unlink()

        console.print("\n[green]✓[/green] Extension installed successfully!")
        console.print(f"\n[bold]{manifest.name}[/bold] (v{manifest.version})")
        console.print(f"  {manifest.description}")
        console.print("\n[bold cyan]Provided commands:[/bold cyan]")
        for cmd in manifest.commands:
            console.print(f"  • {cmd['name']} - {cmd.get('description', '')}")

        # Report agent skills registration
        reg_meta = manager.registry.get(manifest.id)
        reg_skills = reg_meta.get("registered_skills", []) if reg_meta else []
        # Normalize to guard against corrupted registry entries
        if not isinstance(reg_skills, list):
            reg_skills = []
        if reg_skills:
            console.print(
                f"\n[green]✓[/green] {len(reg_skills)} agent skill(s) auto-registered"
            )

        console.print("\n[yellow]⚠[/yellow]  Configuration may be required")
        console.print(f"   Check: .specify/extensions/{manifest.id}/")

    except ValidationError as e:
        console.print(f"\n[red]Validation Error:[/red] {e}")
        raise typer.Exit(1)
    except CompatibilityError as e:
        console.print(f"\n[red]Compatibility Error:[/red] {e}")
        raise typer.Exit(1)
    except ExtensionError as e:
        console.print(f"\n[red]Error:[/red] {e}")
        raise typer.Exit(1)


@extension_app.command("remove")
def extension_remove(
    extension: str = typer.Argument(help="Extension ID or name to remove"),
    keep_config: bool = typer.Option(
        False, "--keep-config", help="Don't remove config files"
    ),
    force: bool = typer.Option(False, "--force", help="Skip confirmation"),
):
    """Uninstall an extension."""
    from .extensions import ExtensionManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = ExtensionManager(project_root)

    # Resolve extension ID from argument (handles ambiguous names)
    installed = manager.list_installed()
    extension_id, display_name = _resolve_installed_extension(
        extension, installed, "remove"
    )

    # Get extension info for command and skill counts
    ext_manifest = manager.get_extension(extension_id)
    cmd_count = len(ext_manifest.commands) if ext_manifest else 0
    reg_meta = manager.registry.get(extension_id)
    raw_skills = reg_meta.get("registered_skills") if reg_meta else None
    skill_count = len(raw_skills) if isinstance(raw_skills, list) else 0

    # Confirm removal
    if not force:
        console.print("\n[yellow]⚠  This will remove:[/yellow]")
        console.print(f"   • {cmd_count} commands from AI agent")
        if skill_count:
            console.print(f"   • {skill_count} agent skill(s)")
        console.print(f"   • Extension directory: .specify/extensions/{extension_id}/")
        if not keep_config:
            console.print("   • Config files (will be backed up)")
        console.print()

        confirm = typer.confirm("Continue?")
        if not confirm:
            console.print("Cancelled")
            raise typer.Exit(0)

    # Remove extension
    success = manager.remove(extension_id, keep_config=keep_config)

    if success:
        console.print(
            f"\n[green]✓[/green] Extension '{display_name}' removed successfully"
        )
        if keep_config:
            console.print(
                f"\nConfig files preserved in .specify/extensions/{extension_id}/"
            )
        else:
            console.print(
                f"\nConfig files backed up to .specify/extensions/.backup/{extension_id}/"
            )
        console.print(f"\nTo reinstall: specify extension add {extension_id}")
    else:
        console.print("[red]Error:[/red] Failed to remove extension")
        raise typer.Exit(1)


@extension_app.command("search")
def extension_search(
    query: str = typer.Argument(None, help="Search query (optional)"),
    tag: Optional[str] = typer.Option(None, "--tag", help="Filter by tag"),
    author: Optional[str] = typer.Option(None, "--author", help="Filter by author"),
    verified: bool = typer.Option(
        False, "--verified", help="Show only verified extensions"
    ),
):
    """Search for available extensions in catalog."""
    from .extensions import ExtensionCatalog, ExtensionError

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    catalog = ExtensionCatalog(project_root)

    try:
        console.print("🔍 Searching extension catalog...")
        results = catalog.search(
            query=query, tag=tag, author=author, verified_only=verified
        )

        if not results:
            console.print("\n[yellow]No extensions found matching criteria[/yellow]")
            if query or tag or author or verified:
                console.print("\nTry:")
                console.print("  • Broader search terms")
                console.print("  • Remove filters")
                console.print("  • specify extension search (show all)")
            raise typer.Exit(0)

        console.print(f"\n[green]Found {len(results)} extension(s):[/green]\n")

        for ext in results:
            # Extension header
            verified_badge = " [green]✓ Verified[/green]" if ext.get("verified") else ""
            console.print(
                f"[bold]{ext['name']}[/bold] (v{ext['version']}){verified_badge}"
            )
            console.print(f"  {ext['description']}")

            # Metadata
            console.print(f"\n  [dim]Author:[/dim] {ext.get('author', 'Unknown')}")
            if ext.get("tags"):
                tags_str = ", ".join(ext["tags"])
                console.print(f"  [dim]Tags:[/dim] {tags_str}")

            # Source catalog
            catalog_name = ext.get("_catalog_name", "")
            install_allowed = ext.get("_install_allowed", True)
            if catalog_name:
                if install_allowed:
                    console.print(f"  [dim]Catalog:[/dim] {catalog_name}")
                else:
                    console.print(
                        f"  [dim]Catalog:[/dim] {catalog_name} [yellow](discovery only — not installable)[/yellow]"
                    )

            # Stats
            stats = []
            if ext.get("downloads") is not None:
                stats.append(f"Downloads: {ext['downloads']:,}")
            if ext.get("stars") is not None:
                stats.append(f"Stars: {ext['stars']}")
            if stats:
                console.print(f"  [dim]{' | '.join(stats)}[/dim]")

            # Links
            if ext.get("repository"):
                console.print(f"  [dim]Repository:[/dim] {ext['repository']}")

            # Install command (show warning if not installable)
            if install_allowed:
                console.print(
                    f"\n  [cyan]Install:[/cyan] specify extension add {ext['id']}"
                )
            else:
                console.print(
                    f"\n  [yellow]⚠[/yellow]  Not directly installable from '{catalog_name}'."
                )
                console.print(
                    f"  Add to an approved catalog with install_allowed: true, "
                    f"or install from a ZIP URL: specify extension add {ext['id']} --from <zip-url>"
                )
            console.print()

    except ExtensionError as e:
        console.print(f"\n[red]Error:[/red] {e}")
        console.print(
            "\nTip: The catalog may be temporarily unavailable. Try again later."
        )
        raise typer.Exit(1)


@extension_app.command("info")
def extension_info(
    extension: str = typer.Argument(help="Extension ID or name"),
):
    """Show detailed information about an extension."""
    from .extensions import ExtensionCatalog, ExtensionManager, normalize_priority

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    catalog = ExtensionCatalog(project_root)
    manager = ExtensionManager(project_root)
    installed = manager.list_installed()

    # Try to resolve from installed extensions first (by ID or name)
    # Use allow_not_found=True since the extension may be catalog-only
    resolved_installed_id, resolved_installed_name = _resolve_installed_extension(
        extension, installed, "info", allow_not_found=True
    )

    # Try catalog lookup (with error handling)
    # If we resolved an installed extension by display name, use its ID for catalog lookup
    # to ensure we get the correct catalog entry (not a different extension with same name)
    lookup_key = resolved_installed_id if resolved_installed_id else extension
    ext_info, catalog_error = _resolve_catalog_extension(lookup_key, catalog, "info")

    # Case 1: Found in catalog - show full catalog info
    if ext_info:
        _print_extension_info(ext_info, manager)
        return

    # Case 2: Installed locally but catalog lookup failed or not in catalog
    if resolved_installed_id:
        # Get local manifest info
        ext_manifest = manager.get_extension(resolved_installed_id)
        metadata = manager.registry.get(resolved_installed_id)
        metadata_is_dict = isinstance(metadata, dict)
        if not metadata_is_dict:
            console.print(
                "[yellow]Warning:[/yellow] Extension metadata appears to be corrupted; "
                "some information may be unavailable."
            )
        version = metadata.get("version", "unknown") if metadata_is_dict else "unknown"

        console.print(f"\n[bold]{resolved_installed_name}[/bold] (v{version})")
        console.print(f"ID: {resolved_installed_id}")
        console.print()

        if ext_manifest:
            console.print(f"{ext_manifest.description}")
            console.print()
            # Author is optional in extension.yml, safely retrieve it
            author = ext_manifest.data.get("extension", {}).get("author")
            if author:
                console.print(f"[dim]Author:[/dim] {author}")
                console.print()

            if ext_manifest.commands:
                console.print("[bold]Commands:[/bold]")
                for cmd in ext_manifest.commands:
                    console.print(f"  • {cmd['name']}: {cmd.get('description', '')}")
                console.print()

        # Show catalog status
        if catalog_error:
            console.print(f"[yellow]Catalog unavailable:[/yellow] {catalog_error}")
            console.print(
                "[dim]Note: Using locally installed extension; catalog info could not be verified.[/dim]"
            )
        else:
            console.print(
                "[yellow]Note:[/yellow] Not found in catalog (custom/local extension)"
            )

        console.print()
        console.print("[green]✓ Installed[/green]")
        priority = normalize_priority(
            metadata.get("priority") if metadata_is_dict else None
        )
        console.print(f"[dim]Priority:[/dim] {priority}")
        console.print(f"\nTo remove: specify extension remove {resolved_installed_id}")
        return

    # Case 3: Not found anywhere
    if catalog_error:
        console.print(
            f"[red]Error:[/red] Could not query extension catalog: {catalog_error}"
        )
        console.print("\nTry again when online, or use the extension ID directly.")
    else:
        console.print(f"[red]Error:[/red] Extension '{extension}' not found")
        console.print("\nTry: specify extension search")
    raise typer.Exit(1)


def _print_extension_info(ext_info: dict, manager):
    """Print formatted extension info from catalog data."""
    from .extensions import normalize_priority

    # Header
    verified_badge = " [green]✓ Verified[/green]" if ext_info.get("verified") else ""
    console.print(
        f"\n[bold]{ext_info['name']}[/bold] (v{ext_info['version']}){verified_badge}"
    )
    console.print(f"ID: {ext_info['id']}")
    console.print()

    # Description
    console.print(f"{ext_info['description']}")
    console.print()

    # Author and License
    console.print(f"[dim]Author:[/dim] {ext_info.get('author', 'Unknown')}")
    console.print(f"[dim]License:[/dim] {ext_info.get('license', 'Unknown')}")

    # Source catalog
    if ext_info.get("_catalog_name"):
        install_allowed = ext_info.get("_install_allowed", True)
        install_note = "" if install_allowed else " [yellow](discovery only)[/yellow]"
        console.print(
            f"[dim]Source catalog:[/dim] {ext_info['_catalog_name']}{install_note}"
        )
    console.print()

    # Requirements
    if ext_info.get("requires"):
        console.print("[bold]Requirements:[/bold]")
        reqs = ext_info["requires"]
        if reqs.get("speckit_version"):
            console.print(f"  • Spec Kit: {reqs['speckit_version']}")
        if reqs.get("tools"):
            for tool in reqs["tools"]:
                tool_name = tool["name"]
                tool_version = tool.get("version", "any")
                required = " (required)" if tool.get("required") else " (optional)"
                console.print(f"  • {tool_name}: {tool_version}{required}")
        console.print()

    # Provides
    if ext_info.get("provides"):
        console.print("[bold]Provides:[/bold]")
        provides = ext_info["provides"]
        if provides.get("commands"):
            console.print(f"  • Commands: {provides['commands']}")
        if provides.get("hooks"):
            console.print(f"  • Hooks: {provides['hooks']}")
        console.print()

    # Tags
    if ext_info.get("tags"):
        tags_str = ", ".join(ext_info["tags"])
        console.print(f"[bold]Tags:[/bold] {tags_str}")
        console.print()

    # Statistics
    stats = []
    if ext_info.get("downloads") is not None:
        stats.append(f"Downloads: {ext_info['downloads']:,}")
    if ext_info.get("stars") is not None:
        stats.append(f"Stars: {ext_info['stars']}")
    if stats:
        console.print(f"[bold]Statistics:[/bold] {' | '.join(stats)}")
        console.print()

    # Links
    console.print("[bold]Links:[/bold]")
    if ext_info.get("repository"):
        console.print(f"  • Repository: {ext_info['repository']}")
    if ext_info.get("homepage"):
        console.print(f"  • Homepage: {ext_info['homepage']}")
    if ext_info.get("documentation"):
        console.print(f"  • Documentation: {ext_info['documentation']}")
    if ext_info.get("changelog"):
        console.print(f"  • Changelog: {ext_info['changelog']}")
    console.print()

    # Installation status and command
    is_installed = manager.registry.is_installed(ext_info["id"])
    install_allowed = ext_info.get("_install_allowed", True)
    if is_installed:
        console.print("[green]✓ Installed[/green]")
        metadata = manager.registry.get(ext_info["id"])
        priority = normalize_priority(
            metadata.get("priority") if isinstance(metadata, dict) else None
        )
        console.print(f"[dim]Priority:[/dim] {priority}")
        console.print(f"\nTo remove: specify extension remove {ext_info['id']}")
    elif install_allowed:
        console.print("[yellow]Not installed[/yellow]")
        console.print(f"\n[cyan]Install:[/cyan] specify extension add {ext_info['id']}")
    else:
        catalog_name = ext_info.get("_catalog_name", "community")
        console.print("[yellow]Not installed[/yellow]")
        console.print(
            f"\n[yellow]⚠[/yellow]  '{ext_info['id']}' is available in the '{catalog_name}' catalog "
            f"but not in your approved catalog. Add it to .specify/extension-catalogs.yml "
            f"with install_allowed: true to enable installation."
        )


@extension_app.command("update")
def extension_update(
    extension: str = typer.Argument(
        None, help="Extension ID or name to update (or all)"
    ),
):
    """Update extension(s) to latest version."""
    from .extensions import (
        ExtensionManager,
        ExtensionCatalog,
        ExtensionError,
        ValidationError,
        HookExecutor,
        normalize_priority,
    )
    from .agents import CommandRegistrar
    from .atomic_io import atomic_write_bytes, read_local_state_bytes, safe_local_state_path
    from packaging import version as pkg_version
    import shutil

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = ExtensionManager(project_root)
    catalog = ExtensionCatalog(project_root)
    speckit_version = get_speckit_version()

    try:
        # Get list of extensions to update
        installed = manager.list_installed()
        if extension:
            # Update specific extension - resolve ID from argument (handles ambiguous names)
            extension_id, _ = _resolve_installed_extension(
                extension, installed, "update"
            )
            extensions_to_update = [extension_id]
        else:
            # Update all extensions
            extensions_to_update = [ext["id"] for ext in installed]

        if not extensions_to_update:
            console.print("[yellow]No extensions installed[/yellow]")
            raise typer.Exit(0)

        console.print("🔄 Checking for updates...\n")

        updates_available = []

        for ext_id in extensions_to_update:
            # Get installed version
            metadata = manager.registry.get(ext_id)
            if (
                metadata is None
                or not isinstance(metadata, dict)
                or "version" not in metadata
            ):
                console.print(
                    f"⚠  {ext_id}: Registry entry corrupted or missing (skipping)"
                )
                continue
            try:
                installed_version = pkg_version.Version(metadata["version"])
            except pkg_version.InvalidVersion:
                console.print(
                    f"⚠  {ext_id}: Invalid installed version '{metadata.get('version')}' in registry (skipping)"
                )
                continue

            # Get catalog info
            ext_info = catalog.get_extension_info(ext_id)
            if not ext_info:
                console.print(f"⚠  {ext_id}: Not found in catalog (skipping)")
                continue

            # Check if installation is allowed from this catalog
            if not ext_info.get("_install_allowed", True):
                console.print(
                    f"⚠  {ext_id}: Updates not allowed from '{ext_info.get('_catalog_name', 'catalog')}' (skipping)"
                )
                continue

            try:
                catalog_version = pkg_version.Version(ext_info["version"])
            except pkg_version.InvalidVersion:
                console.print(
                    f"⚠  {ext_id}: Invalid catalog version '{ext_info.get('version')}' (skipping)"
                )
                continue

            if catalog_version > installed_version:
                updates_available.append(
                    {
                        "id": ext_id,
                        "name": ext_info.get(
                            "name", ext_id
                        ),  # Display name for status messages
                        "installed": str(installed_version),
                        "available": str(catalog_version),
                        "download_url": ext_info.get("download_url"),
                    }
                )
            else:
                console.print(f"✓ {ext_id}: Up to date (v{installed_version})")

        if not updates_available:
            console.print("\n[green]All extensions are up to date![/green]")
            raise typer.Exit(0)

        # Show available updates
        console.print("\n[bold]Updates available:[/bold]\n")
        for update in updates_available:
            console.print(
                f"  • {update['id']}: {update['installed']} → {update['available']}"
            )

        console.print()
        confirm = typer.confirm("Update these extensions?")
        if not confirm:
            console.print("Cancelled")
            raise typer.Exit(0)

        # Perform updates with atomic backup/restore
        console.print()
        updated_extensions = []
        failed_updates = []
        registrar = CommandRegistrar()
        hook_executor = HookExecutor(project_root)

        def command_assets(metadata: dict | None) -> dict[Path, bool]:
            """Find registered command paths and mark skill entrypoints."""
            assets: dict[Path, bool] = {}
            registered = (metadata or {}).get("registered_commands", {})
            for agent_name, cmd_names in registered.items():
                config = registrar.AGENT_CONFIGS.get(agent_name)
                if config is None:
                    continue
                commands_dir = registrar._commands_dir(project_root, agent_name)
                suffix = config["extension"]
                for name in cmd_names:
                    output = registrar._compute_output_name(agent_name, name, config)
                    if Path(output).parts != (output,) or output == ".." or ":" in output:
                        continue
                    assets[commands_dir / f"{output}{suffix}"] = suffix == "/SKILL.md"
                    if agent_name == "copilot":
                        assets[project_root / ".github" / "prompts" / f"{name}.prompt.md"] = False

            skills = (metadata or {}).get("registered_skills", [])
            if skills and (skills_dir := manager._get_skills_dir()):
                for name in skills:
                    if isinstance(name, str) and Path(name).parts == (name,) and name != ".." and ":" not in name:
                        assets[skills_dir / name / "SKILL.md"] = True
            return assets

        def owns_extension_skill(path: Path, extension_id: str) -> bool:
            content = read_local_state_bytes(path, root=project_root)
            header, _ = registrar.parse_frontmatter(content.decode("utf-8"))
            metadata = header.get("metadata")
            source = metadata.get("source") if isinstance(metadata, dict) else None
            return isinstance(source, str) and (
                source == f"extension:{extension_id}" or source.startswith(f"{extension_id}:")
            )

        for update in updates_available:
            extension_id = update["id"]
            ext_name = update["name"]  # Use display name for user-facing messages
            console.print(f"📦 Updating {ext_name}...")

            # Backup paths
            backup_base = manager.extensions_dir / ".backup" / f"{extension_id}-update"
            backup_ext_dir = backup_base / "extension"
            backup_commands_dir = backup_base / "commands"
            backup_config_dir = backup_base / "config"

            # Store backup state
            backup_registry_entry = None
            backup_hooks = (
                None  # None means no hooks key in config; {} means hooks key existed
            )
            backed_up_command_files = {}

            try:
                # 1. Backup registry entry (always, even if extension dir doesn't exist)
                backup_registry_entry = manager.registry.get(extension_id)

                # 2. Backup extension directory
                extension_dir = manager.extensions_dir / extension_id
                if extension_dir.exists():
                    backup_base.mkdir(parents=True, exist_ok=True)
                    if backup_ext_dir.exists():
                        shutil.rmtree(backup_ext_dir)
                    shutil.copytree(extension_dir, backup_ext_dir)

                    # Backup config files separately so they can be restored
                    # after a successful install (install_from_directory clears dest dir).
                    config_files = list(extension_dir.glob("*-config.yml")) + list(
                        extension_dir.glob("*-config.local.yml")
                    )
                    for cfg_file in config_files:
                        backup_config_dir.mkdir(parents=True, exist_ok=True)
                        shutil.copy2(cfg_file, backup_config_dir / cfg_file.name)

                # 3. Back up the exact current outputs, including shared skills.
                shared_skills_dir = project_root / ".agents" / "skills"
                for cmd_file, is_skill in command_assets(backup_registry_entry).items():
                    cmd_file = safe_local_state_path(cmd_file, root=project_root)
                    if not cmd_file.is_file():
                        continue
                    if (
                        is_skill and cmd_file.is_relative_to(shared_skills_dir)
                        and not owns_extension_skill(cmd_file, extension_id)
                    ):
                        continue
                    backup_cmd_path = backup_commands_dir / cmd_file.relative_to(project_root)
                    backup_cmd_path.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(cmd_file, backup_cmd_path)
                    backed_up_command_files[cmd_file] = (backup_cmd_path, is_skill)

                # 4. Backup hooks from extensions.yml
                # Use backup_hooks=None to indicate config had no "hooks" key (don't create on restore)
                # Use backup_hooks={} to indicate config had "hooks" key with no hooks for this extension
                config = hook_executor.get_project_config()
                if "hooks" in config:
                    backup_hooks = {}  # Config has hooks key - preserve this fact
                    for hook_name, hook_list in config["hooks"].items():
                        ext_hooks = [
                            h for h in hook_list if h.get("extension") == extension_id
                        ]
                        if ext_hooks:
                            backup_hooks[hook_name] = ext_hooks

                # 5. Download new version
                zip_path = catalog.download_extension(extension_id)
                try:
                    # 6. Validate extension ID from ZIP BEFORE modifying installation
                    # Handle both root-level and nested extension.yml (GitHub auto-generated ZIPs)
                    with zipfile.ZipFile(zip_path, "r") as zf:
                        import yaml

                        manifest_data = None
                        namelist = zf.namelist()

                        # First try root-level extension.yml
                        if "extension.yml" in namelist:
                            with zf.open("extension.yml") as f:
                                manifest_data = yaml.safe_load(f) or {}
                        else:
                            # Look for extension.yml in a single top-level subdirectory
                            # (e.g., "repo-name-branch/extension.yml")
                            manifest_paths = [
                                n
                                for n in namelist
                                if n.endswith("/extension.yml") and n.count("/") == 1
                            ]
                            if len(manifest_paths) == 1:
                                with zf.open(manifest_paths[0]) as f:
                                    manifest_data = yaml.safe_load(f) or {}

                        if manifest_data is None:
                            raise ValueError(
                                "Downloaded extension archive is missing 'extension.yml'"
                            )

                    zip_extension_id = manifest_data.get("extension", {}).get("id")
                    if zip_extension_id != extension_id:
                        raise ValueError(
                            f"Extension ID mismatch: expected '{extension_id}', got '{zip_extension_id}'"
                        )

                    # 7. Remove old extension (handles command file cleanup and registry removal)
                    manager.remove(extension_id, keep_config=True)

                    # 8. Install new version
                    _ = manager.install_from_zip(zip_path, speckit_version)

                    # Restore user config files from backup after successful install.
                    new_extension_dir = manager.extensions_dir / extension_id
                    if backup_config_dir.exists() and new_extension_dir.exists():
                        for cfg_file in backup_config_dir.iterdir():
                            if cfg_file.is_file():
                                shutil.copy2(
                                    cfg_file, new_extension_dir / cfg_file.name
                                )

                    # 9. Restore metadata from backup (installed_at, enabled state)
                    if backup_registry_entry and isinstance(
                        backup_registry_entry, dict
                    ):
                        # Copy current registry entry to avoid mutating internal
                        # registry state before explicit restore().
                        current_metadata = manager.registry.get(extension_id)
                        if current_metadata is None or not isinstance(
                            current_metadata, dict
                        ):
                            raise RuntimeError(
                                f"Registry entry for '{extension_id}' missing or corrupted after install — update incomplete"
                            )
                        new_metadata = dict(current_metadata)

                        # Preserve the original installation timestamp
                        if "installed_at" in backup_registry_entry:
                            new_metadata["installed_at"] = backup_registry_entry[
                                "installed_at"
                            ]

                        # Preserve the original priority (normalized to handle corruption)
                        if "priority" in backup_registry_entry:
                            new_metadata["priority"] = normalize_priority(
                                backup_registry_entry["priority"]
                            )

                        # If extension was disabled before update, disable it again
                        if not backup_registry_entry.get("enabled", True):
                            new_metadata["enabled"] = False

                        # Use restore() instead of update() because update() always
                        # preserves the existing installed_at, ignoring our override
                        manager.registry.restore(extension_id, new_metadata)

                        # Also disable hooks in extensions.yml if extension was disabled
                        if not backup_registry_entry.get("enabled", True):
                            config = hook_executor.get_project_config()
                            if "hooks" in config:
                                for hook_name in config["hooks"]:
                                    for hook in config["hooks"][hook_name]:
                                        if hook.get("extension") == extension_id:
                                            hook["enabled"] = False
                                hook_executor.save_project_config(config)
                finally:
                    # Clean up downloaded ZIP
                    if zip_path.exists():
                        zip_path.unlink()

                # 10. Clean up backup on success
                if backup_base.exists():
                    shutil.rmtree(backup_base)

                console.print(f"   [green]✓[/green] Updated to v{update['available']}")
                updated_extensions.append(ext_name)

            except KeyboardInterrupt:
                raise
            except Exception as e:
                console.print(f"   [red]✗[/red] Failed: {e}")
                failed_updates.append((ext_name, str(e)))

                # Rollback on failure
                console.print(f"   [yellow]↩[/yellow] Rolling back {ext_name}...")

                try:
                    # Restore extension directory
                    # Only perform destructive rollback if backup exists (meaning we
                    # actually modified the extension). This avoids deleting a valid
                    # installation when failure happened before changes were made.
                    extension_dir = manager.extensions_dir / extension_id
                    if backup_ext_dir.exists():
                        if extension_dir.exists():
                            shutil.rmtree(extension_dir)
                        shutil.copytree(backup_ext_dir, extension_dir)

                    # Remove replacement outputs that were not in the original backup.
                    new_entry = manager.registry.get(extension_id)
                    for cmd_file, is_skill in command_assets(new_entry).items():
                        cmd_file = safe_local_state_path(cmd_file, root=project_root)
                        if cmd_file in backed_up_command_files or not cmd_file.is_file():
                            continue
                        if is_skill and not owns_extension_skill(cmd_file, extension_id):
                            continue
                        cmd_file.unlink()

                    # Restore each original path from its distinct backup file.
                    for original_file, (backup_file, is_skill) in backed_up_command_files.items():
                        if is_skill:
                            original_bytes = backup_file.read_bytes()
                            if original_file.exists():
                                if read_local_state_bytes(original_file, root=project_root) == original_bytes:
                                    continue
                                if not owns_extension_skill(original_file, extension_id):
                                    raise OSError(f"Skill changed during update; preserved {original_file}")
                            atomic_write_bytes(
                                safe_local_state_path(original_file, root=project_root), original_bytes,
                                new_file_mode=stat.S_IMODE(backup_file.stat().st_mode),
                            )
                        else:
                            original_file.parent.mkdir(parents=True, exist_ok=True)
                            shutil.copy2(backup_file, original_file)

                    # Restore hooks in extensions.yml
                    # - backup_hooks=None means original config had no "hooks" key
                    # - backup_hooks={} or {...} means config had hooks key
                    config = hook_executor.get_project_config()
                    if "hooks" in config:
                        modified = False

                        if backup_hooks is None:
                            # Original config had no "hooks" key; remove it entirely
                            del config["hooks"]
                            modified = True
                        else:
                            # Remove any hooks for this extension added by failed install
                            for hook_name, hooks_list in config["hooks"].items():
                                original_len = len(hooks_list)
                                config["hooks"][hook_name] = [
                                    h
                                    for h in hooks_list
                                    if h.get("extension") != extension_id
                                ]
                                if len(config["hooks"][hook_name]) != original_len:
                                    modified = True

                            # Add back the backed up hooks if any
                            if backup_hooks:
                                for hook_name, hooks in backup_hooks.items():
                                    if hook_name not in config["hooks"]:
                                        config["hooks"][hook_name] = []
                                    config["hooks"][hook_name].extend(hooks)
                                    modified = True

                        if modified:
                            hook_executor.save_project_config(config)

                    # Restore registry entry (use restore() since entry was removed)
                    if backup_registry_entry:
                        manager.registry.restore(extension_id, backup_registry_entry)

                    console.print("   [green]✓[/green] Rollback successful")
                    # Clean up backup directory only on successful rollback
                    if backup_base.exists():
                        shutil.rmtree(backup_base)
                except Exception as rollback_error:
                    console.print(f"   [red]✗[/red] Rollback failed: {rollback_error}")
                    console.print(f"   [dim]Backup preserved at: {backup_base}[/dim]")

        # Summary
        console.print()
        if updated_extensions:
            console.print(
                f"[green]✓[/green] Successfully updated {len(updated_extensions)} extension(s)"
            )
        if failed_updates:
            console.print(
                f"[red]✗[/red] Failed to update {len(failed_updates)} extension(s):"
            )
            for ext_name, error in failed_updates:
                console.print(f"   • {ext_name}: {error}")
            raise typer.Exit(1)

    except ValidationError as e:
        console.print(f"\n[red]Validation Error:[/red] {e}")
        raise typer.Exit(1)
    except ExtensionError as e:
        console.print(f"\n[red]Error:[/red] {e}")
        raise typer.Exit(1)


@extension_app.command("enable")
def extension_enable(
    extension: str = typer.Argument(help="Extension ID or name to enable"),
):
    """Enable a disabled extension."""
    from .extensions import ExtensionManager, HookExecutor

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = ExtensionManager(project_root)
    hook_executor = HookExecutor(project_root)

    # Resolve extension ID from argument (handles ambiguous names)
    installed = manager.list_installed()
    extension_id, display_name = _resolve_installed_extension(
        extension, installed, "enable"
    )

    # Update registry
    metadata = manager.registry.get(extension_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Extension '{extension_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    if metadata.get("enabled", True):
        console.print(f"[yellow]Extension '{display_name}' is already enabled[/yellow]")
        raise typer.Exit(0)

    manager.registry.update(extension_id, {"enabled": True})

    # Enable hooks in extensions.yml
    config = hook_executor.get_project_config()
    if "hooks" in config:
        for hook_name in config["hooks"]:
            for hook in config["hooks"][hook_name]:
                if hook.get("extension") == extension_id:
                    hook["enabled"] = True
        hook_executor.save_project_config(config)

    console.print(f"[green]✓[/green] Extension '{display_name}' enabled")


@extension_app.command("disable")
def extension_disable(
    extension: str = typer.Argument(help="Extension ID or name to disable"),
):
    """Disable an extension without removing it."""
    from .extensions import ExtensionManager, HookExecutor

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    manager = ExtensionManager(project_root)
    hook_executor = HookExecutor(project_root)

    # Resolve extension ID from argument (handles ambiguous names)
    installed = manager.list_installed()
    extension_id, display_name = _resolve_installed_extension(
        extension, installed, "disable"
    )

    # Update registry
    metadata = manager.registry.get(extension_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Extension '{extension_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    if not metadata.get("enabled", True):
        console.print(
            f"[yellow]Extension '{display_name}' is already disabled[/yellow]"
        )
        raise typer.Exit(0)

    manager.registry.update(extension_id, {"enabled": False})

    # Disable hooks in extensions.yml
    config = hook_executor.get_project_config()
    if "hooks" in config:
        for hook_name in config["hooks"]:
            for hook in config["hooks"][hook_name]:
                if hook.get("extension") == extension_id:
                    hook["enabled"] = False
        hook_executor.save_project_config(config)

    console.print(f"[green]✓[/green] Extension '{display_name}' disabled")
    console.print("\nCommands will no longer be available. Hooks will not execute.")
    console.print(f"To re-enable: specify extension enable {extension_id}")


@extension_app.command("set-priority")
def extension_set_priority(
    extension: str = typer.Argument(help="Extension ID or name"),
    priority: int = typer.Argument(help="New priority (lower = higher precedence)"),
):
    """Set the resolution priority of an installed extension."""
    from .extensions import ExtensionManager

    project_root = Path.cwd()

    # Check if we're in a spec-kit project
    _require_spec_kit_plus_project(project_root)

    # Validate priority
    if priority < 1:
        console.print(
            "[red]Error:[/red] Priority must be a positive integer (1 or higher)"
        )
        raise typer.Exit(1)

    manager = ExtensionManager(project_root)

    # Resolve extension ID from argument (handles ambiguous names)
    installed = manager.list_installed()
    extension_id, display_name = _resolve_installed_extension(
        extension, installed, "set-priority"
    )

    # Get current metadata
    metadata = manager.registry.get(extension_id)
    if metadata is None or not isinstance(metadata, dict):
        console.print(
            f"[red]Error:[/red] Extension '{extension_id}' not found in registry (corrupted state)"
        )
        raise typer.Exit(1)

    from .extensions import normalize_priority

    raw_priority = metadata.get("priority")
    # Only skip if the stored value is already a valid int equal to requested priority
    # This ensures corrupted values (e.g., "high") get repaired even when setting to default (10)
    if isinstance(raw_priority, int) and raw_priority == priority:
        console.print(
            f"[yellow]Extension '{display_name}' already has priority {priority}[/yellow]"
        )
        raise typer.Exit(0)

    old_priority = normalize_priority(raw_priority)

    # Update priority
    manager.registry.update(extension_id, {"priority": priority})

    console.print(
        f"[green]✓[/green] Extension '{display_name}' priority changed: {old_priority} → {priority}"
    )
    console.print(
        "\n[dim]Lower priority = higher precedence in template resolution[/dim]"
    )


def main():
    app()


if __name__ == "__main__":
    main()
