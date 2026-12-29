package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
)

func acceptanceRepairBlocked(feature reviewAcceptFeature, detail string) Envelope {
	env := blockedEnvelope("human acceptance repair handoff is not ready", detail)
	env.Data["error_code"] = "acceptance-repair-resume-invalid"
	env.ShowArgv = workflowShowArgv(reviewAcceptWorkflowFeature(feature))
	env.NextArgv = env.ShowArgv
	return env
}

// Old first-pass confirmations retain their original contract namespace. For a
// repaired Review cycle, even an identical product fingerprint requires new
// actual human observations and a separate new overall decision confirmation.
func acceptanceProofContract(contract string, review reviewValidationResult) string {
	if nestedString(review.state, "source", "acceptance_finding_id") == "" {
		return contract
	}
	return canonicalJSONSHA256(map[string]any{
		"contract_sha256":     contract,
		"review_cycle_id":     nestedString(review.state, "source", "review_cycle_id"),
		"review_state_sha256": canonicalJSONSHA256(review.state),
	})
}

// Rollover is authorized only by the existing CLI route-repair transaction,
// its unchanged invalidated state, and the new approved Review for that finding.
// The caller already holds the Human Acceptance lock; lock Workflow in the
// same acceptance -> workflow order as the original repair/terminal owners.
func (service reviewAcceptService) resumeHumanAcceptanceRepair(root string, feature reviewAcceptFeature, existing map[string]any) Envelope {
	fail := func(detail string) Envelope { return acceptanceRepairBlocked(feature, detail) }
	resume, _ := existing["repair_resume"].(map[string]any)
	if existing["status"] != "draft" || resume == nil || stringField(resume, "new_review_state_sha256") != "" {
		return fail("no pending CLI-owned acceptance repair; preserve the existing human-acceptance.json")
	}
	workflow, release, env, ok := lockReviewAcceptWorkflow(root, feature, nil, "accept", "accept prepare")
	if !ok {
		return env
	}
	defer release()
	id, route := stringField(resume, "finding_id"), stringField(resume, "route")
	findingSHA, previousSHA := stringField(resume, "finding_contract_sha256"), stringField(resume, "previous_review_state_sha256")
	revision, revisionOK := jsonInteger(resume["expected_revision"])
	reopen := workflow.state.LastReopen
	if id == "" || (route != "sp-review" && route != "spx-review") || !revisionOK || revision < 1 || !reviewSHA256RE.MatchString(findingSHA) || !reviewSHA256RE.MatchString(previousSHA) ||
		stringField(resume, "target_stage") != "review" || stringField(reopen, "source_stage") != "accept" || stringField(reopen, "target_stage") != "review" ||
		stringField(reopen, "finding_id") != id || stringField(reopen, "repair_route") != route {
		return fail("the active Accept workflow does not belong to the routed Review repair")
	}
	if err := workflow.owner.validateAcceptanceRepairTransaction(workflow.feature, revision, route, id); err != nil {
		return fail(err.Error())
	}
	finding := findAcceptanceFinding(existing, id)
	journal, err := readJSONObject(filepath.Join(feature.abs, humanAcceptanceRepairJournalName))
	if err != nil {
		return fail(err.Error())
	}
	invalidatedSHA := stringField(journal, "invalidated_acceptance_sha256")
	if finding == nil || finding["status"] != "open" || stringField(finding, "route") != route || acceptanceFindingSHA256(finding) != findingSHA ||
		stringField(journal, "finding_contract_sha256") != findingSHA || stringField(journal, "previous_review_state_sha256") != previousSHA ||
		stringField(journal, "backup_file") != humanAcceptanceRepairBackupName || nestedString(existing, "source", "review_state_sha256") != previousSHA {
		return fail("the invalidated acceptance, repair journal, and routed finding do not match")
	}
	backupPath, err := secureProjectPath(root, feature.rel+"/"+humanAcceptanceRepairBackupName)
	if err != nil {
		return fail(err.Error())
	}
	backup, err := readBoundedRecoveryFile(backupPath, "acceptance repair backup")
	if err != nil {
		return fail(err.Error())
	}
	if digest := stringField(journal, "backup_sha256"); digest != "" && digest != fmt.Sprintf("%x", sha256.Sum256(backup)) {
		return fail("the preserved acceptance repair backup digest changed")
	}
	// Legacy journals omitted backup_sha256. Reconstruct the exact CLI-only
	// invalidation from the original backup and match its persisted digest;
	// this also protects prior history and unmodified evidence in old projects.
	var original map[string]any
	if json.Unmarshal(backup, &original) != nil || (original["status"] != "rejected" && original["status"] != "blocked") {
		return fail("the acceptance repair backup is not the original rejected/blocked state")
	}
	original["status"] = "draft"
	original["repair_resume"] = cloneAny(resume)
	original["repair_history"] = appendAny(original["repair_history"], map[string]any{"finding_id": id, "route": route, "target": "review"})
	original["overall"] = map[string]any{"verdict": "pending", "next_command": route}
	reconstructed, err := json.MarshalIndent(original, "", "  ")
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(append(reconstructed, '\n'))) != invalidatedSHA {
		return fail("the preserved backup and invalidated acceptance do not describe the same CLI repair")
	}

	handoffPath := filepath.Join(feature.abs, implementationHandoffFilename)
	reviewPath := filepath.Join(feature.abs, reviewStateFilename)
	handoffSHA, reviewSHA := optionalFileSHA256(handoffPath), optionalFileSHA256(reviewPath)
	handoff, err := readJSONObject(handoffPath)
	if err != nil {
		return fail(err.Error())
	}
	review := service.validateReview(feature)
	if errs := reviewTerminalErrors(review); len(errs) != 0 {
		return fail(fmt.Sprint(errs))
	}
	if handoffSHA == "" || handoffSHA != nestedString(existing, "source", "implementation_handoff_sha256") || handoffSHA != optionalFileSHA256(handoffPath) ||
		reviewSHA == "" || reviewSHA == previousSHA || reviewSHA != optionalFileSHA256(reviewPath) {
		return fail("repair requires the fresh approved Review and unchanged frozen Implement handoff")
	}
	source, _ := review.state["source"].(map[string]any)
	cycle, reviewRevision := intField(source, "review_cycle"), intField(source, "workflow_revision")
	cycleID := stringField(source, "review_cycle_id")
	if stringField(source, "acceptance_finding_id") != id || stringField(source, "acceptance_finding_sha256") != findingSHA ||
		stringField(source, "previous_review_state_sha256") != previousSHA || stringField(source, "implementation_handoff_sha256") != handoffSHA ||
		cycle < 2 || reviewRevision <= revision || workflow.state.Revision <= reviewRevision || cycleID != reviewCycleID(reviewRevision, handoffSHA, cycle, previousSHA, id, findingSHA) {
		return fail("the current approved Review is not the new cycle for this acceptance finding")
	}
	matchedRepair := false
	for _, raw := range listValue(review.state["repair_cycles"]) {
		item, _ := raw.(map[string]any)
		if stringField(item, "finding_id") == id && stringField(item, "finding_sha256") == findingSHA && stringField(item, "acceptance_state_sha256") == invalidatedSHA &&
			stringField(item, "review_cycle_id") == cycleID && intField(item, "review_cycle") == cycle && stringField(item, "route") == route {
			matchedRepair = true
		}
	}
	if !matchedRepair {
		return fail("the approved Review cycle lacks the routed acceptance source proof")
	}

	// Re-materialize the frozen universe from the verified handoff, not from old
	// candidate results. Carry only historical findings, repair history, cursor.
	next := newHumanAcceptanceState(feature, handoff, review.state, handoffSHA, reviewSHA)
	scenarioID, stepID := stringField(finding, "scenario_id"), stringField(finding, "step_id")
	if scenario := findObjectByID(next["scenarios"], scenarioID); scenario == nil || findObjectByID(scenario["steps"], stepID) == nil {
		return fail("the routed finding must identify a frozen human scenario and step")
	}
	next["findings"] = cloneAny(existing["findings"])
	findAcceptanceFinding(next, id)["status"] = "resolved"
	history, _ := cloneAny(existing["repair_history"]).([]any)
	record := map[string]any{
		"finding_id": id, "finding_contract_sha256": findingSHA, "previous_review_state_sha256": previousSHA,
		"new_review_state_sha256": reviewSHA, "review_cycle_id": cycleID,
		"affected_obligation_ids": reviewStateIDs(handoff["human_acceptance_obligations"]),
		"affected_scenario_ids":   reviewStateIDs(handoff["human_acceptance_scenarios"]),
		"preserved_scenario_ids":  []string{}, "scenario_id": scenarioID, "step_id": stepID,
	}
	if len(history) == 0 || stringField(findHistoryRecord(history[len(history)-1]), "finding_id") != id {
		return fail("the pending repair history is missing")
	}
	history[len(history)-1] = cloneAny(record)
	next["repair_history"], next["repair_resume"] = history, record
	next["cursor"] = map[string]any{"scenario_id": scenarioID, "step_id": stepID}
	if err := resetHumanAcceptanceProof(next, handoff, review); err != nil {
		return fail(err.Error())
	}
	if err := writeReviewAcceptJSONAtomic(filepath.Join(feature.abs, humanAcceptanceFilename), next); err != nil {
		return errorEnvelope("failed to prepare repaired Human Acceptance state", err)
	}
	env = NewEnvelope("ok", "human acceptance prepared after approved Review repair; repeat all human observations")
	env.Data = next
	env.ShowArgv = acceptShowArgv(feature.rel)
	env.NextArgv = env.ShowArgv
	return env
}

