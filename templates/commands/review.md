---
description: Use when sp-implement has completed and the integrated product must be started, exercised, repaired, and proven usable from real entrypoints before human acceptance.
workflow_contract:
  when_to_use: '`implementation-handoff.json` exists, the deterministic workflow runtime is ready to transition from `implement` to `review`, and the integrated product needs system-level verification and repair.'
  primary_objective: Review the implemented software as an operable product, find broken startup, interaction, registration, and end-to-end wiring, repair understood in-scope defects, and revalidate the exact affected paths.
  primary_outputs: A fresh approved `review-state.json`, integrated evidence under `review-evidence/`, resolved or routed findings, and a final implementation summary plus Review-to-Accept handoff bound to the reviewed implementation fingerprint and runtime identity basis.
  default_handoff: Continue the Leader-owned Review Universe through independent audit, Fix, join, and revalidation waves inside Review's reserved delivery gate; classify runner interruption separately from test failure, approve only from fresh integrated proof, hand only proven truth gaps upstream, then hand human product acceptance to /sp.accept and stop.
scripts:
  sh: scripts/bash/check-prerequisites.sh --json --require-tasks --include-tasks
  ps: scripts/powershell/check-prerequisites.ps1 -Json -RequireTasks -IncludeTasks
---

{{spec-kit-include: ../command-partials/review/shell.md}}

{{spec-kit-include: ../command-partials/common/senior-consequence-analysis-gate.md}}

{{spec-kit-include: ../command-partials/common/agent-phase-handoff.md}}
{{spec-kit-include: ../command-partials/common/execution-bootstrap.md}}

[AGENT] For project-cognition-backed semantic intake, routing, audit, resume, or final-claim gates, read `references/semantic-work-contract.md`.

[AGENT] `sp-review` starts from the current worktree's validated
`implementation-handoff.json` and exact implementation fingerprint. Register
only its allowed artifacts and accepted repair scopes on Work Board; preserve
artifact leases and independent Review/Fix/revalidation ownership. Bind product
targets through `specify-runtime review target-bind`. Every repair requires
fresh integrated evidence against the final reviewed fingerprint before Review
approval and human Accept. Do not allocate worktrees or merge or publish changes.

## Read-Only Test Design Oracle Intake

When the upstream gate is `selected` or `required`, or the canonical task index
carries a Test Design binding, require a producer-built Review projection and
verify it before reading any selected ref:

`{{specify-subcmd:specify-runtime test-design projection-verify --feature-dir <feature-dir> --projection-ref <project-relative-ref> --expected-sha256 <sha256> --format json}}`

The verified projection is a canonical, typed, pointer-only oracle/input for
coverage discovery and scenario expectations. Review consumes it read-only and
must not create, patch, replace, weaken, or copy the Test Design publication,
projection, cases, data, coverage, gaps, or audit. Missing, stale, tampered,
foreign, active, blocked, or unpublished selected/required input routes to
`{{invoke:test-design}}` and stops. **Test Design is not PASS evidence** and
does not prove the implementation passes. Review still performs independent
coverage discovery and captures fresh integrated evidence from every applicable
real entrypoint against the final reviewed snapshot.

## Main Flow

