package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func e2eTestDesktopInit(t *testing.T, mode, target string, surface string) string {
	t.Helper()
	root := t.TempDir()
	plan := e2eTestPlan(mode)
	scope := plan["scope"].([]any)[0].(map[string]any)
	scope["target"] = target
	if surface != "" {
		scope["surface"] = surface
	}
	e2eTestFile(t, root, "request.md", "Cover save through the declared desktop GUI target\n")
	e2eTestData(t, root, "init", "--run-id", "run-1", "--leader-id", "leader", "--input-json", e2eTestJSON(t, plan))
	return root
}

func TestIssue169RejectStaticDesktopReadiness(t *testing.T) {
	root := e2eTestDesktopInit(t, "execution", "windows-desktop", "")
	e2eTestCompleteTask(t, root, "S1")
	e2eTestCompleteTask(t, root, "S2")
	input := e2eTestPrepareSubmission(t, root, "S3", "pass")
	delete(e2eDesktopTestCheck(input), "desktop_gui")
	code, result := e2eTestCall(t, root, "task-submit", "--run-id", "run-1", "--task-id", "S3", "--worker-id", "worker-S3", "--expected-revision", e2eTestRevision(t, root), "--result-json", e2eTestJSON(t, input))
	if code == 0 || !strings.Contains(e2eTestJSON(t, result), "desktop_gui") {
		t.Fatalf("desktop readiness passed with static-only evidence: exit=%d %v", code, result)
	}
	// Missing capabilities can be delivered and reviewed honestly as a
	// blocked report; that report cannot unlock the passing execution stage.
	input["outcome"] = "blocked"
	input["worker_result"].(map[string]any)["status"] = "blocked"
	row := e2eDesktopTestCheck(input)
	row["status"], row["actual"] = "blocked", "No native desktop window/driver available"
	e2eTestMutation(t, root, "task-submit", "--task-id", "S3", "--worker-id", "worker-S3", "--result-json", e2eTestJSON(t, input))
	e2eTestReviewAndAccept(t, root, "S3")
	code, result = e2eTestCall(t, root, "task-start", "--run-id", "run-1", "--task-id", "S4", "--worker-id", "worker-S4", "--expected-revision", e2eTestRevision(t, root))
	if code == 0 {
		t.Fatalf("blocked readiness unlocked GUI execution: %v", result)
	}
}

func e2eDesktopTestCheck(input map[string]any) map[string]any {
	return input["checks"].([]any)[0].(map[string]any)
}

func e2eDesktopTestPNG(t *testing.T, root, path string, pixel color.RGBA) {
	t.Helper()
	// Synthetic decoder fixture, not a claim of real desktop operation.
	var raw bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, pixel)
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	e2eTestFile(t, root, path, raw.String())
}

func e2eDesktopTestProof(t *testing.T, root, task string, input map[string]any) map[string]any {
	t.Helper()
	before := "tests/e2e/" + task + "-before.png"
	e2eDesktopTestPNG(t, root, before, color.RGBA{R: 255, A: 255})
	obs := map[string]any{"driver": "uia", "executable": "test-fixture.exe", "process_id": 123, "window_id": "fixture-window-1", "before_screenshot_ref": before}
	row := e2eDesktopTestCheck(input)
	refs := append(row["evidence_refs"].([]any), before)
	if task == "S4" {
		after, readback := "tests/e2e/S4-after.png", "tests/e2e/S4-readback.json"
		e2eDesktopTestPNG(t, root, after, color.RGBA{B: 255, A: 255})
		e2eTestFile(t, root, readback, `{"persisted_value":"fixture"}`)
		obs["after_screenshot_ref"] = after
		obs["actions"] = []any{map[string]any{"action": "invoke", "target": "Save", "observed": "fixture window confirmed saved state"}}
		obs["readback_refs"] = []string{readback}
		refs = append(refs, after, readback)
	}
	row["evidence_refs"], row["desktop_gui"] = refs, obs
	return obs
}