func findHistoryRecord(value any) map[string]any {
	record, _ := value.(map[string]any)
	return record
}

// Reset even if a handoff happened to carry old result-shaped fields. No old
// readiness assertion, PASS, screenshot, observation or overall decision survives.
func resetHumanAcceptanceProof(state, handoff map[string]any, review reviewValidationResult) error {
	for _, raw := range listValue(state["runtime_targets"]) {
		target, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("frozen runtime target is not an object")
		}
		target["acceptance_status"] = "pending"
		target["acceptance_ready_evidence"], target["agent_actions"] = []any{}, []any{}
	}
	for _, raw := range listValue(state["scenarios"]) {
		scenario, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("frozen acceptance scenario is not an object")
		}
		scenario["verdict"], scenario["notes"] = "pending", nil
		delete(scenario, "runtime_target_id")
		for _, raw := range listValue(scenario["steps"]) {
			step, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("frozen acceptance step is not an object")
			}
			step["result"], step["observed_result"], step["evidence"] = "pending", nil, []any{}
			delete(step, "confirmation_id")
		}
	}
	materializeAcceptanceProofSlots(state, handoff, review)
	return nil
}

// Check completed repair provenance at idempotent prepare and terminal validate.
// Copying the current Review SHA into an old acceptance cannot substitute for
// the CLI-owned completed repair record or make old confirmation IDs valid.
func validateCompletedAcceptanceRepair(state map[string]any, review reviewValidationResult) error {
	id := nestedString(review.state, "source", "acceptance_finding_id")
	if id == "" {
		return nil
	}
	resume, _ := state["repair_resume"].(map[string]any)
	history := listValue(state["repair_history"])
	finding := findAcceptanceFinding(state, id)
	if resume == nil || len(history) == 0 || finding == nil || finding["status"] != "resolved" ||
		stringField(resume, "finding_id") != id || stringField(resume, "finding_contract_sha256") != nestedString(review.state, "source", "acceptance_finding_sha256") ||
		stringField(resume, "previous_review_state_sha256") != nestedString(review.state, "source", "previous_review_state_sha256") ||
		stringField(resume, "new_review_state_sha256") != nestedString(state, "source", "review_state_sha256") ||
		stringField(resume, "review_cycle_id") != nestedString(review.state, "source", "review_cycle_id") || canonicalJSONSHA256(history[len(history)-1]) != canonicalJSONSHA256(resume) {
		return fmt.Errorf("fresh human acceptance requires the CLI-completed repair history for the approved Review cycle; run accept prepare")
	}
	original := cloneAny(finding).(map[string]any)
	original["status"] = "open"
	if acceptanceFindingSHA256(original) != stringField(resume, "finding_contract_sha256") {
		return fmt.Errorf("the resolved acceptance finding no longer matches its original repair record")
	}
	return nil
}
