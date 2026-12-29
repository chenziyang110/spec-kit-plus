{{spec-kit-include: ../common/user-input.md}}

## Objective

Guide a contextless human through accepting completed product behavior and keep the conversation resumable from `FEATURE_DIR/human-acceptance.json`.

## Process

## Intake and Freshness

- Resolve the feature with the explicit argument, a validated durable workflow binding in the current worktree, or `{SCRIPT}` paths-only output; require exactly one match and never infer it from a Git ref or branch name.
- Require fresh `review-state.json` with `status: approved`, every mandatory scenario passed or covered by a current human-confirmed hardware waiver, no blocking finding, and a reviewed fingerprint matching current implementation/configuration evidence. Require the Review-to-Accept handoff's `human_acceptance_obligations`, `human_acceptance_scenarios`, immutable `review_exceptions`, non-empty `reviewed_runtime_targets`, and matching digests. State waived scope, withheld claims, and residual risk plainly during orientation; never call a waiver PASS or send it back to Review merely because it is waived.
- Transition from the validated `review` stage into `accept` through CLI-owned `workflow.json` via `specify-runtime workflow` before any acceptance-owned write; the runtime state is the required phase lock.
- Run `{{specify-subcmd:specify-runtime accept prepare --feature-dir <feature-dir> --format json}}`. This creates the deterministic state skeleton after Review closeout or reports that the existing guide is stale/conflicting.
- Query the reviewed `implementation-summary.md` and `human-acceptance.json` through `specify-runtime artifact show`, then use the frozen Human Acceptance Universe and real user entrypoint. Each selected requirement must retain a stable obligation/scenario mapping; require zero uncovered required obligations.
- `accept prepare` materializes `runtime_targets` as an exact immutable projection of Review's approved `source`, `build`, `deployment`, or `device` targets and binds scenarios to matching official entrypoints. Do not invent or edit target identity, artifact, deployment, version, configuration, snapshot, ready evidence, linked Review scenarios, `identity_evidence_ref`, or `identity_evidence_sha256`; preserve both identity-evidence fields read-only with the Review target digest. Safely start or health-check that exact target, wait for readiness, prepare or reset isolated acceptance data through documented reversible paths, and open the exact start. Fill only `acceptance_status`, `acceptance_ready_evidence`, and `agent_actions`; do not use production data, deploy without authority, or perform irreversible external effects.
- Validate acceptance-owned rich resume/evidence state with `{{specify-subcmd:specify-runtime hook validate-state --command accept --feature-dir <feature-dir> --format json}}`.

## Zero-Context Reset

Before asking the human to do anything, give them a compact reset:

- what was added or changed;
- what user problem it solves;
- which new or changed requirement journeys they will personally verify;
- prerequisites and exact starting entrypoint;
- what is intentionally outside this acceptance.

Use product words and concrete labels. Do not assume they remember the feature name, branch, commands, architecture, prior decisions, or the last conversation.

## Guided Conversation

- Do not repeat System Review. Reuse its startup, wiring, automated, diagnostics, and broad regression proof; the human acceptance scenarios cover the frozen requirement delta and genuinely human-observable end-to-end outcomes.
- Lead one scenario and one step at a time. Do not present the entire procedure as homework unless the human explicitly asks for a printable checklist.
- For the current step, state the exact click path or command, explain placeholders, state the expected visible result, and state the safe failure branch.
- For a frozen UI acceptance scenario, guide the exact declared input, data
  condition, and size/resize state—including keyboard/focus, empty or populated
  data, degraded/recovery behavior, or active resize when named—rather than
  silently replacing it with the easiest populated pointer path.
- End with one tiny response request such as “回复 `看到了`；如果没有，发当前画面或报错文本（不要发密钥）”.
- Human performs the real end-to-end actions. The Agent maintains the prepared session, interprets the human's natural reply, and records a structured confirmation bound to the runtime-generated `confirmation_id`, Review-approved runtime target, and reviewed snapshot without changing its meaning. It then updates the step/scenario result and cursor. The final decision uses its separate confirmation id. Agent preparation, automation, or inspection never counts as human PASS and cannot author a receipt without an actual human reply.
- On resume, restate only the accepted context and the exact current step. A fresh Review repair cycle resets every scenario, so rerun the full frozen universe and preserve no earlier PASS.

## Verdict Rules

