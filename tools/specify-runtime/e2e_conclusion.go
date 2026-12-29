package main

import (
	"fmt"
	"strings"
)

const e2eFinalConclusionCapability = "e2e.final-conclusion.v1"
const e2eConclusionCloseoutSchema = "e2e-closeout-v2"

var e2eConclusionLevels = []string{"PASS", "PARTIAL", "CONDITIONAL", "FAIL", "BLOCKED", "PLANNING-ONLY"}

// Stage 7 adds human-readable interpretation to the existing, independently
// reviewed report. The report's conclusion is immutable with its submission;
// it does not create another evidence or acceptance owner.
type e2eConclusionVerdict struct {
	Level         string `json:"level"`
	ScopeBoundary string `json:"scope_boundary"`
}

type e2eConclusionAction struct {
	Owner   string `json:"owner"`
	Action  string `json:"action"`
	Unblock string `json:"unblock"`
	Resume  string `json:"resume"`
}

type e2eConclusion struct {
	Verdict        e2eConclusionVerdict  `json:"verdict"`
	DoneSummary    string                `json:"done_summary"`
	NotDoneAndGaps string                `json:"not_done_and_gaps"`
	NextActions    []e2eConclusionAction `json:"next_actions"`
}

func e2eConclusionTemplate() e2eConclusion {
	// Empty placeholders cannot pass validation without actual report content.
	return e2eConclusion{
		Verdict:     e2eConclusionVerdict{Level: "<PASS|PARTIAL|CONDITIONAL|FAIL|BLOCKED|PLANNING-ONLY>"},
		NextActions: []e2eConclusionAction{{}},
	}
}

// A completed report is not a passing execution. In particular, the worker
// may successfully produce a failure report when an earlier observation fails.
func e2eValidateConclusion(state *e2eState, task e2eTaskSpec, outcome string, diagnostic bool, conclusion *e2eConclusion, required bool) error {
	if task.Stage != 7 {
		if conclusion != nil {
			return fmt.Errorf("conclusion belongs only to Stage 7 report submissions")
		}
		return nil
	}
	if conclusion == nil {
		if required {
			return fmt.Errorf("conclusion is required for Stage 7")
		}
		// Previously accepted v1 reports remain readable; close requires
		// the current Stage 7 report to carry a reviewed conclusion.
		return nil
	}
	if !e2eContains(e2eConclusionLevels, conclusion.Verdict.Level) {
		return fmt.Errorf("conclusion.verdict.level must be one of %s", strings.Join(e2eConclusionLevels, ", "))
	}
	for _, field := range []struct{ name, value string }{
		{"verdict.scope_boundary", conclusion.Verdict.ScopeBoundary},
		{"done_summary", conclusion.DoneSummary},
		{"not_done_and_gaps", conclusion.NotDoneAndGaps},
	} {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("conclusion.%s must not be empty", field.name)
		}
	}
	if len(conclusion.NextActions) == 0 {
		return fmt.Errorf("conclusion.next_actions requires at least one actionable continuation")
	}
	for index, action := range conclusion.NextActions {
		for _, field := range []struct{ name, value string }{
			{"owner", action.Owner}, {"action", action.Action}, {"unblock", action.Unblock}, {"resume", action.Resume},
		} {
			if strings.TrimSpace(field.value) == "" {
				return fmt.Errorf("conclusion.next_actions[%d].%s must not be empty", index, field.name)
			}
		}
	}
	level := conclusion.Verdict.Level
	if level == "PASS" && state.Mode != "execution" || level == "PLANNING-ONLY" && state.Mode != "planning" {
		return fmt.Errorf("conclusion.verdict.level %s conflicts with run mode %s", level, state.Mode)
	}
	if level == "PASS" || level == "PLANNING-ONLY" {
		if diagnostic || outcome != "pass" {
			return fmt.Errorf("conclusion.verdict.level %s requires a passing nondiagnostic report", level)
		}
		for _, prior := range state.Tasks {
			if prior.Contract.Stage < 7 && prior.Status != "not_requested" && e2eOverlap(task.ScopeIDs, prior.Contract.ScopeIDs) && (prior.Status != "accepted" || prior.Outcome != "pass") {
				return fmt.Errorf("conclusion.verdict.level %s conflicts with unresolved or nonpassing task %s", level, prior.Contract.ID)
			}
		}
	}
	return nil
}

type e2eMissingConclusionError struct {
	TaskID      string
	EvidenceRef string
}

func (err *e2eMissingConclusionError) Error() string {
	return fmt.Sprintf("accepted Stage 7 report %s lacks conclusion; update and independently review only that report", err.TaskID)
}

