package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

// Run the actual task lifecycle and joined verification on an unborn branch.
// Exercise both the first closeout and the user's already-marked-dirty recovery.
func TestIssue174JoinedImplementGreenfieldCloseout(t *testing.T) {
	for _, previouslyDirty := range []bool{false, true} {
		name := "first-code"
		if previouslyDirty {
			name = "legacy-mark-dirty-recovery"
		}
		t.Run(name, func(t *testing.T) {
			root, feature, scope := newImplementFeatureProject(t)
			withImplementCwd(t, root)
			paths, err := rt.ResolvePaths(root)
			if err != nil {
				t.Fatal(err)
			}
			graph, err := store.Open(paths)
			if err != nil {
				t.Fatal(err)
			}
			generation, err := graph.InitializeGreenfieldEmpty(context.Background())
			graph.Close()
			if err != nil {
				t.Fatal(err)
			}
			status := rt.DefaultStatus(paths)
			status.Status, status.Freshness, status.Readiness, status.RecommendedNextAction = "ok", rt.ReadyFreshness, rt.ReadyReadiness, "use_project_cognition"
			status.GraphReady, status.ActiveGenerationID, status.BaselineKind = true, generation, rt.BaselineKindGreenfieldEmpty
			status.QueryContractVersion, status.UpdateContractVersion = 1, 1
			if err := rt.WriteStatus(paths, status); err != nil {
				t.Fatal(err)
			}
			writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "integration.json"), map[string]any{"integration": "codex"})
			index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
			task := index["tasks"].([]any)[0].(map[string]any)
			task["objective"], task["status"], task["dependencies"], task["expected_write_scope"], task["task_checks"] = "bounded first code", "pending", []any{}, []any{"src/**"}, []any{"required check"}
			index["source_revision"] = "issue174-source"
			writeImplementJSONFile(t, filepath.Join(feature, "task-index.json"), index)
			writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "templates", "task-lifecycle-template.json"), map[string]any{"version": 1, "revision": 0, "status": "pending", "validation": []any{}, "blockers": []any{}, "ui_verification": map[string]any{"applicable": false}})
			bindImplementTestWork(t, root, scope, []string{"src", scope, ".specify/project-cognition"})
			mustWriteScriptDomainTest(t, filepath.Join(root, "unrelated.txt"), "user-owned changes\n")
			assertTaskRuntimeCommandOK(t, []string{"implement", "task-start", "--feature-dir", scope, "--task-id", "T001", "--execution-mode", "leader-direct", "--format", "json"})
			// A failed attempt left a generated auxiliary file. Current success does
			// not repeat that path; recovery still needs the historical denominator.
			mustWriteScriptDomainTest(t, filepath.Join(root, "src", "retained-cache.txt"), "retained generated evidence\n")
			failed := map[string]any{"task_id": "T001", "status": "failed", "summary": "first attempt failed", "changed_files": []any{"src/retained-cache.txt"}, "validation_results": []any{map[string]any{"command": "required check", "status": "failed"}}, "blockers": []any{}}
			assertTaskRuntimeCommandOK(t, []string{"implement", "result-merge", "--feature-dir", scope, "--task-id", "T001", "--result-json", marshalJSONForCLI(t, failed), "--format", "json"})
			mustWriteScriptDomainTest(t, filepath.Join(root, "src", "product.txt"), "retained source\n")
			result := map[string]any{"task_id": "T001", "status": "success", "summary": "first implementation", "cognition_delta": workerDeltaFixture("T001", "accepted implementation", []string{"src/product.txt"}), "validation_results": []any{map[string]any{"command": "required check", "status": "passed"}}, "blockers": []any{}}
			assertTaskRuntimeCommandOK(t, []string{"implement", "result-merge", "--feature-dir", scope, "--task-id", "T001", "--result-json", marshalJSONForCLI(t, result), "--format", "json"})
			assertTaskRuntimeCommandOK(t, []string{"implement", "task-accept", "--feature-dir", scope, "--task-id", "T001", "--format", "json"})
			convergence := func() {
				t.Helper()
				assertTaskRuntimeCommandOK(t, []string{"implement", "validation-start", "--feature-dir", scope, "--stage", "implement", "--purpose", "convergence", "--command", "required check", "--task-id", "T001", "--format", "json"})
				assertTaskRuntimeCommandOK(t, []string{"implement", "validation-finish", "--feature-dir", scope, "--run-id", "V1", "--status", "passed", "--evidence-ref", "implementation-review/validation-evidence/V1.txt", "--summary", "observed current pass", "--format", "json"})
			}
			convergence() // Existing pass is not a fresh joined binding.
			if previouslyDirty {
				if _, err := update.MarkDirty(paths, update.DirtyInput{Reason: "old closeout fallback", ScopePaths: []string{"src/product.txt"}}); err != nil {
					t.Fatal(err)
				}
				if _, err := recordMutationCognitionReceipt(feature, "sp-implement", scope, "mark-dirty", "old fallback", "", nil); err != nil {
					t.Fatal(err)
				}
			}
			code, blocked := runTaskRuntimeCommand(t, []string{"implement", "closeout", "--feature-dir", scope, "--format", "json"})
			if code == 0 {
				t.Fatal("unbound closeout was incorrectly accepted")
			}
			if len(blocked.NextArgv) < 2 {
				t.Fatalf("missing recovery command: %#v", blocked)
			}
			// The returned argv must be a real read-only recovery command, not
			// a planner invocation with an omitted explicit path or invalid flag.
			if blocked.NextArgv[1] != "cognition" || blocked.NextArgv[2] != "closeout-plan" || !hasFlag(blocked.NextArgv, "--changed-path") {
				t.Fatalf("recovery must name accepted changed paths: %v", blocked.NextArgv)
			}
			plan := assertTaskRuntimeCommandOK(t, blocked.NextArgv[1:])
			if !equalCloseoutPaths(anyStringSlice(plan["unknown_paths"]), []string{"src/product.txt", "src/retained-cache.txt"}) {
				t.Fatalf("unexpected planner result: %#v", plan)
			}
			binding := r3Begin(t, root, scope, "implement", os.Getenv("SPECIFY_WORK_ID"), nil, nil)
			if binding.ItemID != "" || !equalCloseoutPaths(binding.OwnedDelta, []string{"src/product.txt", "src/retained-cache.txt"}) {
				t.Fatalf("unexpected joined delta: %#v", binding)
			}
			convergence()
			binding = r3Seal(t, root, binding)
			// Use returned planner payload; the real controls, not the test,
			// own the Work and native current verification proof.
			draft := plan["payload_draft"].(map[string]any)
			for _, value := range draft["unknown_path_dispositions"].([]any) {
				row := value.(map[string]any)
				row["agent_disposition"] = "adoptable"
				if row["path"] == "src/retained-cache.txt" {
					row["agent_disposition"] = "ignored"
				}
			}
			draft["verification"] = []any{map[string]any{"command": "required check", "result": "passed"}}
			draft["verification_evidence"] = draft["verification"]
			raw, err := json.Marshal(draft)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"--project-root", root, "--workflow", "sp-implement", "--scope-dir", scope, "--binding-id", binding.ID, "--payload-json", "-", "--format", "json"}
			var out bytes.Buffer
			withoutBinding := []string{"--project-root", root, "--workflow", "sp-implement", "--scope-dir", scope, "--payload-json", "-", "--format", "json"}
			if code := runCognitionCloseoutApplyCLIWithInput(withoutBinding, bytes.NewReader(raw), &out); code == 0 {
				t.Fatalf("unbound first-code closeout allowed: %s", out.String())
			}
			if queued, err := listCloseoutIntents(paths); err != nil || len(queued) != 0 {
				t.Fatalf("unbound closeout enqueued %v %v", queued, err)
			}
			out.Reset()
			if code := runCognitionCloseoutApplyCLIWithInput(args, bytes.NewReader(raw), &out); code != 0 {
				t.Fatalf("closeout apply returned %d: %s", code, out.String())
			}
			var envelope Envelope
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Data["allowed_close"] != true || envelope.Data["closeout_state"] != "mark-dirty" || envelope.Data["global_readiness"] != rt.NeedsRebuildReadiness {
				t.Fatalf("unexpected truthful closeout: %s", out.String())
			}
			intents, err := listCloseoutIntents(paths)
			if err != nil || len(intents) != 0 {
				t.Fatalf("greenfield left poison intent: %#v %v", intents, err)
			}
			status, err = rt.ReadStatus(paths)
			if err != nil || !status.Dirty || status.Readiness != rt.NeedsRebuildReadiness || status.ActiveGenerationID != generation || !equalCloseoutPaths(status.DirtyScopePaths, []string{"src/product.txt"}) {
				t.Fatalf("not exact visible graph debt: %#v %v", status, err)
			}
			receipt, err := loadMutationCognitionReceipt(feature)
			if err != nil || receipt == nil || receipt.StrongBinding == nil || receipt.GraphDebt == nil || receipt.GraphDebt.CauseCode != rt.GreenfieldBaselineHasProjectCodeReason {
				t.Fatalf("missing source-bound greenfield repair evidence: %#v %v", receipt, err)
			}
			// A publication error after recording graph debt must not pretend no
			// mutation occurred. Repair only the receipt path and retry, not tasks.
			if !previouslyDirty {
				receiptPath := mutationCognitionReceiptPath(feature)
				if err := os.Remove(receiptPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(receiptPath, 0o755); err != nil {
					t.Fatal(err)
				}
				out.Reset()
				if code := runCognitionCloseoutApplyCLIWithInput(args, bytes.NewReader(raw), &out); code == 0 {
					t.Fatal("receipt directory incorrectly accepted")
				}
				var failed Envelope
				if err := json.Unmarshal(out.Bytes(), &failed); err != nil {
					t.Fatal(err)
				}
				if failed.Data["mutation_performed"] != true || failed.Data["graph_update_performed"] != false || failed.Data["allowed_close"] != false || failed.Data["closeout_status"] != "graph_debt_recorded" {
					t.Fatalf("post-debt failure misreported: %s", out.String())
				}
				if err := os.Remove(receiptPath); err != nil {
					t.Fatal(err)
				}
				out.Reset()
				if code := runCognitionCloseoutApplyCLIWithInput(args, bytes.NewReader(raw), &out); code != 0 {
					t.Fatalf("retry debt receipt: %s", out.String())
				}
			}
			terminal := assertTaskRuntimeCommandOK(t, []string{"implement", "closeout", "--feature-dir", scope, "--format", "json"})
			if terminal["cognition_closeout"].(map[string]any)["result_state"] != "mark-dirty" {
				t.Fatalf("terminal hid graph debt: %#v", terminal)
			}
			if _, err := os.Stat(filepath.Join(feature, "implementation-handoff.json")); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("git", "rev-parse", "--verify", "HEAD")
			cmd.Dir = root
			if err := cmd.Run(); err == nil {
				t.Fatal("closeout created a Git commit")
			}
			graph, err = store.OpenExisting(paths)
			if err != nil {
				t.Fatal(err)
			}
			covered, err := graph.NodeIDsForExactPaths(context.Background(), []string{"src/product.txt"})
			graph.Close()
			if err != nil || len(covered) != 0 {
				t.Fatalf("greenfield fallback fabricated graph coverage: %v %v", covered, err)
			}
			if previouslyDirty {
				// A prior durable intent belongs to its existing owner; a
				// greenfield fallback must neither erase it nor publish a new one.
				payload := `{"workflow":"sp-fast","changed_paths":["unrelated.txt"],"scope_paths":["unrelated.txt"],"boundary":{"scope_mode":"explicit","workflow_owned_paths":["unrelated.txt"]},"verification":[{"command":"check","result":"passed"}]}`
				prior, _, _, err := ensureCloseoutIntent(paths, "sp-fast", ".", "workflow-finalize", payload, "", "", []string{"unrelated.txt"})
				if err != nil {
					t.Fatal(err)
				}
				out.Reset()
				if code := runCognitionCloseoutApplyCLIWithInput(args, bytes.NewReader(raw), &out); code == 0 {
					t.Fatal("greenfield closeout bypassed prior durable intent")
				}
				var failed Envelope
				if err := json.Unmarshal(out.Bytes(), &failed); err != nil {
					t.Fatal(err)
				}
				pending, err := listCloseoutIntents(paths)
				if err != nil || len(pending) != 1 || pending[0].ID != prior.ID || failed.Data["blocked_intent_id"] != prior.ID || failed.Data["current_intent_admitted"] != false {
					t.Fatalf("earlier intent was replaced or bypassed: %s %v %v", out.String(), pending, err)
				}
			}
			mustWriteScriptDomainTest(t, filepath.Join(root, "src", "product.txt"), "source changed after verification\n")
			if err := requireMutationCognitionReceipt(feature, "sp-implement"); err == nil {
				t.Fatal("stale proof still allowed closeout")
			}
		})
	}
}
