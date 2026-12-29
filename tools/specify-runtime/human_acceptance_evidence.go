package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Human Accept keeps the same deterministic confirmation IDs as the original
// acceptance contract. Preparing these slots never records an observation or pass.
func humanAcceptanceConfirmationID(contract string, parts ...string) string {
	return "HC-" + canonicalJSONSHA256(map[string]any{"contract_sha256": contract, "parts": parts})[:24]
}

func acceptanceTargetMatchesScenario(scenario, target map[string]any) bool {
	if target == nil || stringField(scenario, "entrypoint_id") != stringField(target, "entrypoint_id") {
		return false
	}
	for _, id := range listStrings(scenario["review_scenario_ids"]) {
		if !stringInSlice(id, listStrings(target["review_scenario_ids"])) {
			return false
		}
	}
	return true
}

func materializeAcceptanceProofSlots(state, handoff map[string]any, review reviewValidationResult) bool {
	changed := false
	set := func(item map[string]any, field string, value any) {
		if current, ok := item[field]; item != nil && (!ok || current == "") {
			item[field] = value
			changed = true
		}
	}
	contract := stringField(handoff, "human_acceptance_contract_sha256")
	source, _ := state["source"].(map[string]any)
	set(source, "reviewed_snapshot_sha256", review.currentFingerprint)
	set(source, "acceptance_universe_sha256", contract)
	proofContract := acceptanceProofContract(contract, review)
	overall, _ := state["overall"].(map[string]any)
	set(overall, "decision_confirmation_id", humanAcceptanceConfirmationID(proofContract, "overall-decision"))
	set(overall, "decision_evidence", []any{})
	for _, raw := range listValue(state["runtime_targets"]) {
		target, _ := raw.(map[string]any)
		set(target, "acceptance_status", "pending")
		set(target, "acceptance_ready_evidence", []any{})
		set(target, "agent_actions", []any{})
	}
	for _, raw := range listValue(state["scenarios"]) {
		scenario, _ := raw.(map[string]any)
		set(scenario, "verdict", "pending")
		matches := []string{}
		for _, raw := range listValue(state["runtime_targets"]) {
			target, _ := raw.(map[string]any)
			if acceptanceTargetMatchesScenario(scenario, target) {
				matches = append(matches, stringField(target, "id"))
			}
		}
		if len(matches) == 1 {
			set(scenario, "runtime_target_id", matches[0])
		}
		for _, raw := range listValue(scenario["steps"]) {
			step, _ := raw.(map[string]any)
			set(step, "confirmation_id", humanAcceptanceConfirmationID(proofContract, stringField(scenario, "id"), stringField(step, "id")))
			set(step, "result", "pending")
			set(step, "observed_result", nil)
			set(step, "evidence", []any{})
		}
	}
	return changed
}

func hasHumanAcceptanceConfirmation(value any, confirmationID, targetID, snapshot string) bool {
	for _, raw := range listValue(value) {
		evidence, _ := raw.(map[string]any)
		if stringField(evidence, "actor") == "human" &&
			stringInSlice(stringField(evidence, "source"), []string{"human-reply", "interactive-input", "attached-evidence"}) &&
			stringField(evidence, "statement") != "" && stringField(evidence, "confirmation_id") == confirmationID &&
			stringField(evidence, "runtime_target_id") == targetID && stringField(evidence, "reviewed_snapshot_sha256") == snapshot {
			return true
		}
	}
	return false
}