1. Run `{SCRIPT}` to resolve one implemented feature and inspect repository status. Initial Review transitions from validated `implement`; an acceptance repair arrives through CLI-owned `accept route-repair` with `review` already active. Run `{{specify-subcmd:specify-runtime review prepare --feature-dir <feature-dir> --expected-revision <revision> --format json}}`; stop when the implementation handoff, fingerprint, prior approved Review digest, routed acceptance finding, or revision is missing, stale, or ambiguous. Acceptance repair must create the next immutable Review cycle rather than editing or reapproving the old cycle.
2. Query `implementation-handoff.json` and current `review-state.json` through targeted `specify-runtime artifact show` calls, including every confirmed deferral, required acceptance ref, official entrypoint, and upstream Test Design gate/binding. Verify any selected/required Review projection before using it as an oracle. Each DEF is unresolved scope transferred from Implement: restore its exact refs and withheld claims, then rerun it; never count it or Test Design as prior PASS evidence.
3. Compile the bounded Review Universe from authoritative acceptance obligations, official entrypoints, changed consumer surfaces, runtime-discovered controls and registrations, and affected regression paths. Use independent coverage discovery so the handoff scenario matrix is a minimum rather than a blind spot; the Leader owns the zero-uncovered reconciliation. Before executing a heavyweight command or real scenario, inspect validation status and follow its `attempt_decision`. `remaining_epochs: 0` means no new logical gate slots, not that Review is dead: a returned `retry_same_gate` opens the next physical attempt inside delivery, while `repair_before_retry` requires diagnosis and a changed fingerprint. Scenario slices within that attempt share it rather than incrementing logical gate count.
4. Start the software from every applicable official real entrypoint and wait for its declared ready signal. The Leader orchestrates an independent read-only Review/Audit wave, joins every result, reconciles coverage, and forbids audit workers from editing product code or declaring coverage complete. Register/import all new scenario evidence through `specify-runtime evidence`, and submit every packet result inline through `specify-runtime result submit --command review`; the CLIs alone materialize current-cycle evidence and results, and earlier-cycle evidence cannot close the new cycle.
5. Exercise real actions and observable results inside that delivery attempt. Trace button, link, menu, form, command, route, handler, provider, factory, service, persistence or external dependency, and user feedback wiring where applicable. For UI scenarios capture integrated `structure_snapshot`, `visual_capture`, and `runtime_diagnostics` evidence from the real entrypoint once per applicable surface/fingerprint. Revalidate design fidelity, anti-slop, and design DNA/hierarchy against the task's exact registered design-change ref/hash and UI contract—not code correctness alone. Do not run the full viewport/state capture loop per Txx.
6. After the audit join, run an independent Fix wave for accepted findings. The Leader sends bounded Fix workers one or more accepted findings with authoritative expected behavior, isolated write scopes, forbidden truth artifacts, and exact regression obligations. Fix workers run cheap task checks and report test impact; they do not independently start heavyweight verification. Every approved-scope defect stays inside Review regardless of repair size: missing code, a task omission, incomplete tests, broken wiring, and an unknown root cause are not reasons to exit. Use a read-only diagnostic packet for an unknown root cause; Review remains the stage owner and then dispatches the repair itself.
7. Join and inspect every repair result, open a new attempt in the same delivery gate, restart the integrated product, and run an independent revalidation wave. A repair author must not verify its own finding; the Leader or a different read-only subagent reruns the exact failed journey, dependent scenarios, and credible regression set against the post-repair fingerprint. That bounded set attributes finding-level revalidation only: after any Fix, approval still requires every executable required Review scenario and all required evidence against the single final reviewed snapshot in that attempt. No pre-Fix scenario evidence can satisfy approval. Record the complete accepted Fix-set digest plus an exact byte-bound full-matrix evidence manifest in the final revalidation; partial, missing, extra, or relabeled scenario evidence also blocks approval. Timeout/termination is interrupted and may retry the same fingerprint; a real failure requires repair and a new fingerprint. Never open a fourth logical gate. Cycle 1 uses the same path, cycle-id, and byte-digest gates as later cycles. If—and only if—a required scenario cannot execute because named physical hardware is absent, use the deterministic hardware exception lane in the included shell contract. After bounded alternatives and byte-bound unavailability evidence, obtain explicit human confirmation of the exact digest. Record `waived` and `pass_with_waivers`, never PASS, exclude only that confirmed scenario from executable revalidation, and carry its withheld claims and residual risk forward.
8. Only a proven missing or contradictory requirement, design, or architecture truth may stop Review; missing code remains Review-owned repair and never reopens Implement. After all joins and zero uncovered obligations, prepare one compact target input per required Human Acceptance scenario: `id`, `mode`, official `entrypoint_id`, environment/instance/configuration refs, optional artifact/deployment/version fields, test-data refs, linked Review scenario ids, and fresh ready-evidence refs.
9. Bind every compact target through `{{specify-subcmd:specify-runtime review target-bind --feature-dir <feature-dir> --input-json '<compact-target-json>' --format json}}`. Never author the target row or identity JSON. The runtime verifies current-cycle evidence and product artifacts, derives `status`, the current implementation fingerprint, the canonical identity path and bytes, both byte/dataset digests, and atomically updates `review-state.json` plus the current-cycle identity file.
10. Run `{{specify-subcmd:specify-runtime review validate --feature-dir <feature-dir> --format json}}` and approve only with fresh cycle-specific integrated evidence, runtime-bound targets, and zero blocking findings. Then run `{{specify-subcmd:specify-runtime review closeout --feature-dir <feature-dir> --expected-revision <revision> --format json}}`, execute its returned workflow argv separately, recommend `{{invoke:accept}}`, and stop. The handoff preserves the frozen Human Acceptance Universe, targets, identity evidence, waiver ledger, withheld claims, and digests without prefilling human PASS; acceptance repair resets every human scenario.

After a same-stage interruption, refresh the workflow revision and let the runtime verify continuity. Never rewrite the Implement handoff to match it.

Use Review closeout's `data.final_conclusion` when provided as the verified basis for the final user-facing conclusion. Preserve its scope, current evidence, waived/unverified work, and blocked-gate reasons. Reconcile the actual result of executing `next_argv`: approval ready for stage completion is not a completed transition, and system Review approval is never human Accept.

{{spec-kit-include: ../command-partials/common/inline-project-cognition-update.md}}

For source-changing Review repair joins, first call the planner in the shared
inline closeout contract for the owned changed paths, then use its inputs to begin
the native work/source binding before the existing delivery revalidation attempt. Seal it with that
attempt's fresh integrated observations, then require the current binding at
shared apply and Review closeout. Keep the final scenario denominator, independent
revalidation and human Accept boundary; do not open another logical gate.

## Detailed References

Read [Reference index](references/INDEX.md) before applying detailed contracts.

- [system scenario contract](references/system-scenario-contract.md)
- [subagent review contract](references/subagent-review-contract.md)
- [repair and revalidation](references/repair-and-revalidation.md)
- [final claim and handoff](references/final-claim-and-handoff.md)
