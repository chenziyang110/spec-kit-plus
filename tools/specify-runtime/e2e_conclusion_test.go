package main

import (
	"bytes"
	"strings"
	"testing"
)

func e2eTestConclusion(t *testing.T, root string, data map[string]any, level string) {
	t.Helper()
	conclusion, ok := data["final_conclusion"].(map[string]any)
	if !ok {
		t.Fatalf("close did not return conclusion: %v", data)
	}
	verdict, ok := conclusion["verdict"].(map[string]any)
	if !ok || verdict["level"] != level || strings.TrimSpace(asString(verdict["scope_boundary"])) == "" {
		t.Fatalf("unexpected final verdict: %v", conclusion)
	}
	if !strings.Contains(asString(conclusion["done_summary"]), "web-save") ||
		!strings.Contains(asString(conclusion["not_done_and_gaps"]), "Runtime ledger:") {
		t.Fatalf("conclusion is missing scoped reports or full ledger gaps: %v", conclusion)
	}
	actions, ok := conclusion["next_actions"].([]any)
	if !ok || len(actions) == 0 {
		t.Fatalf("conclusion lacks next actions: %v", conclusion)
	}
	for _, view := range []string{"full", "compact"} {
		current := e2eTestData(t, root, "status", "--run-id", "run-1", "--view", view)
		if !e2eSameJSON(current["final_conclusion"], conclusion) || current["closeout_sha256"] != data["closeout_sha256"] {
			t.Fatalf("%s status did not return the identical accepted conclusion: %v", view, current)
		}
	}
}

func TestIssue175RequiresConclusionAndRetainsCurrentAttempt(t *testing.T) {
	root := e2eTestInit(t, "execution")
	input := e2eTestPrepareSubmission(t, root, "S7", "blocked", "--diagnostic")
	template := input["conclusion"].(map[string]any)
	for _, field := range []string{"conclusion", "done_summary", "not_done_and_gaps", "next_actions", "verdict", "next_actions[0].owner", "illegal-pass"} {
		t.Run(field, func(t *testing.T) {
			input["conclusion"] = template
			// Clone so one malformed retry never changes the valid template.
			var edited map[string]any
			if err := e2eDecode([]byte(e2eTestJSON(t, input)), &edited); err != nil {
				t.Fatal(err)
			}
			submitted := edited["conclusion"].(map[string]any)
			want := field
			switch field {
			case "conclusion":
				delete(edited, field)
			case "next_actions[0].owner":
				submitted["next_actions"].([]any)[0].(map[string]any)["owner"] = " "
			case "illegal-pass":
				submitted["verdict"].(map[string]any)["level"] = "PASS"
				want = "conclusion.verdict.level"
			default:
				delete(submitted, field)
			}
			code, rejected := e2eTestCall(t, root, "task-submit", "--run-id", "run-1", "--task-id", "S7", "--worker-id", "worker-S7", "--expected-revision", e2eTestRevision(t, root), "--result-json", e2eTestJSON(t, edited))
			if code == 0 || !strings.Contains(e2eTestJSON(t, rejected["blockers"]), want) {
				t.Fatalf("incomplete/invalid report accepted or imprecise diagnostic: %v", rejected)
			}
			retry := e2eTestNextArgv(t, rejected)
			if retry[2] != "task-submit" || optionValue(retry, "--task-id", "") != "S7" || optionValue(retry, "--expected-revision", "") != e2eTestRevision(t, root) {
				t.Fatalf("retry did not target the same report attempt: %v", retry)
			}
		})
	}
	input["conclusion"] = template
	e2eTestMutation(t, root, "task-submit", "--task-id", "S7", "--worker-id", "worker-S7", "--result-json", e2eTestJSON(t, input))
	e2eTestReviewAndAccept(t, root, "S7")
	closed := e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "blocked")
	e2eTestConclusion(t, root, closed, "BLOCKED")
}

