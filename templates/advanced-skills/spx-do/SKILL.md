---
name: spx-do
description: Advanced workflow for explicitly requested project operations with progressive verified-method retrieval, native tools, a resumable DoSession, and evidence-backed method improvements.
---

# Do

This invocation authorizes only this requested operation. Execute the user's
project goal through available process, file, browser, desktop or connector
tools. Go `do` owns session/receipt state and `playbook` owns reusable methods.
Read the applicable sections of `references/operation-contract.md` before
starting, resuming, or finalizing; it owns the detailed evidence contract.

Before method retrieval or session mutation, require the complete installed contract:

`{{specify-subcmd:specify-runtime api ensure --capabilities do.start,do.record,do.validate,do.finish,do.resume,do.show,playbook.find,playbook.show,playbook.update,playbook.validate,do.prepare,do.next,do.complete,playbook.metrics,do.scoped-recovery.v1 --format json}}`

Missing capabilities block DO until the pinned runtime is repaired/upgraded.
Preserve existing sessions and methods; never fall back to Python or authored state.

1. Establish the real entrypoint, requested result, acceptance checks, current
   environment, output scope, and authorized source write scope. Preserve other
   work and existing external-side-effect approvals. For each invocation, do
   not create a formal feature, Activity, companion Work, or retired Run;
   `do start` binds `do:<id>`.
   If products overwrite shared staging or verification paths, verify and
   close one DoSession per product before starting the next.
2. **Execute first, learn after success.** On first use of a known maintained script, use
   prepare's compact `command` input with literal current argv, explicit small
   checks and authorized scopes. Runtime derives metadata and binds the script.
   Do not design a reusable method, add parameter declarations, retrieve method
   history or rebuild a map before the first execution. Skip method history,
   not project constraints: review prepare's delivery guidance. Read other
   Learning for a concrete pitfall. Use cognition as
   advisory navigation when needed; read `references/project-cognition.md` for
   its routing contract, and let live source prove current applicability.
   A missing map does not force reconstruction before an ordinary operation.
3. On subsequent similar work, do one compact lookup and prefer an applicable
   verified method. Also use lookup when the entrypoint is unknown.
   Run `{{specify-subcmd:specify-runtime playbook find --query "$ARGUMENTS" --format json}}`;
   filter by observed operation/target/context and actual parameters. Follow matching `show_argv` and
   only required `expand_argv`. Inspect current prerequisites and referenced
   scripts before applying a pinned revision. Confirm `needs_context` facts;
   `pending_proposal` stays unverified. Stored commands do not grant
   permission. No match is a normal live-discovery path. Use observed ranking
   only for comparable-history decisions and expand recovery for matching failures.
4. Inspect `{{specify-subcmd:specify-runtime api show do.prepare --format json}}`
   and its schema once. Prefer `command: {operation, argv, checks}` for a known
   script; use optional `target`/`variant` for stable product profiles.
   Inspect `method_conflict` rather than replacing another method. Review
   `delivery_guidance` before freezing checks. Follow its page continuation,
   resolve or disclose warnings, and confirm uncertain notes. Do not filter
   global rules by goal text. Guidance is not evidence or permission.
   Cwd defaults to `.`, and runtime fills method boilerplate. If the
   pinned schema lacks it, prepare one minimal literal definition without
   parameterizing it. Otherwise prepare the exact template, parameter values, method binding,
   context, source files, scopes and real leader `agent_id` read-only; send its
   returned `start_input` unchanged to `do start`, which rechecks live conditions.
   Use `adapter_id="__AGENT__"`; same-adapter ambiguity still needs an explicit ID.
   Resume only an explicit session ID through `do show` / `do resume`.
   `do show --active` never licenses selecting the latest ambiguous candidate.
   Repair all returned field diagnostics together and retry changed input.
   Prepare creates no session: never inspect a nonexistent proposed session,
   retry identical input, or repeatedly reload unchanged schemas.
   External configuration requires `do.protected-inputs.v1` and installed
   `.specify/scripts/shared/do_protected_process.py`. Declare `external_inputs:
   {official_config: {environment: SPECIFY_OFFICIAL_CONFIG}}` in command or
   definition; use whole `{{external:official_config}}` as script data argv.
   Inherit the already configured local variable; never inspect/print its
   value, include it in tool arguments, or copy the external file. Fix missing
   binding diagnostics by name; use exit-code/file metadata checks only.
