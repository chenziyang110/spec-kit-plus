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
// coverage. Close the verified joined Implement source scope, not the graph.
// The normal apply lock owns this debt/receipt; never enqueue an update which
// the greenfield baseline cannot consume, or replace an earlier durable intent.
func closeoutGreenfieldImplementLocked(runtime *update.LockedRuntime, paths rt.Paths, scopeDir, scope string, input update.UpdateInput, changed []string, proof *closeoutBinding, registrationJSON string) (map[string]any, error) {
	if input.Workflow != "sp-implement" || len(changed) == 0 {
		return nil, nil
	}
	agreement, exists := runtimegate.CheckExisting(paths)
	if !exists || agreement.Status != "ok" || agreement.DBBaselineKind != rt.BaselineKindGreenfieldEmpty {
		return nil, nil
	}
	effective, err := update.CloseoutEffectiveChangeScope(paths, input)
	if err != nil || len(effective) == 0 {
		return nil, err
	}
	pending, err := listCloseoutIntents(paths)
	if err != nil {
		return nil, err
	}
	if len(pending) > 0 {
		return nil, &closeoutReplayError{IntentID: pending[0].ID, Err: fmt.Errorf("resolve earlier durable closeout before greenfield Implement debt publication")}
	}
	if registrationJSON != "" {
		return nil, fmt.Errorf("greenfield first project code requires run_map_scan_build before scoped graph registration; no intent or registration was written")
	}
	if proof == nil || proof.ItemID != "" || !equalCloseoutPaths(proof.OwnedDelta, changed) {
		return nil, fmt.Errorf("greenfield first project code requires a sealed joined Implement Work and exact owned delta, or run_map_scan_build before applying")
	}
	if audit := auditImplementResume(paths.Root, scopeDir); audit["trusted_terminal_state"] != true {
		return nil, fmt.Errorf("greenfield Implement closeout requires accepted tasks and a passing current convergence gate")
	}
	recorded, err := recordedImplementRecoveryPaths(paths.Root, scopeDir)
	if err != nil {
		return nil, err
	}
	owned := closeoutPathSet(changed)
	for _, ref := range effective {
		if !owned[ref] {
			return nil, fmt.Errorf("effective graph path %s is outside the joined Work delta", ref)
		}
	}
	for _, ref := range recorded {
		if !owned[ref] {
			return nil, fmt.Errorf("joined Work delta is missing retained Implement path %s; reconcile native ownership before closeout", ref)
		}
	}
	if _, err := requireStrongCloseoutBinding(paths.Root, input.Workflow, scope, proof.ID, proof.WorkID); err != nil {
		return nil, err
	}
	status, err := runtime.MarkDirty(update.DirtyInput{Reason: rt.GreenfieldBaselineHasProjectCodeReason, OriginCommand: input.Workflow, OriginFeatureDir: scope, ScopePaths: effective})
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"closeout_status": "graph_debt_recorded", "workflow": input.Workflow, "scope": scope,
		"result_state": update.ResultNeedsRebuild, "scope_result_state": update.ResultNeedsRebuild,
		"global_freshness": status.Freshness, "global_readiness": status.Readiness,
		"global_debt_reasons": status.DirtyReasons, "closeout_state": "blocked", "allowed_close": false,
		"mutation_performed": true, "graph_update_performed": false,
		"changed_paths": changed, "changed_path_count": len(changed), "graph_debt_paths": effective,
		"recommended_next_action": "retry_current_joined_closeout",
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
	current, err := requireStrongCloseoutBinding(paths.Root, input.Workflow, scope, proof.ID, proof.WorkID)
	if err != nil {
		return result, err
	}
	receipt, err := publishMutationCognitionReceipt(scopeDir, mutationCognitionReceipt{
		Version: mutationCognitionReceiptVersion, Workflow: input.Workflow, Scope: filepath.ToSlash(scope),
		ResultState: "mark-dirty", Reason: rt.GreenfieldBaselineHasProjectCodeReason,
		Evidence:     []string{"global_result_state=needs_rebuild", "scope_result_state=needs_rebuild", "first full graph baseline still required"},
		ChangedPaths: changed, RecordedAt: nowUTCString(), StrongBinding: current, GraphDebt: debt,
	})
	if err != nil {
		return result, err
	}
	result["receipt"] = receipt
	if receipt["allowed_close"] != true {
		return result, fmt.Errorf("greenfield source receipt not closeable: %v", receipt["blocked_reason"])
	}
	result["closeout_status"], result["closeout_state"], result["allowed_close"], result["recommended_next_action"] = "recorded", "mark-dirty", true, debt.RecoveryAction
	return result, nil
}
