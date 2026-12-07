# Do Closeout

Trigger: read before knowledge updates, final completion, source closeout, or a
blocked stop.

Preserved Contract: execution outcome and knowledge outcome are separate. A
successful native command does not by itself finish DO, and a useful proposal
does not turn a failed operation into a success.

Use fresh `do validate <id>` or the validation-backed `do next` result.

## Review delivery requirements

Before finishing or reporting a blocker, read current `delivery_guidance`
from closeout `do next` or `do validate`. The validation response can carry
guidance and a blocker at the same time. Follow
`delivery_guidance_page.next_argv` until all pages are checked. If guidance
is unavailable or partial, inspect its warnings and disclose unresolved
coverage; do not equate missing guidance with no requirements.

Account for each applicable project constraint in the final deliverable or
handoff (for example, a required QA worksheet or release note). Confirm
uncertain candidates; explain why a relevant constraint was not applicable or
was deferred. When the pinned schema supports it, submit optional
`guidance_dispositions` on validated `do complete` or `do finish`: each key
is the returned Learning ref, with value `applied`, `not_applicable`, or
`deferred`. This is an agent-reported note, not a passed check or rule promotion.
On older runtimes, read applicable project constraints through `learning list`
without a product-name filter, page the matching entries, and report decisions
in the handoff.

Unrecovered interrupted attempts anywhere in the session block validation,
finish and playbook updates, including optional steps/checks, superseded attempts
and older definition epochs. Explicit recovery is required even if a later
attempt passed; a recovered optional attempt need not rerun unless a frozen
required dependency needs its result.

`ready_to_finish` means the execution may be finalized; it is not already a
terminal receipt. Require `data.terminal=true` from complete/finish or a fresh
`do show <id>` before
claiming this invocation complete. If execution passed but method persistence
is still pending, report that split and resume only the missing knowledge step;
do not rerun an already successful external operation.

For ordinary verified reuse/update, prefer `do next` followed by its
`complete_argv`: add a truthful `change_summary` to `complete_input`.
`do complete` performs finish-pending, exact-template publication and
finish-saved through the existing owners. It does not execute native actions,
capture Learning, bypass source closeout, or turn `complete_ready` into a
terminal result. If publication fails, inspect the current revision and retry
complete with execution passed and knowledge pending; no successful operation
needs replay. Require the returned terminal state, or reread `do show`.

For a meaningful Learning signal or manual publication, preserve this order:

1. Finish validated execution with
   `do finish <id> --input-json '{"expected_revision":<current>,"knowledge_status":"pending"}'`.
   The runtime sets execution to passed only after the frozen checks and source
   closeout gates pass; the session remains resumable for knowledge persistence.
   Capture a policy-eligible Learning signal now, before method persistence,
   through `learning capture-auto --command sp-do --session-id <id>` or manual
   `learning capture --command sp-do --session-id <id>`. Routine passing output
   does not justify a lesson; a real capture registers its exact metadata scope.
2. After any Learning capture, `do complete` can finish the pending knowledge
   from a fresh revision. Alternatively call `playbook update` with the exact
   verified `method_definition` from `do show <id> --section method`, matching completed
   `session_id`, and current `base_digest` when updating an existing method.
   Do not publish the resolved instance as the parameterized template. An
   unchanged method still records usage and returns a receipt without creating
   another revision. Retain the returned `data.knowledge_receipt`.
3. Use the publication's `data.finish_argv` and `data.finish_input` to save the
   exact knowledge receipt at the current session revision. On older runtimes,
   read `do show <id>` for the post-publication revision and pass
   `knowledge_status="saved"` with the returned receipt as `knowledge`.

Use `not_applicable` with a concrete reason when no reusable method or usage
should be retained. Capture a significant sanitized Learning signal through its runtime
API when its policy permits; otherwise record the honest no-learning outcome.
Use `do finish` for not-applicable knowledge and the blocked branch below;
ordinary `do complete` publishes reusable method/usage knowledge.

## Source Mutation

If DO created or changed retained project source, scripts, tests, or configuration,
read [Source mutation](source-mutation.md) and apply its complete shared
`sp-do` closeout before `do finish`. It binds the existing session directory,
exact owned source paths, current checks, and runtime receipt. Failed, blocked,
or interrupted execution does not erase an owned source delta or its pending
closeout obligation.

When the operation only produced declared outputs or changed playbook/session
metadata, record the runtime's explicit `no_source_mutation` / not-applicable
disposition. Do not fabricate graph facts or call an invented cognition no-op
command. Cognition at intake is advisory; source-mutation closeout is a separate
completion gate and cannot be replaced with a stale map-status assertion.

## Blocked Exit and User Result

If validation returns `external_changes_review`, inspect every proposed path
before using its `resume_argv` and completing the recovery evidence. Only
acknowledge paths known to be unrelated. An empty write scope is not a blanket
exemption. Revalidate after the inspection; do not rerun verified actions or
revert changes you did not make just to clear a blocker.

Keep agent-owned diagnosis, local repair, retries, and state recovery inside the
same invocation. Stop only at a real authorization, credential/access, external
system, destructive decision, or unresolved user-owned boundary. Report the
session ID, failed step/check, exact sanitized cause, attempted recovery,
preserved outputs and source edits, next action, observable unblock condition,
and exact resume command. Never transfer routine runtime-state repair to the user.

For such a genuine blocker, use `do finish` with the current `expected_revision`
and the schema's `blocker`: category, owner `human` or `external`, cause,
attempted recovery, actual scoped evidence refs, next action, unblock criteria,
and resume point. Keep knowledge pending. A runtime-accepted blocker holds Work
ownership and returns `can_stop=true` with `terminal=false`; this permits an
honest blocked exit, never a completion claim. Agent-owned failures remain in
active recovery. Resume after resolution through `do resume` with fresh typed
recovery evidence and `side_effects_inspected=true`. Confirm
`processes_stopped=true` for process operations or `native_action_settled=true`
for nonprocess native operations; mixed operations require both. Follow
[Recovery Evidence](operation-contract.md#recovery-evidence): supply exactly one
scoped `evidence_ref` or bounded sanitized `evidence_text`, with a concrete reason
and the applicable confirmations true; do not provide a digest or prewrite the
protected session evidence directory. The inline alternative belongs to
`do resume` recovery, not `do finish`'s `blocker.evidence_refs`.
Resolving an external blocker does not silently recover or retry a separately
interrupted attempt.

The final response must state the actual operation outcome, what was verified,
requested output locations, whether a method was reused/updated/proposed, and
any remaining gap. Explain a measured efficiency gain only if comparable
observations support it; do not turn a single faster run into a broad claim.
Project-local methods are not automatically committed or shared across machines.
