package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/query"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtimegate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

// The immutable repair record is the publication decision. Recovery can finish
// publishing its successor after a crash without guessing which input won.
type closeoutRepairRecord struct {
	Original    closeoutIntent `json:"original"`
	Replacement closeoutIntent `json:"replacement"`
	// Runtime-derived only: a stale, unpublished source proof may be replaced
	// after its update committed. The old input and update remain immutable.
	SupersededUpdateID string `json:"superseded_update_id,omitempty"`
}

func validateCommittedSourceRepair(record closeoutRepairRecord) error {
	if record.SupersededUpdateID == "" {
		return nil
	}
	old, next := record.Original, record.Replacement
	if old.State != "pending_update" && old.State != "pending_validation" && old.State != "receipt_recorded" {
		return fmt.Errorf("published closeout intents cannot be superseded")
	}
	if old.StrongBinding == nil || next.StrongBinding == nil || old.StrongBinding.ID == next.StrongBinding.ID || old.StrongBinding.WorkID != next.StrongBinding.WorkID {
		return fmt.Errorf("committed source repair requires a different proof for the same native Work")
	}
	if old.UpdateID != "" && old.UpdateID != record.SupersededUpdateID {
		return fmt.Errorf("committed source repair changed the original update binding")
	}
	return nil
}

type closeoutReplayError struct {
	IntentID string
	Err      error
}

func (err *closeoutReplayError) Error() string {
	return fmt.Sprintf("replay older closeout intent %s: %v", err.IntentID, err.Err)
}
func (err *closeoutReplayError) Unwrap() error { return err.Err }

var (
	closeoutRepairAfterJournalHook         func() error
	closeoutRepairAfterReplacementHook     func() error
	closeoutRepairAfterOriginalRemovalHook func() error
)

func closeoutRecoveryArgv(paths rt.Paths, action, id, digest string) []string {
	argv := []string{"specify-runtime", "cognition", "closeout", action, "--project-root", paths.Root, "--intent-id", id}
	if digest != "" {
		argv = append(argv, "--expected-digest", digest)
	}
	return append(argv, "--format", "json")
}

// Returned recovery_cwd changes where the command will be launched. Bind its
// argv to the target runtime itself, not a relative path calculated from the
// caller's current (possibly different project's) directory. Never persist
// this absolute executable into a portable scope receipt.
func boundRecoveryArgvForCwd(paths rt.Paths, argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	executable := fixedProjectRuntime(paths.Root)
	if executable == "" {
		var err error
		executable, err = os.Executable()
		if err != nil {
			return nil
		}
		executable, err = filepath.Abs(executable)
		if err != nil {
			return nil
		}
	}
	return append([]string{executable}, argv[1:]...)
}

func closeoutDebtRecoveryData(paths rt.Paths, data map[string]any, debt *mutationCognitionGraphDebt) {
	if debt == nil || debt.CauseCode != rt.GreenfieldBaselineHasProjectCodeReason {
		return
	}
	data["recovery_cwd"] = paths.Root
	data["recovery_argv"] = boundRecoveryArgvForCwd(paths, debt.RecoveryArgv)
	data["recovery_workflow_routes"] = query.RebuildAction().WorkflowRoutes
}

// Some cognition commands resolve the project from cwd rather than accepting
// --project-root. State the actual invocation directory in the response.
func closeoutBaselineRecoveryData(paths rt.Paths, data map[string]any, err *update.CloseoutBaselineError) {
	data["cause_code"], data["baseline_readiness"] = err.CauseCode, err.Readiness
	data["error"], data["recommended_next_action"] = err.Error(), err.Action
	data["recovery_cwd"] = paths.Root
	argv := []string{"specify-runtime", "cognition", "status", "--format", "json"}
	switch err.Action {
	case runtimegate.RepairStatusAction:
		argv = []string{"specify-runtime", "cognition", "repair-status", "--format", "json"}
	case runtimegate.FinalizeUpdateAction:
		argv = []string{"specify-runtime", "cognition", "validate-build", "--format", "json"}
	case "inspect_incompatible_store":
		argv = []string{"specify-runtime", "cognition", "archive-incompatible-store", "--inspect", "--project-root", paths.Root, "--format", "json"}
	case "run_map_scan_build":
		data["recovery_workflow_routes"] = query.RebuildAction().WorkflowRoutes
		data["recovery_instruction"] = "Build the full project cognition baseline in this project, then retry the same bounded closeout; keep any existing durable intent for exact recovery."
	}
	data["recovery_argv"] = boundRecoveryArgvForCwd(paths, argv)
}

func closeoutRetainedIntentRecoveryData(paths rt.Paths, id string, data map[string]any) {
	if committed, err := closeoutCommittedUpdate(paths, id); err == nil && committed != "" {
		data["committed_update_id"] = committed
		data["baseline_recovery_action"], data["baseline_recovery_argv"] = data["recommended_next_action"], data["recovery_argv"]
		delete(data, "recovery_workflow_routes")
		data["recommended_next_action"] = "inspect_closeout_intent"
		data["recovery_argv"] = boundRecoveryArgvForCwd(paths, closeoutRecoveryArgv(paths, "inspect", id, ""))
		data["recovery_instruction"] = "The existing intent already committed. Inspect the exact journal before changing the generation; preserve both the durable owner and audit history."
	}
}

func closeoutRepairPath(paths rt.Paths, id string) string {
	return filepath.Join(paths.RuntimeDir, "closeout-repairs", id+".json")
}

