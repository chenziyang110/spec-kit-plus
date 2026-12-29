"""Base classes for AI-assistant integrations.

Provides:
- ``IntegrationOption`` — declares a CLI option an integration accepts.
- ``IntegrationBase`` — abstract base every integration must implement.
- ``MarkdownIntegration`` — concrete base for standard Markdown-format
  integrations (the common case — subclass, set three class attrs, done).
- ``TomlIntegration`` — concrete base for TOML-format integrations
  (Gemini, Tabnine — subclass, set three class attrs, done).
- ``SkillsIntegration`` — concrete base for integrations that install
  commands as agent skills (``sp-<name>/SKILL.md`` layout).
"""

from __future__ import annotations

import importlib
import inspect
import json
import logging
import re
from abc import ABC
from dataclasses import dataclass
from pathlib import Path
from typing import TYPE_CHECKING, Any, Callable

from specify_cli.atomic_io import safe_local_state_path
from specify_cli.orchestration import (
    NATIVE_SUBAGENT_TERMINAL_GUIDANCE,
    CapabilitySnapshot,
    describe_delegation_surface,
)
from .manifest import copy_managed_file

if TYPE_CHECKING:
    from .manifest import IntegrationManifest


IMPLEMENTATION_RESTRAINT_PATH = Path("command-partials/common/implementation-restraint.md")
USER_FACING_CONCLUSION_PATH = Path("command-partials/common/user-facing-conclusion.md")


EPISTEMIC_CONTRACT_GUIDANCE = (
    "Read and carry `epistemic_contract`; require `graph_role=route_candidate_only`, "
    "`fact_source_of_truth=live_repository`, `live_verification_required=true`, "
    "`graph_only_claims_allowed=false`, and `unverified_claim_action=withhold`. "
    "The contract cannot authorize source changes and cannot prove current behavior; "
    "contradictory live evidence overrides the route candidate. Graph claims are indexed assertions; "
    "even `verified_in_graph_generation` is only an active graph-generation state, not current repository truth. "
    "Graph claims cannot authorize source changes and cannot set workflow `claim_ready=true`; bounded live evidence "
    "and the separate workflow final-claim gate remain required."
)


COGNITION_CAPSULE_REUSE_GUIDANCE = (
    "Reuse a cognition capsule only for the exact unchanged task/query, workflow intent/binding, target project, "
    "scope and required facets, negative constraints, permissions, relevant live-source/evidence digests, and runtime identity. "
    "Retain `expansion_ref.id`, `query_fingerprint`, `active_generation_id`, `navigation_digest`, and contract versions. "
    "For one unchanged phase pass, verify a prior capsule with an actual read-only "
    "`{{specify-subcmd:specify-runtime cognition expand --id <id> --section <section> --format json}}` "
    "using its ID and an available section such as `related_paths`; require the inner cognition payload's `status=ok`, usable `readiness=query_ready|review`, "
    "`expansion_contract_version=2`, matching ID, query fingerprint, generation, and advisory `epistemic_contract`. "
    "Native outer exit code 0 alone is not proof. Missing, stale, invalid, incompatible, or failed expansion disables reuse. "
    "Preparatory capability/API, artifact query, script dry run, and board calls alone do not repeat Compass, Learning, "
    "or this unchanged Expand check. Refresh on target/task/query/intent/scope/facet/constraint/permission/runtime drift, "
    "relevant source/evidence, generation, status or claim-revision change, contradictory evidence, and required resume/recovery. "
    "Learning reuse separately requires unchanged applicable lessons, Learning index/source evidence, and project rules; "
    "a graph digest does not prove Learning unchanged. Refresh owning read-only start/list/show intake on relevant lesson/rule "
    "drift or uncertain applicability. Preserve live verification and mutation-closeout gates. "
    "Require the selected capability IDs `cognition.expansion.snapshot.v2`, `cognition.claim-evidence.page.v1`, "
    "and `cognition.catalog.snapshot.v1` before their respective routes; verify only the needed set once with "
    "`{{specify-subcmd:specify-runtime api ensure --capabilities <comma-separated-capability-ids> --format json}}` "
    "or one older-runtime `api list` fallback. Missing capability disables the affected route; use supported fresh "
    "Compass/live evidence. Capability IDs are not CLI commands."
)

COGNITION_CATALOG_PAGING_GUIDANCE = (
    "Inspect catalog semantic cards and bind current `concept_id` values or exact paths with the same `lexicon_generation_id`. "
    "Stop paging only when every required facet has a valid binding and live evidence: owners, necessary consumers/dependencies, "
    "verification routes, and negative constraints, with ambiguity/conflicts resolved and `missing_facets` empty; "
    "the first word match or one bound owner is insufficient. Otherwise, while `catalog_page.has_more=true`, execute "
    "`catalog_page.next_argv` exactly and preserve `revision`, `navigation_digest`, `snapshot_bound`, `offset`, `limit`, "
    "`returned`, and `total`. The project launcher may replace only the executable; never reconstruct continuation flags. "
    "Stale catalog/expansion requires fresh intake; retain unresolved facets and index gaps as `insufficient_index` "
    "and do not claim no match before relevant pages are exhausted. `resolution_state=resolved_exact` proves binding only. "
    "Required claim-evidence pages retain `total_count`, `returned_count`, `offset`, and `has_more`, including exact zero counts, "
    "and consume `next_argv` exactly while needed. Full risk summaries remain binding; a returned page is not the denominator."
)


# ---------------------------------------------------------------------------
# IntegrationOption
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class IntegrationOption:
    """Declares an option that an integration accepts via ``--integration-options``.

    Attributes:
        name:      The flag name (e.g. ``"--commands-dir"``).
        is_flag:   ``True`` for boolean flags (``--skills``).
        required:  ``True`` if the option must be supplied.
        default:   Default value when not supplied (``None`` → no default).
        help:      One-line description shown in ``specify integrate info``.
    """

    name: str
    is_flag: bool = False
    required: bool = False
    default: Any = None
    help: str = ""


# ---------------------------------------------------------------------------
# IntegrationBase — abstract base class
# ---------------------------------------------------------------------------