func TestIssue169DesktopExecutionRequiresBoundNativeEvidence(t *testing.T) {
	root := e2eTestDesktopInit(t, "execution", "custom-product-name", "desktop_gui")
	for _, id := range []string{"S1", "S2"} {
		e2eTestCompleteTask(t, root, id)
	}
	ready := e2eTestPrepareSubmission(t, root, "S3", "pass")
	if _, exists := e2eDesktopTestCheck(ready)["desktop_gui"]; !exists {
		t.Fatal("desktop submission template did not announce evidence requirement")
	}
	e2eDesktopTestProof(t, root, "S3", ready)
	e2eTestMutation(t, root, "task-submit", "--task-id", "S3", "--worker-id", "worker-S3", "--result-json", e2eTestJSON(t, ready))
	e2eTestReviewAndAccept(t, root, "S3")
	input := e2eTestPrepareSubmission(t, root, "S4", "pass")
	obs := e2eDesktopTestProof(t, root, "S4", input)
	row := e2eDesktopTestCheck(input)
	refuse := func(reason string) {
		t.Helper()
		code, result := e2eTestCall(t, root, "task-submit", "--run-id", "run-1", "--task-id", "S4", "--worker-id", "worker-S4", "--expected-revision", e2eTestRevision(t, root), "--result-json", e2eTestJSON(t, input))
		if code == 0 || !strings.Contains(e2eTestJSON(t, result), reason) {
			t.Fatalf("invalid desktop proof not refused for %s: exit=%d %v", reason, code, result)
		}
	}
	actions := obs["actions"]
	delete(obs, "actions")
	refuse("requires actual action")
	obs["actions"] = actions
	before := obs["before_screenshot_ref"]
	bad := "tests/e2e/not-a-screenshot.png"
	e2eTestFile(t, root, bad, "text renamed PNG")
	row["evidence_refs"] = append(row["evidence_refs"].([]any), bad)
	obs["before_screenshot_ref"] = bad
	refuse("valid bounded PNG")
	obs["before_screenshot_ref"] = before
	after := obs["after_screenshot_ref"]
	obs["after_screenshot_ref"] = before
	refuse("distinct before_screenshot_ref")
	obs["after_screenshot_ref"] = after
	readbacks := obs["readback_refs"]
	obs["readback_refs"] = []any{before}
	refuse("distinct from each other and the screenshot paths")
	obs["readback_refs"] = []any{"tests/e2e/unbound.json"}
	refuse("must appear in this row's evidence_refs")
	obs["readback_refs"] = readbacks
	// A screenshot merely copied to a different name is still not independent
	// state readback. Raw bytes determine image type.
	copyPNG := "tests/e2e/readback-as-text.txt"
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(before.(string))))
	if err != nil {
		t.Fatal(err)
	}
	e2eTestFile(t, root, copyPNG, string(raw))
	row["evidence_refs"] = append(row["evidence_refs"].([]any), copyPNG)
	obs["readback_refs"] = []any{copyPNG}
	refuse("separate nonempty state observation")
	obs["readback_refs"] = readbacks
	submit := e2eTestMutation(t, root, "task-submit", "--task-id", "S4", "--worker-id", "worker-S4", "--result-json", e2eTestJSON(t, input))
	snapshot, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(submit["submission_ref"].(string))))
	if err != nil {
		t.Fatal(err)
	}
	var submission e2eSubmission
	if err := e2eDecode(snapshot, &submission); err != nil {
		t.Fatal(err)
	}
	// Check the exact archive bytes, not just that the field was accepted.
	for _, capture := range []string{before.(string), after.(string), "tests/e2e/S4-readback.json"} {
		found := false
		for _, binding := range submission.Evidence {
			if binding.Path != capture {
				continue
			}
			actual, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(capture)))
			if err != nil {
				t.Fatal(err)
			}
			archived, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(binding.ArchiveRef)))
			if err != nil || !bytes.Equal(actual, archived) || fileContentSHA256(archived) != binding.SHA256 {
				t.Fatalf("desktop evidence archive not bound to raw bytes: %v", binding)
			}
			found = true
		}
		if !found {
			t.Fatalf("missing immutable GUI evidence binding for %s", capture)
		}
	}
	e2eTestReviewAndAccept(t, root, "S4")
	for _, id := range []string{"S5", "S6", "S7"} {
		e2eTestCompleteTask(t, root, id)
	}
	closed := e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "pass")
	if closed["status"] != "complete" || closed["product_pass"] != true {
		t.Fatalf("verified structural GUI fixture did not close: %v", closed)
	}
}

