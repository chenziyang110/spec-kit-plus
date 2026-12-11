Trigger: when creating, resuming, recovering, closing, or archiving a quick-task workspace.

Purpose: preserve `.planning/quick` workspace layout, STATUS.md scaffold, recovery routing, lifecycle commands, and learning capture.

Preserved Contract: STATUS.md remains the source of truth and quick-task workspaces stay recoverable and id-based.

## Quick-Task Workspace Protocol

- Every quick task must have a dedicated id-based workspace under `.planning/quick/<id>-<slug>/`.
- If a matching active workspace already exists, resume it instead of creating a second parallel quick-task directory for the same goal.
- The minimum artifact set is:
  - `STATUS.md`: the source of truth for the current quick-task state.
  - `SUMMARY.md`: the final outcome, `changed_code_paths`, `changed_behavior_surfaces`, verification evidence, residual risk, and `project_cognition_refresh` outcome.
  - Optional task-local support artifacts when needed for the task shape, such as `PLAN.md`, `RESEARCH.md`, or `DISCUSSION.md`. Create an absent `PLAN.md` only with `specify-runtime artifact scaffold --kind quick-plan` and fill named sections through leased patches. `RESEARCH.md` and `DISCUSSION.md` carry flexible semantic content and therefore use `artifact prepare` plus inline `artifact submit`, followed by leased patches. Larger work should use the scaffolded `PLAN.md` for architecture, dependency batches, migration/rollout, consequence tables, and acceptance coverage while keeping active state compact in `STATUS.md`.
- `STATUS.md` is the lifecycle source of truth for the Quick task. `.planning/quick/index.json` is a shared, runtime-owned projection, not part of any task's long-lived write scope.
- On `quick_index_unverified`, inspect and save unexpected bytes, then use the returned digest-bound `quick rebuild-index` command if it is a working-file issue. Review and correct any separately reported Git staging/history issue. Retry the original gate with a fresh overview if guarding. Do not abandon another Work to repair the index; its real files and evidence stay protected.
- The quick-task directory format is `<id>-<slug>`. Do not use slug-only workspace names for the enhanced quick flow.
- The first hard gate is a targeted `specify-runtime artifact show` query of the Constitution. CLI-owned `STATUS.md` scaffolding comes immediately after it.
- `STATUS.md` must stay compact; leased artifact patches replace only the active fields or sections instead of growing a long log. It must always make these fields obvious:
  - current focus
  - execution strategy
  - confirmed ordered work items and per-item acceptance
  - current work-item status and prerequisite evidence
  - active lane or batch
  - join point, if any
  - blocked dispatch or explicit workflow-change state, if any
  - next action
  - recovery action
  - retry attempts
  - blocker reason
  - blockers, if any
- At each material phase transition, aggregate multiple same-checkpoint `STATUS.md` targets and prefer one prepared lease plus `specify-runtime artifact patch-batch`; older runtimes fall back to leased `specify-runtime artifact patch` calls.
- Each `work_item_status` value must be one of `pending`, `ready`, `in_progress`, `blocked`, or `accepted`. Only `accepted` satisfies a dependency; implementation completion without the item's required acceptance evidence does not unlock its dependents.
- After the constitution gate, `STATUS.md` initialization is the next hard gate. Record a bounded current-state evidence lane in gathering state before deeper targeted reads. It is not a Q-item start: source/log/test reads, safe checks and read-only evidence workers may inform the concrete proposal while confirmation is false. Product/test/harness edits, persistent instrumentation, implementation design and implementation dispatch wait for runtime confirmation or validated inheritance and the original execution gates. Do not use `artifact patch` to turn the confirmation boolean into implementation authority.
- When the quick task completes, create an absent `SUMMARY.md` with `specify-runtime artifact scaffold --kind quick-summary --path .planning/quick/<id>-<slug>/SUMMARY.md`, or query the existing digest with `artifact show`; patch its named terminal sections in one same-checkpoint `artifact patch-batch`. Older runtimes fall back to a fresh `artifact patch` lease per section. Never submit or reconstruct the whole summary.
- Close through `specify-runtime quick close`, and use `specify-runtime quick archive` when the local convention prefers archived resolved state. Never move or rename the workspace directly.

## STATUS.md Scaffold

Create an absent `STATUS.md` only with `specify-runtime artifact scaffold --kind quick-status`;
the runtime renders the installed skeleton. Valid lifecycle values are
`status: gathering | planned | executing | validating | blocked | resolved`.

Command shape:

```text
{{specify-subcmd:specify-runtime artifact scaffold --kind quick-status --path ".planning/quick/<id>-<slug>/STATUS.md" --vars "<compact-json>"}}
```

`--path` must be project-relative. Do not pass an absolute path. The scaffold is create-only and returns `agent_fill_required` plus `fill_targets`; write semantic quick-task content only at those returned anchors.

The compact JSON variables are:

- `id`: quick-task id
- `slug`: quick-task slug
- `title`: short quick-task title
- `trigger`: verbatim user input

The generated scaffold initializes `understanding_confirmed: false`, `status: gathering`, `execution_model: subagent-mandatory`, `dispatch_shape: one-subagent | parallel-subagents`, and `execution_surface: native-subagents`. It also creates fixed sections for discussion handoff source, current focus, execution intent, understanding checkpoint, confirmed `ordered_work_items`, `work_item_acceptance`, execution `work_item_status`, `batches`, validation, summary pointer, and senior consequence analysis. The agent must fill the returned `fill_targets` only through leased `specify-runtime artifact patch` calls and keep `STATUS.md` compact.

## Recovery Routing

- `sp-quick <description>` creates a new quick task.
- Empty `sp-quick` should run `specify-runtime quick preflight --format json`
  and look for unfinished quick tasks before asking for a new description. The
  combined snapshot is authoritative for discovery: an empty Work Board does
  not mean the Quick list is empty.
- If exactly one unfinished quick task exists, resume it automatically.
- If multiple unfinished quick tasks exist, ask the user which quick task to continue.
- The selection list should show `id`, title, current status, and `next_action`.
- Treat `gathering`, `planned`, `executing`, `validating`, and `blocked` as unfinished quick-task states for recovery routing.
- If resuming a `blocked` quick task, prioritize `blocker_reason`, `recovery_action`, and `next_action` before widening scope.
- A `write_overlap` signal is a hard blocker. Untracked or merely concurrent
  Quick tasks are advisory until repository evidence proves a write conflict or
  a shared product outcome that should be resumed, merged, or sequenced.
- `same_quick_active_owner` is a hard blocker, including when the caller has no
  current Work id. A matching Quick task ref identifies the task, not the
  process that owns it; bind the exact live Work identity and fence, wait for
  the owner, or follow the explicit interrupted-work recovery protocol.

## Lifecycle Commands

- `close` controls lifecycle semantics. Use it to place a quick task into `resolved` or `blocked`.
- `archive` controls storage semantics. Use it only after the quick task has already been closed.
- Do not treat archive as an implied synonym for resolved. Closure says what happened; archive says where the closed task now lives.

{{spec-kit-include: ../../command-partials/common/learning-layer.md}}

**This command tier: light.** Auto-capture learnings on resolution only. No review, no signal.