class IntegrationBase(ABC):
    """Abstract base class every integration must implement.

    Subclasses must set the following class-level attributes:

    * ``key``              — unique identifier, matches actual CLI tool name
    * ``config``           — dict compatible with ``AGENT_CONFIG`` entries
    * ``registrar_config`` — dict compatible with ``CommandRegistrar.AGENT_CONFIGS``

    And may optionally set:

    * ``context_file``     — path (relative to project root) of the agent
                             context/instructions file (e.g. ``"CLAUDE.md"``)
    """

    # -- Must be set by every subclass ------------------------------------

    key: str = ""
    """Unique integration key — should match the actual CLI tool name."""

    config: dict[str, Any] | None = None
    """Metadata dict matching the ``AGENT_CONFIG`` shape."""

    registrar_config: dict[str, Any] | None = None
    """Registration dict matching ``CommandRegistrar.AGENT_CONFIGS`` shape."""

    # -- Optional ---------------------------------------------------------

    context_file: str | None = None
    """Relative path to the agent context file (e.g. ``CLAUDE.md``)."""

    question_tool_config: dict[str, Any] | None = None
    """Optional structured-question-tool metadata for the integration."""

    MAP_SUBAGENT_DISCOVERY_COMMANDS = frozenset({"map-scan", "map-build", "map-update"})
    ADVANCED_CLASSIC_COMPANION_COMMANDS = frozenset(
        {"map-scan", "map-build", "map-update"}
    )
    RUNTIME_SUBAGENT_CONTRACT_COMMANDS = frozenset(
        {"implement", "review", "debug", "quick"}
    )
    RETIRED_WORKFLOW_COMMANDS = frozenset({"prd", "research"})
    SUBAGENT_DISCOVERY_EXCLUDED_COMMANDS = frozenset({"fast"})
    PROJECT_COGNITION_WORKFLOW_TOKEN = "{{project-cognition-workflow}}"
    PROJECT_COGNITION_WORKFLOW_REGISTRY = "project-cognition-workflow-registry.json"
    PROJECT_COGNITION_WORKFLOW_MODES = frozenset(
        {
            "mutation_closeout",
            "map_maintenance",
            "baseline_maintenance",
            "no_closeout",
        }
    )
    SUBAGENT_DISCOVERY_TRIGGERS = (
        "## mandatory subagent execution",
        "choose_subagent_dispatch",
        "choose_evidence_lane_dispatch",
        "choose_ui_reference_lane_dispatch",
        "execution_model: subagent-mandatory",
        "execution model: `subagents-first`",
        "dispatch_shape: one-subagent",
        "dispatch `one-subagent`",
        "parallel-subagents",
        "subagent-assisted",
        "native-subagents",
        "spawn_agent",
        "spawn_subagent",
        "task tool",
    )
    COMMAND_REFERENCE_WORKFLOWS = frozenset(
        {
            "analyze",
            "checklist",
            "debug",
            "deep-research",
            "design",
            "discussion",
            "fast",
            "implement",
            "implement-teams",
            "map-build",
            "map-scan",
            "map-update",
            "plan",
            "prd-scan",
            "quick",
            "review",
            "specify",
            "tasks",
            "test-design",
        }
    )
    UNRESOLVED_RENDERER_TOKEN_RE = re.compile(
        r"\{SCRIPT\}|\{AGENT_SCRIPT\}|\{ARGS\}|__AGENT__|"
        r"\{\{invoke:[^}]+}}|\{\{spec-kit-include:|"
        r"\{\{project-cognition-workflow}}"
    )

    # -- Public API -------------------------------------------------------

    @classmethod
    def options(cls) -> list[IntegrationOption]:
        """Return options this integration accepts. Default: none."""
        return []

    # -- Primitives — building blocks for setup() -------------------------

    def shared_commands_dir(self) -> Path | None:
        """Return path to the shared command templates directory.

        Checks ``core_pack/commands/`` (wheel install) first, then
        ``templates/commands/`` (source checkout).  Returns ``None``
        if neither exists.
        """
        import inspect

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        for candidate in [
            pkg_dir / "core_pack" / "commands",
            pkg_dir.parent.parent / "templates" / "commands",
        ]:
            if candidate.is_dir():
                return candidate
        return None

    def shared_command_references_dir(self) -> Path | None:
        """Return path to the shared command reference templates directory."""
        import inspect

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        for candidate in [
            pkg_dir / "core_pack" / "command-references",
            pkg_dir.parent.parent / "templates" / "command-references",
        ]:
            if candidate.is_dir():
                return candidate
        return None

    def shared_templates_dir(self) -> Path | None:
        """Return path to the shared page templates directory.

        Contains ``vscode-settings.json``, ``spec-template.md``, etc.
        Checks ``core_pack/templates/`` then ``templates/``.
        """
        import inspect

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        for candidate in [
            pkg_dir / "core_pack" / "templates",
            pkg_dir.parent.parent / "templates",
        ]:
            if candidate.is_dir():
                return candidate
        return None

    @classmethod
    def project_cognition_workflow_registry(cls) -> dict[str, Any]:
        """Load and validate the shared workflow closeout registry."""

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        candidates = (
            pkg_dir
            / "core_pack"
            / "templates"
            / "artifacts"
            / cls.PROJECT_COGNITION_WORKFLOW_REGISTRY,
            pkg_dir.parent.parent
            / "templates"
            / "artifacts"
            / cls.PROJECT_COGNITION_WORKFLOW_REGISTRY,
        )
        registry_path = next((path for path in candidates if path.is_file()), None)
        if registry_path is None:
            raise FileNotFoundError(
                "Project cognition workflow registry is unavailable; checked: "
                + ", ".join(str(path) for path in candidates)
            )

        try:
            registry = json.loads(registry_path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError) as exc:
            raise ValueError(
                f"Invalid project cognition workflow registry: {registry_path}"
            ) from exc
        cls._validate_project_cognition_workflow_registry(registry)
        return registry

    @classmethod
    def _validate_project_cognition_workflow_registry(
        cls,
        registry: Any,
    ) -> None:
        """Validate the stable subset consumed by prompt renderers."""

        if not isinstance(registry, dict):
            raise ValueError("Project cognition workflow registry must be an object")
        if registry.get("$schema") != "project-cognition-workflow-registry.schema.json":
            raise ValueError(
                "Project cognition workflow registry has an unknown schema"
            )
        if registry.get("schema_version") != 1:
            raise ValueError(
                "Project cognition workflow registry must use schema_version 1"
            )
        workflows = registry.get("workflows")
        if not isinstance(workflows, dict) or not workflows:
            raise ValueError("Project cognition workflow registry requires workflows")

        for command_name, policy in workflows.items():
            if not isinstance(command_name, str) or not re.fullmatch(
                r"[a-z0-9]+(?:-[a-z0-9]+)*", command_name
            ):
                raise ValueError(f"Invalid workflow command name: {command_name!r}")
            if not isinstance(policy, dict):
                raise ValueError(
                    f"Workflow policy for {command_name!r} must be an object"
                )
            if set(policy) != {"mode", "canonical_workflow", "reason"}:
                raise ValueError(
                    f"Workflow policy for {command_name!r} has invalid fields"
                )
            mode = policy.get("mode")
            if mode not in cls.PROJECT_COGNITION_WORKFLOW_MODES:
                raise ValueError(
                    f"Workflow policy for {command_name!r} has invalid mode {mode!r}"
                )
            canonical = policy.get("canonical_workflow")
            requires_canonical = mode in {"mutation_closeout", "map_maintenance"}
            if requires_canonical:
                if not isinstance(canonical, str) or not re.fullmatch(
                    r"sp-[a-z0-9]+(?:-[a-z0-9]+)*", canonical
                ):
                    raise ValueError(
                        f"Workflow policy for {command_name!r} requires a canonical sp-* workflow"
                    )
            elif canonical is not None:
                raise ValueError(
                    f"Workflow policy for {command_name!r} must not define a canonical workflow"
                )
            if (
                not isinstance(policy.get("reason"), str)
                or not policy["reason"].strip()
            ):
                raise ValueError(
                    f"Workflow policy for {command_name!r} requires a reason"
                )

    @classmethod
    def project_cognition_workflow_policy(
        cls,
        command_name: str,
    ) -> dict[str, Any]:
        """Return one validated closeout policy by Classic command name."""

        workflows = cls.project_cognition_workflow_registry()["workflows"]
        try:
            return workflows[command_name]
        except KeyError as exc:
            raise ValueError(
                f"No project cognition workflow policy for {command_name!r}"
            ) from exc

    @staticmethod
    def _command_name_for_template(template_path: Path | None) -> str | None:
        if template_path is None:
            return None
        parts = template_path.parts
        topology_directories = {
            "commands",
            "command-references",
            "command-partials",
        }
        topology_indices = [
            index for index, part in enumerate(parts) if part in topology_directories
        ]
        if not topology_indices:
            return None

        # Source checkouts use templates/<surface>/..., while wheels use
        # core_pack/<surface>/.... Prefer those known roots over an unrelated
        # ancestor that happens to share a surface directory name. Fixtures may
        # provide only <surface>/..., so retain the nearest-match fallback.
        rooted_indices = [
            index
            for index in topology_indices
            if index > 0 and parts[index - 1] in {"templates", "core_pack"}
        ]
        index = max(rooted_indices or topology_indices)
        if index + 1 >= len(parts):
            return None

        directory = parts[index]
        owner = parts[index + 1]
        if directory == "commands":
            return Path(owner).stem
        if owner == "common":
            return None
        return owner

    @classmethod
    def render_project_cognition_workflow_token(
        cls,
        content: str,
        template_path: Path | None,
    ) -> str:
        """Render the closeout workflow token to a registry-owned literal ID."""

        if cls.PROJECT_COGNITION_WORKFLOW_TOKEN not in content:
            return content
        command_name = cls._command_name_for_template(template_path)
        if command_name is None:
            raise ValueError(
                "Cannot render project cognition workflow without an owning command"
            )
        policy = cls.project_cognition_workflow_policy(command_name)
        canonical = policy.get("canonical_workflow")
        if policy.get("mode") != "mutation_closeout" or not canonical:
            raise ValueError(
                f"Workflow {command_name!r} does not own mutation closeout"
            )
        return content.replace(cls.PROJECT_COGNITION_WORKFLOW_TOKEN, canonical)

    def list_command_templates(self) -> list[Path]:
        """Return sorted list of command template files from the shared directory."""
        cmd_dir = self.shared_commands_dir()
        if not cmd_dir or not cmd_dir.is_dir():
            return []
        excluded_templates = {"team.md", "implement-teams.md"}
        return sorted(
            f
            for f in cmd_dir.iterdir()
            if f.is_file() and f.suffix == ".md" and f.name not in excluded_templates
        )

    def remove_retired_command_surfaces(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        commands_dir: Path,
    ) -> list[Path]:
        """Remove unchanged command files for workflows retired as entrypoints."""

        project_root_resolved = project_root.resolve()
        commands_prefix = commands_dir.resolve().relative_to(project_root_resolved)
        retired_filenames = {
            self.command_filename(command_name)
            for command_name in self.RETIRED_WORKFLOW_COMMANDS
        }
        removed: list[Path] = []
        for relative in sorted(manifest.files):
            relative_path = Path(relative)
            try:
                command_relative = relative_path.relative_to(commands_prefix)
            except ValueError:
                continue
            if len(command_relative.parts) != 1:
                continue
            if command_relative.name not in retired_filenames:
                continue
            if manifest.remove_file_if_unmodified(relative_path):
                removed.append(project_root_resolved / relative_path)
        return removed

    def list_command_reference_templates(self, command_name: str) -> list[Path]:
        """Return sorted reference template files for *command_name*."""
        references_dir = self.shared_command_references_dir()
        if not references_dir or not references_dir.is_dir():
            return []
        if (
            not command_name
            or ".." in command_name
            or "/" in command_name
            or "\\" in command_name
        ):
            return []

        references_root = references_dir.resolve()
        workflow_dir = (references_root / command_name).resolve()
        try:
            workflow_dir.relative_to(references_root)
        except ValueError:
            return []
        if not workflow_dir.is_dir():
            return []

        return sorted(
            (path for path in workflow_dir.rglob("*") if path.is_file()),
            key=lambda path: path.relative_to(workflow_dir).as_posix(),
        )

    def command_filename(self, template_name: str) -> str:
        """Return the destination filename for a command template.

        *template_name* is the stem of the source file (e.g. ``"plan"``).
        Default: ``sp.{template_name}.md``.  Subclasses override
        to change the extension or naming convention.
        """
        return f"sp.{template_name}.md"

    def commands_dest(self, project_root: Path) -> Path:
        """Return the absolute path to the commands output directory.

        Derived from ``config["folder"]`` and ``config["commands_subdir"]``.
        Raises ``ValueError`` if ``config`` or ``folder`` is missing.
        """
        if not self.config:
            raise ValueError(
                f"{type(self).__name__}.config is not set; integration "
                "subclasses must define a non-empty 'config' mapping."
            )
        folder = self.config.get("folder")
        if not folder:
            raise ValueError(
                f"{type(self).__name__}.config is missing required 'folder' entry."
            )
        subdir = self.config.get("commands_subdir", "commands")
        return project_root / folder / subdir

    # -- File operations — granular primitives for setup() ----------------

    @staticmethod
    def copy_command_to_directory(
        src: Path,
        dest_dir: Path,
        filename: str,
    ) -> Path:
        """Copy a command template to *dest_dir* with the given *filename*.

        Creates *dest_dir* if needed.  Returns the absolute path of the
        written file.  The caller can post-process the file before
        recording it in the manifest.
        """
        dest_dir.mkdir(parents=True, exist_ok=True)
        dst = dest_dir / filename
        copy_managed_file(src, dst)
        return dst

    @staticmethod
    def record_file_in_manifest(
        file_path: Path,
        project_root: Path,
        manifest: IntegrationManifest,
    ) -> None:
        """Hash *file_path* and record it in *manifest*.

        *file_path* must be inside *project_root*.
        """
        rel = file_path.resolve().relative_to(project_root.resolve())
        manifest.record_existing(rel)

    @classmethod
    def validate_no_unresolved_renderer_tokens(
        cls,
        content: str,
        source_path: Path,
    ) -> None:
        """Raise if rendered *content* still contains renderer-only tokens."""
        match = cls.UNRESOLVED_RENDERER_TOKEN_RE.search(content)
        if match:
            raise ValueError(
                f"{source_path} contains unresolved renderer token {match.group(0)!r}"
            )

    @staticmethod
    def write_file_and_record(
        content: str,
        dest: Path,
        project_root: Path,
        manifest: IntegrationManifest,
    ) -> Path:
        """Write *content* to *dest*, hash it, and record in *manifest*.

        Creates parent directories as needed.  Writes bytes directly to
        avoid platform newline translation (CRLF on Windows).  Any
        ``\r\n`` sequences in *content* are normalised to ``\n`` before
        writing.  Returns *dest*.
        """
        normalized = content.replace("\r\n", "\n")
        rel = dest.resolve().relative_to(project_root.resolve())
        manifest.record_file(rel, normalized.encode("utf-8"))
        return dest

    def integration_scripts_dir(self) -> Path | None:
        """Return path to this integration's bundled ``scripts/`` directory.

        Looks for a ``scripts/`` sibling of the module that defines the
        concrete subclass (not ``IntegrationBase`` itself).
        Returns ``None`` if the directory doesn't exist.
        """
        import inspect

        cls_file = inspect.getfile(type(self))
        scripts = Path(cls_file).resolve().parent / "scripts"
        return scripts if scripts.is_dir() else None

    def install_scripts(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        preserve_modified: bool = False,
        skipped_modified: list[str] | None = None,
    ) -> list[Path]:
        """Copy integration-specific scripts into the project.

        Copies files from this integration's ``scripts/`` directory to
        ``.specify/integrations/<key>/scripts/`` in the project.  Shell
        scripts are made executable.  All copied files are recorded in
        *manifest*.

        Returns the list of files created.
        """
        created = self.install_asset_policy_template(
            project_root, manifest, skipped_modified=skipped_modified
        )
        scripts_src = self.integration_scripts_dir()
        if not scripts_src:
            return created
        modified = set(manifest.check_modified()) if preserve_modified else set()
        scripts_dest = project_root / ".specify" / "integrations" / self.key / "scripts"
        if preserve_modified:
            scripts_dest = safe_local_state_path(scripts_dest, root=project_root)
        scripts_dest.mkdir(parents=True, exist_ok=True)

        for src_script in sorted(scripts_src.iterdir()):
            if not src_script.is_file():
                continue
            dst_script = scripts_dest / src_script.name
            relative = dst_script.relative_to(project_root).as_posix()
            if preserve_modified and (dst_script.exists() or dst_script.is_symlink()):
                if relative not in manifest.files or relative in modified:
                    if skipped_modified is not None:
                        skipped_modified.append(relative)
                    continue
            copy_managed_file(src_script, dst_script)
            if dst_script.suffix == ".sh":
                dst_script.chmod(dst_script.stat().st_mode | 0o111)
            self.record_file_in_manifest(dst_script, project_root, manifest)
            created.append(dst_script)

        return created

    def install_asset_policy_template(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        skipped_modified: list[str] | None = None,
    ) -> list[Path]:
        """Publish an opt-in policy example without creating project policy.

        A user-owned template survives repeat/profile-additive init and repair.
        The Go runtime supplies defaults when ``.asset-policy.json`` is absent.
        """
        templates_dir = self.shared_templates_dir()
        if templates_dir is None:
            return []
        source = templates_dir / "asset-policy.json"
        if not source.is_file():
            return []
        destination = project_root / ".specify/templates/asset-policy.json"
        relative = destination.relative_to(project_root).as_posix()
        safe_local_state_path(destination.parent, root=project_root)
        if destination.exists() or destination.is_symlink():
            if (
                destination.is_symlink()
                or relative not in manifest.files
                or relative in manifest.check_modified()
            ):
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                return []
        safe_local_state_path(destination, root=project_root)
        return [self.write_file_and_record(
            source.read_text(encoding="utf-8"), destination, project_root, manifest
        )]

    def _question_tool_use_cases(self, command_name: str) -> list[str]:
        use_cases = {
            "specify": [
                "planning-critical clarification",
                "capability split confirmation",
                "user-owned semantic delta before planning readiness",
            ],
            "discussion": [
                "one high-impact product or technical clarification",
                "resume selection when multiple incomplete discussions exist",
                "explicit handoff request and boundary confirmation before drafting agent-only `handoff-to-specify.json`",
                "user confirmation before marking the handoff ready for `sp-specify`",
            ],
            "deep-research": [
                "whether the feasibility question is actually a requirement gap",
                "minimum research tracks needed before planning",
                "manual confirmation before force-proceeding with unresolved feasibility risk",
            ],
            "test-design": [
                "project versus feature scope and mode confirmation when active state is ambiguous",
                "included paths, exclusions, or risk dimensions that materially change the frozen Test Universe",
                "human-owned or sensitive test-material input needed to resolve a blocking data requirement",
            ],
            "checklist": [
                "initial contextual clarifying questions (`Q1`-`Q3`)",
                "optional targeted follow-ups (`Q4`-`Q5`) when high-value gaps remain",
            ],
            "quick": [
                "lightweight clarification when `--discuss` is active",
                "resume selection when multiple unfinished quick tasks exist",
            ],
            "debug": [
                "missing-information questions during map-backed intake",
                "deep Stage 1A/1B fallback when project cognition is insufficient",
            ],
        }
        return use_cases.get(command_name, [])

    def _question_tool_fallback_hint(self, command_name: str) -> str:
        fallback_hints = {
            "specify": "If the native tool is unavailable in the current runtime or the tool call fails, fall back to the shared open question block structure already defined in this template.",
            "discussion": "If the native tool is unavailable in the current runtime or the tool call fails, ask one concise plain-text product or technical question and continue with the discussion state update.",
            "deep-research": "If the native tool is unavailable in the current runtime or the tool call fails, ask one concise plain-text question about the missing feasibility or research-track decision, then continue with the existing research workflow.",
            "test-design": "If the native tool is unavailable in the current runtime or the tool call fails, ask one concise plain-text question about the unresolved scope, risk, or test-material decision, then continue with the existing test-design workflow.",
            "checklist": "If the native tool is unavailable in the current runtime or the tool call fails, keep the template's existing `Q1`/`Q2`/`Q3` (and optional `Q4`/`Q5`) textual question format.",
            "quick": "If the native tool is unavailable in the current runtime or the tool call fails, use the template's existing concise plain-text clarification or quick-task selection wording.",
            "debug": "If the native tool is unavailable in the current runtime or the tool call fails, ask one concise missing-information question in plain text during observer framing before entering reproduction work.",
        }
        return fallback_hints.get(
            command_name,
            "If the native tool is unavailable in the current runtime or the tool call fails, fall back to the template's existing textual question format.",
        )

    def _append_question_tool_preference(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
    ) -> str:
        question_driven_commands = {
            "specify",
            "discussion",
            "deep-research",
            "test-design",
            "checklist",
            "quick",
            "debug",
        }
        if command_name not in question_driven_commands:
            return content

        marker = f"## {agent_name} Structured Question Preference"
        if marker in content:
            return content

        config = self.question_tool_config or {}
        tool_name = config.get("tool_name")
        availability_note = config.get("availability_note")
        question_limit = config.get("question_limit")
        option_limit = config.get("option_limit")
        question_fields = config.get("question_fields") or []
        option_fields = config.get("option_fields") or []
        extra_notes = config.get("extra_notes") or []

        lines = [
            "",
            f"## {agent_name} Structured Question Preference",
            "",
            "- If this command was routed by `sp-auto` with `auto_default_recommendation: true`, evaluate the automatic recommended/default continuation gate before any question path.",
            "- When that gate has one safe recommended/default answer, you must auto-resolve the question or confirmation, record the accepted recommendation in the workflow state or summary, continue the workflow, and do not invoke the native structured question tool only to ask for that approval.",
            "- If the automatic gate is not safe, write the blocker and self-unblock recommendation before using the normal question path.",
            "- If the runtime's native structured question tool is available for the current turn and the `sp-auto` automatic gate did not resolve the question, you must use it.",
            "- Do not render the textual fallback block when the native tool is available.",
            "- Do not self-authorize textual fallback because the question seems simple, short, or easy to phrase manually.",
            "- Treat the template's textual question format as fallback-only guidance; use it to shape the question content, but do not render the textual block unless the native tool is unavailable in the current runtime or the tool call fails.",
            "- Keep native-tool availability, runtime mode, and fallback mechanics backstage. Do not tell the user that a structured question tool is unavailable, that the current runtime/mode lacks a tool, or that a fallback is being used; ask the user-facing question directly when a question is genuinely required.",
            "- Ask only the minimum number of questions required by this workflow's existing contract.",
            "- Keep the user-visible question text in the user's current language and keep option labels short.",
            "- Do not emit both a native tool question and the textual fallback block in the same turn. The user should see the active question exactly once.",
            f"- {self._question_tool_fallback_hint(command_name)}",
        ]

        use_cases = self._question_tool_use_cases(command_name)
        if use_cases:
            lines.append(f"- In `{command_name}`, use this preference for:")
            for use_case in use_cases:
                lines.append(f"  - {use_case}")

        if tool_name:
            tool_intro = f"- Native tool target: `{tool_name}`"
            if availability_note:
                tool_intro += f" {availability_note}"
            lines.append(tool_intro)
            if not availability_note:
                lines.append(
                    "- When this native tool target is listed for the integration and the runtime does not signal otherwise, assume it is available by default in normal interactive sessions."
                )
        if question_limit:
            lines.append(f"- Question count: {question_limit}")
        if option_limit:
            lines.append(f"- Option count: {option_limit}")
        if question_fields:
            lines.append(
                "- Required question fields: "
                + ", ".join(f"`{field}`" for field in question_fields)
            )
        if option_fields:
            lines.append(
                "- Option fields: " + ", ".join(f"`{field}`" for field in option_fields)
            )
        for note in extra_notes:
            lines.append(f"- {note}")

        return content + "\n".join(lines) + "\n"

    def _append_specify_semantic_traceability_guidance(
        self,
        *,
        content: str,
    ) -> str:
        """Append simplified `sp-specify` semantic-traceability guidance when absent."""

        marker = "## Semantic Traceability Guidance"
        if marker in content:
            return content

        addendum = (
            "\n"
            "## Semantic Traceability Guidance\n\n"
            "- Preserve the concise `sp-specify` flow: explore project context, ask one high-impact question at a time, compare two or three approaches, write artifacts, self-review, and ask for user review.\n"
            "- When `sp-specify` comes from `sp-discussion`, initialize canonical `spec-contract.json` with `specify-runtime artifact scaffold --kind spec-contract` and fill it only through leased `artifact patch` calls using the confirmed requirement contract; preserve its decision digest by reference.\n"
            "- Read supporting discussion files only when a named evidence reference is stale, missing, or contradictory; record only the refs actually needed in the compact context capsule.\n"
            "- Compute `semantic_delta`; when it is empty and deterministic review passes, do not repeat upstream questions or user confirmation.\n"
            "- Decompose semantic terms before narrowing scope and keep unconfirmed narrowing out of planning-ready state.\n"
            "- Downstream stages must reopen upstream intent explicitly instead of silently reinterpreting it.\n"
        )
        return content + addendum

    def _append_specify_pre_analysis_protocol(
        self,
        *,
        content: str,
    ) -> str:
        """Keep skills-based specify prompts explicit when includes are trimmed."""

        marker = "## Pre-Analysis Protocol"
        if marker in content:
            return content

        addendum = (
            "\n"
            f"{marker}\n\n"
            f"- {COGNITION_CAPSULE_REUSE_GUIDANCE}\n"
            "- Before drafting or asking clarification questions, identify the target need, scope boundary, key constraints, acceptance proof, known unknowns, and safest next step.\n"
            "- Keep guided requirement discovery concise and avoid reviving the deprecated fixed heavy discovery lifecycle.\n"
            "- Treat `final-handoff-decision` as a compatibility readiness check name only; do not restore the legacy staged handoff flow.\n"
            '- In compile mode, retain the confirmed discussion decision digest and reuse its context only after the valid-capsule checks. Run one bounded `{{specify-subcmd:specify-runtime cognition compass --intent plan --query="$ARGUMENTS" --format json}}` intake only when a planning facet is absent or outdated; preserve `{{specify-subcmd:specify-runtime cognition query --intent plan --query-plan "<query_plan_json>" --format json}}` as a precision escalation for an explicit unresolved concept.\n'
            "- Read top-level `minimal_live_reads` first and open live files only for the named gap. Do not build a second broad repository summary or infer final scope from first-pass paths.\n"
            "- After `FEATURE_DIR` is known, use the idempotent `{{specify-subcmd:specify-runtime workflow ensure --command specify --feature-dir <feature-dir> --format json}}`; older runtimes fall back to `{{specify-subcmd:specify-runtime workflow show --feature-dir <feature-dir> --format json}}` and, only when missing, `{{specify-subcmd:specify-runtime workflow enter --command specify --feature-dir <feature-dir> --format json}}`. The deterministic workflow runtime owns `workflow.json` as required-stage state; do not author or advance it manually. Rich `workflow-state.md` remains specification evidence and resume state inside the fixed workflow artifact boundary: initialize it with `{{specify-subcmd:specify-runtime artifact scaffold --kind workflow-state --path <project-relative-workflow-state-path> --format json}}`, query it through targeted `artifact show` or bounded `artifact show-many`, and mutate multiple same-checkpoint targets through one leased `artifact patch-batch` when available, falling back to leased `artifact patch` calls on older runtimes. Never create a temporary authoring file or use rich state to skip runtime stages. Do not implement code, edit source files, edit tests, or run implementation-oriented fix loops from `sp-specify`.\n"
            "- Initialize canonical `spec-contract.json` first through `specify-runtime artifact scaffold --kind spec-contract` and fill it through leased `artifact patch` calls. Fill the prerequisite-created `spec.md` skeleton only through leased `specify-runtime artifact patch --section` calls; submit `alignment.md`, `context.md`, `references.md`, or diagnostics through `artifact prepare` plus `artifact submit` only when the triggered content has independent project-review value and cannot be represented by a stable ref. Keep small payloads inline, send large model-authored content through stdin, and use `@path` only for an existing runtime-owned or registered project artifact; never create a temporary authoring file solely to transport bytes.\n"
            "- Clarify only planning-critical ambiguity. Recommend returning to `/sp.specify` or routing to `/sp.deep-research` only when the unresolved item belongs there.\n"
            "- Preserve this as an internal understand-before-acting pass; do not replace the one-question-at-a-time requirement discovery flow with a broad analysis report.\n"
        )
        return content + addendum

    def _append_planning_skill_cognition_refresh_guidance(
        self,
        *,
        content: str,
        command_name: str,
    ) -> str:
        """Keep planning navigation visible without granting mutation closeout."""

        if command_name not in {"specify", "plan", "tasks"}:
            return content

        marker = "## Project Cognition Navigation (Planning Only)"
        if marker in content:
            return content

        addendum = (
            "\n"
            f"{marker}\n\n"
            "- Query `specify-runtime cognition status --format json` for "
            "Git-baseline freshness and use `specify-runtime cognition compass` "
            "only as advisory navigation; never inspect cognition storage, and "
            "prove planning facts from bounded live repository evidence.\n"
            "- This planning-only section does not grant source-mutation authority "
            "or mutation-closeout execution. The current workflow remains "
            "artifact-only.\n"
            "- Planning artifact writes do not run `specify-runtime cognition "
            "complete-refresh`. Any manual override/fallback belongs to an explicit "
            "map-maintenance recovery path, not specification closeout.\n"
            "- Recommend `/sp-map-update` for ordinary existing-baseline gaps; run "
            "`/sp-map-scan` followed by `/sp-map-build` only for a missing or "
            "unusable baseline or an explicit rebuild condition.\n"
        )
        return content + addendum

    def _append_checklist_project_cognition_guidance(
        self,
        *,
        content: str,
    ) -> str:
        """Keep checklist skills explicit about brownfield navigation inputs."""

        marker = "## Checklist Project Cognition Intake"
        if marker in content:
            return content

        addendum = (
            "\n"
            f"{marker}\n\n"
            f"- {COGNITION_CAPSULE_REUSE_GUIDANCE}\n"
            '- When no valid unchanged capsule is available, run `{{specify-subcmd:specify-runtime cognition compass --intent plan --query="$ARGUMENTS" --format json}}` before shaping the checklist. Read top-level `minimal_live_reads` first, then use lane-level `first_pass_paths` reasons, `verification_hints`, `followup_surfaces`, and `before_fix_claim`; treat `coverage_diagnostics` as confidence and closeout signals and `expansion_ref` as a continuation path only when coverage state or live evidence requires it.\n'
            '- Preserve the advanced `lexicon -> semantic_intake -> query` path with `{{specify-subcmd:specify-runtime cognition query --intent plan --query-plan "<query_plan_json>" --format json}}` when explicit concept decisions are needed; include `query_plan`, `semantic_intake`, `concept_decisions`, `covered_facets`, `missing_facets`, `match_sources`, `lexicon_generation_id`, and `repository_search_terms` there.\n'
        )
        return content + addendum

    def _append_delegation_surface_contract(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
        snapshot: CapabilitySnapshot,
        heading: str,
    ) -> str:
        """Append a normalized subagent dispatch contract section when absent."""

        marker = f"## {agent_name} {heading}"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name=command_name,
            snapshot=snapshot,
        )
        managed_team_hint = descriptor.managed_team_hint
        execution_model = (
            "adaptive" if command_name == "implement" else "subagents-first"
        )
        if command_name == "implement":
            local_route = (
                "- Leader-direct route: valid for a small or tightly coupled task when it independently passes the workflow safety gate; record the selected route in the current lifecycle record.\n"
            )
        elif command_name == "quick":
            local_route = (
                "- Leader-inline is **not** docs-only / few-files / serial / time-saving. "
                "After `item-start` (`requires_worker: true`), spawn a subagent before any `write_scope` Edit/Write. "
                "`item-accept` requires matching `result submit`. "
                "Audited fallback only: `quick allow-inline --item Qn --reason \"spawn_failed: ...\"` "
                "(runtime rejects soft reasons).\n"
            )
        else:
            local_route = (
                "- Leader-inline fallback: record the reason before local execution.\n"
            )
        addendum = (
            "\n"
            f"## {agent_name} {heading}\n\n"
            f"- Execution model: `{execution_model}`\n"
            "- Dispatch shape: `one-subagent`, `parallel-subagents`, or `subagent-blocked`\n"
            "- Execution surface: `native-subagents`, `managed-team`, or `leader-inline`\n"
            "- Delegation surface contract: preserve the native dispatch, fallback, worker result contract, and CLI-owned result channel below.\n"
            f"- Native subagent capability discovery: {descriptor.native_discovery_hint}\n"
            "- Do not record `subagent-blocked` until this capability discovery step is complete and the exact unavailable or unsafe surface is recorded.\n"
            f"- Native subagent dispatch: {descriptor.native_dispatch_hint}\n"
            f"- Join behavior: {descriptor.native_join_hint}\n"
            f"- Managed-team fallback: {managed_team_hint}\n"
            f"{local_route}"
            f"- Worker result contract: {descriptor.result_contract_hint}\n"
            f"- Result contract: {descriptor.result_contract_hint}\n"
            f"- Inline result submission: {descriptor.result_submit_hint}\n"
            f"- Runtime-owned compatibility path: `{descriptor.result_handoff_hint}`; never compute, create, or write it directly.\n"
        )
        return content + addendum

    def _append_runtime_project_cognition_gate(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
    ) -> str:
        """Append a hard project cognition read gate for runtime-facing commands when absent."""

        policy = self.project_cognition_workflow_policy(command_name)
        if policy["mode"] != "mutation_closeout":
            return content

        if command_name not in self.RUNTIME_SUBAGENT_CONTRACT_COMMANDS:
            return content

        marker = f"## {agent_name} Project Cognition Advisory Gate"
        if marker in content:
            return content

        command_step = {
            "implement": "before any implementation actions",
            "review": "before any system review, repair, or revalidation actions",
            "debug": "before any investigation or fixes",
            "quick": "before repository analysis or implementation",
        }[command_name]
        query_gate = self._project_cognition_query_gate_line(
            command_name=command_name, command_step=command_step
        )
        carry_forward = {
            "implement": "- Carry forward only the current task's selected capability, minimal live reads, boundary constraints, required references, validation route, and evidence gaps into its lifecycle record or just-in-time `WorkerTaskPacket`.\n",
            "review": "- Carry forward the selected user journeys, official entrypoints, affected runtime surfaces, minimal live reads, validation routes, and evidence gaps into `review-state.json` or the just-in-time review packet.\n",
            "debug": "- Carry forward the selected capability or symptom, evidence routes, minimal reads, competing truths, and unresolved coverage gaps through a fresh `specify-runtime artifact patch` lease before root-cause claims.\n",
            "quick": "- Patch the selected capability, minimal reads, validation route, and known risk into quick-task `STATUS.md` through a fresh `specify-runtime artifact patch` lease before implementation proceeds.\n",
        }[command_name]

        addendum = (
            "\n"
            f"## {agent_name} Project Cognition Advisory Gate\n\n"
            f"{query_gate}\n"
            f"- {EPISTEMIC_CONTRACT_GUIDANCE}\n"
            "- Route every Compass packet by `recommended_next_action.action_id`, never by readiness alone. `query_ready` reads top-level `minimal_live_reads` first and then lane-level `first_pass_paths`; `review` permits only returned `minimal_live_reads` plus `coverage_diagnostics`; `needs_rebuild` may carry a resumable non-rebuild action such as `complete_scan_packets`, which must be preserved. Only `action_id=project_cognition.rebuild` may consume `rebuild_reasons[]` and the canonical Classic steps in `recommended_next_action.workflow_routes.classic.steps`; `action_id=project_cognition.repair_status` must run its returned `argv`. `blocked` reports the runtime issue as advisory map state and continues with live repository evidence unless the user's request is to repair cognition; `unsupported_runtime` continues with live evidence and records that compass intake was unavailable. If `baseline_kind=greenfield_empty`, continue with workflow artifacts and live requirements instead of inferring rebuild from absent graph paths.\n"
            "- Use `map-update` for ordinary existing-baseline gaps. If `baseline_kind=greenfield_empty`, do not recommend map-scan -> map-build solely because the graph has no paths; continue with workflow artifacts and live requirements. Use `map-scan -> map-build` only for brownfield first/missing/unusable baseline, schema failure, schema v1 or old broad-schema rebuild-required readiness, zero active-generation `path_index` rows outside `greenfield_empty`, missing or invalid `alias_index`, `explicit_rebuild_requested`, or `baseline_identity_invalid`.\n"
            "- Treat the project cognition compass packet as advisory navigation for brownfield context; do not fall back to chat memory or ad hoc repository instincts when compass-backed runtime coverage should guide the route.\n"
            "- Treat this as advisory navigation, not a hard gate; continue with live repository evidence when the bundle is weak, stale, or missing, and use map maintenance only when it is actually useful.\n"
            "- Mutation closeout is separate from entry routing. Its single semantic owner is the shared inline closeout contract rendered in the owning command or triggered closeout reference; this advisory gate does not restate or execute closeout.\n"
            "- `sp-map-update` is for manual/external maintenance and follow-up repair after user edits, interrupted workflows, or explicit operator map-maintenance requests. It is not routine cleanup for changes this workflow just made.\n"
            "- A specify-runtime cognition compass intake is not complete when it returns JSON. It is complete only when readiness drives routing, `minimal_live_reads` constrains inspection, lane-level `first_pass_paths` reasons are considered, and relevant facts are carried into the next workflow artifact or execution state.\n"
            f"{carry_forward}"
        )

        insert_before = None
        if "## Orchestration Model" in content:
            insert_before = "## Orchestration Model"
        elif "## Outline" in content:
            insert_before = "## Outline"
        elif "## Process" in content:
            insert_before = "## Process"
        elif "## Session Lifecycle" in content:
            insert_before = "## Session Lifecycle"

        if insert_before:
            return content.replace(insert_before, addendum + f"\n{insert_before}", 1)
        return content + addendum

    def _project_cognition_query_gate_line(
        self, *, command_name: str, command_step: str
    ) -> str:
        intent = {
            "debug": "debug",
            "implement": "implement",
            "review": "implement",
            "quick": "implement",
        }.get(command_name, "implement")
        if command_name == "implement":
            return (
                "**Current-Task Navigation Repair**: Reuse the current task's required refs and live touched-area evidence. "
                f"{COGNITION_CAPSULE_REUSE_GUIDANCE} "
                "Only when a required ref is stale, missing, or contradicted by live code, or the valid-capsule checks fail, "
                "run at most one intake for each unchanged phase pass: "
                '`{{specify-subcmd:specify-runtime cognition compass --intent implement --query="$ARGUMENTS" --format json}}` '
                f"{command_step}. {EPISTEMIC_CONTRACT_GUIDANCE} Use `compass_state`, `minimal_live_reads`, `first_pass_paths`, `coverage_diagnostics`, "
                "and `expansion_ref` only to repair current-task context; they do not replace live proof or authorize "
                "broader implementation scope."
            )
        return (
            "**Crucial First Step**: Use the valid unchanged cognition capsule when available. "
            f"{COGNITION_CAPSULE_REUSE_GUIDANCE} Otherwise use project cognition compass first: "
            f'run `{{{{specify-subcmd:specify-runtime cognition compass --intent {intent} --query="$ARGUMENTS" --format json}}}}` '
            f"{command_step}. {EPISTEMIC_CONTRACT_GUIDANCE} Read top-level `minimal_live_reads` first, then use lane-level `first_pass_paths` reasons, "
            "`verification_hints`, `followup_surfaces`, and `before_fix_claim`; treat `coverage_diagnostics` as confidence "
            "and closeout signals, never as route candidates. Treat `expansion_ref` as a normal continuation path and run "
            "`{{specify-subcmd:specify-runtime cognition expand --id <id> --section <section> --format json}}` only when coverage state or live evidence "
            "requires more map detail. Do not infer final edit scope from `minimal_live_reads` or `first_pass_paths`. "
            "Readiness values are `query_ready`, `review`, `needs_rebuild`, `blocked`, and `unsupported_runtime`. "
            "When `compass_state=needs_semantic_intake`, build `semantic_intake` in memory from project vocabulary and rerun compass "
            "with `--semantic-intake-json '<semantic-intake-json>'`; never create an intake file. Alternatively use the advanced `lexicon -> semantic_intake -> query` path when explicit "
            "concept decisions are needed. Preserve advanced routing through "
            f'`{{{{specify-subcmd:specify-runtime cognition query --intent {intent} --query-plan "<query_plan_json>" --format json}}}}` '
            "for precision cases. Treat `query` as an exact-binding consumer, never a natural-language search endpoint. "
            f"{COGNITION_CATALOG_PAGING_GUIDANCE}"
        )

    def _append_toml_debug_runtime_bridge(
        self,
        *,
        content: str,
        agent_name: str,
    ) -> str:
        """Append TOML-only debug compatibility wording without polluting markdown bases."""

        marker = f"## {agent_name} Debug Compatibility Bridge"
        if marker in content:
            return content

        handbook = "DEBUG" + "-HANDBOOK.md"
        contract = "debug" + "-workflow-contract"
        bridge_label = "Runtime " + "handbook contract"
        addendum = (
            "\n"
            f"## {agent_name} Debug Compatibility Bridge\n\n"
            f"- {bridge_label}: read `{handbook}` only when a compatibility/export debug view is needed alongside the query-backed runtime.\n"
            "- Fixed chapter IDs required for debug remain compatibility identifiers layered on top of the query-backed runtime, not a replacement brownfield truth source.\n"
            f"- Compatibility tag: `{contract}`.\n"
        )

        if "## Investigation Protocol" in content:
            return content.replace(
                "## Investigation Protocol", addendum + "\n## Investigation Protocol", 1
            )
        if "## Session Lifecycle" in content:
            return content.replace(
                "## Session Lifecycle", addendum + "\n## Session Lifecycle", 1
            )
        return content + addendum

    @staticmethod
    def native_dispatch_join_tools(
        snapshot: CapabilitySnapshot | None,
    ) -> tuple[str, str]:
        """Return (dispatch_tool, join_tool) names for the active surface.

        Policy text follows the Codex-standard subagent lifecycle. Tool names
        come from the integration snapshot so Grok/Cursor/etc. keep their real
        APIs while sharing the same dispatch rules.
        """

        if snapshot is None:
            return "spawn_agent", "wait_agent"
        surface = str(snapshot.native_worker_surface or "").strip().lower()
        if surface == "spawn_subagent":
            return "spawn_subagent", "get_command_or_subagent_output"
        if surface == "spawn_agent":
            return "spawn_agent", "wait_agent"
        if surface == "cursor-task":
            return "Task", "Task await/resume"
        if surface == "native-cli":
            return "native subagent dispatch", "native join"
        return "native subagent dispatch", "native join"

    def runtime_capability_snapshot(self) -> CapabilitySnapshot:
        """Return the best available capability snapshot for this integration."""

        local_snapshot = getattr(self, "_runtime_capability_snapshot", None)
        if callable(local_snapshot):
            return local_snapshot()

        class_module = type(self).__module__
        package_name = class_module.rsplit(".", 1)[0]
        module_names = []
        for module_name in (
            f"{class_module}.multi_agent",
            f"{package_name}.multi_agent",
        ):
            if module_name not in module_names:
                module_names.append(module_name)

        for module_name in module_names:
            try:
                module = importlib.import_module(module_name)
            except ImportError:
                continue
            for _, value in inspect.getmembers(module, inspect.isclass):
                if getattr(value, "integration_key", None) != self.key:
                    continue
                detect_capabilities = getattr(value(), "detect_capabilities", None)
                if callable(detect_capabilities):
                    return detect_capabilities()

        from specify_cli.orchestration.adapters import build_capability_snapshot

        return build_capability_snapshot(
            integration_key=self.key,
            native_subagents=False,
            managed_team_supported=False,
            structured_results=False,
            durable_coordination=False,
            native_worker_surface="unknown",
            delegation_confidence="low",
            model_family=self.key,
            notes=[
                "No integration-specific capability adapter was registered; using the conservative shared subagent dispatch contract.",
            ],
        )

    def _append_subagent_capability_discovery(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Append subagent discovery guidance to generated workflows that dispatch lanes."""

        if command_name in self.SUBAGENT_DISCOVERY_EXCLUDED_COMMANDS:
            return content

        if "Native subagent capability discovery" in content:
            return content

        lowered = content.lower()
        if not any(trigger in lowered for trigger in self.SUBAGENT_DISCOVERY_TRIGGERS):
            return content

        section_name = (
            "Map Subagent Capability Discovery"
            if command_name in self.MAP_SUBAGENT_DISCOVERY_COMMANDS
            else "Subagent Capability Discovery"
        )
        marker = f"## {agent_name} {section_name}"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name=command_name,
            snapshot=snapshot,
        )
        schema_note = (
            "- Keep map packet/result schemas from this workflow authoritative; do not substitute implementation `WorkerTaskResult` fields for map scan/build/update packet contracts.\n"
            if command_name in self.MAP_SUBAGENT_DISCOVERY_COMMANDS
            else "- Preserve this workflow's existing packet, handoff, artifact, and result schema; this section only governs capability discovery before dispatch or blocked-state recording.\n"
        )
        addendum = (
            "\n"
            f"## {agent_name} {section_name}\n\n"
            "- Execution model: preserve the workflow's existing `subagent-mandatory`, `subagents-first`, `adaptive`, or `subagent-assisted` policy.\n"
            "- Dispatch shape: preserve the workflow's existing dispatch shape; use `subagent-blocked` only after the discovery step below fails or is unsafe.\n"
            "- Execution surface: prefer `native-subagents` when the current runtime supports it; use `none` only after recording the unavailable or unsafe surface.\n"
            f"- Native subagent capability discovery: {descriptor.native_discovery_hint}\n"
            "- Do not record `subagent-blocked` until this capability discovery step is complete and the exact unavailable or unsafe surface is recorded.\n"
            f"- Native subagent dispatch: {descriptor.native_dispatch_hint}\n"
            f"- Join behavior: {descriptor.native_join_hint}\n"
            f"{schema_note}"
        )
        return content + addendum

    def _append_map_subagent_capability_discovery(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Compatibility wrapper for older integration-specific setup loops."""

        return self._append_subagent_capability_discovery(
            content=content,
            agent_name=agent_name,
            command_name=command_name,
            snapshot=snapshot,
        )

    def _append_implement_leader_gate(
        self,
        *,
        content: str,
        agent_name: str,
    ) -> str:
        """Append the shared implement leader-gate contract when absent."""

        if "## Orchestration Model" in content:
            return content

        gate_marker = f"## {agent_name} Leader Gate"
        if gate_marker in content:
            return content

        gate_addendum = (
            "\n"
            f"## {agent_name} Leader Gate\n\n"
            f"When running `sp-implement` in {agent_name}, you are the leader and own route selection, execution-state truth, acceptance, and recovery.\n"
            "\n"
            f"{self._project_cognition_query_gate_line(command_name='implement', command_step='before any implementation actions')}\n"
            "\n"
            "Before implementation actions:\n"
            '- Call `{{specify-subcmd:specify-runtime implement task-next --feature-dir "$FEATURE_DIR" --format json}}` for compact execution state and the next ready task; query only named additional fields through targeted `specify-runtime artifact show` calls. Light mode uses the same canonical task control plane.\n'
            '- **Resume Audit**: If the tracker is `resolved`, all tasks appear checked, or the previous session exit is unknown, run `{{specify-subcmd:specify-runtime implement resume-audit --feature-dir "$FEATURE_DIR" --format json}}` before trusting completion.\n'
            "- Treat completed task markers as claims until changed paths, validation, required consumer evidence, review status, and mutation closeout prove them.\n"
            "- Choose `leader-direct` for a small or tightly coupled ready task when delegation adds no quality or critical-path benefit and no high-risk trigger calls for an independent lane.\n"
            "- Choose `one-subagent` for one independent bounded task and `parallel-subagents` only for validated lanes with isolated write sets and an explicit join point.\n"
            "- Compile and validate a `WorkerTaskPacket` just in time only for delegated work; leader-direct work does not require one.\n"
            "- If dispatch fails, record the event and re-evaluate route safety. Use leader-direct only if the task independently qualifies; otherwise repair the packet/surface or block truthfully.\n"
            "- Wait for every subagent's structured handoff before accepting the join point, closing the batch, or declaring completion.\n"
            "- Do not treat an idle subagent as done work; idle without a consumed handoff means the result channel is still unresolved.\n"
            "- Require consumer evidence when a worker creates a reusable UI, route, provider, registry, factory, config, API, or test surface; a created but not wired file is not complete.\n"
            "- When a packet requires `real_entrypoint_evidence`, require `consumer_evidence` with `kind: real_entrypoint`, `entrypoint`, `producer`, `transformer`, `consumer`, `boundary_or_executor`, and `validation`; synthetic-only component, reducer, helper, or hand-built state evidence is not enough.\n"
            "- The leader must not edit a delegated lane's write scope while that subagent is active.\n"
            "- On technical blockers, attempt the smallest safe autonomous recovery or specialist lane before asking for manual intervention.\n"
        )

        if "## Outline" in content:
            return content.replace("## Outline", gate_addendum + "\n## Outline", 1)
        return content + gate_addendum

    def _append_runtime_worker_result_contract(
        self,
        *,
        content: str,
        agent_name: str,
        command_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Append the runtime worker-result contract when absent."""

        marker = f"## {agent_name} Subagent Result Contract"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name=command_name,
            snapshot=snapshot,
        )
        addendum = (
            "\n"
            f"## {agent_name} Subagent Result Contract\n\n"
            "- Worker result contract: preserve the shared `WorkerTaskResult` semantics even when the runtime calls lanes subagents.\n"
            f"- Preferred result contract: {descriptor.result_contract_hint}\n"
            f"- Inline result submission: {descriptor.result_submit_hint}\n"
            f"- Runtime-owned compatibility path: `{descriptor.result_handoff_hint}`. The runtime derives and writes it; never create a result file or use `--result-file`.\n"
            "- Normalize subagent-reported statuses like `DONE`, `DONE_WITH_CONCERNS`, `BLOCKED`, and `NEEDS_CONTEXT` into the shared `WorkerTaskResult` contract before the leader accepts the handoff.\n"
            "- Keep `reported_status` when normalization occurs so runtime-specific subagent language can be reconciled with canonical orchestration state.\n"
            "- Wait for every subagent's structured handoff before accepting the join point, closing the batch, or declaring completion.\n"
            "- Do not treat an idle subagent as done work; idle without a consumed handoff means the result channel is still unresolved.\n"
            "- Do not interrupt or shut down subagent work before the handoff has been returned inline, submitted through its runtime result owner, or explicitly reported as `BLOCKED` or `NEEDS_CONTEXT`.\n"
            "- Treat `DONE_WITH_CONCERNS` as completed work plus follow-up concerns, not as silent success.\n"
            "- Treat `NEEDS_CONTEXT` as a blocked handoff that must carry the missing context or failed assumption explicitly.\n"
        )
        return content + addendum

    def _append_debug_leader_gate(
        self,
        *,
        content: str,
        agent_name: str,
    ) -> str:
        """Append the shared debug leader-gate contract when absent."""

        gate_marker = f"## {agent_name} Leader Gate"
        if gate_marker in content:
            return content

        gate_addendum = (
            "\n"
            f"## {agent_name} Leader Gate\n\n"
            f"When running `sp-debug` in {agent_name}, you are the **leader**, not a freeform debugger.\n"
            "\n"
            f"{self._project_cognition_query_gate_line(command_name='debug', command_step='before any investigation or fixes')}\n"
            "\n"
            "Before applying fixes or running investigation actions:\n"
            "- Query the current debug session through `specify-runtime artifact show`, then choose `execution_model: leader-inline | subagent-assisted | blocked` from the investigation shape.\n"
            "- Use `leader-inline` for a small focused investigation with one short evidence chain.\n"
            "- Use `subagent-assisted` when there are two or more independent evidence-gathering lanes, broad surface area, or meaningful parallelism.\n"
            "- If the next step is unsafe, unavailable, or unpacketizable, persist `subagent-blocked`, `execution_surface: none`, and a concrete `blocked_reason` through a fresh `specify-runtime artifact patch` lease before stopping.\n"
            "- Rejoin only at the current investigation join point, then integrate returned results on the leader path.\n"
            "\n"
            "**Hard rule:** During `investigating`, the leader must not let subagents mutate the debug file, declare the root cause final, or advance the session state.\n"
        )

        if "## Session Lifecycle" in content:
            return content.replace(
                "## Session Lifecycle", gate_addendum + "\n## Session Lifecycle", 1
            )
        return content + gate_addendum

    def _append_debug_routing_contract(
        self,
        *,
        content: str,
        agent_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Append the shared debug routing contract when absent."""

        marker = f"## {agent_name} Investigation Routing Contract"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name="debug",
            snapshot=snapshot,
        )
        managed_team_hint = descriptor.managed_team_hint
        addendum = (
            "\n"
            f"## {agent_name} Investigation Routing Contract\n\n"
            f"When running `sp-debug` in {agent_name}, treat `investigating` as a complexity-based leader decision.\n"
            "- Execution model: `leader-inline | subagent-assisted | blocked`.\n"
            "- Dispatch shape: `leader-inline`, `one-subagent`, `parallel-subagents`, or `subagent-blocked`.\n"
            "- Execution surface: `leader-inline`, `native-subagents`, or `none`.\n"
            f"- Subagent dispatch: {descriptor.native_dispatch_hint}\n"
            f"- Integration-native join point: {descriptor.native_join_hint}\n"
            f"- Fallback path: {managed_team_hint}\n"
            "- Small focused investigation -> `leader-inline`.\n"
            "- One safe isolated evidence lane -> `one-subagent` when the current runtime supports it safely.\n"
            "- Two or more independent evidence lanes -> `parallel-subagents` when the current runtime supports it safely.\n"
            "- Unsafe, unavailable, or unpacketizable next step -> persist `subagent-blocked`, `execution_surface: none`, and `blocked_reason` through a fresh `specify-runtime artifact patch` lease.\n"
            "- Suitable subagent tasks include running targeted tests or repro commands, collecting logs and exit codes, searching for error text, tracing isolated code paths, and gathering evidence after diagnostic logging has been added.\n"
            "- Query `diagnostic_profile` through `specify-runtime artifact show` before choosing subagent lanes.\n"
            "- Subagents must return facts, command results, and observations; they must not update the debug file, declare the root cause final, or transition the session state.\n"
            "- Keep fixing, verification, `awaiting_human_verify`, and final session resolution on the leader path.\n"
        )
        return content + addendum

    def _append_quick_leader_gate(
        self,
        *,
        content: str,
        agent_name: str,
    ) -> str:
        """Append the shared quick leader-gate contract when absent."""

        gate_marker = f"## {agent_name} Leader Gate"
        if gate_marker in content:
            return content

        gate_addendum = (
            "\n"
            f"## {agent_name} Leader Gate\n\n"
            f"When running `sp-quick` in {agent_name}, you are the **leader**, not the concrete implementer.\n"
            "\n"
            f"{self._project_cognition_query_gate_line(command_name='quick', command_step='before repository analysis or implementation')}\n"
            "\n"
            "### Hard Q Loop (mandatory; do not skip)\n"
            "1. `quick packet-compile --item Qn`\n"
            "2. `quick item-start --item Qn` (`requires_worker: true`)\n"
            "3. Spawn native subagent for write scope (**required**; no Edit/Write first)\n"
            "4. Join / wait\n"
            "5. `result submit --command quick --lane-id Qn --result-json <inline-json|@path|->`\n"
            "6. `quick item-accept --item Qn --evidence '...'`\n"
            "7. Only then start the next Q\n"
            "\n"
            "Keep small result payloads inline, send large model-authored JSON through stdin, "
            "and reserve `@path` for an existing runtime-owned or registered project artifact. "
            "Never create a temporary result file merely for transport.\n"
            "\n"
            "**Illegal leader-inline excuses:** docs-only, few files, serial order, save time.\n"
            "**Legal leader-inline only via:** `quick allow-inline --item Qn --reason \"spawn_failed: ...\"`.\n"
            "\n"
            "Before code edits, test edits, or implementation commands:\n"
            "- Query `.specify/memory/constitution.md` first through `specify-runtime artifact show` if it exists.\n"
            "- Create a new quick-task `STATUS.md` only through `specify-runtime artifact scaffold --kind quick-status`, or resume it through targeted `artifact show` calls.\n"
            "- If `understanding_confirmed` is not `true`, stage the runtime Decision Checkpoint with `specify-runtime quick checkpoint-stage`, show `--view decision` and `--view delivery`, and wait for user confirmation (or inherit a discussion digest with no semantic delta) before implementation work.\n"
            "- Do not proceed to code edits, broad repository analysis, delegation, or validation commands until `understanding_confirmed: true` has been set by `quick checkpoint-confirm` / inherited stage (or an equivalent leased frontmatter patch).\n"
            "- After confirmation, run the Hard Q Loop for each Q item.\n"
            "- Dispatch `one-subagent` for serial/shared write scopes; `parallel-subagents` only for isolated write sets.\n"
            "- Wait for every subagent's structured handoff before accepting the join point.\n"
            "- When `subagent-blocked`, run `quick allow-inline` with a concrete spawn/tool reason before any leader write_scope edit.\n"
            "\n"
            "**Hard rule:** Leader owns scope, STATUS, join, accept—not write_scope implementation.\n"
        )

        if "## Process" in content:
            return content.replace("## Process", gate_addendum + "\n## Process", 1)
        return content + gate_addendum

    def _append_quick_routing_contract(
        self,
        *,
        content: str,
        agent_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Append the shared quick routing contract when absent."""

        marker = f"## {agent_name} Quick Execution Routing"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name="quick",
            snapshot=snapshot,
        )
        managed_team_hint = descriptor.managed_team_hint
        addendum = (
            "\n"
            f"## {agent_name} Quick Execution Routing\n\n"
            f"When running `sp-quick` in {agent_name}, do not start execution routing until targeted `specify-runtime artifact show` reports that CLI-owned `STATUS.md` has `understanding_confirmed: true`.\n"
            "- Dispatch shape: `one-subagent`, `parallel-subagents`, or `subagent-blocked`.\n"
            "- Execution surface: `native-subagents` by default; `leader-inline` only via `quick allow-inline` after spawn/tool failure.\n"
            "- Hard order per Q: `packet-compile` → `item-start` → spawn → join → `result submit --lane-id Qn` → `item-accept`.\n"
            "- Runtime refuses `item-accept` without a matching worker result (or prior allow-inline). Docs-only is invalid.\n"
            f"- Subagent dispatch: {descriptor.native_dispatch_hint}\n"
            f"- Integration-native join point: {descriptor.native_join_hint}\n"
            f"- Fallback path: {managed_team_hint}\n"
            "- Once the first lane is chosen, dispatch it before any leader write_scope Edit/Write.\n"
            "- If multiple safe subagent lanes exist and they materially improve throughput, dispatch them in parallel.\n"
            "- Keep `.planning/quick/<id>-<slug>/STATUS.md` as the leader-owned source of truth.\n"
            f"- Decision order for {agent_name} `sp-quick`: mandatory packetized subagents → audited allow-inline only on spawn/tool failure → never silent leader-inline.\n"
            "- Require a validated `WorkerTaskPacket` (via `packet-compile`) before every Q dispatch.\n"
            "- Re-check strategy after every join point and continue automatically until the quick task is complete or blocked.\n"
        )
        return content + addendum

    @staticmethod
    def resolve_template_includes(
        content: str,
        base_dir: Path | None,
        *,
        _stack: tuple[Path, ...] = (),
    ) -> str:
        """Resolve narrow include directives inside shared prompt templates."""

        if not isinstance(content, str) or not content or base_dir is None:
            return content

        include_pattern = re.compile(
            r"(?m)^[ \t]*\{\{spec-kit-include:\s*(?P<path>[^}]+?)\s*\}\}[ \t]*(?:\r?\n)?"
        )

        def _replace(match: re.Match[str]) -> str:
            rel_path = match.group("path").strip()
            include_path = (base_dir / rel_path).resolve()

            if include_path in _stack:
                chain = " -> ".join(str(path) for path in (*_stack, include_path))
                raise ValueError(f"Template include cycle detected: {chain}")
            if not include_path.is_file():
                raise FileNotFoundError(f"Template include not found: {include_path}")

            included = include_path.read_text(encoding="utf-8")
            return IntegrationBase.resolve_template_includes(
                included,
                include_path.parent,
                _stack=(*_stack, include_path),
            )

        return include_pattern.sub(_replace, content)

    @staticmethod
    def _split_frontmatter(content: str) -> tuple[str, str]:
        """Split YAML frontmatter from the remaining content.

        Returns ``("", content)`` when no complete frontmatter block is
        present. The body is preserved exactly as written so later
        rendering stages keep their intended formatting.
        """
        if not content.startswith("---"):
            return "", content

        lines = content.splitlines(keepends=True)
        if not lines or lines[0].rstrip("\r\n") != "---":
            return "", content

        frontmatter_end = -1
        for i, line in enumerate(lines[1:], start=1):
            if line.rstrip("\r\n") == "---":
                frontmatter_end = i
                break

        if frontmatter_end == -1:
            return "", content

        frontmatter = "".join(lines[1:frontmatter_end])
        body = "".join(lines[frontmatter_end + 1 :])
        return frontmatter, body

    @staticmethod
    def _transform_markdown_body(
        content: str,
        transform: Callable[[str], str],
    ) -> str:
        """Transform Markdown body text without touching YAML frontmatter."""

        _, body = IntegrationBase._split_frontmatter(content)
        if len(body) == len(content):
            return transform(content)
        body_start = len(content) - len(body)
        return content[:body_start] + transform(body)

    @staticmethod
    def _parse_frontmatter_mapping(frontmatter_text: str) -> dict[str, Any]:
        """Parse YAML frontmatter into a mapping, returning ``{}`` on failure."""
        import yaml

        if not frontmatter_text:
            return {}

        try:
            frontmatter = yaml.safe_load(frontmatter_text) or {}
        except yaml.YAMLError:
            return {}

        if not isinstance(frontmatter, dict):
            return {}

        return frontmatter

    @staticmethod
    def _render_workflow_contract_summary(frontmatter: dict[str, Any]) -> str:
        """Render the shared workflow contract summary from frontmatter."""
        workflow_contract = frontmatter.get("workflow_contract")
        if not isinstance(workflow_contract, dict):
            return ""

        fields = (
            ("When to use", "when_to_use"),
            ("Primary objective", "primary_objective"),
            ("Primary outputs", "primary_outputs"),
            ("Default handoff", "default_handoff"),
        )

        rendered_lines = ["## Workflow Contract Summary", ""]
        for label, key in fields:
            value = workflow_contract.get(key)
            if not isinstance(value, str) or not value.strip():
                return ""
            rendered_lines.append(f"- **{label}**: {value.strip()}")

        rendered_lines.append(
            "- **Execution note**: This summary is routing metadata only. "
            "Follow the full contract below end-to-end rather than inferring "
            "behavior from the description alone."
        )
        return "\n".join(rendered_lines) + "\n\n"

    @staticmethod
    def _include_shared_workflow_guidance(content: str, templates_root: Path) -> str:
        guidance_blocks = []
        for path in (IMPLEMENTATION_RESTRAINT_PATH, USER_FACING_CONCLUSION_PATH):
            fragment = templates_root / path
            if fragment.is_file():
                guidance = fragment.read_text(encoding="utf-8").strip()
                if guidance and guidance not in content:
                    guidance_blocks.append(guidance)
        if not guidance_blocks:
            return content
        guidance = "\n\n".join(guidance_blocks)
        frontmatter, body = IntegrationBase._split_frontmatter(content)
        if frontmatter:
            return f"---\n{frontmatter}---\n\n{guidance}\n\n{body.lstrip()}"
        return f"{guidance}\n\n{content.lstrip()}"

    @staticmethod
    def render_template_content(
        content: str,
        template_path: Path | None = None,
    ) -> str:
        """Resolve shared template structure before agent-specific processing.

        This expands ``{{spec-kit-include: ...}}`` directives and renders
        the shared workflow-contract summary from frontmatter when present.
        """
        content = IntegrationBase.resolve_template_includes(
            content,
            template_path.parent if template_path is not None else None,
        )

        if template_path is not None and template_path.parent.name == "commands":
            content = IntegrationBase._include_shared_workflow_guidance(
                content, template_path.parent.parent
            )
            asset_contract_path = (
                template_path.parent.parent
                / "command-partials"
                / "common"
                / "asset-governance.md"
            )
            if asset_contract_path.is_file() and "## Document and Asset Placement" not in content:
                asset_contract = asset_contract_path.read_text(encoding="utf-8").strip()
                frontmatter_text, body = IntegrationBase._split_frontmatter(content)
                content = (
                    f"---\n{frontmatter_text}---\n\n{asset_contract}\n\n{body.lstrip()}"
                    if frontmatter_text
                    else f"{asset_contract}\n\n{content.lstrip()}"
                )
            blocker_contract_path = (
                template_path.parent.parent
                / "command-partials"
                / "common"
                / "blocker-resolution.md"
            )
            if (
                blocker_contract_path.is_file()
                and "## Blocked Exit Contract" not in content
            ):
                blocker_contract = blocker_contract_path.read_text(
                    encoding="utf-8"
                ).strip()
                frontmatter_text, body = IntegrationBase._split_frontmatter(content)
                if frontmatter_text:
                    rendered_body = body.lstrip("\r\n")
                    content = (
                        f"---\n{frontmatter_text}---\n\n"
                        f"{blocker_contract}\n\n{rendered_body}"
                    )
                else:
                    content = f"{blocker_contract}\n\n{content.lstrip()}"

            recovery_contract_path = (
                template_path.parent.parent
                / "command-partials"
                / "common"
                / "autonomous-blocker-recovery.md"
            )
            if (
                recovery_contract_path.is_file()
                and "## Autonomous Blocker Recovery" not in content
            ):
                recovery_contract = recovery_contract_path.read_text(
                    encoding="utf-8"
                ).strip()
                frontmatter_text, body = IntegrationBase._split_frontmatter(content)
                content = (
                    f"---\n{frontmatter_text}---\n\n"
                    f"{recovery_contract}\n\n{body.lstrip()}"
                    if frontmatter_text
                    else f"{recovery_contract}\n\n{content.lstrip()}"
                )

            runtime_boundary_path = (
                template_path.parent.parent
                / "command-partials"
                / "common"
                / "runtime-artifact-boundary.md"
            )
            if (
                runtime_boundary_path.is_file()
                and "## Fixed Workflow Artifact Boundary" not in content
            ):
                runtime_boundary = runtime_boundary_path.read_text(
                    encoding="utf-8"
                ).strip()
                frontmatter_text, body = IntegrationBase._split_frontmatter(content)
                if frontmatter_text:
                    rendered_body = body.lstrip("\r\n")
                    content = (
                        f"---\n{frontmatter_text}---\n\n"
                        f"{runtime_boundary}\n\n{rendered_body}"
                    )
                else:
                    content = f"{runtime_boundary}\n\n{content.lstrip()}"

        frontmatter_text, body = IntegrationBase._split_frontmatter(content)
        if not frontmatter_text or "## Workflow Contract Summary" in body:
            return content

        summary = IntegrationBase._render_workflow_contract_summary(
            IntegrationBase._parse_frontmatter_mapping(frontmatter_text)
        )
        if not summary:
            return content

        rendered_body = body.lstrip("\r\n")
        return f"---\n{frontmatter_text}---\n\n{summary}{rendered_body}"

    @staticmethod
    def _renderer_context_frontmatter(frontmatter_text: str) -> str:
        """Return only frontmatter sections needed for renderer substitutions."""
        renderer_sections = {"scripts:", "agent_scripts:"}
        output_lines: list[str] = []
        in_renderer_section = False

        for line in frontmatter_text.splitlines(keepends=True):
            stripped = line.strip()
            if stripped in renderer_sections:
                output_lines.append(line)
                in_renderer_section = True
                continue

            if in_renderer_section:
                if line and line[0].isspace():
                    output_lines.append(line)
                    continue
                in_renderer_section = False

        return "".join(output_lines)

    @classmethod
    def render_command_reference_content(
        cls,
        raw_reference: str,
        *,
        owner_template_raw: str,
        owner_template_path: Path,
        reference_path: Path,
        agent_name: str,
        script_type: str,
        arg_placeholder: str,
        project_root: Path | None = None,
        apply_invocation_conventions: bool = False,
    ) -> str:
        """Render a command reference template using its owner command context."""
        _ = owner_template_path
        owner_frontmatter, _ = cls._split_frontmatter(owner_template_raw)
        render_input = raw_reference
        renderer_context = cls._renderer_context_frontmatter(owner_frontmatter)
        if renderer_context:
            render_input = f"---\n{renderer_context}---\n\n{raw_reference}"

        processed = cls.process_template(
            render_input,
            agent_name,
            script_type,
            arg_placeholder,
            template_path=reference_path,
            project_root=project_root,
        )
        _, body = cls._split_frontmatter(processed)

        if apply_invocation_conventions:
            from specify_cli.agents import CommandRegistrar

            body = CommandRegistrar.apply_skill_invocation_conventions(
                agent_name,
                body,
            )

        cls.validate_no_unresolved_renderer_tokens(body, reference_path)
        return body.lstrip("\r\n")

    def render_inline_command_references(
        self,
        *,
        command_name: str,
        owner_template_raw: str,
        owner_template_path: Path,
        agent_name: str | None = None,
        script_type: str,
        arg_placeholder: str,
        project_root: Path | None = None,
    ) -> str:
        """Render command references as an inline section for single-file commands."""
        reference_files = self.list_command_reference_templates(command_name)
        if not reference_files:
            return ""

        references_dir = self.shared_command_references_dir()
        workflow_dir = (
            (references_dir / command_name).resolve() if references_dir else None
        )
        display_root = (
            workflow_dir
            if workflow_dir is not None and workflow_dir.is_dir()
            else reference_files[0].parent.resolve()
        )

        lines = ["", "## Reference Contracts", ""]
        for reference_path in reference_files:
            try:
                relative_reference = reference_path.resolve().relative_to(display_root)
            except ValueError:
                relative_reference = Path(reference_path.name)
            display_path = f"references/{relative_reference.as_posix()}"
            rendered_body = self.render_command_reference_content(
                reference_path.read_text(encoding="utf-8"),
                owner_template_raw=owner_template_raw,
                owner_template_path=owner_template_path,
                reference_path=reference_path,
                agent_name=agent_name or self.key,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                project_root=project_root,
            ).rstrip()

            lines.extend([f"### {display_path}", ""])
            if rendered_body:
                lines.extend([rendered_body, ""])

        section = "\n".join(lines).rstrip() + "\n"
        self.validate_no_unresolved_renderer_tokens(section, owner_template_path)
        return section

    @staticmethod
    def rewrite_command_reference_links(content: str, command_name: str) -> str:
        """Point a single-file command at its namespaced reference sidecars."""
        if not command_name or "references/" not in content:
            return content
        return re.sub(
            r"references/(?=[A-Za-z0-9_.-]+\.md\b)",
            f"references/{command_name}/",
            content,
        )

    def install_command_reference_sidecars(
        self,
        *,
        command_name: str,
        owner_template_raw: str,
        owner_template_path: Path,
        commands_destination: Path,
        project_root: Path,
        manifest: IntegrationManifest,
        script_type: str,
        arg_placeholder: str,
    ) -> list[Path]:
        """Render references beside a single-file command under a stable namespace."""
        reference_files = self.list_command_reference_templates(command_name)
        references_dir = self.shared_command_references_dir()
        if not reference_files or not references_dir:
            return []

        references_root = (references_dir / command_name).resolve()
        references_destination = commands_destination / "references" / command_name
        created: list[Path] = []
        for source in reference_files:
            try:
                relative = source.resolve().relative_to(references_root)
            except ValueError:
                relative = Path(source.name)
            rendered = self.render_command_reference_content(
                source.read_text(encoding="utf-8"),
                owner_template_raw=owner_template_raw,
                owner_template_path=owner_template_path,
                reference_path=source,
                agent_name=self.key,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                project_root=project_root,
            )
            # Sidecars share the command's namespace. References within them
            # must point to that same installed root, as the entrypoint does.
            rendered = self.rewrite_command_reference_links(rendered, command_name)
            created.append(
                self.write_file_and_record(
                    rendered,
                    references_destination / relative,
                    project_root,
                    manifest,
                )
            )
        return created

    @staticmethod
    def process_template(
        content: str,
        agent_name: str,
        script_type: str,
        arg_placeholder: str = "$ARGUMENTS",
        template_path: Path | None = None,
        project_root: Path | None = None,
    ) -> str:
        """Process a raw command template into agent-ready content.

        Performs the same transformations as the release script:
        1. Resolve ``{{spec-kit-include: ...}}`` directives
        2. Extract ``scripts.<script_type>`` value from YAML frontmatter
        3. Replace ``{SCRIPT}`` with the extracted script command
        4. Extract ``agent_scripts.<script_type>`` and replace ``{AGENT_SCRIPT}``
        5. Strip ``scripts:`` and ``agent_scripts:`` sections from frontmatter
        6. Replace ``{ARGS}`` with *arg_placeholder*
        7. Replace ``__AGENT__`` with *agent_name*
        8. Rewrite paths: ``scripts/`` → ``.specify/scripts/`` etc.
        """
        content = IntegrationBase.render_template_content(
            content,
            template_path=template_path,
        )
        content = IntegrationBase.render_project_cognition_workflow_token(
            content,
            template_path,
        )

        # 1. Extract script command from frontmatter
        script_command = ""
        script_pattern = re.compile(
            rf"^\s*{re.escape(script_type)}:\s*(.+)$", re.MULTILINE
        )
        # Find the scripts: block
        in_scripts = False
        for line in content.splitlines():
            if line.strip() == "scripts:":
                in_scripts = True
                continue
            if in_scripts and line and not line[0].isspace():
                in_scripts = False
            if in_scripts:
                m = script_pattern.match(line)
                if m:
                    script_command = m.group(1).strip()
                    break

        # 2. Replace {SCRIPT}
        if script_command:
            content = content.replace("{SCRIPT}", script_command)

        # 3. Extract agent_script command
        agent_script_command = ""
        in_agent_scripts = False
        for line in content.splitlines():
            if line.strip() == "agent_scripts:":
                in_agent_scripts = True
                continue
            if in_agent_scripts and line and not line[0].isspace():
                in_agent_scripts = False
            if in_agent_scripts:
                m = script_pattern.match(line)
                if m:
                    agent_script_command = m.group(1).strip()
                    break

        if agent_script_command:
            content = content.replace("{AGENT_SCRIPT}", agent_script_command)

        # 4. Strip scripts: and agent_scripts: sections from frontmatter
        lines = content.splitlines(keepends=True)
        output_lines: list[str] = []
        in_frontmatter = False
        skip_section = False
        dash_count = 0
        for line in lines:
            stripped = line.rstrip("\n\r")
            if stripped == "---":
                dash_count += 1
                if dash_count == 1:
                    in_frontmatter = True
                else:
                    in_frontmatter = False
                skip_section = False
                output_lines.append(line)
                continue
            if in_frontmatter:
                if stripped in ("scripts:", "agent_scripts:"):
                    skip_section = True
                    continue
                if skip_section:
                    if line[0:1].isspace():
                        continue  # skip indented content under scripts/agent_scripts
                    skip_section = False
            output_lines.append(line)
        content = "".join(output_lines)

        # 5. Replace {ARGS}
        content = content.replace("{ARGS}", arg_placeholder)

        # 6. Replace __AGENT__
        content = content.replace("__AGENT__", agent_name)

        # 7. Rewrite paths — delegate to the shared implementation in
        #    CommandRegistrar so extension-local paths are preserved and
        #    boundary rules stay consistent across the codebase.
        from specify_cli.agents import CommandRegistrar
        from specify_cli.launcher import render_project_launcher_placeholders

        content = CommandRegistrar.rewrite_project_relative_paths(content)
        content = CommandRegistrar.render_invocation_placeholders(agent_name, content)
        if project_root is not None:
            content = IntegrationBase._transform_markdown_body(
                content,
                lambda body: render_project_launcher_placeholders(
                    project_root,
                    body,
                ),
            )

        for unresolved in (
            "{{spec-kit-include:",
            IntegrationBase.PROJECT_COGNITION_WORKFLOW_TOKEN,
        ):
            if unresolved in content:
                raise ValueError(
                    f"{template_path or '<template>'} contains unresolved renderer token "
                    f"{unresolved!r}"
                )

        return content

    def setup(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        """Install integration command files into *project_root*.

        Returns the list of files created.  Copies raw templates without
        processing.  Integrations that need placeholder replacement
        (e.g. ``{SCRIPT}``, ``__AGENT__``) should override ``setup()``
        and call ``process_template()`` in their own loop — see
        ``CopilotIntegration`` for an example.
        """
        templates = self.list_command_templates()
        if not templates:
            return []

        project_root_resolved = project_root.resolve()
        if manifest.project_root != project_root_resolved:
            raise ValueError(
                f"manifest.project_root ({manifest.project_root}) does not match "
                f"project_root ({project_root_resolved})"
            )

        dest = self.commands_dest(project_root).resolve()
        try:
            dest.relative_to(project_root_resolved)
        except ValueError as exc:
            raise ValueError(
                f"Integration destination {dest} escapes "
                f"project root {project_root_resolved}"
            ) from exc

        created: list[Path] = []

        for src_file in templates:
            dst_name = self.command_filename(src_file.stem)
            dst_file = self.copy_command_to_directory(src_file, dest, dst_name)
            self.record_file_in_manifest(dst_file, project_root, manifest)
            created.append(dst_file)

        return created

    def teardown(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        force: bool = False,
    ) -> tuple[list[Path], list[Path]]:
        """Uninstall integration files from *project_root*.

        Delegates to ``manifest.uninstall()`` which only removes files
        whose hash still matches the recorded value (unless *force*).

        Returns ``(removed, skipped)`` file lists.
        """
        return manifest.uninstall(project_root, force=force)

    # -- Convenience helpers for subclasses -------------------------------

    def install(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        """High-level install — calls ``setup()`` and returns created files."""
        return self.setup(project_root, manifest, parsed_options=parsed_options, **opts)

    def uninstall(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        force: bool = False,
    ) -> tuple[list[Path], list[Path]]:
        """High-level uninstall — calls ``teardown()``."""
        return self.teardown(project_root, manifest, force=force)

    def repair_runtime_assets(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        **opts: Any,
    ) -> list[Path]:
        """Refresh runtime-managed integration assets without rewriting workflow content."""
        skipped: list[str] = []
        cognition_skipped: list[str] = []
        created = self.install_scripts(
            project_root,
            manifest,
            preserve_modified=True,
            skipped_modified=skipped,
        )
        created.extend(
            self.rebind_unavailable_specify_runtime_commands(
                project_root,
                manifest,
                skipped_modified=cognition_skipped,
            )
        )
        skipped.extend(cognition_skipped)
        rebound, guidance_skipped = self.rebind_manifest_owned_specify_guidance(
            project_root,
            manifest,
        )
        created.extend(rebound)
        skipped.extend(guidance_skipped)
        self._last_repair_skipped_modified = tuple(sorted(set(skipped)))
        self._last_repair_unresolved_cognition_markers = tuple(
            sorted(set(cognition_skipped))
        )
        self._last_repair_unresolved_cognition_calls = tuple(
            sorted(set(cognition_skipped))
        )
        return created

    def rebind_unavailable_specify_runtime_commands(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        skipped_modified: list[str] | None = None,
    ) -> list[Path]:
        """Rebind unmodified generated guidance after unified runtime recovery."""

        from specify_cli.launcher import (
            SPECIFY_RUNTIME_UNAVAILABLE_MARKER,
            load_runtime_launcher,
            rebind_unavailable_specify_runtime_commands,
            rebind_unbound_unified_runtime_calls,
        )

        project_root_resolved = project_root.resolve()
        runtime_launcher = load_runtime_launcher(project_root)
        modified = set(manifest.check_modified())
        rebound: list[Path] = []
        for relative in sorted(manifest.files):
            lexical_path = project_root_resolved / relative
            if lexical_path.is_symlink():
                if relative in modified and skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            path = lexical_path.resolve()
            try:
                path.relative_to(project_root_resolved)
            except ValueError:
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            if not path.is_file() or path.suffix.lower() not in {".md", ".toml"}:
                continue
            try:
                content = path.read_text(encoding="utf-8")
            except (OSError, UnicodeError):
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            frontmatter_text, markdown_body = self._split_frontmatter(content)
            has_frontmatter = len(markdown_body) != len(content)
            runtime_content = (
                markdown_body
                if path.suffix.lower() == ".md" and has_frontmatter
                else content
            )
            repaired_frontmatter = frontmatter_text
            if path.suffix.lower() == ".md" and has_frontmatter:
                unavailable_runtime = (
                    f"{SPECIFY_RUNTIME_UNAVAILABLE_MARKER}:specify-runtime"
                )
                repaired_frontmatter = repaired_frontmatter.replace(
                    unavailable_runtime,
                    "specify-runtime",
                )
                if runtime_launcher is not None:
                    repaired_frontmatter = repaired_frontmatter.replace(
                        runtime_launcher.command,
                        "specify-runtime",
                    )
            frontmatter_changed = repaired_frontmatter != frontmatter_text
            marker_present = (
                f"{SPECIFY_RUNTIME_UNAVAILABLE_MARKER}:specify-runtime"
                in runtime_content
            )
            _, bare_count = rebind_unbound_unified_runtime_calls(
                runtime_content,
                "__SPEC_KIT_BOUND_SPECIFY_RUNTIME__",
            )
            if not marker_present and bare_count == 0 and not frontmatter_changed:
                continue
            if relative in modified:
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            if runtime_launcher is None:
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            command_renderer = None
            if path.suffix.lower() == ".toml":
                render_toml_string = getattr(self, "_render_toml_string", None)
                if not callable(render_toml_string):
                    if skipped_modified is not None:
                        skipped_modified.append(relative)
                    continue

                def command_renderer(command: str) -> str:
                    rendered = render_toml_string(command)
                    return rendered[1:-1]

            def rebind_content(value: str) -> str:
                repaired_value = rebind_unavailable_specify_runtime_commands(
                    project_root,
                    value,
                    command_renderer=command_renderer,
                )
                repaired_value, _ = rebind_unbound_unified_runtime_calls(
                    repaired_value,
                    runtime_launcher.command,
                    command_renderer=command_renderer,
                )
                return repaired_value

            repaired = (
                self._transform_markdown_body(content, rebind_content)
                if path.suffix.lower() == ".md"
                else rebind_content(content)
            )
            if frontmatter_changed:
                repaired = repaired.replace(
                    frontmatter_text,
                    repaired_frontmatter,
                    1,
                )
            if repaired == content:
                if skipped_modified is not None:
                    skipped_modified.append(relative)
                continue
            rebound.append(
                self.write_file_and_record(
                    repaired,
                    path,
                    project_root,
                    manifest,
                )
            )
        return rebound

    def rebind_manifest_owned_specify_guidance(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
    ) -> tuple[list[Path], list[str]]:
        """Rebind safe generated guidance while preserving every user edit."""

        from specify_cli.launcher import (
            SPEC_KIT_MANAGED_BLOCK_RE,
            load_project_specify_launcher,
            rebind_source_bound_specify_launchers,
            rebind_unbound_specify_runtime_calls,
        )

        launcher = load_project_specify_launcher(project_root)
        if launcher is None:
            return [], []
        project_root_resolved = project_root.resolve()
        modified = set(manifest.check_modified())
        context_relative = (
            Path(self.context_file).as_posix() if self.context_file else None
        )
        rebound: list[Path] = []
        skipped: list[str] = []
        for relative in sorted(manifest.files):
            lexical_path = project_root_resolved / Path(relative)
            if lexical_path.is_symlink():
                skipped.append(relative)
                continue
            path = lexical_path.resolve()
            try:
                path.relative_to(project_root_resolved)
            except ValueError:
                skipped.append(relative)
                continue
            if not path.is_file() or path.suffix.lower() not in {".md", ".toml"}:
                continue
            try:
                content = path.read_text(encoding="utf-8")
            except OSError:
                skipped.append(relative)
                continue
            command_renderer = None
            if path.suffix.lower() == ".toml":
                render_toml_string = getattr(self, "_render_toml_string", None)
                if not callable(render_toml_string):
                    continue

                def command_renderer(command: str) -> str:
                    rendered = render_toml_string(command)
                    return rendered[1:-1]

            updated, source_count = rebind_source_bound_specify_launchers(
                content,
                launcher,
                command_renderer=command_renderer,
            )
            updated, bare_count = rebind_unbound_specify_runtime_calls(
                updated,
                launcher.command,
                command_renderer=command_renderer,
            )
            if source_count + bare_count == 0 or updated == content:
                continue
            if relative in modified:
                if relative == context_relative:

                    def rebind_managed_block(match: re.Match[str]) -> str:
                        block, _ = rebind_source_bound_specify_launchers(
                            match.group(0),
                            launcher,
                        )
                        block, _ = rebind_unbound_specify_runtime_calls(
                            block,
                            launcher.command,
                        )
                        return block

                    managed_updated = SPEC_KIT_MANAGED_BLOCK_RE.sub(
                        rebind_managed_block,
                        content,
                    )
                    if managed_updated != content:
                        path.write_bytes(managed_updated.encode("utf-8"))
                        rebound.append(path)
                    if managed_updated != updated:
                        skipped.append(relative)
                    continue
                skipped.append(relative)
                continue
            rebound.append(
                self.write_file_and_record(
                    updated,
                    path,
                    project_root,
                    manifest,
                )
            )
        return rebound, sorted(set(skipped))

    def post_init_bootstrap(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
    ) -> list[Path]:
        """Optional post-init adjustments after context/bootstrap assets exist."""
        return []


# ---------------------------------------------------------------------------
# MarkdownIntegration — covers ~20 standard agents
# ---------------------------------------------------------------------------


class MarkdownIntegration(IntegrationBase):
    """Concrete base for integrations that use standard Markdown commands.

    Subclasses only need to set ``key``, ``config``, ``registrar_config``
    (and optionally ``context_file``).  Everything else is inherited.

    ``setup()`` processes command templates (replacing ``{SCRIPT}``,
    ``{ARGS}``, ``__AGENT__``, rewriting paths) and installs
    integration-specific scripts (``update-context.sh`` / ``.ps1``).
    """

    def setup(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        templates = self.list_command_templates()
        if not templates:
            return []

        project_root_resolved = project_root.resolve()
        if manifest.project_root != project_root_resolved:
            raise ValueError(
                f"manifest.project_root ({manifest.project_root}) does not match "
                f"project_root ({project_root_resolved})"
            )

        dest = self.commands_dest(project_root).resolve()
        try:
            dest.relative_to(project_root_resolved)
        except ValueError as exc:
            raise ValueError(
                f"Integration destination {dest} escapes "
                f"project root {project_root_resolved}"
            ) from exc
        dest.mkdir(parents=True, exist_ok=True)
        self.remove_retired_command_surfaces(project_root, manifest, dest)

        script_type = opts.get("script_type", "sh")
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        runtime_snapshot = self.runtime_capability_snapshot()
        created: list[Path] = []

        for src_file in templates:
            raw = src_file.read_text(encoding="utf-8")
            processed = self.process_template(
                raw,
                self.key,
                script_type,
                arg_placeholder,
                template_path=src_file,
                project_root=project_root,
            )
            processed = self.rewrite_command_reference_links(
                processed,
                src_file.stem,
            )
            agent_name = (
                self.config.get("name", self.key.capitalize())
                if self.config
                else self.key.capitalize()
            )
            processed = self._append_runtime_project_cognition_gate(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
            )
            if src_file.stem == "implement":
                processed = self._append_implement_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
            if src_file.stem == "debug":
                processed = self._append_debug_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
                processed = self._append_debug_routing_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    snapshot=runtime_snapshot,
                )
            if src_file.stem == "quick":
                processed = self._append_quick_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
                processed = self._append_quick_routing_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    snapshot=runtime_snapshot,
                )
            if src_file.stem in self.RUNTIME_SUBAGENT_CONTRACT_COMMANDS:
                processed = self._append_delegation_surface_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    command_name=src_file.stem,
                    snapshot=runtime_snapshot,
                    heading="Subagent Dispatch Contract",
                )
                processed = self._append_runtime_worker_result_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    command_name=src_file.stem,
                    snapshot=runtime_snapshot,
                )
            processed = self._append_map_subagent_capability_discovery(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
                snapshot=runtime_snapshot,
            )
            processed = self._append_question_tool_preference(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
            )
            from specify_cli.launcher import render_project_launcher_placeholders

            processed = self._transform_markdown_body(
                processed,
                lambda body: render_project_launcher_placeholders(
                    project_root,
                    body,
                ),
            )
            dst_name = self.command_filename(src_file.stem)
            dst_file = self.write_file_and_record(
                processed, dest / dst_name, project_root, manifest
            )
            created.append(dst_file)
            created.extend(
                self.install_command_reference_sidecars(
                    command_name=src_file.stem,
                    owner_template_raw=raw,
                    owner_template_path=src_file,
                    commands_destination=dest,
                    project_root=project_root,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
            )

        created.extend(self.install_scripts(project_root, manifest))
        return created


# ---------------------------------------------------------------------------
# TomlIntegration — TOML-format agents (Gemini, Tabnine)
# ---------------------------------------------------------------------------


class TomlIntegration(IntegrationBase):
    """Concrete base for integrations that use TOML command format.

    Mirrors ``MarkdownIntegration`` closely: subclasses only need to set
    ``key``, ``config``, ``registrar_config`` (and optionally
    ``context_file``).  Everything else is inherited.

    ``setup()`` processes command templates through the same placeholder
    pipeline as ``MarkdownIntegration``, then converts the result to
    TOML format (``description`` key + ``prompt`` multiline string).
    """

    def command_filename(self, template_name: str) -> str:
        """TOML commands use ``.toml`` extension."""
        return f"sp.{template_name}.toml"

    @staticmethod
    def _extract_description(content: str) -> str:
        """Extract the ``description`` value from YAML frontmatter.

        Parses the YAML frontmatter so block scalar descriptions (``|``
        and ``>``) keep their YAML semantics instead of being treated as
        raw text.
        """
        frontmatter_text, _ = IntegrationBase._split_frontmatter(content)
        frontmatter = IntegrationBase._parse_frontmatter_mapping(frontmatter_text)
        if not frontmatter:
            return ""

        description = frontmatter.get("description", "")
        if isinstance(description, str):
            return description
        return ""

    @staticmethod
    def _split_frontmatter(content: str) -> tuple[str, str]:
        """Split YAML frontmatter from the remaining content.

        Returns ``("", content)`` when no complete frontmatter block is
        present. The body is preserved exactly as written so prompt text
        keeps its intended formatting.
        """
        return IntegrationBase._split_frontmatter(content)

    @staticmethod
    def _render_toml_string(value: str) -> str:
        """Render *value* as a TOML string literal.

        Uses a basic string for single-line values. Multiline values are
        emitted as multiline basic strings with explicit escaping and
        leading/trailing line trimming so the parsed value matches the
        original exactly while keeping the closing delimiter on its own
        line for parser compatibility.
        """
        if "\n" not in value and "\r" not in value:
            escaped = (
                value.replace("\\", "\\\\")
                .replace('"', '\\"')
                .replace("\r", "\\r")
                .replace("\t", "\\t")
            )
            return f'"{escaped}"'

        escaped = (
            value.replace("\\", "\\\\")
            .replace('"', '\\"')
            .replace("\r", "\\r")
            .replace("\t", "\\t")
        )
        return '"""\\\n' + escaped + '\\\n"""'

    @staticmethod
    def _render_toml(description: str, body: str) -> str:
        """Render a TOML command file from description and body.

        The body is ``rstrip("\\n")``'d before rendering, so the TOML
        value preserves content without forcing a trailing newline.
        """
        toml_lines: list[str] = []

        if description:
            toml_lines.append(
                f"description = {TomlIntegration._render_toml_string(description)}"
            )
            toml_lines.append("")

        body = body.rstrip("\n")
        toml_lines.append(f"prompt = {TomlIntegration._render_toml_string(body)}")

        return "\n".join(toml_lines) + "\n"

    def setup(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        templates = self.list_command_templates()
        if not templates:
            return []

        project_root_resolved = project_root.resolve()
        if manifest.project_root != project_root_resolved:
            raise ValueError(
                f"manifest.project_root ({manifest.project_root}) does not match "
                f"project_root ({project_root_resolved})"
            )

        dest = self.commands_dest(project_root).resolve()
        try:
            dest.relative_to(project_root_resolved)
        except ValueError as exc:
            raise ValueError(
                f"Integration destination {dest} escapes "
                f"project root {project_root_resolved}"
            ) from exc
        dest.mkdir(parents=True, exist_ok=True)
        self.remove_retired_command_surfaces(project_root, manifest, dest)

        script_type = opts.get("script_type", "sh")
        arg_placeholder = (
            self.registrar_config.get("args", "{{args}}")
            if self.registrar_config
            else "{{args}}"
        )
        runtime_snapshot = self.runtime_capability_snapshot()
        created: list[Path] = []

        for src_file in templates:
            raw = src_file.read_text(encoding="utf-8")
            description = self._extract_description(raw)
            processed = self.process_template(
                raw,
                self.key,
                script_type,
                arg_placeholder,
                template_path=src_file,
                project_root=project_root,
            )
            processed = self.rewrite_command_reference_links(
                processed,
                src_file.stem,
            )
            agent_name = (
                self.config.get("name", self.key.capitalize())
                if self.config
                else self.key.capitalize()
            )
            processed = self._append_runtime_project_cognition_gate(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
            )
            if src_file.stem == "implement":
                processed = self._append_implement_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
            if src_file.stem == "debug":
                processed = self._append_debug_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
                processed = self._append_toml_debug_runtime_bridge(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
                processed = self._append_debug_routing_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    snapshot=runtime_snapshot,
                )
            if src_file.stem == "quick":
                processed = self._append_quick_leader_gate(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                )
                processed = self._append_quick_routing_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    snapshot=runtime_snapshot,
                )
            if src_file.stem in self.RUNTIME_SUBAGENT_CONTRACT_COMMANDS:
                processed = self._append_delegation_surface_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    command_name=src_file.stem,
                    snapshot=runtime_snapshot,
                    heading="Subagent Dispatch Contract",
                )
                processed = self._append_runtime_worker_result_contract(
                    content=processed,
                    agent_name=agent_name.replace(" CLI", ""),
                    command_name=src_file.stem,
                    snapshot=runtime_snapshot,
                )
            processed = self._append_map_subagent_capability_discovery(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
                snapshot=runtime_snapshot,
            )
            processed = self._append_question_tool_preference(
                content=processed,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=src_file.stem,
            )
            from specify_cli.launcher import render_project_launcher_placeholders

            processed = self._transform_markdown_body(
                processed,
                lambda body: render_project_launcher_placeholders(
                    project_root,
                    body,
                ),
            )
            _, body = self._split_frontmatter(processed)
            toml_content = self._render_toml(description, body)
            dst_name = self.command_filename(src_file.stem)
            dst_file = self.write_file_and_record(
                toml_content, dest / dst_name, project_root, manifest
            )
            created.append(dst_file)
            created.extend(
                self.install_command_reference_sidecars(
                    command_name=src_file.stem,
                    owner_template_raw=raw,
                    owner_template_path=src_file,
                    commands_destination=dest,
                    project_root=project_root,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
            )

        created.extend(self.install_scripts(project_root, manifest))
        return created


# ---------------------------------------------------------------------------
# SkillsIntegration — skills-format agents (Codex, Kimi, Agy)
# ---------------------------------------------------------------------------


class SkillsIntegration(IntegrationBase):
    """Concrete base for integrations that install commands as agent skills.

    Skills use the ``sp-<name>/SKILL.md`` directory layout following
    the `agentskills.io <https://agentskills.io/specification>`_ spec.

    Subclasses set ``key``, ``config``, ``registrar_config`` (and
    optionally ``context_file``) like any integration.  They may also
    override ``options()`` to declare additional CLI flags (e.g.
    ``--skills``, ``--migrate-legacy``).

    ``setup()`` processes each shared command template into a
    ``sp-<name>/SKILL.md`` file with skills-oriented frontmatter, and
    may also install passive repository skills from
    ``templates/passive-skills/<name>/SKILL.md``.
    """

    WORKFLOW_PROFILES = frozenset({"classic", "advanced"})
    SHARED_SKILLS_DIR = Path(".agents/skills")
    RETIRED_PASSIVE_SKILLS = frozenset(
        {"spec-kit-ui-design", "spec-kit-workflow-routing"}
    )
    RETIRED_WORKFLOW_SKILLS = frozenset(
        {"sp-prd", "sp-research", "spx-prd", "spx-research"}
    )

    def native_skills_dest(self, project_root: Path) -> Path:
        """Return the integration's configured native (or historical) path.

        Derived from ``config["folder"]`` and the configured
        ``commands_subdir`` (defaults to ``"skills"``).

        Raises ``ValueError`` when ``config`` or ``folder`` is missing.
        """
        if not self.config:
            raise ValueError(f"{type(self).__name__}.config is not set.")
        folder = self.config.get("folder")
        if not folder:
            raise ValueError(
                f"{type(self).__name__}.config is missing required 'folder' entry."
            )
        subdir = self.config.get("commands_subdir", "skills")
        return project_root / folder / subdir

    @property
    def reads_shared_project_skills(self) -> bool:
        return bool((self.config or {}).get("shared_project_skills"))

    def installed_skill_layout(self, manifest: IntegrationManifest) -> str | None:
        """Resolve older installs by owned paths, never by directory existence."""
        native = self.native_skills_dest(manifest.project_root)
        shared = manifest.project_root / self.SHARED_SKILLS_DIR
        native_prefix = native.relative_to(manifest.project_root).as_posix() + "/"
        shared_prefix = self.SHARED_SKILLS_DIR.as_posix() + "/"
        paths = manifest.files
        has_shared = any(path.startswith(shared_prefix) for path in paths)
        if native == shared:
            return "shared" if has_shared or manifest.skill_layout else None
        has_native = any(path.startswith(native_prefix) for path in paths)
        if has_shared and has_native:
            raise ValueError("The integration owns skills in both layouts; repair the installation before changing it.")
        recorded = "shared" if has_shared else "native" if has_native else None
        if recorded and manifest.skill_layout and recorded != manifest.skill_layout:
            raise ValueError("The integration's skill layout does not match its owned files.")
        return recorded or manifest.skill_layout

    def skills_dest(
        self, project_root: Path, manifest: IntegrationManifest | None = None
    ) -> Path:
        """Return the persisted location, with the native path for unmanaged projects."""
        if manifest is None and self.key:
            from .manifest import IntegrationManifest

            try:
                manifest = IntegrationManifest.load(self.key, project_root)
            except FileNotFoundError:
                pass
        if manifest is not None and self.installed_skill_layout(manifest) == "shared":
            return project_root / self.SHARED_SKILLS_DIR
        native = self.native_skills_dest(project_root)
        if manifest is None and self.key == "codex" and not native.exists():
            shared = project_root / self.SHARED_SKILLS_DIR
            entry = shared / "sp-plan" / "SKILL.md"
            try:
                safe_local_state_path(entry, root=project_root)
                header = self._parse_skill_frontmatter(entry.read_text(encoding="utf-8"))
            except (OSError, ValueError):
                return native
            metadata = header.get("metadata")
            if isinstance(metadata, dict) and metadata.get("source") == "templates/commands/plan.md":
                return shared
        return native

    def _planned_skill_install_files(self, profile: str) -> set[Path]:
        """Inventory the files an in-place profile refresh actually generates."""
        files: set[Path] = set()
        for template in self.list_command_templates():
            command = template.stem
            if profile != "classic" and command not in self.ADVANCED_CLASSIC_COMPANION_COMMANDS:
                continue
            name = "sp-teams" if command == "team" else f"sp-{command.replace('.', '-')}"
            skill = Path(name)
            files.update({skill / "SKILL.md", skill / "agents/openai.yaml"})
            files.update(
                skill / "references" / relative
                for _, relative in self._command_reference_install_files(command)
            )
        templates = (
            self.list_passive_skill_templates() if profile == "classic"
            else self.list_advanced_skill_templates()
        )
        advanced_dir = self.shared_advanced_skills_dir() if profile == "advanced" else None
        shared = sorted((advanced_dir / "_shared").glob("*.md")) if advanced_dir else []
        files.update(Path("references") / path.name for path in shared)
        for template in templates:
            skill = Path(template.name)
            files.add(skill / "SKILL.md")
            support = (
                self._passive_support_files(template) if profile == "classic"
                else [path for path in template.rglob("*") if path.is_file() and path.name != "SKILL.md"]
            )
            files.update(skill / path.relative_to(template) for path in support)
            files.update(skill / "references" / path.name for path in shared)
        return files

    def prepare_skill_install(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None,
        *,
        replacing_manifest: IntegrationManifest | None = None,
    ) -> tuple[Path, dict[str, str]]:
        """Choose the layout, reserve workflows, and report skipped passive bundles."""
        from .skill_layout import preflight_skill_install

        requested = (parsed_options or {}).get("skills_layout")
        installed = self.installed_skill_layout(manifest)
        native = self.native_skills_dest(project_root)
        shared = project_root / self.SHARED_SKILLS_DIR
        layout = installed or (
            "shared"
            if native == shared or (requested == "auto" and self.reads_shared_project_skills)
            else "native"
        )
        if requested == "native" and installed == "shared" and native != shared:
            raise ValueError("Run specify integration migrate-skills --skills-layout native first.")
        skills_dir = shared if layout == "shared" else native
        skipped_passive: dict[str, str] = {}

        # Keep historical behavior for direct native-only adapters. Apply the
        # ownership check whenever the same adapter can write to shared storage.
        if self.reads_shared_project_skills or layout == "shared":
            profile = self.workflow_profile(parsed_options)
            names = {
                "sp-teams" if template.stem == "team" else f"sp-{template.stem.replace('.', '-')}"
                for template in self.list_command_templates()
                if profile == "classic" or template.stem in self.ADVANCED_CLASSIC_COMPANION_COMMANDS
            }
            passive_roots: dict[str, str] = {}
            if profile == "classic":
                passive_roots = {path.name: path.name for path in self.list_passive_skill_templates()}
            else:
                names.update(path.name for path in self.list_advanced_skill_templates())
                names.add("references")
            if (self.config or {}).get("flat_project_skills"):
                names.update(f"{name}.md" for name in tuple(names) if name != "references")
                passive_roots.update({f"{name}.md": name for name in tuple(passive_roots)})
            optional_roots = passive_roots.keys() - names
            names.update(optional_roots)
            destinations = [skills_dir]
            # Some loaders prefer the legacy directory, while others show both
            # same-named entries. Do not install a shadowed workflow.
            if self.reads_shared_project_skills and native != shared:
                destinations.append(native if skills_dir == shared else shared)
            planned_files = self._planned_skill_install_files(profile)
            for destination in destinations:
                blocked = preflight_skill_install(
                    project_root, manifest, destination, names,
                    replacing_manifest=replacing_manifest,
                    optional_roots=optional_roots,
                    planned_files=planned_files if destination == skills_dir else None,
                )
                skipped_passive.update(
                    (passive_roots[name], reason) for name, reason in blocked.items()
                )
        manifest.skill_layout = layout
        return skills_dir, skipped_passive

    def shared_passive_skills_dir(self) -> Path | None:
        """Return path to the shared passive skill template directory."""
        import inspect

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        for candidate in [
            pkg_dir / "core_pack" / "passive-skills",
            pkg_dir.parent.parent / "templates" / "passive-skills",
        ]:
            if candidate.is_dir():
                return candidate
        return None

    def list_passive_skill_templates(self) -> list[Path]:
        """Return sorted passive skill directories containing ``SKILL.md``."""
        passive_dir = self.shared_passive_skills_dir()
        if not passive_dir or not passive_dir.is_dir():
            return []
        return sorted(
            path
            for path in passive_dir.iterdir()
            if path.is_dir()
            and path.name not in self.RETIRED_PASSIVE_SKILLS
            and (path / "SKILL.md").is_file()
        )

    def remove_retired_passive_skills(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        skills_dir: Path,
    ) -> list[Path]:
        """Remove unchanged files from passive skills retired by the product."""
        project_root_resolved = project_root.resolve()
        skills_prefix = skills_dir.resolve().relative_to(project_root_resolved)
        removed: list[Path] = []
        for relative in sorted(manifest.files):
            relative_path = Path(relative)
            try:
                skill_relative = relative_path.relative_to(skills_prefix)
            except ValueError:
                continue
            if (
                not skill_relative.parts
                or skill_relative.parts[0] not in self.RETIRED_PASSIVE_SKILLS
            ):
                continue
            if manifest.remove_file_if_unmodified(relative_path):
                removed.append(project_root_resolved / relative_path)
        return removed

    def remove_retired_workflow_skills(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        skills_dir: Path,
    ) -> list[Path]:
        """Remove unchanged skill files for workflows retired as entrypoints."""

        project_root_resolved = project_root.resolve()
        skills_prefix = skills_dir.resolve().relative_to(project_root_resolved)
        removed: list[Path] = []
        for relative in sorted(manifest.files):
            relative_path = Path(relative)
            try:
                skill_relative = relative_path.relative_to(skills_prefix)
            except ValueError:
                continue
            if (
                not skill_relative.parts
                or skill_relative.parts[0] not in self.RETIRED_WORKFLOW_SKILLS
            ):
                continue
            if manifest.remove_file_if_unmodified(relative_path):
                removed.append(project_root_resolved / relative_path)
        return removed

    def shared_advanced_skills_dir(self) -> Path | None:
        """Return the opt-in advanced-model skill template directory."""
        import inspect

        pkg_dir = Path(inspect.getfile(IntegrationBase)).resolve().parent.parent
        for candidate in [
            pkg_dir / "core_pack" / "advanced-skills",
            pkg_dir.parent.parent / "templates" / "advanced-skills",
        ]:
            if candidate.is_dir():
                return candidate
        return None

    def list_advanced_skill_templates(self) -> list[Path]:
        """Return sorted explicit skills for the advanced prompt profile."""
        advanced_dir = self.shared_advanced_skills_dir()
        if not advanced_dir or not advanced_dir.is_dir():
            return []
        return sorted(
            path
            for path in advanced_dir.iterdir()
            if path.is_dir()
            and path.name.startswith("spx-")
            and (path / "SKILL.md").is_file()
        )

    @classmethod
    def workflow_profile(
        cls,
        parsed_options: dict[str, Any] | None,
    ) -> str:
        """Resolve and validate the prompt profile for one install pass."""
        profile = str((parsed_options or {}).get("workflow_profile") or "classic")
        if profile not in cls.WORKFLOW_PROFILES:
            choices = ", ".join(sorted(cls.WORKFLOW_PROFILES))
            raise ValueError(
                f"Unknown workflow profile {profile!r}; choose from: {choices}"
            )
        return profile

    def render_advanced_invocations(self, content: str) -> str:
        """Project canonical ``$spx-*`` handoffs to this skill integration."""
        if self.key in {"codex", "trae", "zcode"}:
            return content
        if self.key == "kimi":
            replacement = r"/skill:spx-\1"
        else:
            replacement = r"/spx-\1"
        return re.sub(r"\$spx-([a-z0-9][a-z0-9-]*)", replacement, content)

    def _can_augment_generated_file(self, skill_path: Path, project_root: Path) -> bool:
        """Return True when an integration post-processing target is safe to edit."""

        repair_scope = getattr(self, "_repair_augmentation_paths", None)
        if repair_scope is not None and skill_path not in repair_scope:
            return False
        if not skill_path.is_file():
            return False
        try:
            skill_path.resolve().relative_to(project_root.resolve())
        except ValueError:
            return False
        return True

    @staticmethod
    def _parse_skill_frontmatter(raw: str) -> dict[str, Any]:
        """Parse YAML frontmatter from a skill template."""
        frontmatter_text, _ = IntegrationBase._split_frontmatter(raw)
        return IntegrationBase._parse_frontmatter_mapping(frontmatter_text)

    @staticmethod
    def _quote_skill_value(value: str) -> str:
        escaped = value.replace("\\", "\\\\").replace('"', '\\"')
        return f'"{escaped}"'

    def _render_skill_content(
        self,
        *,
        raw: str,
        skill_name: str,
        description: str,
        source: str,
        project_root: Path,
        script_type: str,
        arg_placeholder: str,
        apply_invocation_conventions: bool = False,
        template_path: Path | None = None,
    ) -> str:
        """Render a command or passive skill template into normalized ``SKILL.md``."""
        processed_body = self.process_template(
            raw,
            self.key,
            script_type,
            arg_placeholder,
            template_path=template_path,
            project_root=project_root,
        )
        if processed_body.startswith("---"):
            parts = processed_body.split("---", 2)
            if len(parts) >= 3:
                processed_body = parts[2]

        # Integration-specific Classic skills (for example Claude Teams) can
        # bypass templates/commands but still share the same output contract.
        commands_dir = self.shared_commands_dir()
        if skill_name.startswith("sp-") and "## Document and Asset Placement" not in processed_body and commands_dir is not None:
            asset_contract_path = commands_dir.parent / "command-partials/common/asset-governance.md"
            if asset_contract_path.is_file():
                contract = self.process_template(
                    asset_contract_path.read_text(encoding="utf-8"),
                    self.key,
                    script_type,
                    arg_placeholder,
                    template_path=asset_contract_path,
                    project_root=project_root,
                )
                processed_body = f"\n{contract.strip()}\n\n{processed_body.lstrip()}"

        # Native integration-owned Classic commands have the same recovery
        # obligations as the shared templates/commands catalog.
        if skill_name.startswith("sp-") and commands_dir is not None:
            for filename, heading in (
                ("autonomous-blocker-recovery.md", "## Autonomous Blocker Recovery"),
                ("blocker-resolution.md", "## Blocked Exit Contract"),
            ):
                contract_path = commands_dir.parent / "command-partials/common" / filename
                if heading not in processed_body and contract_path.is_file():
                    contract = self.process_template(
                        contract_path.read_text(encoding="utf-8"),
                        self.key,
                        script_type,
                        arg_placeholder,
                        template_path=contract_path,
                        project_root=project_root,
                    )
                    processed_body = f"\n{contract.strip()}\n\n{processed_body.lstrip()}"

        from specify_cli.agents import CommandRegistrar

        if (
            commands_dir is not None
            and CommandRegistrar.is_user_invoked_workflow_skill(skill_name)
        ):
            processed_body = "\n" + self._include_shared_workflow_guidance(
                processed_body, commands_dir.parent
            ).lstrip("\r\n")

        if apply_invocation_conventions:
            processed_body = CommandRegistrar.apply_skill_invocation_conventions(
                self.key,
                processed_body,
            )

        description = CommandRegistrar.apply_workflow_skill_invocation_policy(
            skill_name,
            description,
        )
        model_invocation_control = (
            "disable-model-invocation: true\n"
            if CommandRegistrar.requires_native_model_invocation_disable(
                self.key,
                skill_name,
            )
            else ""
        )

        compatibility = "Requires spec-kit project structure with .specify/ directory"
        return (
            f"---\n"
            f"name: {self._quote_skill_value(skill_name)}\n"
            f"description: {self._quote_skill_value(description)}\n"
            f"compatibility: {self._quote_skill_value(compatibility)}\n"
            f"metadata:\n"
            f"  author: {self._quote_skill_value('github-spec-kit')}\n"
            f"  source: {self._quote_skill_value(source)}\n"
            f"{model_invocation_control}"
            f"---\n"
            f"{processed_body}"
        )

    def _render_classic_skill_content(
        self,
        *,
        src_file: Path,
        raw: str,
        project_root: Path,
        script_type: str,
        arg_placeholder: str,
        runtime_snapshot: CapabilitySnapshot,
    ) -> tuple[str, str, str]:
        """Return the Classic name, description and fully rendered entrypoint."""
        # Derive the skill name from the template stem
        command_name = src_file.stem  # e.g. "plan"
        skill_name = (
            "sp-teams"
            if command_name == "team"
            else f"sp-{command_name.replace('.', '-')}"
        )

        # Parse frontmatter for description
        frontmatter = self._parse_skill_frontmatter(raw)

        # Keep the original template description for ZIP parity.
        description = frontmatter.get("description", "")
        if not description:
            description = f"Spec Kit: {command_name} workflow"

        skill_content = self._render_skill_content(
            raw=raw,
            skill_name=skill_name,
            description=description,
            source=f"templates/commands/{src_file.name}",
            project_root=project_root,
            script_type=script_type,
            arg_placeholder=arg_placeholder,
            apply_invocation_conventions=True,
            template_path=src_file,
        )
        agent_name = (
            self.config.get("name", self.key.capitalize())
            if self.config
            else self.key.capitalize()
        )
        skill_content = self._append_runtime_project_cognition_gate(
            content=skill_content,
            agent_name=agent_name.replace(" CLI", ""),
            command_name=command_name,
        )
        if command_name == "implement":
            skill_content = self._append_implement_leader_gate(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
            )
        if command_name == "debug":
            skill_content = self._append_debug_leader_gate(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
            )
            skill_content = self._append_debug_routing_contract(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
                snapshot=runtime_snapshot,
            )
        if command_name == "quick":
            skill_content = self._append_quick_leader_gate(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
            )
            skill_content = self._append_quick_routing_contract(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
                snapshot=runtime_snapshot,
            )
        if command_name in self.RUNTIME_SUBAGENT_CONTRACT_COMMANDS:
            skill_content = self._append_delegation_surface_contract(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=command_name,
                snapshot=runtime_snapshot,
                heading="Subagent Dispatch Contract",
            )
            skill_content = self._append_runtime_worker_result_contract(
                content=skill_content,
                agent_name=agent_name.replace(" CLI", ""),
                command_name=command_name,
                snapshot=runtime_snapshot,
            )
        skill_content = self._append_map_subagent_capability_discovery(
            content=skill_content,
            agent_name=agent_name.replace(" CLI", ""),
            command_name=command_name,
            snapshot=runtime_snapshot,
        )
        skill_content = self._append_question_tool_preference(
            content=skill_content,
            agent_name=agent_name.replace(" CLI", ""),
            command_name=command_name,
        )
        if command_name == "specify":
            skill_content = self._append_specify_pre_analysis_protocol(
                content=skill_content,
            )
            skill_content = self._append_specify_semantic_traceability_guidance(
                content=skill_content,
            )
        if command_name == "checklist":
            skill_content = self._append_checklist_project_cognition_guidance(
                content=skill_content,
            )
        skill_content = self._append_planning_skill_cognition_refresh_guidance(
            content=skill_content,
            command_name=command_name,
        )
        from specify_cli.launcher import render_project_launcher_placeholders

        skill_content = self._transform_markdown_body(
            skill_content,
            lambda body: render_project_launcher_placeholders(
                project_root,
                body,
            ),
        )

        return skill_name, description, skill_content

    def _render_classic_openai_metadata(
        self,
        *,
        skill_name: str,
        description: str,
    ) -> str:
        display_words = [
            part.capitalize()
            for part in skill_name.removeprefix("sp-").split("-")
            if part
        ]
        display_name = f"SP {' '.join(display_words)}".strip()
        return (
            "interface:\n"
            f"  display_name: {self._quote_skill_value(display_name)}\n"
            f"  short_description: {self._quote_skill_value(description)}\n"
            f"  default_prompt: {self._quote_skill_value(f'Use ${skill_name} to run this workflow.')}\n"
            "\n"
            "policy:\n"
            "  allow_implicit_invocation: false\n"
        )

    def _command_reference_install_files(self, command_name: str) -> list[tuple[Path, Path]]:
        """Return command reference sources and their relative install paths."""
        references_dir = self.shared_command_references_dir()
        if not references_dir:
            return []
        references_root = (references_dir / command_name).resolve()
        sources = []
        for source in self.list_command_reference_templates(command_name):
            try:
                relative = source.resolve().relative_to(references_root)
            except ValueError:
                relative = Path(source.name)
            sources.append((source, relative))
        return sources

    def _copy_command_reference_sidecars(
        self,
        *,
        command_name: str,
        owner_template_raw: str,
        owner_template_path: Path,
        destination_dir: Path,
        project_root: Path,
        manifest: IntegrationManifest,
        script_type: str,
        arg_placeholder: str,
    ) -> list[Path]:
        """Render command references into a skill's ``references/`` directory."""
        created: list[Path] = []
        for src_file, relative in self._command_reference_install_files(command_name):
            dst_file = destination_dir / "references" / relative
            rendered = self.render_command_reference_content(
                src_file.read_text(encoding="utf-8"),
                owner_template_raw=owner_template_raw,
                owner_template_path=owner_template_path,
                reference_path=src_file,
                agent_name=self.key,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                project_root=project_root,
                apply_invocation_conventions=True,
            )
            created.append(
                self.write_file_and_record(
                    rendered,
                    dst_file,
                    project_root,
                    manifest,
                )
            )

        return created

    def repair_missing_classic_skill_files(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        script_type: str,
    ) -> list[Path]:
        """Restore missing manifest-owned Classic entrypoints without rewriting edits."""
        project_root_resolved = project_root.resolve()
        skills_dir = self.skills_dest(project_root_resolved, manifest)
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        restored: list[Path] = []
        runtime_snapshot: CapabilitySnapshot | None = None
        for source in self.list_command_templates():
            skill_name = (
                "sp-teams" if source.stem == "team"
                else f"sp-{source.stem.replace('.', '-')}"
            )
            skill_path = skills_dir / skill_name / "SKILL.md"
            relative = skill_path.relative_to(project_root_resolved).as_posix()
            if (
                relative not in manifest.files
                or skill_path.exists()
                or skill_path.is_symlink()
            ):
                continue
            safe_local_state_path(skill_path, root=project_root_resolved)
            if runtime_snapshot is None:
                runtime_snapshot = self.runtime_capability_snapshot()
            _, _, content = self._render_classic_skill_content(
                src_file=source,
                raw=source.read_text(encoding="utf-8"),
                project_root=project_root,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                runtime_snapshot=runtime_snapshot,
            )
            restored.append(
                self.write_file_and_record(content, skill_path, project_root, manifest)
            )
        if restored:
            previous_scope = getattr(self, "_repair_augmentation_paths", None)
            self._repair_augmentation_paths = frozenset(restored)
            try:
                self.augment_generated_skills(
                    restored, project_root, manifest, skills_dir
                )
                self.finalize_native_skill_files(
                    restored, project_root, manifest, skills_dir
                )
            finally:
                self._repair_augmentation_paths = previous_scope
        return restored

    def repair_missing_command_reference_sidecars(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        script_type: str,
    ) -> list[Path]:
        """Restore missing manifest-owned reference sidecars without overwriting edits."""
        skills_dir = self.skills_dest(project_root, manifest)
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        restored: list[Path] = []

        references_dir = self.shared_command_references_dir()
        if not references_dir:
            return restored

        project_root_resolved = project_root.resolve()
        for src_file in self.list_command_templates():
            command_name = src_file.stem
            reference_files = self.list_command_reference_templates(command_name)
            if not reference_files:
                continue
            skill_name = (
                "sp-teams"
                if command_name == "team"
                else f"sp-{command_name.replace('.', '-')}"
            )
            skill_dir = skills_dir / skill_name
            if not (skill_dir / "SKILL.md").is_file():
                continue

            owner_raw = src_file.read_text(encoding="utf-8")
            references_root = (references_dir / command_name).resolve()
            for reference_src in reference_files:
                try:
                    relative = reference_src.resolve().relative_to(references_root)
                except ValueError:
                    relative = Path(reference_src.name)
                destination = skill_dir / "references" / relative
                rel_manifest_path = (
                    destination.resolve().relative_to(project_root_resolved).as_posix()
                )
                if rel_manifest_path not in manifest.files:
                    continue
                if destination.exists():
                    continue
                rendered = self.render_command_reference_content(
                    reference_src.read_text(encoding="utf-8"),
                    owner_template_raw=owner_raw,
                    owner_template_path=src_file,
                    reference_path=reference_src,
                    agent_name=self.key,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                    project_root=project_root,
                    apply_invocation_conventions=True,
                )
                restored.append(
                    self.write_file_and_record(
                        rendered,
                        destination,
                        project_root,
                        manifest,
                    )
                )

        return restored

    def repair_missing_passive_skill_entrypoints(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        script_type: str,
    ) -> list[Path]:
        """Restore owned passive entrypoints without adding a bundle to Advanced."""
        project_root_resolved = project_root.resolve()
        skills_dir = self.skills_dest(project_root_resolved, manifest)
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        restored: list[Path] = []
        for template_dir in self.list_passive_skill_templates():
            restored.extend(
                self._copy_supporting_passive_files(
                    template_dir=template_dir,
                    destination_dir=skills_dir / template_dir.name,
                    project_root=project_root_resolved,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                    missing_only=True,
                )
            )
            destination = skills_dir / template_dir.name / "SKILL.md"
            relative = destination.relative_to(project_root_resolved).as_posix()
            if relative not in manifest.files or destination.exists() or destination.is_symlink():
                continue
            safe_local_state_path(destination, root=project_root_resolved)
            source = template_dir / "SKILL.md"
            raw = source.read_text(encoding="utf-8")
            frontmatter = self._parse_skill_frontmatter(raw)
            content = self._render_skill_content(
                raw=raw,
                skill_name=template_dir.name,
                description=frontmatter.get("description") or f"Spec Kit passive skill: {template_dir.name}",
                source=f"templates/passive-skills/{template_dir.name}/SKILL.md",
                project_root=project_root,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                template_path=source,
            )
            restored.append(self.write_file_and_record(content, destination, project_root, manifest))
        if restored:
            self.finalize_native_skill_files(restored, project_root, manifest, skills_dir)
        return restored

    def repair_runtime_assets(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        **opts: Any,
    ) -> list[Path]:
        created = self.repair_missing_classic_skill_files(
            project_root,
            manifest,
            script_type=opts.get("script_type", "sh"),
        )
        created.extend(
            self.repair_missing_command_reference_sidecars(
                project_root,
                manifest,
                script_type=opts.get("script_type", "sh"),
            )
        )
        created.extend(
            self.repair_missing_passive_skill_entrypoints(
                project_root,
                manifest,
                script_type=opts.get("script_type", "sh"),
            )
        )
        created.extend(
            self.repair_missing_advanced_skill_files(
                project_root,
                manifest,
                script_type=opts.get("script_type", "sh"),
            )
        )
        # Restored files must participate in the same project-binding pass.
        created.extend(super().repair_runtime_assets(project_root, manifest, **opts))
        return created

    def repair_missing_advanced_skill_files(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        *,
        script_type: str,
    ) -> list[Path]:
        """Restore manifest-owned SPX entrypoints and support files without overwriting edits."""
        advanced_dir = self.shared_advanced_skills_dir()
        if not advanced_dir:
            return []

        project_root_resolved = project_root.resolve()
        skills_dir = self.skills_dest(project_root_resolved, manifest)
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        restored: list[Path] = []
        runtime_snapshot: CapabilitySnapshot | None = None

        def restore_file(
            source: Path,
            destination: Path,
            *,
            render: bool,
            native_subagent_command: str | None = None,
        ) -> None:
            nonlocal runtime_snapshot
            relative = (
                destination.resolve().relative_to(project_root_resolved).as_posix()
            )
            if relative not in manifest.files or destination.exists():
                return
            destination.parent.mkdir(parents=True, exist_ok=True)
            if render:
                content = self.process_template(
                    source.read_text(encoding="utf-8"),
                    self.key,
                    script_type,
                    arg_placeholder,
                    template_path=source,
                    project_root=project_root,
                )
                content = self.render_advanced_invocations(content)
                if native_subagent_command is not None:
                    if runtime_snapshot is None:
                        runtime_snapshot = self.runtime_capability_snapshot()
                    content = self._render_advanced_native_subagent_reference(
                        content=content,
                        command_name=native_subagent_command,
                        snapshot=runtime_snapshot,
                    )
                restored.append(
                    self.write_file_and_record(
                        content,
                        destination,
                        project_root,
                        manifest,
                    )
                )
                return
            copy_managed_file(source, destination)
            self.record_file_in_manifest(destination, project_root, manifest)
            restored.append(destination)

        shared_references = sorted((advanced_dir / "_shared").glob("*.md"))
        for source in shared_references:
            restore_file(source, skills_dir / "references" / source.name, render=True)
        for template_dir in self.list_advanced_skill_templates():
            skill_dir = skills_dir / template_dir.name
            skill_path = skill_dir / "SKILL.md"
            source_path = template_dir / "SKILL.md"
            if not skill_path.is_file():
                relative = skill_path.relative_to(project_root_resolved).as_posix()
                if (
                    relative not in manifest.files
                    or skill_path.exists()
                    or skill_path.is_symlink()
                ):
                    continue
                safe_local_state_path(skill_path, root=project_root_resolved)
                raw = source_path.read_text(encoding="utf-8")
                content = self._render_advanced_skill_content(
                    source_path=source_path,
                    raw=raw,
                    project_root=project_root,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
                restored.append(
                    self.write_file_and_record(
                        content, skill_path, project_root, manifest
                    )
                )
            else:
                raw = source_path.read_text(encoding="utf-8")
            for source in sorted(template_dir.rglob("*")):
                if source.is_file() and source.name != "SKILL.md":
                    relative = source.relative_to(template_dir)
                    restore_file(
                        source,
                        skill_dir / relative,
                        render=(
                            relative.parts[0] == "references"
                            and source.suffix.lower() == ".md"
                        ),
                    )
            for source in shared_references:
                destination = skill_dir / "references" / source.name
                restore_file(
                    source,
                    destination,
                    render=True,
                    native_subagent_command=(
                        template_dir.name.removeprefix("spx-")
                        if source.name == "native-subagents.md"
                        and "references/native-subagents.md" in raw
                        else None
                    ),
                )
        if restored:
            self.finalize_native_skill_files(
                restored, project_root, manifest, skills_dir
            )
        return restored

    @staticmethod
    def _passive_support_files(template_dir: Path) -> list[Path]:
        pending = [template_dir]
        files: list[Path] = []
        while pending:
            current = pending.pop()
            for child in current.iterdir():
                if child.is_dir():
                    pending.append(child)
                elif child.is_file() and child.name != "SKILL.md":
                    files.append(child)
        return sorted(files)

    def _copy_supporting_passive_files(
        self,
        *,
        template_dir: Path,
        destination_dir: Path,
        project_root: Path,
        manifest: IntegrationManifest,
        script_type: str,
        arg_placeholder: str,
        missing_only: bool = False,
    ) -> list[Path]:
        """Install support files, rendering Markdown template contracts when present."""
        created: list[Path] = []
        for src_file in self._passive_support_files(template_dir):
            relative = src_file.relative_to(template_dir)
            dst_file = destination_dir / relative
            if missing_only:
                owned_path = dst_file.relative_to(project_root).as_posix()
                if owned_path not in manifest.files or dst_file.exists() or dst_file.is_symlink():
                    continue
                safe_local_state_path(dst_file, root=project_root)
            dst_file.parent.mkdir(parents=True, exist_ok=True)
            if src_file.suffix == ".md":
                raw = src_file.read_text(encoding="utf-8")
                if any(marker in raw for marker in ("{{specify-subcmd:", "{{invoke:", "{{spec-kit-include:")):
                    content = self.process_template(
                        raw,
                        self.key,
                        script_type,
                        arg_placeholder,
                        template_path=src_file,
                        project_root=project_root,
                    )
                    created.append(self.write_file_and_record(content, dst_file, project_root, manifest))
                    continue
            copy_managed_file(src_file, dst_file)
            self.record_file_in_manifest(dst_file, project_root, manifest)
            created.append(dst_file)
        return created

    def _render_advanced_native_subagent_reference(
        self,
        *,
        content: str,
        command_name: str,
        snapshot: CapabilitySnapshot,
    ) -> str:
        """Bind the shared Advanced delegation contract to the active tool surface."""

        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")
        marker = f"## {agent_name} Native Subagent Surface"
        if marker in content:
            return content

        descriptor = describe_delegation_surface(
            command_name=command_name,
            snapshot=snapshot,
        )
        return content + (
            "\n"
            f"{marker}\n\n"
            f"- Capability discovery: {descriptor.native_discovery_hint}\n"
            f"- Dispatch: {descriptor.native_dispatch_hint}\n"
            f"- Join: {descriptor.native_join_hint}\n"
        )

    def _render_advanced_skill_content(
        self,
        *,
        source_path: Path,
        raw: str,
        project_root: Path,
        script_type: str,
        arg_placeholder: str,
    ) -> str:
        """Render the same Advanced entrypoint for installation and missing-file repair."""
        skill_name = source_path.parent.name
        frontmatter = self._parse_skill_frontmatter(raw)
        description = frontmatter.get("description", "")
        if not description:
            description = f"Spec Kit advanced workflow: {skill_name}"

        skill_content = self._render_skill_content(
            raw=raw,
            skill_name=skill_name,
            description=description,
            source=f"templates/advanced-skills/{skill_name}/SKILL.md",
            project_root=project_root,
            script_type=script_type,
            arg_placeholder=arg_placeholder,
            apply_invocation_conventions=False,
            template_path=source_path,
        )
        skill_content = self.render_advanced_invocations(skill_content)
        if "## Document and Asset Placement" not in skill_content:
            frontmatter_text, body = self._split_frontmatter(skill_content)
            asset_contract = (
                "## Document and Asset Placement\n\n"
                "Before creating, relocating, or retaining documents, reports, media, "
                "or temporary files, read `references/asset-governance.md`. "
                "Preserve canonical owners and native source filenames; ordinary "
                "authorized tasks require no workflow activation. Verify the exact "
                "changed assets through the project-local runtime and keep unavailable "
                "checks explicit.\n\n"
            )
            skill_content = (
                f"---\n{frontmatter_text}---\n\n{asset_contract}{body.lstrip()}"
                if frontmatter_text
                else asset_contract + skill_content.lstrip()
            )
        if "## Fixed Workflow Artifact Boundary" not in skill_content:
            frontmatter_text, body = self._split_frontmatter(skill_content)
            boundary = (
                "## Fixed Workflow Artifact Boundary\n\n"
                "Before any canonical workflow artifact access, use "
                "`specify-runtime artifact show`; authorized writes use "
                "`specify-runtime artifact prepare` followed by "
                "`specify-runtime artifact submit`. Read "
                "`references/runtime-artifact-boundary.md` for the exact contract.\n\n"
            )
            if frontmatter_text:
                rendered_body = body.lstrip("\r\n")
                skill_content = (
                    f"---\n{frontmatter_text}---\n\n{boundary}{rendered_body}"
                )
            else:
                skill_content = boundary + skill_content.lstrip()
        if "## Autonomous Blocker Recovery" not in skill_content:
            frontmatter_text, body = self._split_frontmatter(skill_content)
            recovery = (
                "## Autonomous Blocker Recovery\n\n"
                "Read `references/autonomous-blocker-recovery.md` whenever "
                "a prerequisite, tool, delegation, validation, or runtime gate "
                "fails, before interpreting any local stop/blocked/escalation "
                "instruction as a terminal exit. Diagnose, repair, and resume "
                "inside this invocation while preserving owner, authorization, "
                "read-only boundaries, and independent acceptance. Honor the "
                "user's verification budget.\n\n"
            )
            skill_content = (
                f"---\n{frontmatter_text}---\n\n{recovery}{body.lstrip()}"
                if frontmatter_text
                else recovery + skill_content.lstrip()
            )
        if "## Blocked Exit Contract" not in skill_content:
            frontmatter_text, body = self._split_frontmatter(skill_content)
            blocked_exit = (
                "## Blocked Exit Contract\n\n"
                "Read `references/blocker-resolution.md` before any blocked "
                "exit. Keep agent-owned and agent-capable diagnosis, repair, "
                "retry, redispatch, and exact resume actions inside the current "
                "workflow; never transfer lifecycle repair or command "
                "reconstruction to the user. Pause for a Human Action Guide "
                "only at a genuine authority, credential, protected-system, "
                "physical-access, destructive-confirmation, or subjective "
                "review boundary.\n\n"
            )
            if frontmatter_text:
                rendered_body = body.lstrip("\r\n")
                skill_content = (
                    f"---\n{frontmatter_text}---\n\n"
                    f"{blocked_exit}{rendered_body}"
                )
            else:
                skill_content = blocked_exit + skill_content.lstrip()
        from specify_cli.launcher import render_project_launcher_placeholders

        return self._transform_markdown_body(
            skill_content,
            lambda body: render_project_launcher_placeholders(project_root, body),
        )

    def _install_advanced_skills(
        self,
        *,
        project_root: Path,
        manifest: IntegrationManifest,
        script_type: str,
        arg_placeholder: str,
    ) -> list[Path]:
        """Install the advanced prompt profile without classic augmentation."""
        skills_dir = self.skills_dest(project_root, manifest).resolve()
        project_root_resolved = project_root.resolve()
        skills_prefix = skills_dir.relative_to(project_root_resolved).as_posix().rstrip("/")
        advanced_prefix = skills_prefix + "/spx-"
        shared_reference_prefix = skills_prefix + "/references/"
        previous_advanced_files = {
            relative
            for relative in manifest.files
            if relative.startswith((advanced_prefix, shared_reference_prefix))
        }
        advanced_dir = self.shared_advanced_skills_dir()
        shared_references = (
            sorted((advanced_dir / "_shared").glob("*.md")) if advanced_dir else []
        )
        runtime_snapshot: CapabilitySnapshot | None = None
        created: list[Path] = []
        for shared_reference in shared_references:
            reference_content = self.process_template(
                shared_reference.read_text(encoding="utf-8"),
                self.key,
                script_type,
                arg_placeholder,
                template_path=shared_reference,
                project_root=project_root,
            )
            reference_content = self.render_advanced_invocations(reference_content)
            created.append(
                self.write_file_and_record(
                    reference_content,
                    skills_dir / "references" / shared_reference.name,
                    project_root,
                    manifest,
                )
            )
        for template_dir in self.list_advanced_skill_templates():
            source_path = template_dir / "SKILL.md"
            raw = source_path.read_text(encoding="utf-8")
            skill_name = template_dir.name
            skill_content = self._render_advanced_skill_content(
                source_path=source_path,
                raw=raw,
                project_root=project_root,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
            )
            skill_dir = skills_dir / skill_name
            created.append(
                self.write_file_and_record(
                    skill_content,
                    skill_dir / "SKILL.md",
                    project_root,
                    manifest,
                )
            )
            for support_file in sorted(template_dir.rglob("*")):
                if not support_file.is_file() or support_file.name == "SKILL.md":
                    continue
                relative = support_file.relative_to(template_dir)
                destination = skill_dir / relative
                destination.parent.mkdir(parents=True, exist_ok=True)
                if (
                    relative.parts[0] == "references"
                    and support_file.suffix.lower() == ".md"
                ):
                    support_content = self.process_template(
                        support_file.read_text(encoding="utf-8"),
                        self.key,
                        script_type,
                        arg_placeholder,
                        template_path=support_file,
                        project_root=project_root,
                    )
                    support_content = self.render_advanced_invocations(support_content)
                    created.append(
                        self.write_file_and_record(
                            support_content,
                            destination,
                            project_root,
                            manifest,
                        )
                    )
                    continue
                copy_managed_file(support_file, destination)
                self.record_file_in_manifest(destination, project_root, manifest)
                created.append(destination)
            for shared_reference in shared_references:
                reference_content = self.process_template(
                    shared_reference.read_text(encoding="utf-8"),
                    self.key,
                    script_type,
                    arg_placeholder,
                    template_path=shared_reference,
                    project_root=project_root,
                )
                reference_content = self.render_advanced_invocations(reference_content)
                if (
                    shared_reference.name == "native-subagents.md"
                    and "references/native-subagents.md" in raw
                ):
                    if runtime_snapshot is None:
                        runtime_snapshot = self.runtime_capability_snapshot()
                    reference_content = self._render_advanced_native_subagent_reference(
                        content=reference_content,
                        command_name=skill_name.removeprefix("spx-"),
                        snapshot=runtime_snapshot,
                    )
                created.append(
                    self.write_file_and_record(
                        reference_content,
                        skill_dir / "references" / shared_reference.name,
                        project_root,
                        manifest,
                    )
                )
        expected_advanced_files = {
            path.resolve().relative_to(project_root_resolved).as_posix()
            for path in created
        }
        # Shared references also have a top-level copy. Retire renamed sources
        # there as well as in each skill, preserving locally modified files.
        for relative in sorted(previous_advanced_files - expected_advanced_files):
            manifest.remove_file_if_unmodified(relative)
        return created

    def setup(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        """Install command templates as agent skills.

        Creates ``sp-<name>/SKILL.md`` for each shared command
        template.  Each SKILL.md has normalised frontmatter containing
        ``name``, ``description``, ``compatibility``, and ``metadata``.
        """
        from .skill_layout import skill_layout_lock

        if self.reads_shared_project_skills:
            with skill_layout_lock(project_root):
                if not opts.get("reconcile_install"):
                    return self._install_skill_profile(project_root, manifest, parsed_options, **opts)
                previous_files = manifest.files
                try:
                    created = self._install_skill_profile(project_root, manifest, parsed_options, **opts)
                except (Exception, KeyboardInterrupt) as error:
                    # Keep ownership of writes that already succeeded, or the
                    # next init would mistake them for user edits or foreign files.
                    if manifest.files != previous_files:
                        try:
                            manifest.save()
                        except Exception as checkpoint_error:
                            raise RuntimeError(
                                f"{error}; unable to record partial installation: {checkpoint_error}"
                            ) from error
                    raise
                manifest.save()
                return created
        return self._install_skill_profile(project_root, manifest, parsed_options, **opts)

    def _install_skill_profile(
        self,
        project_root: Path,
        manifest: IntegrationManifest,
        parsed_options: dict[str, Any] | None,
        **opts: Any,
    ) -> list[Path]:
        profile = self.workflow_profile(parsed_options)
        templates = self.list_command_templates()
        passive_templates = self.list_passive_skill_templates()
        advanced_templates = self.list_advanced_skill_templates()
        if profile == "advanced":
            templates = [
                template
                for template in templates
                if template.stem in self.ADVANCED_CLASSIC_COMPANION_COMMANDS
            ]
            passive_templates = []
        if not templates and not passive_templates:
            if profile != "advanced" or not advanced_templates:
                return []

        project_root_resolved = project_root.resolve()
        if manifest.project_root != project_root_resolved:
            raise ValueError(
                f"manifest.project_root ({manifest.project_root}) does not match "
                f"project_root ({project_root_resolved})"
            )

        skills_dir, skipped_passive = self.prepare_skill_install(project_root, manifest, parsed_options)
        skills_dir = skills_dir.resolve()
        try:
            skills_dir.relative_to(project_root_resolved)
        except ValueError as exc:
            raise ValueError(
                f"Skills destination {skills_dir} escapes "
                f"project root {project_root_resolved}"
            ) from exc

        self.remove_retired_passive_skills(project_root, manifest, skills_dir)
        self.remove_retired_workflow_skills(project_root, manifest, skills_dir)
        if skipped_passive:
            logging.getLogger(__name__).warning(
                "Kept existing skills; skipped only the bundled passive copies:\n%s",
                "\n".join(f"  {name}: {reason}" for name, reason in sorted(skipped_passive.items())),
            )

        script_type = opts.get("script_type", "sh")
        arg_placeholder = (
            self.registrar_config.get("args", "$ARGUMENTS")
            if self.registrar_config
            else "$ARGUMENTS"
        )
        runtime_snapshot = self.runtime_capability_snapshot()
        created: list[Path] = []

        if profile == "advanced":
            created.extend(
                self._install_advanced_skills(
                    project_root=project_root,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
            )

        for src_file in templates:
            raw = src_file.read_text(encoding="utf-8")

            command_name = src_file.stem
            skill_name, description, skill_content = self._render_classic_skill_content(
                src_file=src_file,
                raw=raw,
                project_root=project_root,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                runtime_snapshot=runtime_snapshot,
            )

            # Write sp-<name>/SKILL.md
            skill_dir = skills_dir / skill_name
            skill_file = skill_dir / "SKILL.md"
            dst = self.write_file_and_record(
                skill_content, skill_file, project_root, manifest
            )
            created.append(dst)
            openai_metadata = self._render_classic_openai_metadata(
                skill_name=skill_name,
                description=description,
            )
            created.append(
                self.write_file_and_record(
                    openai_metadata,
                    skill_dir / "agents" / "openai.yaml",
                    project_root,
                    manifest,
                )
            )
            created.extend(
                self._copy_command_reference_sidecars(
                    command_name=command_name,
                    owner_template_raw=raw,
                    owner_template_path=src_file,
                    destination_dir=skill_dir,
                    project_root=project_root,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
            )

        for template_dir in passive_templates:
            if template_dir.name in skipped_passive:
                continue
            raw = (template_dir / "SKILL.md").read_text(encoding="utf-8")
            skill_name = template_dir.name
            frontmatter = self._parse_skill_frontmatter(raw)
            description = frontmatter.get("description", "")
            if not description:
                description = f"Spec Kit passive skill: {skill_name}"

            skill_content = self._render_skill_content(
                raw=raw,
                skill_name=skill_name,
                description=description,
                source=f"templates/passive-skills/{skill_name}/SKILL.md",
                project_root=project_root,
                script_type=script_type,
                arg_placeholder=arg_placeholder,
                apply_invocation_conventions=False,
                template_path=template_dir / "SKILL.md",
            )
            skill_dir = skills_dir / skill_name
            skill_file = skill_dir / "SKILL.md"
            dst = self.write_file_and_record(
                skill_content, skill_file, project_root, manifest
            )
            created.append(dst)
            created.extend(
                self._copy_supporting_passive_files(
                    template_dir=template_dir,
                    destination_dir=skill_dir,
                    project_root=project_root,
                    manifest=manifest,
                    script_type=script_type,
                    arg_placeholder=arg_placeholder,
                )
            )

        previous_scope = getattr(self, "_repair_augmentation_paths", None)
        self._repair_augmentation_paths = frozenset(created)
        try:
            self.augment_generated_skills(created, project_root, manifest, skills_dir)
        finally:
            self._repair_augmentation_paths = previous_scope
        created.extend(self.install_scripts(
            project_root, manifest,
            preserve_modified=bool(opts.get("reconcile_install")),
        ))
        return created

    def finalize_native_skill_files(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        skills_dir: Path,
    ) -> None:
        """Finalize native metadata/contracts only for the supplied generated files."""
        return None

    def augment_generated_skills(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        skills_dir: Path,
    ) -> None:
        """Hook for integration-specific post-processing of generated skills."""
        return None

    def _augment_shared_skill(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        skill_path: Path,
        marker: str,
        addendum: str,
    ) -> None:
        """Append an integration-specific addendum to a shared skill if it matches the marker."""
        if not self._can_augment_generated_file(skill_path, project_root):
            return
        content = skill_path.read_text(encoding="utf-8")
        if marker in content:
            return
        self._write_augmented_skill(
            content + addendum, skill_path, project_root, manifest
        )

    def _write_augmented_skill(
        self,
        content: str,
        skill_path: Path,
        project_root: Path,
        manifest: IntegrationManifest,
    ) -> None:
        """Write a post-processed skill after resolving launcher placeholders."""

        from specify_cli.launcher import render_project_launcher_placeholders

        repair_scope = getattr(self, "_repair_augmentation_paths", None)
        if repair_scope is not None:
            if skill_path not in repair_scope:
                return
            safe_local_state_path(skill_path, root=project_root.resolve())
        rendered = self._transform_markdown_body(
            content,
            lambda body: render_project_launcher_placeholders(
                project_root,
                body,
            ),
        )
        self.write_file_and_record(rendered, skill_path, project_root, manifest)

    def _augment_implement_skill(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        implement_skill: Path,
        snapshot: CapabilitySnapshot | None = None,
    ) -> None:
        """Inject the adaptive leader/worker routing contract into the implement skill."""
        if not self._can_augment_generated_file(implement_skill, project_root):
            return

        content = implement_skill.read_text(encoding="utf-8")
        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")

        content = self._append_runtime_project_cognition_gate(
            content=content,
            agent_name=agent_name,
            command_name="implement",
        )

        content = self._append_implement_leader_gate(
            content=content,
            agent_name=agent_name,
        )

        descriptor = (
            describe_delegation_surface(
                command_name="implement",
                snapshot=snapshot,
            )
            if snapshot is not None
            else None
        )
        if descriptor is None:
            native_lifecycle = (
                "- Discover the active integration's native subagent dispatch and "
                "join operations before recording a capability blocker.\n"
                "- Dispatch validated isolated lanes with the shared worker packet "
                "and rejoin through the active integration's native result surface.\n"
            )
        else:
            native_lifecycle = (
                f"- Native capability discovery: {descriptor.native_discovery_hint}\n"
                f"- Native dispatch: {descriptor.native_dispatch_hint}\n"
                f"- Native join: {descriptor.native_join_hint}\n"
            )

        marker = f"## {agent_name} Adaptive Execution"
        if marker not in content:
            addendum = (
                "\n"
                f"## {agent_name} Adaptive Execution\n\n"
                f"When running `sp-implement` in {agent_name}, choose the lightest safe route for the current ready task.\n"
                "\n"
                "**Route Scenarios**:\n"
                "1. **Leader-direct**: one small or tightly coupled task, no useful parallel lane, bounded write scope, and no high-risk review trigger.\n"
                "2. **One delegated lane**: one independent bounded task whose specialist focus or context isolation materially improves quality. Compile one packet just in time, then use `one-subagent`.\n"
                "3. **Parallel delegated lanes**: multiple ready tasks with exact isolated write sets and a defined join validation. Compile only the selected packets, then use `parallel-subagents`.\n"
                "4. **Durable team state**: use `managed-team` only when coordination must outlive one in-session wave.\n"
                "5. **Blocked**: if the selected safe route is unavailable and leader-direct is not independently safe, record the blocker and recovery instead of forcing execution.\n"
                "\n"
                "For delegated waves:\n"
                f"- Use {agent_name}'s `native-subagents` lifecycle when available; prefer `execution_surface: native-subagents` when the current runtime supports it.\n"
                "- Fixed runtime budget: `max_parallel_subagents = 4` (at most four validated isolated lanes).\n"
                "- Prefer parallel only for multiple validated lanes with isolated write sets and an explicit join point.\n"
                f"{native_lifecycle}"
                "- Launch the selected parallel wave before waiting; never merge lanes with overlapping writes merely to fill capacity.\n"
                "- Re-check route safety after drift, dispatch failure, and every join. Run event-triggered review when the recorded review triggers fire.\n"
                "- Continue automatically from the smallest ready task until the confirmed scope is complete or genuinely blocked.\n"
            )
            content += addendum

        if snapshot is not None:
            content = self._append_delegation_surface_contract(
                content=content,
                agent_name=agent_name,
                command_name="implement",
                snapshot=snapshot,
                heading="Subagent Dispatch Contract",
            )

        self._write_augmented_skill(content, implement_skill, project_root, manifest)

    def _augment_debug_skill(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        debug_skill: Path,
        snapshot: CapabilitySnapshot | None = None,
    ) -> None:
        """Inject Leader Gate, Think Subagent Dispatch, and evidence collection guidance into the debug skill."""
        if not self._can_augment_generated_file(debug_skill, project_root):
            return

        content = debug_skill.read_text(encoding="utf-8")
        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")
        dispatch_tool, join_tool = self.native_dispatch_join_tools(snapshot)

        content = self._append_runtime_project_cognition_gate(
            content=content,
            agent_name=agent_name,
            command_name="debug",
        )

        gate_marker = f"## {agent_name} Leader Gate"
        if gate_marker not in content:
            gate_addendum = (
                "\n"
                f"## {agent_name} Leader Gate\n\n"
                f"When running `sp-debug` in {agent_name}, you are the **leader**, not a freeform debugger.\n"
                "\n"
                f"{self._project_cognition_query_gate_line(command_name='debug', command_step='before any investigation or fixes')}\n"
                "\n"
                "Before applying fixes or running investigation actions:\n"
                "- Query the current debug session through `specify-runtime artifact show`, then choose `execution_model: leader-inline | subagent-assisted | blocked` from the investigation shape.\n"
                "- Use `leader-inline` for a small focused investigation with one short evidence chain.\n"
                "- Use `subagent-assisted` when there are two or more independent evidence-gathering lanes, broad surface area, or meaningful parallelism.\n"
                "- If the next step is unsafe, unavailable, or unpacketizable, persist `subagent-blocked`, `execution_surface: none`, and a concrete `blocked_reason` through a fresh `specify-runtime artifact patch` lease before stopping.\n"
                f"- Use `{join_tool}` at the investigation join point and integrate returned results. {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
                "\n"
                "**Hard rule:** During `investigating`, the leader must not let subagents mutate the debug file, declare the root cause final, or advance the session state.\n"
            )
            if "## Session Lifecycle" in content:
                content = content.replace(
                    "## Session Lifecycle", gate_addendum + "\n## Session Lifecycle", 1
                )
            else:
                content += gate_addendum

        think_gate_marker = f"## {agent_name} Deep Debug Intake Dispatch"
        if think_gate_marker not in content:
            think_addendum = (
                "\n"
                f"## {agent_name} Deep Debug Intake Dispatch\n\n"
                f"When running `sp-debug` in {agent_name}, the leader schedules intake from the current "
                "project cognition compass packet and permitted report context. Use accepted "
                "`map-backed-minimum-intake` when sufficient, preserving its primary and contrarian "
                "candidates, transition memo and log plan. Do not impose deep-only fields on it.\n"
                "- When cognition is missing, ambiguous, stale or insufficient, compile a bounded Stage 1A "
                "causal-map assignment from the report, allowed context, explicit unknowns and falsifiers.\n"
                f"- Dispatch via `{dispatch_tool}` and join via `{join_tool}`, or record an authorized "
                "leader fallback. Intake workers do not read source/log/test evidence or run commands.\n"
                "- Inspect actual returned fields and family/falsifier coverage before accepting Stage 1A. "
                "Persist accepted causal_map and causal_map_completed through fresh artifact leases.\n"
                "- Stage 1B depends on accepted Stage 1A. Compile its investigation/log contract assignment "
                "with exact accepted inputs, then inspect and persist observer framing, transition memo, "
                "investigation contract and log plan before evidence investigation.\n"
                "- Native tools execute work; Go artifact operations own state. Do not wait for an assumed "
                "graph-engine callback or invoke a Python debug workflow.\n"
                "- Read-only evidence follows accepted framing. Repair writes require exact approved "
                "evidence-backed-repair authority and fresh execution guards.\n"
            )
            content = content.replace(
                "**Hard rule:** During `investigating`",
                think_addendum + "\n**Hard rule:** During `investigating`",
                1,
            )

        marker = f"## {agent_name} Subagent Evidence Collection"
        if marker in content:
            return

        addendum = (
            "\n"
            f"## {agent_name} Subagent Evidence Collection\n\n"
            f"When running `sp-debug` in {agent_name}, choose leader-inline or subagent-assisted evidence collection from the investigation shape.\n"
            "- Execution model: `leader-inline | subagent-assisted | blocked`.\n"
            "- Dispatch shape: `leader-inline`, `one-subagent`, `parallel-subagents`, or `subagent-blocked`.\n"
            "- Execution surface: `leader-inline`, `native-subagents`, or `none`.\n"
            "- Small focused investigation -> `leader-inline`.\n"
            "- One safe isolated evidence lane -> `one-subagent` when the current runtime supports it safely.\n"
            "- Two or more independent evidence lanes -> `parallel-subagents` when the current runtime supports it safely.\n"
            "- Unsafe, unavailable, or unpacketizable next step -> persist `subagent-blocked`, `execution_surface: none`, and `blocked_reason` through a fresh `specify-runtime artifact patch` lease.\n"
            f"- If there are two or more independent evidence-gathering lanes, dispatch subagents through `{dispatch_tool}` instead of doing manual sequential investigation.\n"
            "- Suitable subagent tasks include running targeted tests or repro commands, collecting logs and exit codes, searching for error text, tracing isolated code paths, and gathering evidence after diagnostic logging has been added.\n"
            "- Query `diagnostic_profile` through `specify-runtime artifact show` before choosing subagent lanes.\n"
            "- The leader **MUST** replace the debug session's `Current Focus` through a fresh `specify-runtime artifact patch --section` lease before dispatching subagents and treat subagent work as evidence collection for the current hypothesis.\n"
            "- The think-subagent output is an investigation contract, not advisory prose.\n"
            "- The investigating stage must consume the candidate queue and primary candidate before freeform fixes begin.\n"
            "- After two automated verification failures, persist root-cause mode through a fresh `specify-runtime artifact patch` lease and stop layering point fixes.\n"
            "- Do not close the session until nearest-neighbor related risk targets have been reviewed.\n"
            "- Subagents must return facts, command results, and observations; they must not update the debug file, declare the root cause final, or transition the session state.\n"
            "- Wait for every subagent's structured handoff before accepting the join point or changing the investigation stage.\n"
            "- Wait for every delegated lane's structured handoff before accepting the join point or changing the investigation stage.\n"
            "- Do not treat an idle subagent as done work; idle without a consumed handoff means the evidence lane is still unresolved.\n"
            "- For healthy lanes, wait for their handoff. A crashed, timed-out or unsafe worker may be cancelled through its native owner without waiting for a missing handoff. Cancellation is not task acceptance: preserve partial evidence and owned resource identities, confirm quiescence before redispatch, and do not broadly kill other processes.\n"
            f"- Use `{join_tool}` only after the current investigation fan-out reaches its join point.\n"
            f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            "- Do not resolve the session directly from successful automated verification. Successful automated verification must hand off into formal human verification.\n"
            "- If human feedback reports another problem, classify it as `same_issue`, `derived_issue`, or `unrelated_issue` and persist the classification through a fresh `specify-runtime artifact patch` lease.\n"
            "- Default to `same_issue` unless strong evidence proves the other classes.\n"
            "- Keep fixing, agent verification, `awaiting_human_verify`, and final session resolution on the leader path.\n"
        )

        content = content + addendum
        if snapshot is not None:
            content = self._append_delegation_surface_contract(
                content=content,
                agent_name=agent_name,
                command_name="debug",
                snapshot=snapshot,
                heading="Subagent Dispatch Contract",
            )

        self._write_augmented_skill(content, debug_skill, project_root, manifest)

    def _augment_quick_skill(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        quick_skill: Path,
        snapshot: CapabilitySnapshot | None = None,
    ) -> None:
        """Inject Leader Gate and delegation guidance into the quick-task skill."""
        if not self._can_augment_generated_file(quick_skill, project_root):
            return

        content = quick_skill.read_text(encoding="utf-8")
        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")
        dispatch_tool, join_tool = self.native_dispatch_join_tools(snapshot)

        content = self._append_runtime_project_cognition_gate(
            content=content,
            agent_name=agent_name,
            command_name="quick",
        )

        gate_marker = f"## {agent_name} Leader Gate"
        if gate_marker not in content:
            gate_addendum = (
                "\n"
                f"## {agent_name} Leader Gate\n\n"
                f"When running `sp-quick` in {agent_name}, you are the **leader**, not the concrete implementer.\n"
                "\n"
                f"{self._project_cognition_query_gate_line(command_name='quick', command_step='before repository analysis or implementation')}\n"
                "\n"
                "### Hard Q Loop (mandatory; do not skip)\n"
                "For every in-progress `Qn` after checkpoint confirmation:\n"
                "1. `quick packet-compile --item Qn`\n"
                "2. `quick item-start --item Qn` (`requires_worker: true`)\n"
                f"3. `{dispatch_tool}` for that Qn write scope (**required**; no Edit/Write first)\n"
                f"4. `{join_tool}` / wait\n"
                "5. `result submit --command quick --workspace .planning/quick/<id>-<slug> --lane-id Qn --result-json <inline-json|@path|->`\n"
                "6. `quick item-accept --item Qn --evidence '...'` (runtime requires matching worker result)\n"
                "7. Only then start the next Q\n"
                "\n"
                "Keep small result payloads inline, send large model-authored JSON through stdin, "
                "and reserve `@path` for an existing runtime-owned or registered project artifact. "
                "Never create a temporary result file merely for transport.\n"
                "\n"
                "**Forbidden after item-start / before item-accept:** Leader Edit/Write of that item's `write_scope`.\n"
                "**Illegal leader-inline excuses:** docs-only, few files, serial Q order, save time.\n"
                "**Legal leader-inline only via:** `quick allow-inline --item Qn --reason \"spawn_failed: ...\"` after real spawn/tool failure "
                "(runtime rejects soft reasons).\n"
                "\n"
                "Before code edits, test edits, or implementation commands:\n"
                "- Query `.specify/memory/constitution.md` first through `specify-runtime artifact show` if it exists.\n"
                "- Create a new quick-task `STATUS.md` only through `specify-runtime artifact scaffold --kind quick-status`, or resume it through targeted `artifact show` calls.\n"
                "- If `understanding_confirmed` is not `true`, stage the runtime Decision Checkpoint with `specify-runtime quick checkpoint-stage`, show `--view decision` and `--view delivery`, and wait for user confirmation (or inherit a discussion digest with no semantic delta) before implementation work.\n"
                "- The user-facing surface is the runtime Decision Checkpoint plus Delivery Map/Pulse, not a freeform two-column approval table. Confirm only user-owned goal, visible result, scope, stable Q1/Q2 deliverables, product-level dependencies, per-item acceptance, risks, and reconfirmation trigger. Delivery Map waves, subagents, file splits, and test order stay agent-owned and never enter `confirmation_digest`. For applicable UI work, include `ui_confirmation` and ask once for both decisions.\n"
                "- Do not proceed to code edits, broad repository analysis, delegation, or validation commands until `understanding_confirmed: true` has been set by `quick checkpoint-confirm` / inherited stage (or an equivalent leased frontmatter patch).\n"
                "- After understanding is confirmed, run the Hard Q Loop for each Q item. Runtime rejects dependent starts before prerequisites are accepted and rejects `item-accept` without a worker result.\n"
                "- Dispatch `one-subagent` for serial/shared write scopes; `parallel-subagents` only for isolated write sets.\n"
                f"- Use `native-subagents` through `{dispatch_tool}` before considering any fallback path.\n"
                f"- Use `{join_tool}` only at the current join point and integrate returned results. {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
                "- Wait for every subagent's structured handoff before accepting the join point, closing the batch, or declaring completion.\n"
                "- Do not treat an idle subagent as done work; idle without a consumed handoff means the result channel is still unresolved.\n"
                "- Do not interrupt or shut down subagent work before the handoff has been returned inline, submitted through its runtime result owner, or explicitly reported as `BLOCKED` or `NEEDS_CONTEXT`.\n"
                "- Use `managed-team` only when durable team state is needed beyond one in-session subagent burst.\n"
                "- Use `subagent-blocked` when the selected native lane cannot proceed and no authorized safe route remains; do not require or invoke `managed-team`/`sp-teams` unless durable execution was explicitly selected.\n"
                "- When `subagent-blocked` is used, you **MUST** run `quick allow-inline` with a concrete spawn/tool reason before any leader write_scope edit.\n"
                "\n"
                "**Hard rule:** The leader must keep scope control, strategy selection, join-point handling, validation, summary ownership, and `STATUS.md` accuracy while subagent execution is active.\n"
            )
            if "## Process" in content:
                content = content.replace(
                    "## Process", gate_addendum + "\n## Process", 1
                )
            else:
                content += gate_addendum

        marker = f"## {agent_name} Quick-Task Subagent Execution"
        if marker in content:
            if snapshot is not None:
                content = self._append_delegation_surface_contract(
                    content=content,
                    agent_name=agent_name,
                    command_name="quick",
                    snapshot=snapshot,
                    heading="Subagent Dispatch Contract",
                )
            self._write_augmented_skill(content, quick_skill, project_root, manifest)
            return

        addendum = (
            "\n"
            f"## {agent_name} Quick-Task Subagent Execution\n\n"
            f"When running `sp-quick` in {agent_name}, start execution routing only after targeted `specify-runtime artifact show` reports that CLI-owned `STATUS.md` has `understanding_confirmed: true`.\n"
            "- Decision Checkpoint: before dispatch, stage/show the runtime Decision Checkpoint and Delivery Map (`quick checkpoint-stage` / `checkpoint-show`). Confirm only user-owned Q1/Q2 deliverables, dependencies, and acceptance; never ask users to approve subagent/batch/file choreography.\n"
            "- Hard order per Q: `packet-compile` → `item-start` → "
            f"`{dispatch_tool}` → `{join_tool}` → `result submit --lane-id Qn` → `item-accept`.\n"
            "- Runtime refuses `item-accept` without a matching worker result (or prior `quick allow-inline`).\n"
            "- Docs-only, few files, serial Q order, and time-saving do **not** authorize leader-inline.\n"
            "- Dispatch `one-subagent` or `parallel-subagents` only after the Decision Checkpoint is confirmed or inherited.\n"
            "- Use `subagent-blocked` when the selected native lane cannot proceed and no authorized safe route remains; do not require or invoke `managed-team`/`sp-teams` unless durable execution was explicitly selected. Run `quick allow-inline --reason` before any leader write_scope edit.\n"
            f"- Use `{dispatch_tool}` for every substantive Q write_scope lane.\n"
            "- Once the first lane is chosen, dispatch it before any leader write_scope Edit/Write.\n"
            "- If multiple safe subagent lanes exist and they materially improve throughput, dispatch them in parallel.\n"
            f"- Use `{join_tool}` only at the documented join point for the current quick-task batch.\n"
            f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            "- Keep `.planning/quick/<id>-<slug>/STATUS.md` as the leader-owned source of truth.\n"
            "- Subagents may return evidence, patches, and verification output, but they must not become the authority for resume state; the leader patches `STATUS.md` through fresh `specify-runtime artifact patch` leases before and after each join point.\n"
            f"- Decision order for {agent_name} `sp-quick`: mandatory packetized subagents → audited `allow-inline` only on spawn/tool failure → never silent leader-inline.\n"
            "- Require a validated `WorkerTaskPacket` (via `packet-compile`) before every Q dispatch.\n"
            "- Re-check strategy after every join point and continue automatically until the quick task is complete or blocked.\n"
        )

        content = content + addendum
        if snapshot is not None:
            content = self._append_delegation_surface_contract(
                content=content,
                agent_name=agent_name,
                command_name="quick",
                snapshot=snapshot,
                heading="Subagent Dispatch Contract",
            )

        self._write_augmented_skill(content, quick_skill, project_root, manifest)

    def _augment_implement_teams_result_contract(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        implement_teams_skill: Path,
        snapshot: CapabilitySnapshot,
    ) -> None:
        """Append the shared implement result contract to a teams-backed skill."""
        if not self._can_augment_generated_file(implement_teams_skill, project_root):
            return

        content = implement_teams_skill.read_text(encoding="utf-8")
        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")
        content = self._append_runtime_worker_result_contract(
            content=content,
            agent_name=agent_name,
            command_name="implement",
            snapshot=snapshot,
        )
        self._write_augmented_skill(
            content, implement_teams_skill, project_root, manifest
        )

    def _augment_implement_teams_shared_contract(
        self,
        created: list[Path],
        project_root: Path,
        manifest: IntegrationManifest,
        implement_teams_skill: Path,
        *,
        canonical_command: str,
        teams_command: str,
        backend_label: str,
    ) -> None:
        """Append the shared sp-implement contract to a teams-backed skill."""
        if not self._can_augment_generated_file(implement_teams_skill, project_root):
            return

        content = implement_teams_skill.read_text(encoding="utf-8")
        marker = f"## Shared Contract With `{canonical_command}`"
        if marker in content:
            return

        addendum = (
            "\n"
            f"## Shared Contract With `{canonical_command}`\n\n"
            f"`{canonical_command}` remains the canonical implementation workflow. "
            f"`{teams_command}` is the same execution contract with the concrete team-managed work pinned to {backend_label}.\n\n"
            f"When you use `{teams_command}`, keep the same leader-owned execution semantics that `{canonical_command}` requires:\n\n"
            "1. keep canonical task status, compact execution state, and one lifecycle record per executed task aligned\n"
            "2. compile and validate a `WorkerTaskPacket` just in time before assigning each team-managed execution task\n"
            "3. for implementation-oriented teams flows, preserve the user-visible fields `execution_model`, `dispatch_shape`, and `execution_surface`\n"
            "4. preserve explicit join behavior, blocker/recovery reporting, event-triggered review, and completion checks\n"
            "5. preserve the team result contract and CLI-owned result submission channel\n"
            "6. preserve final-completion truthfulness: do not describe `core implementation complete`, `implementation complete`, or `ready for integration testing` as overall feature completion while required E2E, Polish, documentation, quickstart, or validation work remains\n\n"
            "Every team-managed task in the teams-backed flow must still behave like an explicit execution packet, not a chat-only summary. Preserve these fields whenever the backend exposes task records, mailbox messages, or equivalent runtime-managed assignments:\n\n"
            "1. task id and subject\n"
            "2. write set and shared surfaces\n"
            "3. required references and forbidden drift\n"
            "4. explicit verification command or acceptance check\n"
            "5. exact runtime-owned result-submission owner and required runtime identifiers\n"
            "6. completion-handoff protocol covering start, blocker, and final completion evidence\n"
            "7. platform guardrails such as supported platforms, conditional compilation requirements, or other environment-sensitive constraints\n\n"
            f"Before {backend_label} starts concrete work, ensure the current ready batch is prepared the same way `{canonical_command}` would prepare it:\n\n"
            "1. the current batch is recorded in canonical task and compact execution state\n"
            "2. each team-managed task has a validated `WorkerTaskPacket`\n"
            "3. join point expectations and result handoff expectations are explicit\n"
            "4. the team-managed lane cannot be treated as complete from a status flip alone; the leader still needs the promised completion handoff or result evidence\n\n"
            "Before assigning team-managed work, preserve the same project cognition compass contract that `sp-implement` uses:\n\n"
            "1. " + self._project_cognition_query_gate_line(command_name="implement", command_step="before assigning team-managed work") + " Include the verified capsule or fresh packet in the execution context bundle.\n"
            f"2. {EPISTEMIC_CONTRACT_GUIDANCE} Carry `epistemic_contract` in every teammate context packet.\n"
            "3. read top-level `minimal_live_reads` first, then use lane-level `first_pass_paths` reasons, evidence hints, `verification_hints`, `followup_surfaces`, and `before_fix_claim` checks\n"
            "4. preserve `coverage_diagnostics` as confidence and closeout signals, not route candidates\n"
            "5. treat `expansion_ref` as a normal continuation path and run `{{specify-subcmd:specify-runtime cognition expand --id <id> --section <section> --format json}}` only when coverage state or live evidence requires more map detail\n"
            "6. do not infer final edit scope from `minimal_live_reads` or `first_pass_paths`; carry them as advisory first-pass evidence routes in every teammate context packet\n"
            "7. use the advanced `lexicon -> semantic_intake -> query` path only when explicit concept decisions are needed or coverage cannot be resolved from the default compass packet\n"
            "8. in that precision escalation, normalize user input and write a `semantic_intake` object with `workflow_intent`, `normalized_query`, `intent_facets`, `negative_constraints`, `alias_interpretations`, and `open_semantic_questions`\n"
            "9. treat `agent_normalization.required=true` as a non-intelligent CLI reminder to write `semantic_intake` from the alias catalog (raw lexicon ranking is only a bootstrap; action: write_semantic_intake_from_alias_catalog); if `agent_normalization` is omitted, treat it as `required=false`, not as proof that raw lexical ranking is authoritative\n"
            "10. keep CJK or mixed CJK/ASCII input in agent-owned normalization even when positive raw lexical matches exist because embedded project tokens do not translate the surrounding user language; the agent still owns translation and `agent_normalization` is advisory guidance, not a route decision\n"
            '11. keep `alias_interpretations` object-shaped, for example `{"alias": "<user term>", "meaning": "<project term>", "confidence": "medium"}`, never as a string array\n'
            "12. treat `query` as an exact-binding consumer. "
            f"{COGNITION_CATALOG_PAGING_GUIDANCE} "
            "Build `selected_concepts`, `concept_decisions`, `covered_facets`, `missing_facets`, `match_sources`, `expanded_queries`, and `repository_search_terms`; never submit only raw or rewritten words\n"
            "13. derive project-language search terms from the alias catalog before source search; do not search only the raw user words; include component names, state names, file names, command names, UI labels, and route names from candidates, aliases, matched terms, returned paths, `normalized_query`, and `expanded_queries`\n"
            '14. run `{{specify-subcmd:specify-runtime cognition query --intent implement --query-plan "<query_plan_json>" --format json}}` only for that precision escalation, require `resolution_state=resolved_exact`, and preserve returned readiness, `minimal_live_reads`, `first_pass_paths`, and the task-local bundle in every teammate context packet\n'
            "15. if the query reports diagnostics, preserve `warnings`, `repair_hints`, normalized `query_plan`, structured `errors`, and `expected_shape` so the leader can repair the plan instead of losing the diagnostics in team chat\n\n"
            "The only intended difference is the dispatch path:\n\n"
            f"1. `{canonical_command}` may route the current ready batch through subagents first\n"
            f"2. `{teams_command}` forces the concrete team-managed execution through {backend_label} for the same batch and join-point semantics\n"
            f"3. {backend_label} must not weaken the tracker, packet, validation, or completion contract\n"
        )

        if "## Execution Contract" in content:
            content = content.replace(
                "## Execution Contract", addendum + "\n## Execution Contract", 1
            )
        else:
            content += addendum
        self._write_augmented_skill(
            content, implement_teams_skill, project_root, manifest
        )
