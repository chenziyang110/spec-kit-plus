Trigger: before choosing a ready task, after an execution result, or before final completion.

Purpose: execute the canonical task graph efficiently while preserving live evidence, recovery, review, and truthful closeout.

Preserved Contract: implementation is task-driven, uses validated packets for delegated work, preserves protected obligations, and cannot claim completion without real verification.

## Execution Loop

1. Verify the current worktree and durable workflow binding, resolve its active feature subject, and resume execution state.
2. Call `specify-runtime implement task-next` to select the smallest dependency-ready task. Query additional canonical fields with `specify-runtime artifact show`; do not load the complete task index through an ad-hoc script.
3. Reuse the task graph's context capsule and required refs. Inspect live source for the current task. Run project cognition only when a selected ref is stale, missing, or the live repository contradicts the task-shaping evidence.
4. Choose execution mode:
   - `leader-direct` for compact, tightly coupled, low-risk work;
   - one delegated lane when a validated current packet has clear benefit;
   - parallel delegated lanes only for isolated write sets and explicit join points.
5. For delegated work, call `specify-runtime implement packet-compile` to compile and validate a WorkerTaskPacket just in time. Never dispatch raw task text or author the packet file directly.
6. Establish one change-set RED/repro baseline when required, implement within
   scope, run only cheap task checks per Txx, and record test impact for the next
   Leader-owned validation gate attempt.
7. Run event-triggered review when repository/task drift, parallel join, write-scope drift, validation failure, worker concern, obligation conflict, real-entrypoint gap, or review-window threshold requires it.
8. Use `specify-runtime implement task-start`, `result-merge --result-json`, and `task-accept` to update the lifecycle, execution state, tracker, and canonical task status atomically. Never edit those files or stage a temporary result file.
9. If `task-next` or `resume-audit` returns `reason_code: task-reopen-required`, execute the runtime-provided `implement task-reopen` action with the observed task/workflow revisions plus explicit reason and evidence. Preserve its immutable receipt, do not substitute stage-level `workflow reopen`, and if a workflow blocker remains active, clear it only through the returned `workflow.resolve` action.
10. Continue automatically until complete or genuinely blocked.

For terminal Implement proof after the item Activities complete, use one joined
Work, not a task packet's Work ID. Reuse an active exact `implement:<feature-id>`
Work if it owns the join; otherwise register it with `work begin --task-ref
implement:<feature-id> --summary <join-summary> --agent-id <id> --adapter-id <id>`.
Use the returned Work ID and fence with `work claim --current-work-id <id>
--current-work-fence <fence> --task-ref implement:<feature-id> --write-scope-json
<exact-path-array>` for the accepted product boundary and necessary feature
artifacts. Preserve all existing Work conflicts; finish accepted item Activities
through their normal owner before acquiring their scope. Use the joined
`SPECIFY_WORK_ID` / `SPECIFY_WORK_FENCE` for binding begin, convergence, seal,
apply and terminal handoff. Do not re-run accepted tasks or create a Git commit
just to close out an unborn branch. The binding must have an empty `item_id`.

After accepted source-changing joins and before the existing final convergence
attempt, first call the planner in the shared inline closeout contract for the
owned changed paths, then use its inputs to begin the native work/source binding.
Seal that exact binding with fresh verification observations. This uses
the existing logical gate; old worker checks do not prove a newly bound final
source version. The current binding must survive shared apply and terminal
Implement closeout.

## Minimum-Sufficient Packet And Result

Delegated packets contain objective, authoritative refs, bounded read/write scope, forbidden drift, validation, done condition, task-relevant `MP-*`/`CA-###`, consumer evidence, and recovery. Do not copy global policies or unrelated obligations.

Worker results contain status, changed paths, cheap task checks, test impact,
task-relevant obligation evidence, concerns, and recovery when failed/blocked.
The leader validates results and may advance dependency-safe work, but records
feature verification as pending; a worker result never consumes or approves a
heavyweight gate attempt.

## Obligation And Boundary Integrity

- Preserve task-relevant `MP-*` and `CA-###` IDs through packet, result, review, and closeout.
- If live evidence contradicts a protected requirement, architecture, target
  boundary, or user decision, park the task and emit an explicit handoff to the
  owning upstream phase. Stop rather than silently changing upstream truth;
  resume Implement only after that owner validates the repair.
