package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Draft Review validation remains useful during gathering. Only the existing
// approved, fresh Review contract authorizes terminal handoff.
func reviewTerminalErrors(validation reviewValidationResult) []string {
	errors := append([]string{}, validation.errors...)
	if !validation.fresh {
		errors = append(errors, "Review closeout requires current, fresh evidence")
	}
	if stringField(validation.state, "status") != "approved" {
		errors = append(errors, "Review closeout requires status=approved")
	}
	if !validation.valid && len(errors) == 0 {
		errors = append(errors, "Review validation did not pass")
	}
	return errors
}

// This is a response projection only. The nested argv uses the same runtime
// binding path as NextArgv, rather than inventing or persisting a command.
func setCloseoutConclusion(env *Envelope, level, boundary, done, gaps, owner, action, unblock string) {
	env.Data["final_conclusion"] = map[string]any{
		"verdict":           map[string]any{"level": level, "scope_boundary": boundary},
		"done_summary":      done,
		"not_done_and_gaps": gaps,
		"next_actions": []any{map[string]any{
			"owner": owner, "action": action, "unblock": unblock,
			"resume":      "Use the returned next_argv exactly.",
			"resume_argv": append([]string{}, env.NextArgv...),
		}},
	}
}

func reviewStateIDs(value any) []string {
	result := []string{}
	for _, raw := range listValue(value) {
		item, _ := raw.(map[string]any)
		if id := stringField(item, "id"); id != "" {
			result = append(result, id)
		}
	}
	return result
}

func conclusionList(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func setReviewConclusion(env *Envelope, feature reviewAcceptFeature, validation reviewValidationResult) {
	state := validation.state
	path := filepath.ToSlash(filepath.Join(feature.rel, reviewStateFilename))
	boundary := fmt.Sprintf("System Review of %s; not Human Acceptance, product delivery or completed workflow stage.", feature.rel)
	gaps := []string{"Human Acceptance still requires its own human results and decision."}
	if len(env.Blockers) > 0 {
		reasons := []string{}
		for _, blocker := range env.Blockers {
			reasons = append(reasons, fmt.Sprint(blocker))
		}
		gaps = append(gaps, strings.Join(reasons, "; "))
	}
	if env.Status != "ok" {
		done := "Inspected the available Review record at " + path + ". No current terminal Review is established."
		if status := stringField(state, "status"); status != "" {
			done += " Recorded state: " + status + ". Recorded observations are not a verified closeout."
		}
		if ids := reviewStateIDs(openFindings(state)); len(ids) > 0 {
			gaps = append(gaps, "Recorded open findings: "+conclusionList(ids)+".")
		}
		setCloseoutConclusion(env, "BLOCKED", boundary, done, strings.Join(gaps, " "), "agent (Review Leader)",
			"Resume the current Review audit and address only the recorded blockers.", "Fresh approved Review evidence and any required repair receipt.")
		return
	}
	final, _ := state["final"].(map[string]any)
	level := "PASS"
	if stringField(final, "verdict") == "pass_with_waivers" {
		level = "CONDITIONAL"
	}
	boundary += " Current reviewed snapshot: " + validation.currentFingerprint + "."
	passed, refs, waived, unverified := []string{}, []string{}, []string{}, []string{}
	for _, raw := range listValue(state["scenarios"]) {
		scenario, _ := raw.(map[string]any)
		id := stringField(scenario, "id")
		switch {
		case stringField(scenario, "result") == "waived":
			waived = append(waived, id)
		case boolFieldDefault(scenario, "required", true) && stringField(scenario, "result") == "pass":
			passed = append(passed, id)
			// Mirror validateReviewDeliveryProof: last row per required kind is the verified row.
			evidenceByKind := map[string]map[string]any{}
			for _, rawEvidence := range listValue(scenario["evidence"]) {
				if evidence, ok := rawEvidence.(map[string]any); ok {
					evidenceByKind[stringField(evidence, "kind")] = evidence
				}
			}
			for _, kind := range listStrings(scenario["required_evidence"]) {
				refs = append(refs, filepath.ToSlash(filepath.Join(feature.rel, stringField(evidenceByKind[kind], "path"))))
			}
		default:
			unverified = append(unverified, id)
		}
	}
	done := "Fresh approved Review record: " + path + ". Current required scenarios verified as passing: " + conclusionList(passed) + ". Required integrated evidence: " + conclusionList(refs) + "."
	if len(waived) > 0 {
		gaps = append(gaps, "Human-confirmed waived scenarios (not passed): "+conclusionList(waived)+".")
		for _, raw := range listValue(state["review_exceptions"]) {
			exception, _ := raw.(map[string]any)
			if stringField(exception, "status") == "confirmed" {
				gaps = append(gaps, "Withheld claims: "+conclusionList(listStrings(exception["claims_withheld"]))+"; residual risk: "+stringField(exception, "residual_risk")+".")
			}
		}
	}
	if len(unverified) > 0 {
		gaps = append(gaps, "Other scenarios not counted as verified required passes: "+conclusionList(unverified)+".")
	}
	gaps = append(gaps, "Human Acceptance scenario IDs: "+conclusionList(reviewStateIDs(state["human_acceptance_scenarios"]))+". Workflow stage-completion is still pending.")
	setCloseoutConclusion(env, level, boundary, done, strings.Join(gaps, " "), "agent (Review Leader)",
		"Complete the Review stage using the returned argv; recommend Human Acceptance and stop.", "The revision-bound workflow stage-completion response must succeed.")
}
