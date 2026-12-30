package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
)

func TestIssue178E2EInitAndStatusDescribeExactWorkOwner(t *testing.T) {
	root := t.TempDir()
	e2eTestFile(t, root, "request.md", "Save and read back.")
	assert := func(data map[string]any) {
		t.Helper()
		if data["work_task_ref"] != "e2e:run-1" || data["work_scope_dir"] != ".planning/e2e/run-1" || data["work_agent_id"] != "leader" {
			t.Fatalf("missing exact E2E Work ownership: %v", data)
		}
	}
	assert(e2eTestData(t, root, "init", "--run-id", "run-1", "--leader-id", "leader", "--input-json", e2eTestJSON(t, e2eTestPlan("execution"))))
	assert(e2eTestData(t, root, "status", "--run-id", "run-1", "--view", "compact"))
}

func TestIssue178E2ELegacyClaimCannotRetargetOwners(t *testing.T) {
	root := e2eTestInit(t, "execution")
	const scope = ".planning/e2e/run-1"
	exact := runcontrol.WriteIntent{Path: scope, Confidence: runcontrol.IntentConfirmed, Status: runcontrol.WriteIntentActive}
	other := exact
	other.Path = ".planning/e2e/other"
	caseAlias := exact
	caseAlias.Path = ".PLANNING/E2E/Other"
	exactCaseAlias := exact
	exactCaseAlias.Path = ".PLANNING/E2E/RUN-1"
	broad := exact
	broad.Path = ".planning/e2e"
	released := exact
	released.Status = runcontrol.WriteIntentReleased
	candidate := exact
	candidate.Confidence = runcontrol.IntentCandidate
	for _, row := range []struct {
		name, ref, agent, item string
		claims                 []runcontrol.WriteIntent
		wantErr                bool
	}{
		{"canonical", "e2e:run-1", "leader", "", nil, false},
		{"canonical-item", "e2e:run-1#S1", "worker-S1", "S1", nil, false},
		{"empty-item", "e2e:run-1#", "leader", "", nil, true},
		{"generic", "generic-work", "leader", "", []runcontrol.WriteIntent{exact}, false},
		{"legacy-alias", "sp-e2e:run-1", "leader", "", []runcontrol.WriteIntent{exact}, false},
		{"different-run", "e2e:other", "leader", "", []runcontrol.WriteIntent{exact}, true},
		{"different-run-alias", "sp-e2e:other", "leader", "", []runcontrol.WriteIntent{exact}, true},
		{"different-explicit-workflow", "quick:run-1", "leader", "", []runcontrol.WriteIntent{exact}, true},
		{"different-leader", "", "another-agent", "", []runcontrol.WriteIntent{exact}, true},
		{"other-run-claim", "", "leader", "", []runcontrol.WriteIntent{other}, true},
		{"ambiguous-run", "", "leader", "", []runcontrol.WriteIntent{exact, other}, true},
		{"case-alias-run", "", "leader", "", []runcontrol.WriteIntent{exact, caseAlias}, filepath.Separator == '\\'},
		{"case-alias-exact", "", "leader", "", []runcontrol.WriteIntent{exactCaseAlias}, filepath.Separator != '\\'},
		{"broad", "", "leader", "", []runcontrol.WriteIntent{exact, broad}, true},
		{"candidate", "", "leader", "", []runcontrol.WriteIntent{candidate}, true},
		{"released-active", "", "leader", "", []runcontrol.WriteIntent{released}, true},
		{"missing-claim", "", "leader", "", nil, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			item, err := e2eCloseoutWorkItem(root, scope, runcontrol.WorkItem{TaskRef: row.ref, AgentID: row.agent, Status: runcontrol.WorkActive}, row.claims)
			if (err != nil) != row.wantErr || item != row.item {
				t.Fatalf("wrong owner decision: item=%q error=%v", item, err)
			}
		})
	}
}