func closeoutReplacement(original closeoutIntent, verification []update.VerificationEvidence) closeoutIntent {
	return closeoutReplacementWithBinding(original, verification, original.StrongBinding)
}

func closeoutReplacementWithBinding(original closeoutIntent, verification []update.VerificationEvidence, binding *closeoutBinding) closeoutIntent {
	next := original
	next.StrongBinding = binding
	next.State = "pending_update"
	next.UpdateID, next.UpdateOutcome, next.ActiveGenerationID = "", "", ""
	next.ChangedBasis = nil
	next.VerificationOverride = append([]update.VerificationEvidence{}, verification...)
	next.RepairsIntentID = original.ID
	next.InputDigest = storedCloseoutIntentDigest(next)
	next.ID = "intent-" + next.InputDigest[:24]
	return next
}

func loadCloseoutRepair(paths rt.Paths, id string) (closeoutRepairRecord, error) {
	if !validCloseoutIntentID(id) {
		return closeoutRepairRecord{}, fmt.Errorf("invalid repair intent ID")
	}
	raw, err := os.ReadFile(closeoutRepairPath(paths, id))
	if err != nil {
		return closeoutRepairRecord{}, err
	}
	var record closeoutRepairRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return record, fmt.Errorf("invalid closeout repair record")
	}
	if record.Original.ID != id {
		return record, fmt.Errorf("repair record does not bind its original intent")
	}
	if err := validateCloseoutIntentIdentity(record.Original); err != nil {
		return record, err
	}
	if err := validateCloseoutIntentIdentity(record.Replacement); err != nil {
		return record, err
	}
	if err := validateCommittedSourceRepair(record); err != nil {
		return record, err
	}
	if record.Replacement.StrongBinding != nil {
		proof := record.Replacement.StrongBinding
		if proof.Workflow != record.Original.Workflow || proof.Scope != record.Original.Scope || !equalCloseoutPaths(proof.OwnedDelta, record.Original.ChangedPaths) || record.Original.StrongBinding != nil && proof.WorkID != record.Original.StrongBinding.WorkID {
			return record, fmt.Errorf("repair cannot change the native owner or original delta")
		}
	}
	want, _ := json.Marshal(closeoutReplacementWithBinding(record.Original, record.Replacement.VerificationOverride, record.Replacement.StrongBinding))
	actual, _ := json.Marshal(record.Replacement)
	if !bytes.Equal(want, actual) {
		return record, fmt.Errorf("repair record changes fields outside verification/current source proof")
	}
	return record, nil
}