- `accepted`: the Human Acceptance Universe has zero uncovered required obligations, every required scenario is explicitly `pass` with structured human confirmation against a ready Review-approved `runtime_targets` record bound to the approved reviewed snapshot, no finding is open, `overall.verdict` is `pass`, and the separately confirmed human decision is `accept`.
- `rejected`: at least one observed required behavior fails and the finding records expected, observed, evidence, and repair route.
- `blocked`: the next required observation cannot be performed; preserve the cursor and provide a self-contained Human Action Guide when the boundary is genuinely human-owned.
- Automated tests, agent visual inspection, implementation closeout, or silence from the human never substitute for human PASS.

## Output Contract

- Keep `human-acceptance.json` schema-valid, fresh against the approved Review fingerprint and implementation evidence, and sufficient to resume from the exact current step.
- Preserve the frozen `human_acceptance_obligations`, `human_acceptance_scenarios`, coverage ledger, reviewed target digest, and immutable target identity fields; Acceptance may record only session readiness/actions, progress, human confirmations, and observations, and must not shrink or reinterpret authoritative scope.
- The visible reply restores only the context needed now, gives one current action and expected result, and asks for one minimal human observation.
- Final output records accepted, rejected, or blocked honestly and names the exact next workflow without invoking it.
- After the successful `accept closeout` `next_argv` commits terminal state through `specify-runtime workflow closeout`, `human-acceptance.json`, its immutable terminal snapshot, and the completed runtime are read-only. Changed implementation scope starts a new feature workflow; never rewrite the terminal verdict to draft or stale.

## Guardrails

- Allowed: acceptance-owned fields in runtime-managed `human-acceptance.json`, written through launcher-bound `accept` CLI subcommands and leased `artifact patch` / `patch-batch` for readiness, actual human confirmations and progress; acceptance-owned rich resume/evidence in existing `workflow-state.md`, read through targeted `artifact show`. For multiple same-checkpoint section changes, prefer one prepared lease plus `artifact patch-batch`; older runtimes fall back to a fresh leased `artifact patch` per changed section. Acceptance never submits or reconstructs the whole state document and never authors `workflow.json`; only `specify-runtime workflow` changes that compact phase lock during route-repair or terminal closeout.
- Acceptance must not write production source, tests, `spec.md`, planning/task artifacts, implementation lifecycle records, commits, pushes, deployments, production data, or silent cross-workflow fixes. It may perform only the safe reversible local/sandbox runtime and isolated-fixture preparation described above.
- Accept does not diagnose. Every failed observation first goes to the Review Leader. Record raw expected/observed evidence and, before the handoff, run `{{specify-subcmd:specify-runtime accept route-repair --feature-dir <feature-dir> --finding-id <finding-id> --route <review-route> --expected-revision <revision> --evidence <sanitized-evidence> --format json}}`; do not use it for `human-action`. The result invalidates the prior acceptance and Review verdict, preserves the failed cursor as the first retest point, and returns `repair_handoff_command`, `owning_stage_command`, and `acceptance_return_argv`. Invoke the returned Review handoff separately and stop. Review creates a new cycle, owns diagnosis, uses a read-only diagnostic packet when needed, then owns an independent Fix, independent revalidation, and any later handoff for a proven upstream truth gap. After repair, Review must complete fresh cycle-specific evidence and Acceptance must rerun the entire frozen Human Acceptance Universe with no preserved PASS. A separately stated new-scope request belongs to a later feature workflow and must not rewrite or bypass the failed acceptance route.
- The CLI alone owns `repair_resume`, the append-only `repair_history`, and resolution of Review-routed findings. Never hand-mark one `resolved`: acceptance closeout requires an unbroken route-repair history whose latest cycle matches the current approved Review.
- On return, confirm fresh Review approval and the transition back to Accept before running `acceptance_return_argv` (`accept prepare`). Resume at the failed observation with fresh human confirmations; do not copy prior decisions or edit a pending repair.

{{spec-kit-include: ../common/blocker-resolution.md}}

## Professional UI Contract Continuity

Human Acceptance observes the frozen scenarios derived from the exact
`surface_catalog`, `scenario_matrix`, `interaction_matrix`,
`editing_matrix`, `data_state_matrix`, `accessibility_matrix`, `navigation_matrix`,
`content_matrix`, `motion_contract`, and `usability_validation`; every routed
`smoothness_acceptance_id` must already have exact integrated coverage before
Acceptance, and the frozen human scenario must exercise it when it names a
human-observable outcome. Acceptance never rewrites or diagnoses these
contracts. Execute the
risk-based frozen universe, not an unbounded Cartesian product. Medium/high-risk
usability cannot pass without its required target-user human review.