func TestIssue169LegacyDesktopAcceptanceReopensWithoutCorruptingHistory(t *testing.T) {
	root := e2eTestDesktopInit(t, "execution", "desktop", "other")
	e2eTestCompleteTask(t, root, "S1")
	e2eTestCompleteTask(t, root, "S2")
	input := e2eTestPrepareSubmission(t, root, "S3", "pass")
	delete(e2eDesktopTestCheck(input), "desktop_gui")
	// Seed an old-format accepted snapshot using the existing content-addressed
	// owners, as if it was produced by the pre-gate runtime. Do not relax the
	// current command gate or use altered/corrupt snapshot bytes.
	service := e2eService{projectRoot: root, runID: "run-1", rootRef: ".planning/e2e/run-1"}
	read := func() e2eState {
		t.Helper()
		service.resetReadRequest()
		state, err := service.readState()
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	state := read()
	index, err := e2eTaskIndex(&state, "S3")
	if err != nil {
		t.Fatal(err)
	}
	task := &state.Tasks[index]
	var oldInput e2eSubmissionInput
	if err := e2eDecode([]byte(e2eTestJSON(t, input)), &oldInput); err != nil {
		t.Fatal(err)
	}
	workerResult, err := normalizeE2EWorkerResult(oldInput.WorkerResult, oldInput.Outcome)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := service.bindFiles(e2eEvidenceRefs(oldInput.Checks))
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := service.bindFiles(task.Contract.Outputs)
	if err != nil {
		t.Fatal(err)
	}
	old := e2eSubmission{SchemaVersion: "e2e-worker-result-v1", Packet: task.Packet, WorkerID: task.WorkerID, WorkerResult: workerResult, WorkerResultInput: oldInput.WorkerResult, Outcome: "pass", Checks: oldInput.Checks, Outputs: outputs, Evidence: evidence}
	ref, raw, err := service.snapshot(old)
	if err != nil {
		t.Fatal(err)
	}
	task.Status, task.Outcome, task.Submission = "submitted", "pass", ref
	state.Revision++
	if err := service.persist(&state, "task-submit", map[string][]byte{ref.Ref: raw}); err != nil {
		t.Fatal(err)
	}
	state = read()
	reviewStarted := service.reviewStart(&state, []string{"--task-id", "S3", "--validator-id", "validator-S3"})
	if reviewStarted.Status != "ok" {
		t.Fatalf("seed legacy review request: %v", reviewStarted)
	}
	reviewInput := reviewStarted.Data["review_template"].(map[string]any)
	reviewEvidence := "tests/e2e/legacy-review.txt"
	e2eTestFile(t, root, reviewEvidence, "Old review accepted a static-only test report.")
	reviewRow := e2eDesktopTestCheck(reviewInput)
	reviewRow["status"], reviewRow["method"] = "passed", "inspected"
	reviewRow["expected"], reviewRow["actual"] = "fixture", "fixture"
	reviewRow["reproduction"], reviewRow["preconditions"] = "Read static report", "fixture"
	reviewRow["evidence_refs"] = []string{reviewEvidence}
	state = read()
	if env := service.reviewSubmit(&state, []string{"--task-id", "S3", "--validator-id", "validator-S3", "--result-json", e2eTestJSON(t, reviewInput)}); env.Status != "ok" {
		t.Fatalf("seed legacy review: %v", env)
	}
	state = read()
	if env := service.taskAccept(&state, []string{"--task-id", "S3", "--leader-id", "leader"}); env.Status != "ok" {
		t.Fatalf("seed legacy acceptance: %v", env)
	}
	oldAcceptance := state.Tasks[index].Acceptance
	statePath := filepath.Join(root, ".planning/e2e/run-1/state.json")
	original, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	code, result := e2eTestCall(t, root, "status", "--run-id", "run-1")
	data := result["data"].(map[string]any)
	if code == 0 || data["product_pass"] == true || data["state_mutated"] != false || data["recovery_blocked_by_immutable"] != false || !strings.Contains(e2eTestJSON(t, result), "desktop_gui_evidence_required") || !strings.Contains(e2eTestJSON(t, result), "resume_argv") {
		t.Fatalf("old proof was not reported as read-only recoverable evidence gap: %v", result)
	}
	after, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("read-only status altered historical acceptance")
	}
	code, result = e2eTestCall(t, root, "close", "--run-id", "run-1", "--leader-id", "leader", "--outcome", "pass", "--expected-revision", e2eTestRevision(t, root))
	if code == 0 || !strings.Contains(e2eTestJSON(t, result), "invalidated_task_ids") {
		t.Fatalf("old accepted desktop proof bypassed close or failed to reopen: %v", result)
	}
	state = read()
	reopened := state.Tasks[index]
	if reopened.Status != "pending" || !e2eRefIn(reopened.History, oldAcceptance) || !e2eRefIn(reopened.History, ref) {
		t.Fatalf("old immutable evidence was lost or not reopened: %#v", reopened)
	}
}

func TestIssue169DesktopScopeClassification(t *testing.T) {
	for _, target := range []string{"desktop", "DESKTOP_GUI", "Windows desktop", "desktop:windows", "native-desktop", "linux-desktop", "desktop-linux", "macos-desktop", "desktop-macos", "darwin-desktop", "desktop-darwin"} {
		if !e2eIsDesktopGUIScope(e2eScope{Target: target, Surface: "other"}) {
			t.Fatalf("canonical target downgraded: %s", target)
		}
	}
	if !e2eIsDesktopGUIScope(e2eScope{Target: "custom", Surface: "desktop_gui"}) || e2eIsDesktopGUIScope(e2eScope{Target: "windows-cli"}) || e2eIsDesktopGUIScope(e2eScope{Target: "web"}) {
		t.Fatal("explicit desktop GUI classification or unrelated scope compatibility broken")
	}
}

func TestIssue169DesktopPlanningNeverClaimsExecution(t *testing.T) {
	root := e2eTestDesktopInit(t, "planning", "desktop", "desktop_gui")
	for _, id := range []string{"S1", "S2", "S6", "S7"} {
		e2eTestCompleteTask(t, root, id)
	}
	closed := e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "pass")
	if closed["status"] != "planning-complete" || closed["product_pass"] != false {
		t.Fatalf("GUI planning-only scope claimed real execution or stopped planning: %v", closed)
	}
}