// Historical receipts are created only in this test-owned temporary project.
func e2eIssue175ReadState(t *testing.T, service *e2eService) e2eState {
	t.Helper()
	service.resetReadRequest()
	state, err := service.readState()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestIssue175LegacyReportRecoveryAndBoundReceipt(t *testing.T) {
	root := e2eTestInit(t, "execution")
	e2eTestStartAndSubmit(t, root, "S1", "pass")
	e2eTestReviewAndAccept(t, root, "S1")
	report := e2eTestPrepareSubmission(t, root, "S7", "blocked", "--diagnostic")
	e2eTestMutation(t, root, "task-submit", "--task-id", "S7", "--worker-id", "worker-S7", "--result-json", e2eTestJSON(t, report))
	service := &e2eService{projectRoot: root, runID: "run-1", rootRef: ".planning/e2e/run-1"}
	state := e2eIssue175ReadState(t, service)
	index, err := e2eTaskIndex(&state, "S7")
	if err != nil {
		t.Fatal(err)
	}
	var old e2eSubmission
	if err := service.readSnapshot(state.Tasks[index].Submission, &old); err != nil {
		t.Fatal(err)
	}
	old.Conclusion = nil // v0.8.17-style report, before the conclusion contract
	ref, raw, err := service.snapshot(old)
	if err != nil {
		t.Fatal(err)
	}
	state.Tasks[index].Submission = ref
	state.Revision++
	if err := service.persist(&state, "task-submit", map[string][]byte{ref.Ref: raw}); err != nil {
		t.Fatal(err)
	}
	e2eTestReviewAndAccept(t, root, "S7")
	before := e2eTestRunFiles(t, root)
	code, rejected := e2eTestCall(t, root, "close", "--run-id", "run-1", "--leader-id", "leader", "--outcome", "blocked", "--expected-revision", e2eTestRevision(t, root))
	if code == 0 || rejected["data"].(map[string]any)["missing_conclusion_task_id"] != "S7" || !e2eSameJSON(before, e2eTestRunFiles(t, root)) {
		t.Fatalf("legacy accepted report silently closed or mutated: %v", rejected)
	}
	recovery := e2eTestNextArgv(t, rejected)
	if recovery[2] != "reopen" || optionValue(recovery, "--task-id", "") != "S7" || optionValue(recovery, "--evidence-ref", "") != "tests/e2e/s7.md" {
		t.Fatalf("legacy report recovery did not isolate its Stage 7 report: %v", recovery)
	}
	state = e2eIssue175ReadState(t, service)
	acceptances := map[string]e2eRef{}
	unaccepted, nonpassing := []string{}, []string{}
	for _, task := range state.Tasks {
		if task.Status == "accepted" {
			acceptances[task.Contract.ID] = task.Acceptance
		} else {
			unaccepted = append(unaccepted, task.Contract.ID)
		}
		if task.Outcome != "pass" {
			nonpassing = append(nonpassing, task.Contract.ID)
		}
	}
	legacy := e2eCloseout{SchemaVersion: "e2e-closeout-v1", RunID: state.RunID, FromRevision: state.Revision, LeaderID: state.LeaderID, Mode: state.Mode, Outcome: "blocked", Status: "blocked", Scope: state.Scope, Acceptances: acceptances, UnacceptedTaskIDs: unaccepted, NonpassingTaskIDs: nonpassing}
	ref, raw, err = service.snapshot(legacy)
	if err != nil {
		t.Fatal(err)
	}
	state.Status, state.Closeout = "blocked", ref
	state.Revision++
	if err := service.persist(&state, "close", map[string][]byte{ref.Ref: raw}); err != nil {
		t.Fatal(err)
	}
	legacyData := e2eTestData(t, root, "status", "--run-id", "run-1")
	if legacyData["final_conclusion_status"] != "legacy-receipt" || legacyData["final_conclusion"] != nil {
		t.Fatalf("legacy receipt was rejected or given invented report: %v", legacyData)
	}
	legacyBytes := e2eTestRunFiles(t, root)
	e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "blocked")
	if !e2eSameJSON(legacyBytes, e2eTestRunFiles(t, root)) {
		t.Fatal("repeat close rewrote legacy receipt")
	}
	// Reopen precisely the report, not the verified earlier inventory stage.
	e2eTestMutation(t, root, "reopen", "--task-id", "S7", "--leader-id", "leader", "--reason", "Complete the four-part report", "--evidence-ref", "tests/e2e/s7.md")
	state = e2eIssue175ReadState(t, service)
	if state.Tasks[0].Status != "accepted" || state.Tasks[0].Acceptance != acceptances["S1"] {
		t.Fatal("report-only repair invalidated earlier acceptance")
	}
	report = e2eTestPrepareSubmission(t, root, "S7", "blocked", "--diagnostic")
	e2eTestMutation(t, root, "task-submit", "--task-id", "S7", "--worker-id", "worker-S7", "--result-json", e2eTestJSON(t, report))
	e2eTestReviewAndAccept(t, root, "S7")
	closed := e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "blocked")
	e2eTestConclusion(t, root, closed, "BLOCKED")
	state = e2eIssue175ReadState(t, service)
	var tampered e2eCloseout
	if err := service.readSnapshot(state.Closeout, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.FinalConclusion.DoneSummary = "Unreviewed replacement report"
	ref, raw, err = service.snapshot(tampered)
	if err != nil {
		t.Fatal(err)
	}
	state.Closeout = ref
	if err := service.persist(&state, "close", map[string][]byte{ref.Ref: raw}); err != nil {
		t.Fatal(err)
	}
	code, invalid := e2eTestCall(t, root, "status", "--run-id", "run-1")
	if code == 0 || !strings.Contains(e2eTestJSON(t, invalid), "final conclusion") {
		t.Fatalf("unreviewed summary became a current conclusion: %v", invalid)
	}
	after := e2eTestRunFiles(t, root)
	for name, raw := range legacyBytes {
		if name != "state.json" && !bytes.Equal(raw, after[name]) {
			t.Fatalf("old receipt/evidence not preserved: %s", name)
		}
	}
}

func TestIssue175AggregateVerdict(t *testing.T) {
	for _, item := range []struct {
		name     string
		levels   []string
		verified bool
		want     string
	}{
		{"all pass but failed close", []string{"PASS", "PASS"}, true, "FAIL"},
		{"reviewed partial", []string{"PARTIAL"}, true, "PARTIAL"},
		{"mixed scopes", []string{"PASS", "FAIL"}, true, "PARTIAL"},
		{"qualified only", []string{"CONDITIONAL", "CONDITIONAL"}, true, "CONDITIONAL"},
		{"partial without execution proof", []string{"PARTIAL"}, false, "FAIL"},
		{"conditional without execution proof", []string{"CONDITIONAL"}, false, "FAIL"},
		{"only failure", []string{"FAIL"}, true, "FAIL"},
		{"empty", nil, true, "FAIL"},
	} {
		t.Run(item.name, func(t *testing.T) {
			if got := e2eReportedExecutionVerdict(item.levels, item.verified); got != item.want {
				t.Fatalf("verdict = %s, want %s", got, item.want)
			}
		})
	}
}