5. Ask `do next <id>` for ready full actions and recording skeletons. Record
   the selected `started_input` before executing; fill `completion_event` and
   every `completion_required` fact from the actual tool call. Submit through
   `do record` with the latest revision and unique request ID. Refresh next
   after each checkpoint; ready entries share a revision. Process observations
   use argv/cwd; other tools use typed native actions/results. Required output
   and independent effect checks still execute; receipts do not attest unseen calls.
   For `protected_execution`, refresh next after started, pass its packet
   unchanged on the supplied helper's stdin from project root and inherit the
   environment. The helper resolves paths internally and discards child output.
   Record symbolic argv/status/exit/times with empty summary, no raw logs or
   configuration attachments, and sanitized recovery/closeout text. External
   input changes invalidate evidence, even for source-writing steps.
6. Repair agent-owned failures within scope. Use the contract's failed or
   unstarted replan branch; carry evidence only when explicit `retain_verified`
   receives runtime-approved receipts. Reconcile interrupted effects and
   complete the source-mutation gate below. Read `do next`'s completion result
   or `do validate`; readiness alone is not terminal.
7. Recheck delivery guidance before the final report, even if closeout is
   blocked. Normally supply `change_summary` with next's `complete_input` to `do complete`
   for validated execution, template/usage publication and final saved knowledge.
   Record the successful method after execution; generalization and extra
   parameterization are optional reuse improvements, not prerequisites.
   Use the explicit pending/Learning/manual-publication branch when needed;
   use `not_applicable` when no reusable method or usage should be retained.
   Proposals cannot replace verified methods, and unchanged reuse cannot create
   duplicate revisions. Require fresh validation and `data.terminal=true`.
   Pending knowledge resumes without rerunning successful execution. Never
   auto-promote methods or lessons into project rules.

## Source Mutation Closeout

When retained source, scripts, tests, or configuration changed, read
`references/project-cognition.md`. Use `do next`'s
`data.source_closeout.plan_argv` with the exact source binding, or its
`recovery_argv` for an existing blocker. For older runtimes, use the exact
changed source paths from `do validate` with the planner below.

Use the project root as the native process working directory; the planner does
not accept a `--project-root` flag.

`{{specify-subcmd:specify-runtime cognition closeout-plan --workflow sp-do --scope-dir .specify/do/sessions/<id> --scope-mode explicit --changed-path <owned-source-path> --format json}}`

Repeat `--changed-path` for each owned endpoint, including both sides of a
rename. The session directory is the closeout scope, not a formal feature;
preserve its existing Work binding. Only source deltas enter `changed_paths`,
not declared outputs or method/session metadata. Add `--delta-session` only
when the current operation already has that actual runtime-owned identity.
Fill the planner's agent-owned evidence/disposition fields from current checks,
then execute its structured `apply_argv`; shared apply owns update, validation,
eligible finalization, and the bound receipt. Follow the shared intent inspection,
repair, exact replay, or guarded quarantine contract on interruption. Quarantine
never closes this Do; if its proof is later recovered, verify current source and
prepare a fresh closeout with the returned `fresh_do_closeout_reason`.
Clean completion requires
the receipt-bound finalizer to succeed when globally eligible; preserve a
truthful `scope_ready` receipt with unrelated global debt otherwise. Never stamp
a second receipt, construct direct updates, or treat an entry map status as
source closeout. Successful apply or replay returns `data.do_continuation`.
Add a truthful `change_summary` to its `complete_input` and run
`complete_argv`, or use that revision for explicit finish-pending.
Complete and finish revalidate the live source and receipt. On older
runtimes, use `do next` for the current continuation.

For an actual blocked exit read `references/blocker-resolution.md`. State the
session, failed gate, evidence, attempted recovery, next action, unblock condition,
and exact resume point. Do not invoke another workflow automatically. Report
the actual operation, verified output, reused/updated/proposed method and gaps;
methods remain project-local unless explicitly exported or version-managed.