func TestIssue178E2ERetainedAssetsAndRecordedFailedTraceCanClose(t *testing.T) {
	root := e2eTestInit(t, "execution")
	mustMkdir(t, filepath.Join(root, ".specify"))
	gitRun(t, root, "init")
	r3SeedGraph(t, root, []string{"tests/e2e/s1.md"})
	const asset = "tests/e2e/s1.md"
	const trace = "tests/e2e/evidence-S4.txt"
	const failedAudit = "e2e_scenarios.py audit --trace " + trace
	const assetCheck = "e2e_scenarios.py check tests/e2e/s1.md"

	for stage := 1; stage <= 7; stage++ {
		id, outcome := "S"+strconv.Itoa(stage), "pass"
		if stage == 4 {
			outcome = "failed"
		}
		input := e2eTestPrepareSubmission(t, root, id, outcome)
		if stage == 1 {
			input["worker_result"].(map[string]any)["cognition_delta"] = workerDeltaFixture(id, "retained E2E test asset", []string{asset})
		}
		if stage == 4 {
			e2eTestFile(t, root, trace, "Execution audit exited 1: observed missing saved value.\n")
			input["worker_result"].(map[string]any)["validation_results"] = []any{map[string]any{"command": failedAudit, "status": "failed", "exit_code": 1}}
			row := input["checks"].([]any)[0].(map[string]any)
			row["status"], row["actual"] = "failed", "Readback was missing"
		}
		e2eTestMutation(t, root, "task-submit", "--task-id", id, "--worker-id", "worker-"+id, "--result-json", e2eTestJSON(t, input))
		e2eTestReviewAndAccept(t, root, id)
	}
	scope := ".planning/e2e/run-1"
	intents := []map[string]any{{"path": asset, "operation": "modify", "confidence": "confirmed"}, {"path": scope, "operation": "modify", "confidence": "confirmed"}, {"path": ".specify/project-cognition", "operation": "modify", "confidence": "confirmed"}}
	// The original generic guide omitted --task-ref. It cannot be necessary
	// to abandon this exact, still-live owner or redo seven accepted stages.
	if code, env := invokeCoordinationCLI(t, "work", "begin", "--project-root", root, "--work-id", "e2e-work", "--summary", "joined retained E2E asset", "--agent-id", "leader", "--adapter-id", "test", "--intents-json", marshalWorkBoardCLIJSON(t, intents)); code != 0 {
		t.Fatal(env)
	}
	proof := r3Begin(t, root, scope, "e2e", "e2e-work", nil, nil)
	if proof.TaskRef != "" || proof.WorkID != "e2e-work" || !equalCloseoutPaths(proof.OwnedDelta, []string{asset}) {
		t.Fatalf("legacy recovery changed native owner or owned delta: %+v", proof)
	}
	// This is a source/retained asset validity prerequisite, not a product
	// execution pass. Seal must never accept a failed audit as passing.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := sealCloseoutBinding(root, "sp-e2e", scope, closeoutBindingInput{BindingID: proof.ID, Validation: []closeoutBindingObservation{{Command: failedAudit, Result: "failed", StartedAt: now, FinishedAt: now}}})
	if err == nil {
		t.Fatal("failed execution sealed a passing prerequisite")
	}
	now = time.Now().UTC().Format(time.RFC3339Nano)
	proof, err = sealCloseoutBinding(root, "sp-e2e", scope, closeoutBindingInput{BindingID: proof.ID, Validation: []closeoutBindingObservation{{Command: assetCheck, Result: "passed", StartedAt: now, FinishedAt: now}}})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := rt.ResolvePaths(root)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(verification []map[string]string) (int, Envelope) {
		t.Helper()
		payload := map[string]any{
			"workflow": "sp-e2e", "changed_paths": proof.OwnedDelta, "scope_paths": proof.OwnedDelta,
			"boundary": map[string]any{"scope_mode": "explicit", "workflow_owned_paths": proof.OwnedDelta}, "verification": verification,
		}
		var out bytes.Buffer
		code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", root, "--workflow", "sp-e2e", "--scope-dir", scope, "--payload-json", "-", "--binding-id", proof.ID, "--format", "json"}, bytes.NewBufferString(e2eTestJSON(t, payload)), &out)
		var env Envelope
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatal(out.String())
		}
		return code, env
	}
	recorded := map[string]string{"command": failedAudit + " (observed exit 1)", "result": "recorded", "artifact": trace}
	if code, env := apply([]map[string]string{recorded}); code == 0 || env.Data["closeout_status"] != "needs_agent_input" {
		t.Fatalf("recorded execution alone satisfied passing verification: %v", env)
	}
	if pending, err := listCloseoutIntents(paths); err != nil || len(pending) != 0 {
		t.Fatalf("incomplete input created an intent: %v %v", pending, err)
	}
	if code, env := apply([]map[string]string{recorded, {"command": assetCheck, "result": "passed"}}); code != 0 {
		t.Fatalf("valid retained asset + truthful failed execution rejected: %v", env)
	}
	receipt, err := loadMutationCognitionReceipt(filepath.Join(root, filepath.FromSlash(scope)))
	if err != nil || receipt == nil || receipt.StrongBinding == nil {
		t.Fatalf("retained asset receipt not published: %v %v", receipt, err)
	}
	st, err := store.OpenExisting(paths)
	if err != nil {
		t.Fatal(err)
	}
	var attrs string
	err = st.DB().QueryRowContext(context.Background(), "SELECT attrs_json FROM updates WHERE id = ?", receipt.UpdateID).Scan(&attrs)
	st.Close()
	if err != nil || !strings.Contains(attrs, failedAudit) || !strings.Contains(attrs, "\"recorded\"") {
		t.Fatalf("failed observed audit missing from graph history: %v %s", err, attrs)
	}
	if code, _ := e2eTestCall(t, root, "close", "--run-id", "run-1", "--leader-id", "leader", "--outcome", "pass", "--expected-revision", e2eTestRevision(t, root)); code == 0 {
		t.Fatal("retained asset verification relabeled product failure as pass")
	}
	closed := e2eTestMutation(t, root, "close", "--leader-id", "leader", "--outcome", "failed")
	if closed["product_pass"] != false || closed["status"] != "reported" {
		t.Fatalf("accepted E2E failure was not closed truthfully: %v", closed)
	}
	view, err := runcontrol.OpenViewForRepository(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	work, _, err := view.GetWork(context.Background(), "e2e-work")
	view.Close()
	if err != nil {
		t.Fatal(err)
	}
	if code, env := invokeCoordinationCLI(t, "work", "finish", work.WorkID, "--project-root", root, "--expected-revision", fmt.Sprint(work.Revision), "--fence", fmt.Sprint(work.Fence), "--reason", "retained asset verification passed; E2E reported failure"); code != 0 {
		t.Fatalf("E2E failed report did not permit correct Work finish: %v", env)
	}
	if err := r3Check(root, proof); err != nil {
		t.Fatalf("completed Work invalidated the correctly bound E2E receipt: %v", err)
	}
}
