package main

import (
	"fmt"
	"path/filepath"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtimegate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

// A first-code greenfield graph needs a full baseline instead of sparse typed
// coverage. Native verified owners can account for their exact scope as graph
// debt; that is not a successful index update or scoped graph registration.
func greenfieldDebtScope(paths rt.Paths, scopeDir, scope string, input update.UpdateInput, changed []string, proof *closeoutBinding, doBinding *DoCognitionBinding, registrationJSON string) ([]string, error) {
	if len(changed) == 0 {
		return nil, nil
	}
	// Individual Quick/Implement/Review/E2E items must still join through
	// their native owner. A graph-debt receipt cannot stand in for an item's
	// journal-bound scope update. Map-update itself must repair the graph.
	switch input.Workflow {
	case "sp-implement", "sp-quick", "sp-review", "sp-e2e":
		if proof == nil || proof.ItemID != "" {
			return nil, nil
		}
	case "sp-fast", "sp-debug":
		if proof == nil {
			return nil, nil
		}
	case "sp-do":
		if doBinding == nil {
			return nil, nil
		}
	default:
		return nil, nil
	}
	agreement, exists := runtimegate.CheckExisting(paths)
	if !exists || agreement.Status != "ok" || agreement.DBBaselineKind != rt.BaselineKindGreenfieldEmpty {
		return nil, nil
	}
	status, err := rt.ReadStatus(paths)
	if err != nil || !status.GraphReady {
		return nil, err
	}
	effective, err := update.CloseoutEffectiveChangeScope(paths, input)
	if err != nil || len(effective) == 0 {
		return nil, err
	}
	if registrationJSON != "" {
		return nil, &update.CloseoutBaselineError{CauseCode: rt.GreenfieldBaselineHasProjectCodeReason, Action: "run_map_scan_build", Readiness: rt.NeedsRebuildReadiness, Detail: "greenfield first project code requires the full baseline before scoped graph registration"}
	}
	if proof != nil {
		if !equalCloseoutPaths(proof.OwnedDelta, changed) {
			return nil, fmt.Errorf("greenfield scope requires the exact runtime-bound owned delta")
		}
		if _, err := requireStrongCloseoutBinding(paths.Root, input.Workflow, scope, proof.ID, proof.WorkID); err != nil {
			return nil, err
		}
	}
	if input.Workflow == "sp-do" {
		if !equalCloseoutPaths(doBinding.ChangedPaths, changed) {
			return nil, fmt.Errorf("greenfield scope differs from the exact Do-owned source changes")
		}
		candidate := mutationCognitionReceipt{Workflow: input.Workflow, Scope: scope, ResultState: "mark-dirty"}
		if err := doPrepareCognitionReceipt(scopeDir, &candidate, []*DoCognitionBinding{doBinding}); err != nil {
			return nil, err
		}
	}
	owned := closeoutPathSet(changed)
	for _, ref := range effective {
		if !owned[ref] {
			return nil, fmt.Errorf("effective graph path %s is outside the runtime-owned delta", ref)
		}
	}
	if input.Workflow == "sp-implement" {
		// Retain Implement's accepted tasks and the previously failed attempt
		// denominator; a source proof alone cannot waive its convergence gate.
		if audit := auditImplementResume(paths.Root, scopeDir); audit["trusted_terminal_state"] != true {
			return nil, fmt.Errorf("greenfield Implement closeout requires accepted tasks and a passing current convergence gate")
		}
		recorded, err := recordedImplementRecoveryPaths(paths.Root, scopeDir)
		if err != nil {
			return nil, err
		}
		for _, ref := range recorded {
			if !owned[ref] {
				return nil, fmt.Errorf("joined Work delta is missing retained Implement path %s; reconcile native ownership before closeout", ref)
			}
		}
	}
	return effective, nil
}

// The normal apply lock owns debt publication. Do callers hold the Do lock
// first. Never enqueue an update the greenfield baseline cannot consume or
// replace an earlier durable intent.
func closeoutGreenfieldDebtLocked(runtime *update.LockedRuntime, paths rt.Paths, scopeDir, scope string, input update.UpdateInput, changed []string, proof *closeoutBinding, doBinding *DoCognitionBinding, registrationJSON string) (map[string]any, error) {
	effective, err := greenfieldDebtScope(paths, scopeDir, scope, input, changed, proof, doBinding, registrationJSON)
	if err != nil || len(effective) == 0 {
		return nil, err
	}
	pending, err := listCloseoutIntents(paths)
	if err != nil {
		return nil, err
	}
	if len(pending) > 0 {
		return nil, &closeoutReplayError{IntentID: pending[0].ID, Err: fmt.Errorf("resolve earlier durable closeout before greenfield debt publication")}
	}
	return publishGreenfieldDebtLocked(runtime, paths, scopeDir, scope, input.Workflow, changed, effective, proof, doBinding, nil, "")
}

func publishGreenfieldDebtLocked(runtime *update.LockedRuntime, paths rt.Paths, scopeDir, scope, workflow string, changed, effective []string, proof *closeoutBinding, doBinding *DoCognitionBinding, intent *closeoutIntent, committedID string) (map[string]any, error) {
	status, err := runtime.MarkDirty(update.DirtyInput{Reason: rt.GreenfieldBaselineHasProjectCodeReason, OriginCommand: workflow, OriginFeatureDir: scope, ScopePaths: effective})
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"closeout_status": "graph_debt_recorded", "workflow": workflow, "scope": scope,
		"result_state": update.ResultNeedsRebuild, "scope_result_state": update.ResultNeedsRebuild,
		"global_freshness": status.Freshness, "global_readiness": status.Readiness,
		"global_debt_reasons": status.DirtyReasons, "closeout_state": "blocked", "allowed_close": false,
		"mutation_performed": true, "graph_update_performed": false,
		"changed_paths": changed, "changed_path_count": len(changed), "graph_debt_paths": effective,
		"recommended_next_action": "retry_current_bound_closeout", "current_intent_admitted": false,
	}
	if !status.Dirty || status.Readiness != rt.NeedsRebuildReadiness || status.BaselineKind != rt.BaselineKindGreenfieldEmpty {
		return result, fmt.Errorf("greenfield rebuild debt was not recorded")
	}
	debt := &mutationCognitionGraphDebt{
		CauseCode:      rt.GreenfieldBaselineHasProjectCodeReason,
		GraphStorePath: rt.RelativeRuntimePath(paths, paths.DatabasePath),
		SchemaVersion:  store.SchemaVersion, RequiredSchema: store.SchemaVersion,
		RecoveryAction: "run_map_scan_build",
		RecoveryArgv:   []string{"specify-runtime", "cognition", "status", "--format", "json"},
	}
	result["graph_debt"] = debt
	var current *closeoutBinding
	if proof != nil {
		current, err = requireStrongCloseoutBinding(paths.Root, workflow, scope, proof.ID, proof.WorkID)
		if err != nil {
			return result, err
		}
	}
	candidate := mutationCognitionReceipt{
		Version: mutationCognitionReceiptVersion, Workflow: workflow, Scope: filepath.ToSlash(scope),
		ResultState: "mark-dirty", Reason: rt.GreenfieldBaselineHasProjectCodeReason,
		Evidence:     []string{"global_result_state=needs_rebuild", "scope_result_state=needs_rebuild", "first full graph baseline still required"},
		ChangedPaths: changed, RecordedAt: nowUTCString(), StrongBinding: current, GraphDebt: debt,
	}
	if intent != nil {
		candidate.IntentID, candidate.IntentDigest = intent.ID, intent.InputDigest
		candidate.IntentRef = closeoutIntentRef(paths, closeoutIntentPath(paths, intent.ID))
		candidate.UpdateID = committedID
		result["intent_id"], result["intent_ref"], result["resumed_from_intent"] = intent.ID, candidate.IntentRef, true
	}
	if err := doPrepareCognitionReceipt(scopeDir, &candidate, []*DoCognitionBinding{doBinding}); err != nil {
		return result, err
	}
	receipt, err := publishMutationCognitionReceipt(scopeDir, candidate)
	if err != nil {
		return result, err
	}
	result["receipt"] = receipt
	if receipt["allowed_close"] != true && !(intent != nil && receipt["blocked_reason"] == "pending_closeout_intent_requires_replay") {
		return result, fmt.Errorf("greenfield source receipt not closeable: %v", receipt["blocked_reason"])
	}
	if allowed, reason := mutationCognitionReceiptResultGateReason(scopeDir, &candidate); !allowed {
		return result, fmt.Errorf("greenfield source receipt no longer proves current work: %s", reason)
	}
	if intent != nil {
		// A crash before removal can revalidate this exact intent and repeat
		// publication. Never advance another owner or treat missing proof as a
		// completed scope simply because the old audit row exists.
		if closeoutApplyAfterReplayedScopeReceiptHook != nil {
			if err := closeoutApplyAfterReplayedScopeReceiptHook(intent.ID); err != nil {
				return result, err
			}
		}
		if err := removeCloseoutIntent(paths, *intent); err != nil {
			return result, err
		}
		receipt["allowed_close"] = mutationCognitionReceiptAllowedClose(scopeDir, &candidate)
	}
	result["closeout_status"], result["closeout_state"], result["allowed_close"], result["recommended_next_action"] = "recorded", "mark-dirty", receipt["allowed_close"], debt.RecoveryAction
	closeoutDebtRecoveryData(paths, result, debt)
	return result, nil
}
