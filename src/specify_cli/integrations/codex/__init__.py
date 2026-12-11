"""Codex CLI integration — skills-based agent.

Codex discovers project skills in ``.agents/skills``. The historical Plus
adapter location is ``.codex/skills``.
Commands are deprecated; ``--skills`` defaults to ``True``.
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

from ..base import IntegrationOption, SkillsIntegration
from ...hook_artifacts import strip_claude_managed_hook_entries
from ...orchestration import NATIVE_SUBAGENT_TERMINAL_GUIDANCE, CapabilitySnapshot
from ...codex_team.installer import restore_codex_team_project_configs
from .multi_agent import CodexMultiAgentAdapter


class CodexIntegration(SkillsIntegration):
    """Integration for OpenAI Codex CLI."""

    key = "codex"
    config = {
        "name": "Codex CLI",
        "folder": ".codex/",
        "commands_subdir": "skills",
        "shared_project_skills": True,
        "install_url": "https://github.com/openai/codex",
        "requires_cli": True,
    }
    registrar_config = {
        "dir": ".codex/skills",
        "format": "markdown",
        "args": "$ARGUMENTS",
        "extension": "/SKILL.md",
    }
    context_file = "AGENTS.md"
    question_tool_config = {
        "tool_name": "request_user_input",
        "availability_note": "if the current Codex runtime exposes it",
        "question_limit": "1-3 short questions per call",
        "option_limit": "2-3 options per question",
        "question_fields": ["header", "id", "question", "options"],
        "option_fields": ["label", "description"],
        "extra_notes": [
            "Put the recommended option first and suffix its label with `(Recommended)` when that distinction matters.",
            "Use this native surface for one bounded clarification or selection step; if it is unavailable or too narrow for the needed interaction, fall back immediately to the template's textual question format.",
        ],
    }

    @classmethod
    def options(cls) -> list[IntegrationOption]:
        return [
            IntegrationOption(
                "--skills",
                is_flag=True,
                default=True,
                help="Install as agent skills (default for Codex)",
            ),
        ]

    def list_command_templates(self) -> list[Path]:
        """Return the shared skills plus the Codex-only runtime skills."""
        templates = list(super().list_command_templates())
        commands_dir = self.shared_commands_dir()
        if not commands_dir:
            return templates

        for name in ("team.md", "implement-teams.md"):
            template = commands_dir / name
            if template.exists():
                templates.append(template)
        return sorted(templates, key=lambda path: path.name)

    @staticmethod
    def _remove_misplaced_claude_hook_artifacts(project_root: Path) -> None:
        """Remove Claude native-hook artifacts that were accidentally placed under .codex."""

        hooks_json = project_root / ".codex" / "hooks.json"
        if hooks_json.is_file():
            try:
                payload = json.loads(hooks_json.read_text(encoding="utf-8"))
            except (json.JSONDecodeError, OSError):
                payload = None

            stripped_payload, changed = strip_claude_managed_hook_entries(payload)
            if changed:
                if isinstance(stripped_payload, dict) and stripped_payload:
                    hooks_json.write_text(
                        json.dumps(stripped_payload, ensure_ascii=False, indent=2)
                        + "\n",
                        encoding="utf-8",
                    )
                else:
                    hooks_json.unlink(missing_ok=True)

        hooks_dir = project_root / ".codex" / "hooks"
        if not hooks_dir.is_dir():
            return

        dispatch_script = hooks_dir / "claude-hook-dispatch.py"
        if dispatch_script.is_file():
            dispatch_script.unlink(missing_ok=True)

        readme = hooks_dir / "README.md"
        if readme.is_file():
            try:
                readme_text = readme.read_text(encoding="utf-8")
            except OSError:
                readme_text = ""
            if (
                "Claude Hook Assets" in readme_text
                or "claude-hook-dispatch.py" in readme_text
            ):
                readme.unlink(missing_ok=True)

        try:
            hooks_dir.rmdir()
        except OSError:
            pass

    def setup(
        self,
        project_root: Path,
        manifest,
        parsed_options: dict[str, Any] | None = None,
        **opts: Any,
    ) -> list[Path]:
        # Run base setup which handles the core sp-skill creation and default augmentation
        # for implement, debug, quick, plan, tasks, etc.
        created = super().setup(
            project_root,
            manifest,
            parsed_options=parsed_options,
            **opts,
        )
        if not opts.get("reconcile_install"):
            self._remove_misplaced_claude_hook_artifacts(project_root)
        return created

    def teardown(
        self,
        project_root: Path,
        manifest,
        *,
        force: bool = False,
    ) -> tuple[list[Path], list[Path]]:
        restore_codex_team_project_configs(project_root)
        return super().teardown(project_root, manifest, force=force)

    def repair_runtime_assets(
        self,
        project_root: Path,
        manifest,
        **opts: Any,
    ) -> list[Path]:
        self._remove_misplaced_claude_hook_artifacts(project_root)
        return super().repair_runtime_assets(project_root, manifest, **opts)

    def augment_generated_skills(
        self,
        created: list[Path],
        project_root: Path,
        manifest,
        skills_dir: Path,
    ) -> None:
        """Apply Codex-only leader/runtime guidance to generated skills."""
        agent_name_full = self.config.get("name", self.key.capitalize())
        agent_name = agent_name_full.replace(" CLI", "")
        codex_snapshot = CapabilitySnapshot(
            integration_key=self.key,
            native_subagents=True,
            managed_team_supported=True,
            structured_results=False,
            durable_coordination=True,
            native_worker_surface="spawn_agent",
            delegation_confidence="high",
            model_family="codex",
            runtime_probe_succeeded=True,
        )

        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-specify" / "SKILL.md",
            f"## {agent_name} Subagents-First Dispatch",
            (
                "\n"
                f"## {agent_name} Subagents-First Dispatch\n\n"
                f"When running `sp-specify` in {agent_name}, use Codex native subagents only for bounded evidence, challenge, and artifact-review lanes that support the current collaborative specification pass.\n"
                "- Do not let subagents invent scope, semantic-term choices, or upstream signal dispositions outside the leader-owned artifacts.\n"
                "- Use `spawn_agent` for bounded source-file sweep, repository evidence, semantic-drift challenge, and artifact validation lanes.\n"
                "- Use join points before section approval, before artifact self-review, and before the user review gate when delegated lanes are active.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting.\n"
                "- Suggested bounded lanes include discussion source sweep, targeted repository evidence, semantic-term challenge, upstream disposition review, and written artifact validation.\n"
                "- Keep structured artifact discipline: Codex subagents may return evidence and challenges, but the leader mutates `spec.md`, `alignment.md`, `context.md`, and `workflow-state.md` only through leased `specify-runtime artifact patch` calls, and binds the compatibility `brainstorming/handoff-to-specify.json` pointer only through `specify-runtime discussion bind-consumer`.\n"
                f"- Use `wait_agent` only at explicit review join points and before final user review.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
                "- Keep the shared workflow language integration-neutral in user-visible output.\n"
            ),
        )
        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-plan" / "SKILL.md",
            f"## {agent_name} Adaptive Dispatch",
            (
                "\n"
                f"## {agent_name} Adaptive Dispatch\n\n"
                f"When running `sp-plan` in {agent_name}, apply the adaptive dispatch decision recorded by `choose_subagent_dispatch`.\n"
                "- Light mode records `dispatch_shape: leader-inline` and `execution_surface: leader-inline`; do not spawn planning lanes for light work.\n"
                "- Standard mode uses `spawn_agent` for bounded lanes when `dispatch_shape` is `one-subagent` or `parallel-subagents`.\n"
                "- Standard native-unavailable degradation records `execution_surface: leader-inline` and `capability_degraded: true` only when no high-risk trigger is present.\n"
                "- Heavy or safety-critical blocked work records `dispatch_shape: subagent-blocked` and `execution_surface: none` with `blocked_reason`.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting.\n"
                "- Suggested bounded lanes include research, data model design, contracts drafting, and quickstart or validation scenario generation.\n"
                f"- Use `wait_agent` only at the documented join points before the final constitution and risk re-check and before writing the consolidated implementation plan.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            ),
        )
        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-tasks" / "SKILL.md",
            f"## {agent_name} Adaptive Dispatch",
            (
                "\n"
                f"## {agent_name} Adaptive Dispatch\n\n"
                f"When running `sp-tasks` in {agent_name}, apply the adaptive dispatch decision recorded by `choose_subagent_dispatch`.\n"
                "- Light mode records `dispatch_shape: leader-inline` and `execution_surface: leader-inline`; do not spawn task-generation lanes for light work.\n"
                "- Standard mode uses `spawn_agent` for bounded lanes when `dispatch_shape` is `one-subagent` or `parallel-subagents`.\n"
                "- Standard native-unavailable degradation records `execution_surface: leader-inline` and `capability_degraded: true` only when no high-risk trigger is present.\n"
                "- Heavy or safety-critical blocked work records `dispatch_shape: subagent-blocked` and `execution_surface: none` with `blocked_reason`.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting.\n"
                "- Suggested bounded lanes include story and phase decomposition, dependency graph analysis, and write-set or parallel-safety analysis.\n"
                f"- Use `wait_agent` only at the documented join points before calling `specify-runtime tasks finalize` and `specify-runtime tasks handoff`; `specify-runtime tasks finalize` renders `tasks.md`, and `specify-runtime tasks handoff` emits canonical parallel batches and join points.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            ),
        )
        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-map-scan" / "SKILL.md",
            f"## {agent_name} Subagents-First Dispatch",
            (
                "\n"
                f"## {agent_name} Subagents-First Dispatch\n\n"
                f"When running `sp-map-scan` in {agent_name}, use the subagents-first dispatch model.\n"
                "- Use `spawn_agent` for bounded lanes when `dispatch_shape` is `one-subagent` or `parallel-subagents`.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting.\n"
                "- Use `leader-inline-fallback` only after recording why Codex native subagents are unavailable or unsafe.\n"
                "- Suggested bounded scan lanes include repository tree inventory, source/runtime surfaces, testing/operations surfaces, and generated/cache exclusion review.\n"
                f"- Keep each subagent responsible for scan evidence only; the leader owns the coverage ledger, reverse coverage closure, and final completeness decision.\n"
                f"- Use `wait_agent` only at the documented join points before finalizing `coverage-ledger.md`, `coverage-ledger.json`, `scan-packets/<lane-id>.md`, and `map-state.md`.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            ),
        )
        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-map-build" / "SKILL.md",
            f"## {agent_name} Subagents-First Dispatch",
            (
                "\n"
                f"## {agent_name} Subagents-First Dispatch\n\n"
                f"When running `sp-map-build` in {agent_name}, use the subagents-first dispatch model.\n"
                "- Use `spawn_agent` for bounded lanes when `dispatch_shape` is `one-subagent` or `parallel-subagents`.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting.\n"
                "- Use `leader-inline-fallback` only after recording why Codex native subagents are unavailable or unsafe.\n"
                "- Suggested bounded atlas synthesis lanes include root architecture/structure, conventions/testing, integrations/runtime, and workflow/operations mapping.\n"
                f"- Use the scan package as the subagent input contract; do not let subagents invent unscanned coverage or skip reverse coverage checks.\n"
                f"- Use `wait_agent` only at the documented join points before writing compatibility/export outputs such as `PROJECT-HANDBOOK.md`, before updating project cognition workbench outputs, and before the final packet evidence and consistency pass.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            ),
        )
        self._augment_shared_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-map-update" / "SKILL.md",
            f"## {agent_name} Subagents-First Dispatch",
            (
                "\n"
                f"## {agent_name} Subagents-First Dispatch\n\n"
                f"When running `sp-map-update` in {agent_name}, use the subagents-first dispatch model.\n"
                "- Prefer the smallest executable update lane set.\n"
                "- User-supplied scope remains authoritative unless repository evidence disproves it.\n"
                "- Use `spawn_agent` for bounded lanes when `dispatch_shape` is `one-subagent` or `parallel-subagents`.\n"
                "- Launch all independent lanes in the current `parallel-subagents` wave before waiting, but only after confirming the refresh is not metadata-only or single-slice.\n"
                "- Use `leader-inline-fallback` only after recording why Codex native subagents are unavailable or unsafe.\n"
                "- Leader-inline-fallback for a one-lane update is preferred over forcing extra subagents.\n"
                "- Suggested bounded update lanes include diff impact closure, affected graph and alias refresh, user supplement normalization, and route-pack reconciliation.\n"
                "- Do not turn a one-slice or metadata-only refresh into scan-style parallel exploration.\n"
                f"- Use `wait_agent` only at the documented join points before updating graph, path-index, alias-index, and route-pack outputs.\n"
                f"- {NATIVE_SUBAGENT_TERMINAL_GUIDANCE}\n"
            ),
        )
        self._augment_implement_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-implement" / "SKILL.md",
            snapshot=codex_snapshot,
        )
        self._augment_debug_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-debug" / "SKILL.md",
            snapshot=codex_snapshot,
        )
        self._augment_quick_skill(
            created,
            project_root,
            manifest,
            skills_dir / "sp-quick" / "SKILL.md",
            snapshot=codex_snapshot,
        )
        self._augment_implement_teams_shared_contract(
            created,
            project_root,
            manifest,
            skills_dir / "sp-implement-teams" / "SKILL.md",
            canonical_command="sp-implement",
            teams_command="sp-implement-teams",
            backend_label="the teams runtime",
        )
        self._augment_implement_teams_result_contract(
            created,
            project_root,
            manifest,
            skills_dir / "sp-implement-teams" / "SKILL.md",
            snapshot=codex_snapshot,
        )


__all__ = ["CodexIntegration", "CodexMultiAgentAdapter"]