- If only task metadata is stale, repair the task graph and regenerate the current packet.
- Require real-entrypoint consumer evidence when the task creates or changes routes, registries, providers, factories, handlers, UI entry points, or reusable integration surfaces.

## Blocker Recovery

Agent-owned technical blockers receive diagnosis and safe, progress-bound
retries. Do not retry unchanged failures. Preserve the task while an unknown
technical root cause enters a bounded Debug-grade recovery lane inside
Implement; do not invoke another user-invoked workflow automatically. Route
requirement/design/task truth defects through an explicit owning-phase
handoff-and-stop boundary.

Every terminal blocker records code/cause, owner, exact next action, evidence ref, unblock criteria, whether other tasks may continue, retry guidance, and stop condition.

## Final Reconciliation And Closeout

{{spec-kit-include: ../../command-partials/common/inline-project-cognition-update.md}}

Before completion:

Require `cognition.closeout.recovery.v1` through the shared closeout capability
check before the terminal tail; an older runtime follows its upgrade/recovery action.

- reconcile task graph, execution state, lifecycle records, worker results, and actual changed paths;
- verify every acceptance criterion and open `MP-*`/`CA-###` obligation;
- reconcile the validation ledger shared across Implement and Review,
  including each source fingerprint, result, covered Txx ids, and remaining
  attempt history; the combined workflow allows at most three logical gates;
- run required focused and broader validation once for the integrated change-set
  in the next Leader-owned attempt rather than once per Txx;
- confirm real-entrypoint evidence and no unresolved blocker/open gap;
- perform a broad diff review only when a review trigger fired or the changed surface is high risk; otherwise reuse accepted task validation and lifecycle evidence;
- for UI work, query the task's exact `design_change_ref`/`design_change_sha256`,
  `design_contract_ref`, and `ui-brief.md` through targeted
  `specify-runtime artifact show` calls, then run a visual convergence loop in a coordinated integrated attempt
  rather than per microtask: open the real entry point once per applicable
  surface/fingerprint, capture the required viewport/state matrix,
  inspect it against the returned contracts and original fidelity refs,
  repair observable drift, and recapture. Use Playwright screenshots or
  representative output as applicable; check overflow, browser
  console, keyboard/focus, and accessibility when triggered; distinguish tests passed from visual/interaction acceptance;
- task lifecycles preserve UI contract coverage and reference the shared attempt;
  persist typed evidence with `evidence_scope: integrated`. Do not run the full
  viewport/state capture loop per Txx. `pending-human-review` blocks verified
  closeout;
- update project cognition once from final changed paths and verification evidence through the shared planner-first `apply_argv` before terminal closeout when project truth changed. Shared apply writes the allowed receipt; do not stamp a second receipt. Inspect/repair/replay an existing durable intent rather than downgrade it to dirty fallback;
- only after the cognition receipt allows close, run `{{specify-subcmd:specify-runtime implement closeout --feature-dir "$FEATURE_DIR" --format json}}`.

`specify-runtime implement closeout` exclusively writes `implementation-handoff.json` and `implementation-summary.md` for mandatory system Review. Do not construct, edit, submit, or stage either file yourself. The runtime derives them from accepted lifecycle evidence and live contracts, validates their denominators and frozen Human Acceptance Universe, and keeps agent-only lifecycle details by reference.

Carry the validation ledger, logical gates, and attempt history into that
handoff without resetting it. Review owns the delivery gate. Interrupted
attempts may retry inside their gate; never open a fourth logical gate.

Implement does not own runtime identity for human acceptance. Do not create, infer, or prefill `reviewed_runtime_targets`; only `sp-review` creates immutable reviewed targets after the final integrated restart, evidence capture, and snapshot validation.

Successful implementation closeout reports task execution as complete but integrated product Review as pending, recommends `{{invoke:review}}`, and stops. Do not run system Review or human acceptance inside `sp-implement`. `sp-review` owns real-entrypoint startup, user-journey and wiring proof, bounded repair, final implementation summary, and acceptance preparation; `sp-accept` later owns the human verdict.
