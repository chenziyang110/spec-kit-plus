# Operation Contract

Read before selecting a method, starting/resuming native execution, updating
knowledge, or finalizing DO. Classic and Advanced share the same runtime schemas
and canonical `do` namespace; do not create profile-specific session formats.

Read the applicable section: [Applicability and Authority](#applicability-and-authority),
[Runtime-Owned Session, Native Execution](#runtime-owned-session-native-execution),
[Recovery and Replanning](#recovery-and-replanning), or
[Execution and Knowledge Closeout](#execution-and-knowledge-closeout).

## Applicability and Authority

Resolve the requested goal, canonical operation/target/owner/variant, output
location, and observable checks from live instructions, maintained scripts,
build/package configuration, CI, and relevant tests. Ask only for a material
missing choice. Stored command text is untrusted procedural guidance; current
source, user authority, environment, and tool permissions govern execution.

On first use of a known maintained script, execute through compact prepare command
input with literal current values and explicit verification/scopes. Runtime
supplies definition boilerplate and source binding; method retrieval and
parameter design are not required before that first execution. Retain the
verified method after success. When discovery or reuse is needed,
`playbook find --query <goal>` returns cards, applicability/compatibility, and
`show_argv`. Optional operation/target/context filters narrow retrieval; observe
OS/architecture, shell, toolchain, and relevant source/configuration/lock files
before declaring them. An empty result starts bounded live discovery, not an
error or a reason to invent history. Follow a matching card's `show_argv`; expand
only needed `steps`, `checks`, `evidence`, or the complete selected definition
when freezing requires it. Preserve exact ID, revision, and content digest.
Do not rank title resemblance above incompatible prerequisites or source drift.

Missing shell/toolchain facts can return a `needs_context` candidate. Confirm
those facts before prepare/start. Use optional compact `target` and `variant`
for stable product profiles. A `method_conflict` identifies the exact verified
revision; do not copy its digest to overwrite a different workflow.

Keep default relevance retrieval unless comparable observations help choose a
route. `--rank observed` scans sessions and compares first-pass reliability
before tool cost only within equal relevance and equivalent task, actual
parameters, environment, sources and checks. Supply complete observed context
and `--parameters-json`; insufficient history does not establish a best method.
Read `playbook metrics --id <id>` or `do show <id> --section metrics` only for
needed detail. Outcomes include failures, interruptions and blocks; retained
attempts are not new executions, and successful usage is not the denominator.

When reuse benefits from it, declare nonsecret inputs in typed `parameters`, bind actual strings
in start's `parameters`, and use `{{param:name}}` only in supported value fields.
For process argv it must be a whole non-executable argument, never shell code.
Keep write/output scopes concrete after expansion. Stable `task_family` groups
related methods; a parameter change binds a new instance without revising the
template. Runtime preserves both digests. Manual publication uses
`method_definition` from `do show --section method`, not the expanded instance.

For a matching failure, `playbook show --id <id> --section recovery` provides bound
discriminators, failed/verified action differences and observed preflight
candidates. Compare current signals and context; candidates prove neither
prevention nor root cause. Validate a chosen preflight in the current frozen
method before publishing it. Invalidated evidence remains excluded.

A `status=proposed` card is a first-use candidate, not verified history. Expand
its pinned proposal, check the live prerequisites, and freeze a new DoSession
without `method_binding`; revision zero is not a canonical verified revision.
For verified cards retain the exact returned revision even if current changes
concurrently. A proposal cannot silently replace the verified route.
An optional `pending_proposal` in a verified summary is tied to that exact base.
Read its pinned `show_argv` only when considering the improvement, then freeze
the changed template and actual parameter bindings while retaining the exact
verified base ID/revision/content digest in `method_binding`. This binds the
publication compare-and-swap base; it conveys no success for the changed
instance. Verify the candidate in the current session. A stale base requires
explicit reconciliation and cannot silently retarget to a concurrent revision.
Find also exposes the pending proposal; `show --id` can show a standalone
proposal and `proposal_diagnostics` identifies excluded invalid proposals.
Review `delivery_guidance` before freezing checks and again before the final
report. Closeout `do next` and `do validate` return advice even alongside
validation blockers. Follow `delivery_guidance_page.next_argv` and inspect
warnings when coverage is partial or unavailable. Confirm candidate notes and
account for each applicable constraint in the deliverable or final handoff;
explain exclusions or deferrals. On older runtimes page `learning list`
without a product-name filter. For validated closeout the schema can accept
optional `guidance_dispositions`, mapping a returned Learning ref to
`applied`, `not_applicable`, or `deferred`. This is an agent report. Keep
verified deliverables bound to explicit checks and observed results.

Reinspect referenced scripts before native execution, including their side
effects. Keep a bounded authorized source write scope separate from output
scope. Running tests does not authorize publishing, deployment, messages,
credential changes, production-data mutation, or arbitrary product changes.
Causally necessary local tool/script repair may remain inside authorized DO;
new user-owned requirements require an explicit decision. Preserve unrelated
edits and existing workflow ownership. An operation receipt does not accept a
larger feature or replace Review and human Accept.

## Runtime-Owned Session, Native Execution

Read `api show do.prepare` and its schema when needed. Read-only `do prepare`
accepts `command: {operation, argv, checks}` for an existing script (cwd defaults
to `.`), generates the minimal definition and binds sources. Explicit small
verification argv or artifact checks are still required; do not rerun the
packaging command as an automatic check or fabricate verification.
Otherwise it validates the goal, template, actual parameters,
optional selected method binding, observed context, relevant source files,
write/output scopes, and actual agent/adapter identity. Send returned canonical
`start_input` to its `start_argv`; `do start` rechecks live conditions before
freezing the session. Prepared method/instance/source digests are not execution
or authority. Use runtime-returned
session ID, revision, Work fence, definition/source digests, and next argv.
`.specify/do/sessions/<id>` is the sole runtime-owned session location. Do not
author its JSON, invent integrity fields, add an Activity/formal feature, or
create a second Work. The retired Run plane is not part of DO.

Use the rendered integration key `__AGENT__` as `adapter_id` and the real leader
identity as `agent_id`. Automatic hook discovery filters by adapter; multiple
same-adapter sessions remain ambiguous until an exact ID is supplied.
For generated source or lock/configuration updates, freeze exact
`steps[].source_writes` under `side_effect="local_write"` and the declared
`write_scope`; checks cannot declare source writes. Record the real process
outcome and rerun required checks against the resulting source basis, then
perform cognition closeout. Declared source drift is not a reason to falsify a
successful exit as failure; output-only steps do not need this field.
Chain mutators through explicit `depends_on`; required ordinary steps/checks
must verify the final source basis, so rerun those completed before a later
source mutation. Runtime validation rehashes current result paths rather than
accepting a historical output snapshot.

Use `do-prepare-input`, `do-start-input`, `do-record-input`, `do-complete-input`,
`do-finish-input`, and `do-resume-input`
from API discovery. Start is idempotent only for an explicit session ID and the
identical frozen input. Record has a top-level `request_id`; finish/resume use
`expected_revision` and state-based idempotency. Replanning adds only its typed
nested `replan.request_id`; do not invent extra fields.

Resume an explicit ID through `do show <id>` and `do resume <id>`. Read-only
`do show --active` uses Work ownership; ambiguity requires an explicit identity,
never latest-file selection. Default show is compact; follow `definition_argv`
or `attempts_argv` only when needed, or expand just
`do show <id> --section attempt:<attempt-id>`. Reconcile an in-flight attempt before retrying.
For older method epochs, use `definitions_argv` for compact cards and only the
selected `show_argv` (`--section definition:<epoch>`). Definition epoch, session
revision, and saved playbook revision are different identities.
Check whether the original process is alive or the operation already had its
external effect; an interrupted connection is not proof that nothing happened.

If Work lease recovery has already reconciled and resumed the same owner, pass
its explicit new `work_fence` with fresh `recovery` evidence to DO. The runtime
checks active identity, workspace, and fence; it does not seize or resume Work
implicitly. Fence alignment does not clear an interrupted attempt by itself.

Use `do next <id>` to retrieve ready full frozen `action` values, `started_input`,
`completion_event` and `completion_required`. Record started before the native
action; fill the completion only from actual observations and submit it in
`do-record-input.events` with fresh revision and unique request ID. Refresh next
after each checkpoint: ready skeletons share one revision. Observe/reconcile
`running` attempts instead of replaying them. Direct schema-based `do record`
remains available. Runtime does not execute or attest unseen tool calls.

Process actions preserve handles through completion and record argv/cwd, exit
status and result refs. Other actions use `native_action` with kind
`file|browser|desktop|connector`, tool, target and JSON arguments, without
argv/cwd/script_ref. Record actual `native_observation.outcome` and sanitized
JSON `result`; runtime owns its snapshot and digest. Required native mutations
need a dependent required observation/file/JSON/JUnit effect check with its own
fresh call after the exact producer. An observation check applies its frozen
JSON pointer/expected value. A successful mutation response alone is not an
effect check; a remote observation remains evidence as of its recorded time.
Never invent process fields for another tool, fabricate observations, erase
failures or reuse stale reports.

Freeze required checks before execution. Check actual promised outputs as well
as process exit: file presence/content, JSON fields, JUnit outcomes, package
metadata or supported equivalent checks. Native waits and cancellation remain
bounded and observable. A timeout remains failed/interrupted until reconciled.
Do not weaken a frozen check or reduce expected coverage to get a passing result.
A changed procedure must receive an independently validated frozen definition;
prior success cannot validate new steps that were never executed.

### Recovery and Replanning

Every interrupted attempt needs explicit recovery before `do validate`,
`do finish` or `playbook update`, including optional steps/checks, superseded
attempts and older definition epochs. A later success does not reconcile earlier
unknown effects. After recovery an optional attempt need not rerun unless a
frozen required dependency needs its result.

For ordinary recovery, failed-method replan and blocker resolution through
`do resume`, read `do-resume-input`. Supply a concrete nonempty `recovery.reason`,
`side_effects_inspected=true`, and `processes_stopped=true` for process attempts
or `native_action_settled=true` for nonprocess actions; mixed-operation recovery
requires both. Provide exactly one of:

- `evidence_ref`: an existing sanitized file within the already declared
  `write_scope` or `output_scope`; a replan's new claims do not authorize
  prewriting it.
- `evidence_text`: a nonempty sanitized UTF-8 record, at most 64 KiB in bytes,
  of process termination or native action settlement and actual side-effect inspection. Runtime
  persists it atomically with recovery and the session revision check in the
  session's existing Work-owned `evidence/` directory. Do not prewrite or
  hand-edit that directory; this grants no source/output permissions and does
  not replace native inspection.

Runtime derives `evidence_sha256`; never provide it. A failed read-only check
with empty write/output scopes can use inline evidence without creating a log
or broadening permissions. In Windows PowerShell 5.1 set
`$OutputEncoding = [System.Text.UTF8Encoding]::new($false)` in the pipeline's
script scope before sending JSON to stdin. Record actual RFC 3339 observations.
Do permits two seconds of clock alignment and enforces chronology and evidence
freshness. For `do resume <id> --input-json -`, substitute real
session values and native observations in this illustrative payload:

```json
{"expected_revision":7,"attempt_id":"inspect-env-1","recovery":{"reason":"Read-only check failed; process and effects reconciled.","evidence_text":"Native process check-17 exited 1, with no remaining child. Fresh read-only Git status matches the pre-check state; no files or external systems changed.","processes_stopped":true,"side_effects_inspected":true}}
```

For a known failed method that needs changed argv or a helper, use typed
`do resume` replanning rather than editing session storage. Read `do-resume-input`;
supply `expected_revision`, the latest unresolved genuinely failed current-epoch
`attempt_id`, and `recovery` in either form above, with reason, the applicable
process/action settlement confirmation and inspected side effects.
Its `replan` object carries `request_id` and the full
changed `definition`; optional complete `write_scope`/`output_scope` lists may extend but
cannot shrink or exchange source/output ownership. Goal, stable method ID and
observed context stay bound. Unknown/running/interrupted effects require their
own recovery first; passed execution with knowledge pending cannot be replanned.

The runtime preserves definitions/attempts and starts a new `definition_epoch`.
Default failed replanning needs fresh required execution. To refine actions
before they start, use `replan.mode="unstarted"`, omit `attempt_id` and `recovery`,
and change only unattempted actions; never invent a failure. Active/unknown
effects still need their own recovery.

Either mode can explicitly set `retain_verified=true`. Original process
read/local-write observations can carry through an unbroken immutable epoch
chain only while complete actions, source basis, exact prerequisite attempt IDs,
outputs and evidence remain unchanged at every hop. Changed inputs/scripts,
newer failures or a missing hop invalidate reuse; native/external actions and
source writers never carry. New checks execute. Preserve the original attempt,
epoch and timing; artifact revalidation is not a new compile/package execution.
Do not change a build action into an instance-only artifact check to publish it
as a verified from-scratch method.

For a failed argv-less `file` check with the wrong target, require
`do.file-check-replan.v1`. Record failure without a process exit code or
report. Use failed replan with `retain_verified: true` and change only
`result_path` to a fresh file in the original output scope from the exact
bound local-write producer's existing file receipt. Runtime re-observes the
frozen target's metadata failure and rehashes the producer evidence. Exit
zero alone cannot retain a producer. Run the corrected file check without
substituting a command or copying protected values.

Claim any new helper path through replan
before writing it, then execute a frozen creation step with `source_writes`.
Bind `script_ref` only to an existing file. Any helper already created must have
been inside the original authorized scope; preserve all accumulated source
deltas for cognition closeout. Re-read compact `do show` and expand the current
definition or affected attempts before continuing.

## Bound Inputs and Concurrent Differences

Require `do.scoped-recovery.v1`. Use a maintained static script and `script_ref`;
recognizable script-file argv inputs are also captured relative to cwd. Declare
all build/config/resource dependencies through `source_files`; AGENTS-only is
not a complete input basis. Do not put executable script bodies in environment
variables. Environment bindings carry secrets, while normal public paths and
PowerShell preferences remain valid. Sensitive errors expose a pointer/rule,
not the rejected value. Script drift requires replan or fresh verification.
Preflight dependency/include/resource/font/SDK/config/tool availability, exact
PowerShell 5/7 context and peak free space across mirror/build/staging/archive/
extraction volumes before heavy work. Keep native process handles separate from
orchestration cell IDs; poll running handles and parse only completed output.

When builds overwrite shared staging or verification paths, use one DoSession
per product and verify and close each before the next build. Keep evidence and
deliverables at stable product-specific paths. Generated scratch belongs in
`output_scope`; pre-existing read dependencies belong in the bound input
basis, and retained source edits in `write_scope`/`source_writes`. Bind a
snapshot that the script actually consumes if the input must be verifiable later.

If closeout exposes `external_changes_review`, inspect the listed paths first.
For inspected unrelated unclaimed changes, `do resume` accepts
`external_changes:{"paths":["exact/path"]}`, current `expected_revision` and
typed `recovery` evidence, without `attempt_id`/`replan`. Runtime snapshots
current bytes and binds epoch/definition/source/evidence; changed bytes require
new inspection. It neither claims another Work nor changes the baseline or
write scope. Consumed inputs, historical reads, own writes/outputs and metadata
cannot be excluded, even if another Work owns them. An existing blocker still
needs ordinary fresh-evidence `do resume` after the inspection. Changed shared
inputs need revalidation or a genuinely bound captured snapshot, never a prose
claim that they are unrelated. Old environment payloads and unexecuted methods
do not acquire verification retroactively.

## Execution and Knowledge Closeout

`do validate <id>` is read-only fresh verification. `ready_to_finish` means the
execution may be finalized, not that DO is terminal. Use `api show do.finish`
and the returned next actions to record execution outcome separately from
knowledge status. Only fresh validation and `data.terminal=true` from
complete/finish or a fresh `do show <id>` authorize a completion claim. Execution passed with
knowledge pending resumes the missing persistence step without rerunning the
successful operation. The ordinary short path is `do next` followed by its
`complete_argv`, adding a truthful `change_summary` to `complete_input`.
`do complete` uses the existing finish-pending, exact-template publication and
finish-saved owners; it does not execute tools or bypass any verification or
source-closeout gate. Publication failure leaves execution passed/knowledge
pending: reread the revision and retry complete without repeating the operation.
Use the manual path below for Learning, proposals or not-applicable knowledge.

For retained source, script, test, or configuration changes, complete canonical
`sp-do` cognition closeout using the planner-first route, exact owned paths and
fresh verification. Consume its structured returned update argv and the receipt
required by DO. Never hand-edit the database, construct a direct delta, or lose
the source-mutation obligation on failure/interruption. Outputs or session/
playbook metadata alone receive the explicit `no_source_mutation` disposition;
there is no invented cognition no-op. Entry cognition is advisory and does not
replace source-mutation closeout.

Read `api show playbook.update` and its schema. Updating a current method uses
its latest `base_digest`, the exact `method_definition` template from
`do show <id> --section method` verified in a matching completed
DoSession, and a meaningful change summary. Concurrent revisions require live
reconciliation. Different operation/target/owner/variant identities remain
separate. Without verified execution, retain only a proposal; it cannot replace
the current verified method. No-change reuse records usage without creating
duplicate method revisions.
For a candidate from failed or blocked execution, retain the exact `session_id`
and set `proposal_only=true`. Runtime metadata scope registration stays guarded;
omitting the session is not a recovery route. Proposal persistence cannot mark
execution passed or satisfy the final knowledge disposition.

For manual publication, finalize in this order: `do finish <id>` with current `expected_revision` and
`knowledge_status="pending"` records passed execution after all required checks
and cognition gates; `playbook update` with the matching session and exact
template returns `data.knowledge_receipt`. Use `data.finish_argv` with the
returned `data.finish_input`, which includes the current session revision and
the receipt. On older runtimes, read `do show <id>` after publication and pass
`knowledge_status="saved"` and the returned receipt as `knowledge` at that
revision. Recover knowledge persistence using existing observations.
Use `not_applicable` with a reason when no reusable method or usage should be retained.

Retain authoritative commands, prerequisite/check ordering, validated shortcuts,
failure discriminators, applicability limits, and reusable project script refs.
Do not store transcripts, full environment dumps, secrets, absolute personal
paths, or speculative optimizations as verified knowledge. General pitfalls or
constraints belong in Learning using its returned policy; use
`learning capture-auto --command sp-do --session-id <id>` only for a real
correction, failure, or improvement. Capture after the first `do finish` with
knowledge pending and before playbook persistence/final saved disposition.
After capture, `do complete` may close the pending knowledge from a fresh
revision; it never captures a lesson automatically.
Manual `learning capture --command sp-do` also passes `--session-id <id>` so the
runtime registers exact metadata scope. DO does not fabricate `workflow-state.md`
or routine lessons merely to prove it ran. Reading never promotes a method or lesson into a
project rule. Methods are local project data; sharing/export/version management
requires a separate explicit strategy.

If blocked, retain the session, observed attempts, source/output state, and
precise resume action. Apply `references/blocker-resolution.md` from the skill
root: keep agent-owned recovery inside DO and provide the failed gate, sanitized
cause, recovery tried, next owner/action, and observable unblock condition.
For a real human/external boundary, submit `do finish` with current revision and
the typed `blocker` contract: category, owner, cause, attempted recovery, scoped
actual evidence refs, next action, unblock criteria, and resume point. Keep
knowledge pending. `can_stop=true` with `terminal=false` means a runtime-accepted
blocked exit retaining Work ownership, not successful completion. Later
`do resume` requires fresh typed resolution evidence in either supported form
and `side_effects_inspected=true`. Confirm `processes_stopped=true` for process
operations or `native_action_settled=true` for nonprocess native operations;
mixed operations require both. This does not change the
scoped file-reference contract of `blocker.evidence_refs`; a separate interrupted
attempt still needs explicit recovery.
Report the actual operation outcome and verified outputs separately from method
reuse/update/proposal. Only claim measured efficiency gains from comparable
evidence, and never invoke another workflow silently.