// Build the four user-facing sections from exactly the accepted Stage 7
// submissions. The overall verdict is owned by the runtime (not a worker's
// prose), while each report's scoped result and proposed human actions remain
// attributable to the reviewed report that supplied them.
func (service *e2eService) finalConclusion(state *e2eState, status, outcome string) (*e2eConclusion, error) {
	result := &e2eConclusion{
		Verdict: e2eConclusionVerdict{
			ScopeBoundary: "Only the frozen requested targets/operations and actual evidence boundaries in the independently accepted Stage 7 reports; not product acceptance or release approval.",
		},
		NextActions: []e2eConclusionAction{},
	}
	switch status {
	case "complete":
		result.Verdict.Level = "PASS"
	case "planning-complete":
		result.Verdict.Level = "PLANNING-ONLY"
	default:
		result.Verdict.Level = "BLOCKED"
		if status == "reported" && outcome == "failed" {
			result.Verdict.Level = "FAIL"
		}
	}
	if state.Mode == "planning" {
		result.Verdict.ScopeBoundary += " Planning mode: execution stages were not requested; no product execution or pass is established."
	}
	done, gaps := []string{}, []string{}
	unaccepted, nonpassing, notRequested := []string{}, []string{}, []string{}
	scopedLevels, scopedBoundaries := []string{}, []string{}
	verifiedExecution := false
	for _, task := range state.Tasks {
		if task.Status == "not_requested" {
			notRequested = append(notRequested, task.Contract.ID)
			continue
		}
		if task.Status != "accepted" {
			unaccepted = append(unaccepted, task.Contract.ID)
		}
		if task.Outcome != "pass" {
			nonpassing = append(nonpassing, task.Contract.ID)
		}
		if status == "reported" && outcome == "failed" && state.Mode == "execution" && task.Contract.Stage == 4 && task.Status == "accepted" {
			var submitted e2eSubmission
			if err := service.readSnapshot(task.Submission, &submitted); err != nil {
				return nil, err
			}
			for _, row := range submitted.Checks {
				verifiedExecution = verifiedExecution || row.Status == "passed"
			}
		}
		if task.Contract.Stage != 7 || task.Status != "accepted" {
			continue
		}
		var submission e2eSubmission
		if err := service.readSnapshot(task.Submission, &submission); err != nil {
			return nil, err
		}
		if submission.Conclusion == nil {
			ref := ""
			if len(submission.Outputs) > 0 {
				ref = submission.Outputs[0].Path
			}
			return nil, &e2eMissingConclusionError{TaskID: task.Contract.ID, EvidenceRef: ref}
		}
		var packet e2ePacket
		if err := service.readSnapshot(task.Packet, &packet); err != nil {
			return nil, err
		}
		if err := e2eValidateConclusion(state, task.Contract, task.Outcome, packet.Diagnostic, submission.Conclusion, true); err != nil {
			return nil, fmt.Errorf("Stage 7 report %s: %w", task.Contract.ID, err)
		}
		conclusion := submission.Conclusion
		scopedLevels = append(scopedLevels, conclusion.Verdict.Level)
		scopedBoundaries = append(scopedBoundaries, fmt.Sprintf("%s [%s]: %s — %s", task.Contract.ID, strings.Join(task.Contract.ScopeIDs, ", "), conclusion.Verdict.Level, conclusion.Verdict.ScopeBoundary))
		if outcome == "pass" && conclusion.Verdict.Level != result.Verdict.Level {
			return nil, fmt.Errorf("Stage 7 report %s conclusion.verdict.level=%s does not support a passing close; report a failed/blocked outcome or correct the report if the evidence warrants it", task.Contract.ID, conclusion.Verdict.Level)
		}
		prefix := fmt.Sprintf("%s [%s]; %s within %s (accepted report submission: %s, SHA256 %s)",
			task.Contract.ID, strings.Join(task.Contract.ScopeIDs, ", "), conclusion.Verdict.Level,
			conclusion.Verdict.ScopeBoundary, task.Submission.Ref, task.Submission.SHA256)
		done = append(done, prefix+": "+conclusion.DoneSummary)
		gaps = append(gaps, prefix+": "+conclusion.NotDoneAndGaps)
		for _, action := range conclusion.NextActions {
			action.Action = fmt.Sprintf("%s [%s]: %s", task.Contract.ID, strings.Join(task.Contract.ScopeIDs, ", "), action.Action)
			result.NextActions = append(result.NextActions, action)
		}
	}
	if len(done) == 0 {
		return nil, fmt.Errorf("no accepted Stage 7 reports supply a final conclusion")
	}
	if status == "reported" && outcome == "failed" && state.Mode == "execution" {
		result.Verdict.Level = e2eReportedExecutionVerdict(scopedLevels, verifiedExecution)
	}
	result.Verdict.ScopeBoundary += "\n" + strings.Join(scopedBoundaries, "\n")
	// These are full-denominator facts, not a second agent-authored checklist.
	ids := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return strings.Join(values, ", ")
	}
	gaps = append(gaps, fmt.Sprintf("Runtime ledger: unaccepted task IDs: %s; nonpassing task IDs: %s; planning-only not-requested task IDs: %s.", ids(unaccepted), ids(nonpassing), ids(notRequested)))
	result.DoneSummary, result.NotDoneAndGaps = strings.Join(done, "\n"), strings.Join(gaps, "\n")
	return result, nil
}

// A reported failed execution is nonpassing. A qualified aggregate needs
// actual accepted execution proof and a correspondingly qualified report.
func e2eReportedExecutionVerdict(levels []string, verifiedExecution bool) string {
	if !verifiedExecution || len(levels) == 0 {
		return "FAIL"
	}
	allConditional, hasPass, hasNonPass, hasPartial := true, false, false, false
	for _, level := range levels {
		allConditional = allConditional && level == "CONDITIONAL"
		hasPass = hasPass || level == "PASS"
		hasNonPass = hasNonPass || level != "PASS"
		hasPartial = hasPartial || level == "PARTIAL"
	}
	if allConditional {
		return "CONDITIONAL"
	}
	if hasPartial || (hasPass && hasNonPass) {
		return "PARTIAL"
	}
	return "FAIL"
}