// Query every generation: a crash after the database commit can leave the
// durable intent looking uncommitted, and the active generation can change.
func closeoutCommittedUpdate(paths rt.Paths, id string) (string, error) {
	st, err := store.OpenExisting(paths)
	if err != nil {
		return "", fmt.Errorf("cannot establish whether closeout committed: %w", err)
	}
	defer st.Close()
	rows, err := st.DB().QueryContext(context.Background(), `SELECT id, attrs_json FROM updates WHERE json_extract(attrs_json, '$.closeout_intent_id') = ?`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	found := ""
	for rows.Next() {
		var updateID, attrsJSON string
		if err := rows.Scan(&updateID, &attrsJSON); err != nil {
			return "", err
		}
		var attrs struct {
			IntentID string `json:"closeout_intent_id"`
		}
		if err := json.Unmarshal([]byte(attrsJSON), &attrs); err != nil {
			return "", fmt.Errorf("cannot inspect update binding")
		}
		if attrs.IntentID == id {
			if found != "" {
				return "", fmt.Errorf("intent has multiple committed update bindings")
			}
			found = updateID
		}
	}
	return found, rows.Err()
}

func closeoutCommitInActiveGeneration(paths rt.Paths, updateID string) (bool, error) {
	st, err := store.OpenExisting(paths)
	if err != nil {
		return false, err
	}
	defer st.Close()
	active, err := st.ActiveGenerationID(context.Background())
	if err != nil {
		return false, err
	}
	var generation string
	if err := st.DB().QueryRowContext(context.Background(), `SELECT generation_id FROM updates WHERE id = ?`, updateID).Scan(&generation); err != nil {
		return false, err
	}
	return active == generation, nil
}

// Older runtimes persisted first-code closeout intents and sometimes committed
// the audit-only needs_rebuild update before failing the closeout. Only the
// same current native owner and the exact queue head may convert that record
// into visible graph debt. Never replay the audit into a different generation.
func greenfieldReplayDebtCandidate(paths rt.Paths, scopeDir, scope string, intent closeoutIntent) ([]string, string, error) {
	effective, err := greenfieldDebtScope(paths, scopeDir, scope, closeoutIntentUpdateInput(intent), intent.ChangedPaths, intent.StrongBinding, intent.DoBinding, intent.ScopedRegistrationJSON)
	if err != nil || len(effective) == 0 {
		return nil, "", err
	}
	pending, err := listCloseoutIntents(paths)
	if err != nil {
		return nil, "", err
	}
	if len(pending) == 0 {
		return nil, "", fmt.Errorf("greenfield debt replay requires the exact durable closeout")
	}
	if pending[0].ID != intent.ID {
		return nil, "", &closeoutReplayError{IntentID: pending[0].ID, Err: fmt.Errorf("greenfield debt replay requires the exact oldest durable closeout")}
	}
	committed, err := closeoutCommittedUpdate(paths, intent.ID)
	if err != nil {
		return nil, "", err
	}
	if committed == "" {
		if intent.State != "pending_update" || intent.UpdateID != "" || intent.UpdateOutcome != "" || intent.ActiveGenerationID != "" {
			return nil, "", fmt.Errorf("legacy first-code intent does not prove an uncommitted update")
		}
		return effective, "", nil
	}
	if (intent.State != "pending_update" && intent.State != "pending_validation") || (intent.UpdateID != "" && intent.UpdateID != committed) || (intent.UpdateOutcome != "" && intent.UpdateOutcome != update.ResultNeedsRebuild) {
		return nil, "", fmt.Errorf("legacy first-code intent does not identify an unfinished rebuild audit")
	}
	status, err := rt.ReadStatus(paths)
	if err != nil {
		return nil, "", err
	}
	if status.LastUpdateID != committed || status.LastUpdateOutcome != update.ResultNeedsRebuild || (intent.ActiveGenerationID != "" && intent.ActiveGenerationID != status.ActiveGenerationID) {
		return nil, "", fmt.Errorf("legacy first-code audit is not the current update in its original generation")
	}
	st, err := store.OpenExisting(paths)
	if err != nil {
		return nil, "", err
	}
	defer st.Close()
	var generation, outcome, reason, changed, nodes, claims, slices, rawAttrs string
	if err := st.DB().QueryRowContext(context.Background(), `SELECT generation_id, result_state, "trigger", changed_paths_json, affected_nodes_json, affected_claims_json, affected_slices_json, attrs_json FROM updates WHERE id = ?`, committed).Scan(&generation, &outcome, &reason, &changed, &nodes, &claims, &slices, &rawAttrs); err != nil {
		return nil, "", err
	}
	var attrs struct {
		IntentID    string          `json:"closeout_intent_id"`
		Workflow    string          `json:"workflow"`
		Rebuild     string          `json:"rebuild_reason"`
		ScopeResult string          `json:"scope_result_state"`
		PathChanges json.RawMessage `json:"path_changes"`
	}
	var recordedPaths []string
	if json.Unmarshal([]byte(rawAttrs), &attrs) != nil || json.Unmarshal([]byte(changed), &recordedPaths) != nil || generation != status.ActiveGenerationID || outcome != update.ResultNeedsRebuild || reason != intent.Reason || attrs.IntentID != intent.ID || attrs.Workflow != intent.Workflow || attrs.Rebuild != rt.GreenfieldBaselineHasProjectCodeReason || attrs.ScopeResult != update.ResultNeedsRebuild || !equalCloseoutPaths(recordedPaths, effective) || (len(intent.ChangedBasis) > 0 && !equalCloseoutPaths(intent.ChangedBasis, effective)) {
		return nil, "", fmt.Errorf("legacy first-code journal does not match the exact owner and scope")
	}
	for _, raw := range []string{nodes, claims, slices, string(attrs.PathChanges)} {
		var values []json.RawMessage
		if json.Unmarshal([]byte(raw), &values) != nil || len(values) != 0 {
			return nil, "", fmt.Errorf("legacy first-code journal cannot prove that it was audit-only")
		}
	}
	return effective, committed, nil
}

func publishCloseoutRepairLocked(paths rt.Paths, record closeoutRepairRecord) error {
	if err := validateCloseoutIntent(paths, record.Original); err != nil {
		return err
	}
	if err := validateCloseoutIntent(paths, record.Replacement); err != nil {
		return err
	}
	committed, err := closeoutCommittedUpdate(paths, record.Original.ID)
	if err != nil {
		return err
	}
	if committed != "" && record.SupersededUpdateID == "" {
		return fmt.Errorf("repair is forbidden: original intent already committed")
	}
	if record.SupersededUpdateID != "" {
		if err := validateCommittedSourceRepair(record); err != nil {
			return err
		}
		if committed != record.SupersededUpdateID {
			return fmt.Errorf("committed source repair no longer binds the exact original update")
		}
		current, err := closeoutCommitInActiveGeneration(paths, committed)
		if err != nil || !current {
			return fmt.Errorf("committed source repair requires the original active generation: %v", err)
		}
		if requireCloseoutIntentCurrentBinding(paths, record.Original) == nil {
			return fmt.Errorf("committed source repair requires an actually stale original proof")
		}
	}
	prepared, err := prepareCloseoutInput(paths, record.Replacement.Workflow, record.Replacement.PayloadJSON, record.Replacement.DeltaSessionID, record.Replacement.VerificationOverride, record.Replacement.CommitRange)
	if err != nil {
		return err
	}
	if len(prepared.Missing) != 0 || !equalCloseoutPaths(prepared.ChangedPaths, record.Original.ChangedPaths) {
		return fmt.Errorf("repair does not preserve the complete original closeout scope")
	}
	if prepared.DeltaDigest != record.Replacement.DeltaDigest {
		return fmt.Errorf("delta session changed before repair publication")
	}
	if err := requireCloseoutIntentCurrentBinding(paths, record.Replacement); err != nil {
		return err
	}
	original, err := loadCloseoutIntent(paths, record.Original.ID)
	if err == nil {
		want, _ := json.Marshal(record.Original)
		actual, _ := json.Marshal(original)
		if !bytes.Equal(want, actual) {
			return fmt.Errorf("original intent changed after repair was prepared")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	replacement, err := loadCloseoutIntent(paths, record.Replacement.ID)
	if err == nil {
		if replacement.InputDigest != record.Replacement.InputDigest {
			return fmt.Errorf("replacement intent digest changed")
		}
	} else if os.IsNotExist(err) {
		committed, err := closeoutCommittedUpdate(paths, record.Replacement.ID)
		if err != nil {
			return err
		}
		if committed == "" {
			if err := writeCloseoutIntent(closeoutIntentPath(paths, record.Replacement.ID), record.Replacement); err != nil {
				return err
			}
		}
	} else {
		return err
	}
	if closeoutRepairAfterReplacementHook != nil {
		if err := closeoutRepairAfterReplacementHook(); err != nil {
			return err
		}
	}
	if err := removeCloseoutIntent(paths, record.Original); err != nil {
		return err
	}
	if closeoutRepairAfterOriginalRemovalHook != nil {
		return closeoutRepairAfterOriginalRemovalHook()
	}
	return nil
}

func equalCloseoutPaths(left, right []string) bool {
	left, right = normalizedCloseoutPaths(left), normalizedCloseoutPaths(right)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func reconcileCloseoutRepairsLocked(paths rt.Paths) error {
	entries, err := os.ReadDir(filepath.Join(paths.RuntimeDir, "closeout-intents"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || !validCloseoutIntentID(id) {
			continue
		}
		record, err := loadCloseoutRepair(paths, id)
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			err = publishCloseoutRepairLocked(paths, record)
		}
		if err != nil {
			return &closeoutReplayError{IntentID: id, Err: err}
		}
	}
	return nil
}

func closeoutRecoveryFailure(stdout io.Writer, paths rt.Paths, id, category string, err error) int {
	env := NewEnvelope("blocked", "project cognition closeout recovery blocked")
	env.Data = map[string]any{"closeout_status": category, "intent_id": id, "error": err.Error(), "recommended_next_action": "inspect_closeout_intent"}
	if validCloseoutIntentID(id) {
		env.Data["recovery_argv"] = closeoutRecoveryArgv(paths, "inspect", id, "")
	}
	var baselineErr *update.CloseoutBaselineError
	if errors.As(err, &baselineErr) {
		env.Data["closeout_status"] = "baseline_recovery_required"
		env.Data["allowed_close"] = false
		env.Data["intent_retained"] = true
		closeoutBaselineRecoveryData(paths, env.Data, baselineErr)
		if validCloseoutIntentID(id) {
			env.Data["inspect_argv"] = boundRecoveryArgvForCwd(paths, closeoutRecoveryArgv(paths, "inspect", id, ""))
			closeoutRetainedIntentRecoveryData(paths, id, env.Data)
		}
	}
	env.Blockers = []any{map[string]any{"category": category, "owner": "project_cognition", "detail": err.Error()}}
	return writeEnvelope(stdout, env)
}

func runCognitionCloseoutInspectCLI(args []string, stdout io.Writer) int {
	if containsHelpFlag(args) {
		env := NewEnvelope("ok", "project cognition closeout inspect usage")
		env.Data["usage"] = "specify-runtime cognition closeout inspect [--intent-id <id>] [--project-root <path>] --format json"
		return writeEnvelope(stdout, env)
	}
	paths, err := rt.ResolvePaths(optionValue(args, "--project-root", "."))
	if err != nil {
		return writeEnvelope(stdout, scriptDomainError("cognition", err))
	}
	id := optionValue(args, "--intent-id", "")
	if id == "" {
		entries, err := os.ReadDir(filepath.Join(paths.RuntimeDir, "closeout-intents"))
		if err != nil && !os.IsNotExist(err) {
			return closeoutRecoveryFailure(stdout, paths, "", "inspect_failed", err)
		}
		items := []any{}
		for _, entry := range entries {
			candidate := strings.TrimSuffix(entry.Name(), ".json")
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || !validCloseoutIntentID(candidate) {
				continue
			}
			item := map[string]any{"intent_id": candidate, "inspect_argv": closeoutRecoveryArgv(paths, "inspect", candidate, "")}
			intent, err := loadCloseoutIntent(paths, candidate)
			if err != nil {
				item["state"] = "invalid"
			} else {
				item["state"], item["scope"], item["workflow"] = intent.State, intent.Scope, intent.Workflow
			}
			items = append(items, item)
		}
		env := NewEnvelope("ok", "pending project cognition closeout intents")
		env.Data = map[string]any{"read_only": true, "items": items, "count": len(items)}
		return writeEnvelope(stdout, env)
	}
	if !validCloseoutIntentID(id) {
		return closeoutRecoveryFailure(stdout, paths, id, "invalid_intent_id", fmt.Errorf("an exact intent ID is required"))
	}
	quarantine, quarantineErr := loadCloseoutQuarantine(paths, id)
	if quarantineErr == nil {
		_, pendingErr := os.Stat(closeoutIntentPath(paths, id))
		if pendingErr != nil && !os.IsNotExist(pendingErr) {
			return closeoutRecoveryFailure(stdout, paths, id, "quarantine_state_unknown", pendingErr)
		}
		env := NewEnvelope("ok", "closeout quarantine audit")
		env.Data = closeoutQuarantineResult(paths, quarantine, pendingErr == nil)
		env.Data["read_only"] = true
		return writeEnvelope(stdout, env)
	}
	if !os.IsNotExist(quarantineErr) {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_record_invalid", quarantineErr)
	}
	record, recordErr := loadCloseoutRepair(paths, id)
	if recordErr == nil {
		if _, err := os.Stat(closeoutIntentPath(paths, id)); err == nil {
			env := NewEnvelope("ok", "closeout verification repair is durable and pending publication")
			env.Data = map[string]any{"read_only": true, "intent_id": id, "input_digest": record.Original.InputDigest, "scope": record.Original.Scope, "workflow": record.Original.Workflow, "state": record.Original.State, "closeout_status": "repair_pending", "repair_argv": closeoutRecoveryArgv(paths, "repair", id, record.Original.InputDigest), "recommended_next_action": "resume_closeout_repair"}
			return writeEnvelope(stdout, env)
		}
		env := NewEnvelope("ok", "closeout intent has a verification-bound replacement")
		env.Data = closeoutRepairResult(paths, record)
		env.Data["read_only"] = true
		return writeEnvelope(stdout, env)
	}
	if !os.IsNotExist(recordErr) {
		return closeoutRecoveryFailure(stdout, paths, id, "repair_record_invalid", recordErr)
	}
	intent, err := loadCloseoutIntent(paths, id)
	if err != nil {
		env := NewEnvelope("blocked", "closeout intent cannot be safely replayed or repaired")
		env.Data = map[string]any{"read_only": true, "intent_id": id, "closeout_status": "intent_integrity_blocked", "error": err.Error(), "recommended_next_action": "restore_intent_integrity_through_runtime_maintainer"}
		return writeEnvelope(stdout, env)
	}
	if intent.RepairsIntentID != "" {
		record, err := loadCloseoutRepair(paths, intent.RepairsIntentID)
		if err != nil || record.Replacement.InputDigest != intent.InputDigest {
			env := NewEnvelope("blocked", "repaired intent lineage must be restored before replay")
			env.Data = map[string]any{"read_only": true, "intent_id": id, "input_digest": intent.InputDigest, "closeout_status": "repair_lineage_blocked", "recommended_next_action": "restore_repair_record_through_runtime_maintainer"}
			return writeEnvelope(stdout, env)
		}
	}
	committed, err := closeoutCommittedUpdate(paths, id)
	var baselineErr *update.CloseoutBaselineError
	baselineErrValue := update.PreflightCloseoutBaseline(paths, closeoutIntentUpdateInput(intent))
	_ = errors.As(baselineErrValue, &baselineErr)
	if err != nil {
		if baselineErr != nil {
			// A missing/unreadable DB cannot prove that a historical intent
			// never committed. Keep the owner and name the actual prerequisite.
			env := NewEnvelope("ok", "closeout baseline must be repaired before commit state can be established")
			env.Data = map[string]any{"read_only": true, "intent_id": id, "input_digest": intent.InputDigest, "scope": intent.Scope, "workflow": intent.Workflow, "state": intent.State, "closeout_status": "baseline_recovery_required", "commit_state": "unknown"}
			closeoutBaselineRecoveryData(paths, env.Data, baselineErr)
			return writeEnvelope(stdout, env)
		}
		return closeoutRecoveryFailure(stdout, paths, id, "commit_state_unknown", err)
	}
	data := map[string]any{"read_only": true, "intent_id": id, "input_digest": intent.InputDigest, "scope": intent.Scope, "workflow": intent.Workflow, "state": intent.State, "changed_paths": intent.ChangedPaths, "committed": committed != ""}
	if committed != "" {
		current, err := closeoutCommitInActiveGeneration(paths, committed)
		if err != nil {
			return closeoutRecoveryFailure(stdout, paths, id, "commit_state_unknown", err)
		}
		if !current {
			data["closeout_status"] = "committed_in_prior_generation"
			data["recommended_next_action"] = "reconcile_committed_intent_through_runtime_maintainer"
			env := NewEnvelope("ok", "intent already committed before the graph generation changed; replay is forbidden")
			env.Data = data
			return writeEnvelope(stdout, env)
		}
	}
	if intent.Workflow == "sp-do" {
		if problem := inspectDoCloseoutReplay(paths, intent); problem.Cause != "" {
			addDoCloseoutReplayProblem(paths, intent, problem, data)
			env := NewEnvelope("ok", "native Do closeout cannot currently be replayed")
			env.Data = data
			return writeEnvelope(stdout, env)
		}
	}
	if proofErr := requireCloseoutIntentCurrentBinding(paths, intent); proofErr != nil && (committed == "" || intent.State != "scope_receipt_recorded") {
		data["closeout_status"] = "source_binding_stale"
		if committed != "" {
			data["closeout_status"], data["committed_update_id"] = "source_binding_stale_after_commit", committed
		}
		data["error"] = proofErr.Error()
		data["recommended_next_action"] = "begin_before_fresh_verification_then_seal_and_repair_exact_intent"
		data["repair_argv"] = append(closeoutRecoveryArgv(paths, "repair", id, intent.InputDigest), "--binding-id", "<current binding_id returned by seal>", "--verification-json", "-")
		env := NewEnvelope("ok", "stale source proof remains auditable; replay is withheld")
		env.Data = data
		return writeEnvelope(stdout, env)
	}
	prepared, inputErr := prepareCloseoutInput(paths, intent.Workflow, intent.PayloadJSON, intent.DeltaSessionID, intent.VerificationOverride, intent.CommitRange)
	if inputErr == nil && (prepared.DeltaDigest != intent.DeltaDigest || !equalCloseoutPaths(prepared.ChangedPaths, intent.ChangedPaths)) {
		inputErr = fmt.Errorf("replay input no longer matches its bound scope or delta")
	}
	if inputErr == nil && len(prepared.Missing) == 0 && committed == "" {
		inputErr = update.ValidateCloseoutPathChanges(paths, closeoutIntentUpdateInput(intent))
	}
	if inputErr == nil && len(prepared.Missing) == 0 {
		if baselineErr != nil {
			data["closeout_status"] = "baseline_recovery_required"
			closeoutBaselineRecoveryData(paths, data, baselineErr)
			if baselineErr.CauseCode == rt.GreenfieldBaselineHasProjectCodeReason {
				absScope, relScope, err := resolveCloseoutApplyScope(paths.Root, intent.Scope)
				if err == nil {
					effective, _, candidateErr := greenfieldReplayDebtCandidate(paths, absScope, relScope, intent)
					if candidateErr == nil && len(effective) > 0 {
						data["closeout_status"] = "greenfield_debt_replay_available"
						data["recommended_next_action"] = "replay_closeout_intent"
						data["replay_argv"] = boundRecoveryArgvForCwd(paths, closeoutRecoveryArgv(paths, "replay", id, intent.InputDigest))
						data["baseline_recovery_argv"], data["recovery_argv"] = data["recovery_argv"], data["replay_argv"]
						data["recovery_instruction"] = "Replay this exact first-code intent to record its verified source scope as graph debt; then build the full graph baseline."
						if committed != "" {
							data["committed_update_id"] = committed
						}
					} else if candidateErr != nil {
						data["debt_replay_refusal"] = candidateErr.Error()
						var earlier *closeoutReplayError
						if errors.As(candidateErr, &earlier) {
							data["closeout_status"] = "intent_recovery_blocked"
							data["blocked_intent_id"] = earlier.IntentID
							data["recommended_next_action"] = "inspect_closeout_intent"
							data["recovery_argv"] = boundRecoveryArgvForCwd(paths, closeoutRecoveryArgv(paths, "inspect", earlier.IntentID, ""))
							data["recovery_instruction"] = "Recover the earlier durable queue head before replaying this first-code intent."
						}
					}
				}
			}
			if committed != "" && data["closeout_status"] == "baseline_recovery_required" {
				closeoutRetainedIntentRecoveryData(paths, id, data)
				// A status repair remains the first executable prerequisite;
				// otherwise never instruct a generation change with unresolved
				// committed ownership.
				if baselineErr.Action == runtimegate.RepairStatusAction {
					closeoutBaselineRecoveryData(paths, data, baselineErr)
				} else {
					data["recommended_next_action"] = "reconcile_committed_intent_through_runtime_maintainer"
					delete(data, "recovery_argv") // No safe self-replay or new generation is authorized here.
				}
			}
		} else {
			data["recommended_next_action"] = "replay_closeout_intent"
			data["replay_argv"] = closeoutRecoveryArgv(paths, "replay", id, intent.InputDigest)
		}
	} else {
		issues := prepared.Missing
		if inputErr != nil {
			issues = []string{inputErr.Error()}
		}
		data["input_issues"] = issues
		data["recommended_next_action"] = "repair_input_contract_through_runtime_maintainer"
		if committed == "" && closeoutVerificationOnlyIssues(issues) {
			data["recommended_next_action"] = "supply_verified_evidence_and_repair_closeout"
			data["repair_argv"] = append(closeoutRecoveryArgv(paths, "repair", id, intent.InputDigest), "--verification-json", "-")
			data["verification_fields"] = []string{"command", "result", "artifact (optional)"}
		}
	}
	env := NewEnvelope("ok", "project cognition closeout recovery inspection")
	env.Data = data
	return writeEnvelope(stdout, env)
}

func closeoutVerificationOnlyIssues(issues []string) bool {
	if len(issues) == 0 {
		return false
	}
	for _, issue := range issues {
		if !strings.Contains(issue, "verification") {
			return false
		}
	}
	return true
}

func runCognitionCloseoutRepairCLI(args []string, stdout io.Writer) int {
	return runCognitionCloseoutRepairCLIWithInput(args, os.Stdin, stdout)
}

func runCognitionCloseoutRepairCLIWithInput(args []string, stdin io.Reader, stdout io.Writer) int {
	if containsHelpFlag(args) {
		env := NewEnvelope("ok", "project cognition closeout repair usage")
		env.Data["usage"] = "specify-runtime cognition closeout repair --intent-id <id> --expected-digest <sha256> [--binding-id <fresh sealed source binding>] [--verification-json -|<json>|@path] [--project-root <path>] --format json"
		return writeEnvelope(stdout, env)
	}
	paths, err := rt.ResolvePaths(optionValue(args, "--project-root", "."))
	if err != nil {
		return writeEnvelope(stdout, scriptDomainError("cognition", err))
	}
	id, expected := optionValue(args, "--intent-id", ""), optionValue(args, "--expected-digest", "")
	if !validCloseoutIntentID(id) || len(expected) != 64 {
		return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_binding", fmt.Errorf("exact --intent-id and --expected-digest are required"))
	}
	for _, forbidden := range []string{"--payload-json", "--delta-session", "--workflow", "--scope-dir", "--feature-dir", "--workspace", "--reason"} {
		if hasFlag(args, forbidden) {
			return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_input", fmt.Errorf("repair may replace verification only"))
		}
	}
	var verification update.VerificationEvidenceList
	if hasFlag(args, "--verification-json") {
		raw, err := resolveJSONInputBytesFrom(optionValue(args, "--verification-json", ""), paths.Root, "closeout repair", "--verification-json", stdin)
		if err != nil {
			return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_input", err)
		}
		var structured []update.VerificationEvidence
		if err := json.Unmarshal(raw, &structured); err != nil {
			return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_input", fmt.Errorf("verification repair requires an array of structured evidence"))
		}
		if err := update.ValidateVerificationEvidence(structured); err != nil {
			return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_input", err)
		}
		for i := range structured {
			structured[i].Command = strings.TrimSpace(structured[i].Command)
			structured[i].Result = strings.TrimSpace(structured[i].Result)
			structured[i].Artifact = strings.TrimSpace(structured[i].Artifact)
		}
		verification = structured
		if !closeoutHasPassingVerification(verification) {
			return closeoutRecoveryFailure(stdout, paths, id, "invalid_repair_input", fmt.Errorf("repair requires at least one actual passed verification result"))
		}
	}
	var record closeoutRepairRecord
	err = update.WithLockedRuntime(paths, func(_ *update.LockedRuntime) error {
		var err error
		if err := refuseQuarantinedCloseoutIntent(paths, id); err != nil {
			return err
		}
		record, err = loadCloseoutRepair(paths, id)
		if err == nil {
			if record.Original.InputDigest != expected {
				return fmt.Errorf("repair expected digest does not match original intent")
			}
			if verification != nil {
				a, _ := json.Marshal(record.Replacement.VerificationOverride)
				b, _ := json.Marshal(verification)
				if !bytes.Equal(a, b) {
					return fmt.Errorf("a different verification repair is already bound to this original intent")
				}
			}
			return publishCloseoutRepairLocked(paths, record)
		}
		if !os.IsNotExist(err) {
			return err
		}
		original, err := loadCloseoutIntent(paths, id)
		if err != nil {
			return err
		}
		if original.InputDigest != expected {
			return fmt.Errorf("repair expected digest does not match original intent")
		}
		if verification == nil {
			return fmt.Errorf("--verification-json is required for a new repair; inspect then supply actual verification")
		}
		committed, err := closeoutCommittedUpdate(paths, id)
		if err != nil {
			return err
		}
		before, beforeErr := prepareCloseoutInput(paths, original.Workflow, original.PayloadJSON, original.DeltaSessionID, nil, original.CommitRange)
		issues := before.Missing
		if beforeErr != nil {
			issues = []string{beforeErr.Error()}
		}
		binding := original.StrongBinding
		if newID := strings.TrimSpace(optionValue(args, "--binding-id", "")); newID != "" {
			workID := ""
			if original.StrongBinding != nil {
				workID = original.StrongBinding.WorkID
			}
			binding, err = requireStrongCloseoutBinding(paths.Root, original.Workflow, original.Scope, newID, workID)
			if err != nil {
				return err
			}
			if !equalCloseoutPaths(binding.OwnedDelta, original.ChangedPaths) {
				return fmt.Errorf("source proof repair must preserve every original delta path")
			}
			expectedVerification := []update.VerificationEvidence{}
			for _, row := range binding.Validation {
				expectedVerification = append(expectedVerification, update.VerificationEvidence{Command: row.Command, Result: row.Result, Artifact: row.Artifact})
			}
			if !sameCloseoutBindingJSON(expectedVerification, verification) {
				return fmt.Errorf("repair verification must match the current sealed observations")
			}
		}
		proofStale := requireCloseoutIntentCurrentBinding(paths, original) != nil
		freshSourceRepair := proofStale && binding != nil && original.StrongBinding != nil && binding.ID != original.StrongBinding.ID && beforeErr == nil && len(issues) == 0
		if committed != "" {
			if !freshSourceRepair {
				return fmt.Errorf("repair is forbidden: original intent already committed; fresh native source proof is required")
			}
		} else if original.State != "pending_update" || original.UpdateID != "" || original.RepairsIntentID != "" {
			return fmt.Errorf("only an uncommitted original input may be repaired")
		}
		if !closeoutVerificationOnlyIssues(issues) && !freshSourceRepair {
			return fmt.Errorf("intent does not have a verification-only defect; use its inspected recovery route")
		}
		replacement := closeoutReplacementWithBinding(original, verification, binding)
		prepared, err := prepareCloseoutInput(paths, replacement.Workflow, replacement.PayloadJSON, replacement.DeltaSessionID, verification, replacement.CommitRange)
		if err != nil {
			return err
		}
		if len(prepared.Missing) > 0 || !equalCloseoutPaths(prepared.ChangedPaths, original.ChangedPaths) {
			return fmt.Errorf("verification repair cannot change or omit the original scope")
		}
		if prepared.DeltaDigest != original.DeltaDigest {
			return fmt.Errorf("delta session changed during verification repair")
		}
		// A newly journaled verification repair must not replace a poisoned
		// original with a successor that still has contradictory path input.
		if committed == "" {
			if err := update.ValidateCloseoutPathChanges(paths, closeoutIntentUpdateInput(replacement)); err != nil {
				return fmt.Errorf("replacement path preflight: %w", err)
			}
		}
		record = closeoutRepairRecord{Original: original, Replacement: replacement}
		if committed != "" {
			record.SupersededUpdateID = committed
			if err := validateCommittedSourceRepair(record); err != nil {
				return err
			}
		}
		if err := writeScriptJSONFile(closeoutRepairPath(paths, id), record); err != nil {
			return err
		}
		if closeoutRepairAfterJournalHook != nil {
			if err := closeoutRepairAfterJournalHook(); err != nil {
				return err
			}
		}
		return publishCloseoutRepairLocked(paths, record)
	})
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "repair_blocked", err)
	}
	env := NewEnvelope("ok", "closeout verification repaired without changing project facts")
	env.Data = closeoutRepairResult(paths, record)
	return writeEnvelope(stdout, env)
}

func closeoutRepairResult(paths rt.Paths, record closeoutRepairRecord) map[string]any {
	data := map[string]any{"closeout_status": "intent_repaired", "intent_id": record.Original.ID, "replacement_intent_id": record.Replacement.ID, "replacement_input_digest": record.Replacement.InputDigest, "repair_record_ref": closeoutIntentRef(paths, closeoutRepairPath(paths, record.Original.ID)), "graph_mutation_performed": false, "recommended_next_action": "replay_closeout_intent"}
	if record.SupersededUpdateID != "" {
		data["superseded_update_id"] = record.SupersededUpdateID
		data["original_update_preserved"] = true
	}
	if _, err := os.Stat(closeoutIntentPath(paths, record.Replacement.ID)); err == nil {
		committed, err := closeoutCommittedUpdate(paths, record.Replacement.ID)
		if err != nil {
			data["recommended_next_action"] = "inspect_commit_state_through_runtime_maintainer"
		} else if committed != "" {
			current, err := closeoutCommitInActiveGeneration(paths, committed)
			if err != nil || !current {
				data["recommended_next_action"] = "reconcile_committed_intent_through_runtime_maintainer"
			} else {
				data["replay_argv"] = closeoutRecoveryArgv(paths, "replay", record.Replacement.ID, record.Replacement.InputDigest)
			}
		} else {
			data["replay_argv"] = closeoutRecoveryArgv(paths, "replay", record.Replacement.ID, record.Replacement.InputDigest)
		}
	} else {
		data["recommended_next_action"] = "resume_owning_workflow"
	}
	return data
}

func replaySelectedCloseoutIntent(paths rt.Paths, args []string, stdout io.Writer) int {
	id := optionValue(args, "--intent-id", "")
	expected := optionValue(args, "--expected-digest", "")
	scopeDir := firstNonEmpty(optionValue(args, "--scope-dir", ""), optionValue(args, "--feature-dir", ""), optionValue(args, "--workspace", ""))
	if id != "" && (!validCloseoutIntentID(id) || len(expected) != 64) {
		return closeoutRecoveryFailure(stdout, paths, id, "invalid_replay_binding", fmt.Errorf("exact --intent-id and --expected-digest are required"))
	}
	if id != "" {
		if err := refuseQuarantinedCloseoutIntent(paths, id); err != nil {
			return closeoutRecoveryFailure(stdout, paths, id, "replay_blocked", err)
		}
	}
	releaseDo, err := doBeginCognitionReplay(paths, id, expected, scopeDir)
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "replay_blocked", err)
	}
	defer releaseDo()
	var intent closeoutIntent
	var receipt *mutationCognitionReceipt
	var updateID string
	err = update.WithLockedRuntime(paths, func(runtime *update.LockedRuntime) error {
		var err error
		if id == "" {
			absScope, relScope, err := resolveCloseoutApplyScope(paths.Root, scopeDir)
			if err != nil {
				return err
			}
			receipt, err = loadMutationCognitionReceipt(absScope)
			if err != nil {
				return err
			}
			if receipt == nil || normalizeMutationCognitionState(receipt.ResultState) != "blocked" {
				return fmt.Errorf("closeout replay requires a blocked cognition-closeout.json for %s; use closeout inspect for exact intent recovery", relScope)
			}
			id, expected = receipt.IntentID, receipt.IntentDigest
			if !validCloseoutIntentID(id) {
				return fmt.Errorf("blocked closeout receipt does not bind a replay intent; use closeout inspect")
			}
		}
		intent, err = loadCloseoutIntent(paths, id)
		if err != nil {
			return err
		}
		if intent.InputDigest != expected {
			return fmt.Errorf("replay expected digest does not match selected intent")
		}
		absScope, relScope, err := resolveCloseoutApplyScope(paths.Root, intent.Scope)
		if err != nil {
			return err
		}
		if scopeDir != "" {
			_, requestedScope, err := resolveCloseoutApplyScope(paths.Root, scopeDir)
			if err != nil || requestedScope != relScope {
				return fmt.Errorf("replay scope does not match selected intent")
			}
		}
		if receipt != nil && (receipt.IntentRef != closeoutIntentRef(paths, closeoutIntentPath(paths, id)) || receipt.Scope != relScope) {
			return fmt.Errorf("blocked closeout receipt does not bind the selected replay intent")
		}
		if _, err := os.Stat(closeoutRepairPath(paths, id)); err == nil {
			return fmt.Errorf("original intent has a durable repair; inspect it and resume the replacement")
		}
		updateID, err = replayStoredCloseoutIntentLocked(runtime, paths, intent, intent.DoBinding)
		if err != nil {
			return err
		}
		receipt, err = loadMutationCognitionReceipt(absScope)
		return err
	})
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "replay_blocked", err)
	}
	if receipt == nil {
		return closeoutRecoveryFailure(stdout, paths, id, "replay_receipt_missing", errors.New("replay did not record a scope receipt"))
	}
	absScope, _, _ := resolveCloseoutApplyScope(paths.Root, intent.Scope)
	env := NewEnvelope("ok", "selected project cognition closeout replayed")
	env.Data = map[string]any{"closeout_status": "recorded", "intent_id": id, "workflow": intent.Workflow, "scope": intent.Scope, "update_id": updateID, "resumed_from_intent": true, "closeout_state": receipt.ResultState, "allowed_close": mutationCognitionReceiptAllowedClose(absScope, receipt)}
	if receipt.GraphDebt != nil {
		env.Data["graph_debt"] = receipt.GraphDebt
		env.Data["recommended_next_action"] = receipt.GraphDebt.RecoveryAction
		closeoutDebtRecoveryData(paths, env.Data, receipt.GraphDebt)
	}
	projectQuickCloseoutApply(&env, absScope)
	doAddCognitionContinuation(paths.Root, receipt.DoBinding, env.Data)
	return writeEnvelope(stdout, env)
}