// These are the existing terminal Human Acceptance requirements, not additional
// agent-owned checks: verify the frozen denominator and structured human proof.
func validateAcceptedHumanEvidence(feature reviewAcceptFeature, state map[string]any, review reviewValidationResult) []string {
	if errors := reviewTerminalErrors(review); len(errors) != 0 {
		return errors
	}
	handoff, err := readJSONObject(filepath.Join(feature.abs, implementationHandoffFilename))
	if err != nil {
		return []string{err.Error()}
	}
	contract := stringField(handoff, "human_acceptance_contract_sha256")
	source, _ := state["source"].(map[string]any)
	if stringField(source, "review_state_sha256") == "" || stringField(source, "implementation_handoff_sha256") == "" ||
		stringField(source, "reviewed_snapshot_sha256") != review.currentFingerprint || stringField(source, "acceptance_universe_sha256") != contract {
		return []string{"human acceptance source must bind the current approved Review and frozen acceptance universe; run accept prepare"}
	}
	if err := validateCompletedAcceptanceRepair(state, review); err != nil {
		return []string{err.Error()}
	}
	proofContract := acceptanceProofContract(contract, review)
	errs := []string{}
	frozenScenarios := listValue(handoff["human_acceptance_scenarios"])
	if len(frozenScenarios) != len(listValue(state["scenarios"])) {
		errs = append(errs, "scenarios must retain the frozen Human Acceptance Universe")
	}
	passed := map[string]bool{}
	seen := map[string]bool{}
	for _, raw := range frozenScenarios {
		frozen, _ := raw.(map[string]any)
		id := stringField(frozen, "id")
		scenario := findObjectByID(state["scenarios"], id)
		isRequired, frozenValid := frozen["required"].(bool)
		recordedRequired, recordedValid := scenario["required"].(bool)
		if id == "" || seen[id] || !frozenValid || !recordedValid || isRequired != recordedRequired {
			errs = append(errs, "missing or changed frozen acceptance scenario: "+id)
			continue
		}
		seen[id] = true
		if stringField(scenario, "verdict") != "pass" {
			if isRequired {
				errs = append(errs, "required Human Acceptance scenario must pass: "+id)
			}
			continue
		}
		before := len(errs)
		targetID := stringField(scenario, "runtime_target_id")
		target := findObjectByID(state["runtime_targets"], targetID)
		reviewed := findObjectByID(review.state["reviewed_runtime_targets"], targetID)
		if stringField(target, "acceptance_status") != "ready" || !acceptanceTargetMatchesScenario(frozen, reviewed) ||
			canonicalJSONSHA256(reviewRuntimeIdentityClaim(target)) != canonicalJSONSHA256(reviewRuntimeIdentityClaim(reviewed)) ||
			stringField(target, "identity_evidence_sha256") != stringField(reviewed, "identity_evidence_sha256") {
			errs = append(errs, "Human Acceptance scenario requires a ready Review-approved runtime target: "+id)
		}
		steps := listValue(frozen["steps"])
		if len(steps) == 0 || len(steps) != len(listValue(scenario["steps"])) {
			errs = append(errs, "scenario must retain its frozen Human Acceptance steps: "+id)
			continue
		}
		for _, raw := range steps {
			frozenStep, _ := raw.(map[string]any)
			stepID := stringField(frozenStep, "id")
			step := findObjectByID(scenario["steps"], stepID)
			confirmation := humanAcceptanceConfirmationID(proofContract, id, stepID)
			if stepID == "" || step == nil || stringField(step, "confirmation_id") != confirmation || stringField(step, "result") != "pass" ||
				stringField(step, "action") != stringField(frozenStep, "action") || stringField(step, "expected_result") != stringField(frozenStep, "expected_result") ||
				stringField(step, "observed_result") == "" || !hasHumanAcceptanceConfirmation(step["evidence"], confirmation, targetID, review.currentFingerprint) {
				errs = append(errs, fmt.Sprintf("%s/%s: pass requires a structured human confirmation for the frozen step; agent evidence cannot substitute", id, stepID))
			}
		}
		if len(errs) == before {
			passed[id] = true
		}
	}
	for _, raw := range listValue(handoff["human_acceptance_obligations"]) {
		obligation, _ := raw.(map[string]any)
		if !boolFieldDefault(obligation, "required", true) {
			continue
		}
		covered := false
		for _, id := range listStrings(obligation["scenario_ids"]) {
			covered = covered || passed[id]
		}
		if !covered {
			errs = append(errs, "unverified required Human Acceptance obligation: "+stringField(obligation, "id"))
		}
	}
	overall, _ := state["overall"].(map[string]any)
	decisionID := humanAcceptanceConfirmationID(proofContract, "overall-decision")
	if stringField(overall, "decision_confirmation_id") != decisionID || !hasHumanAcceptanceConfirmation(overall["decision_evidence"], decisionID, "all-reviewed-targets", review.currentFingerprint) {
		errs = append(errs, "overall decision requires separate explicit structured human acceptance confirmation")
	}
	return errs
}

func setHumanAcceptanceConclusion(env *Envelope, feature reviewAcceptFeature, result acceptanceValidationResult) {
	path := filepath.ToSlash(filepath.Join(feature.rel, humanAcceptanceFilename))
	boundary := "Human Acceptance of " + feature.rel + "; not a completed workflow closeout, release or deployment."
	if env.Status != "ok" {
		setCloseoutConclusion(env, "BLOCKED", boundary, "Inspected the available Human Acceptance record at "+path+". Recorded status does not establish verified human acceptance.", strings.Join(result.errors, "; "), "agent (Human Acceptance guide)", "Inspect the state and request only outstanding actual human observations or decision.", "Required current human evidence and explicit final decision must pass validation; agent actions do not count.")
		return
	}
	passed, gaps := []string{}, []string{"Workflow closeout is still pending."}
	unverified := []string{}
	for _, raw := range listValue(result.state["scenarios"]) {
		scenario, _ := raw.(map[string]any)
		if stringField(scenario, "verdict") == "pass" {
			passed = append(passed, stringField(scenario, "id"))
		} else {
			unverified = append(unverified, stringField(scenario, "id"))
		}
	}
	if len(unverified) != 0 {
		gaps = append(gaps, "Scenarios not passed: "+conclusionList(unverified)+".")
	}
	boundary += " Reviewed snapshot: " + nestedString(result.state, "source", "reviewed_snapshot_sha256") + "."
	level := "PASS"
	if result.reviewVerdict == "pass_with_waivers" {
		level = "CONDITIONAL"
		gaps = append(gaps, "Human Acceptance does not remove the prior Review's confirmed waivers.")
	}
	setCloseoutConclusion(env, level, boundary, "Verified structured human results for scenarios: "+conclusionList(passed)+" and separate human accept decision recorded at "+path+".", strings.Join(gaps, " "), "agent (Human Acceptance guide)", "Complete the workflow using the returned argv; report its actual outcome.", "Revision-bound workflow closeout must succeed.")
}
