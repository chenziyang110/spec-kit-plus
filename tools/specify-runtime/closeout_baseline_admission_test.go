package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

func seedCloseoutGreenfield(t *testing.T, root string) rt.Paths {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths, err := rt.ResolvePaths(root)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := store.Open(paths)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := graph.InitializeGreenfieldEmpty(context.Background())
	_ = graph.Close()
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
	return paths
}

func TestAdmissionDoesNotQueueDeterministicallyUnavailableBaseline(t *testing.T) {
	for _, scenario := range []struct{ workflow, baseline, action string }{
		{"sp-fast", "greenfield", "run_map_scan_build"},
		{"sp-quick", "greenfield", "run_map_scan_build"},
		{"sp-debug", "missing", "run_map_scan_build"},
		{"sp-review", "rebuild", "run_map_scan_build"},
		{"sp-map-update", "missing-status", "project_cognition.repair_status"},
	} {
		t.Run(scenario.workflow+"/"+scenario.baseline, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
				t.Fatal(err)
			}
			paths, err := rt.ResolvePaths(root)
			if err != nil {
				t.Fatal(err)
			}
			if scenario.baseline == "greenfield" {
				paths = seedCloseoutGreenfield(t, root)
			} else if scenario.baseline == "rebuild" || scenario.baseline == "missing-status" {
				r3SeedGraph(t, root, []string{"src/app.go"})
				if scenario.baseline == "missing-status" {
					if err := os.Remove(paths.StatusPath); err != nil {
						t.Fatal(err)
					}
				} else {
					status, err := rt.ReadStatus(paths)
					if err != nil {
						t.Fatal(err)
					}
					status.Readiness = rt.NeedsRebuildReadiness
					if err := rt.WriteStatus(paths, status); err != nil {
						t.Fatal(err)
					}
				}
			}
			mustWriteScriptDomainTest(t, filepath.Join(root, "src", "app.go"), "first code\n")
			var payload map[string]any
			if err := json.Unmarshal([]byte(closeoutApplyPayloadJSON(t, true)), &payload); err != nil {
				t.Fatal(err)
			}
			payload["workflow"] = scenario.workflow
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", root, "--workflow", scenario.workflow, "--scope-dir", ".", "--payload-json", "-", "--format", "json"}, bytes.NewReader(raw), &out)
			intents, err := listCloseoutIntents(paths)
			if err != nil {
				t.Fatal(err)
			}
			if code == 0 || len(intents) != 0 {
				t.Fatalf("code=%d, %d poison intents; expected non-admission: %s", code, len(intents), out.String())
			}
			var env Envelope
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if env.Data["recommended_next_action"] != scenario.action || env.Data["allowed_close"] != false || env.Data["current_intent_admitted"] != false {
				t.Fatalf("expected actionable baseline diagnosis without receipt or intent: %s", out.String())
			}
			if _, err := os.Stat(mutationCognitionReceiptPath(root)); !os.IsNotExist(err) {
				t.Fatalf("unexpected scope receipt: %v", err)
			}
		})
	}
}

func greenfieldActivityFixture(t *testing.T, workflow string) (string, rt.Paths, closeoutBinding) {
	t.Helper()
	root := t.TempDir()
	paths := seedCloseoutGreenfield(t, root)
	gitRun(t, root, "init")
	gitRun(t, root, "config", "user.email", "fixture@example.test")
	gitRun(t, root, "config", "user.name", "Fixture")
	gitRun(t, root, "commit", "--allow-empty", "-m", "empty product fixture")
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScope := []string{"src", mutationCognitionReceiptFileName, ".specify/project-cognition"}
	announced := announceExecutionCLI(t, root, "first-code-"+workflow, workflow, "binding", "", writeScope, nil)
	guard := guardExecutionCLI(t, root, announced, executionOverviewCLI(t, root, "first-code-"+workflow), writeScope, nil)
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "app.go"), "package fixture\n")
	proof := r3Seal(t, root, r3Begin(t, root, ".", workflow, stringValue(guard["work_id"]), nil, nil))
	return root, paths, proof
}

func greenfieldActivityPayload(t *testing.T, proof closeoutBinding) string {
	t.Helper()
	return marshalJSONForCLI(t, map[string]any{"workflow": proof.Workflow, "changed_paths": proof.OwnedDelta, "scope_paths": proof.OwnedDelta,
		"boundary": map[string]any{"scope_mode": "explicit", "workflow_owned_paths": proof.OwnedDelta}, "verification": []map[string]string{{"command": "fixture observed check", "result": "passed"}}})
}

func assertBoundGreenfieldDebt(t *testing.T, paths rt.Paths, scopeDir, workflow string, changedPaths []string) *mutationCognitionReceipt {
	t.Helper()
	status, err := rt.ReadStatus(paths)
	if err != nil || status.Readiness != rt.NeedsRebuildReadiness || !status.Dirty || status.BaselineKind != rt.BaselineKindGreenfieldEmpty {
		t.Fatalf("expected visible graph debt, status=%+v, err=%v", status, err)
	}
	intents, err := listCloseoutIntents(paths)
	if err != nil || len(intents) != 0 {
		t.Fatalf("greenfield closeout left intents: %v %v", intents, err)
	}
	receipt, err := loadMutationCognitionReceipt(scopeDir)
	if err != nil || receipt == nil || receipt.GraphDebt == nil || receipt.ResultState != "mark-dirty" || receipt.GraphDebt.CauseCode != rt.GreenfieldBaselineHasProjectCodeReason || !equalCloseoutPaths(receipt.ChangedPaths, changedPaths) {
		t.Fatalf("no exact debt receipt: %#v %v", receipt, err)
	}
	if len(receipt.GraphDebt.RecoveryArgv) == 0 || receipt.GraphDebt.RecoveryArgv[0] != "specify-runtime" {
		t.Fatalf("durable debt receipt must remain portable: %+v", receipt.GraphDebt)
	}
	if err := requireMutationCognitionReceipt(scopeDir, workflow); err != nil {
		t.Fatal(err)
	}
	graph, err := store.OpenExisting(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer graph.Close()
	coverage, err := graph.NodeIDsForExactPaths(context.Background(), changedPaths)
	if err != nil || len(coverage) != 0 {
		t.Fatalf("greenfield debt fabricated path coverage: %v %v", coverage, err)
	}
	return receipt
}

func TestCloseoutBaselineRecoveryArgvBindsRecoveryCwdRuntime(t *testing.T) {
	for _, crossProject := range []bool{false, true} {
		t.Run(fmt.Sprintf("cross-project=%t", crossProject), func(t *testing.T) {
			base := t.TempDir()
			caller := filepath.Join(base, "caller")
			callerPaths := seedCloseoutGreenfield(t, caller)
			target := caller
			if crossProject {
				target = filepath.Join(base, "target 项目")
				if err := os.MkdirAll(filepath.Join(target, ".specify"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, root := range []string{caller, target} {
				name := "specify-runtime"
				if filepath.Separator == '\\' {
					name += ".exe"
				}
				mustWriteScriptDomainTest(t, filepath.Join(root, ".specify", "bin", name), "stub used only for runtime selection\n")
			}
			mustWriteScriptDomainTest(t, filepath.Join(target, "src", "app.go"), "package fixture\n")
			callerSub := filepath.Join(caller, "subdir")
			if err := os.MkdirAll(callerSub, 0o755); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(callerPaths.StatusPath)
			if err != nil {
				t.Fatal(err)
			}
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(callerSub); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chdir(cwd); err != nil {
					t.Error(err)
				}
			}()
			payload := `{"workflow":"sp-fast","changed_paths":["src/app.go"],"boundary":{"scope_mode":"explicit","workflow_owned_paths":["src/app.go"]},"verification":[{"command":"check","result":"passed"}]}`
			var out bytes.Buffer
			code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", target, "--workflow", "sp-fast", "--scope-dir", ".", "--payload-json", "-", "--format", "json"}, strings.NewReader(payload), &out)
			var blocked Envelope
			if err := json.Unmarshal(out.Bytes(), &blocked); err != nil || code == 0 {
				t.Fatalf("expected baseline recovery: %s %v", out.String(), err)
			}
			argv := anyStringSlice(blocked.Data["recovery_argv"])
			recoveryCwd := stringValue(blocked.Data["recovery_cwd"])
			if len(argv) < 3 || argv[0] != fixedProjectRuntime(target) || !filepath.IsAbs(argv[0]) || !sameFilesystemPath(recoveryCwd, target) || hasFlag(argv, "--project-root") {
				t.Fatalf("returned cwd-only recovery does not address target: %+v", blocked.Data)
			}
			// Invoke the emitted command's actual public handler in its emitted
			// cwd (launcher stubs intentionally test selection, not execution).
			if err := os.Chdir(recoveryCwd); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			var stderr bytes.Buffer
			if code := Run(argv[1:], &out, &stderr, "test"); code != 0 {
				t.Fatalf("returned status command invalid: %d %s %s", code, out.String(), stderr.String())
			}
			var observed Envelope
			if err := json.Unmarshal(out.Bytes(), &observed); err != nil {
				t.Fatal(err)
			}
			if crossProject && observed.Data["status"] != "missing" || !crossProject && observed.Data["baseline_kind"] != rt.BaselineKindGreenfieldEmpty {
				t.Fatalf("returned status selected wrong project: %s", out.String())
			}
			after, err := os.ReadFile(callerPaths.StatusPath)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("recovery command mutated caller status: %v", err)
			}
		})
	}
}

func TestBoundNativeActivityGreenfieldDebt(t *testing.T) {
	for _, workflow := range []string{"fast", "debug"} {
		t.Run(workflow, func(t *testing.T) {
			root, paths, proof := greenfieldActivityFixture(t, workflow)
			r3Apply(t, root, proof)
			receipt := assertBoundGreenfieldDebt(t, paths, root, proof.Workflow, proof.OwnedDelta)
			if receipt.StrongBinding == nil || receipt.StrongBinding.ID != proof.ID || receipt.IntentID != "" || receipt.UpdateID != "" {
				t.Fatalf("source proof/intent incorrect: %+v", receipt)
			}
		})
	}
}

func TestLegacyGreenfieldExactDebtReplay(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed=%t", committed), func(t *testing.T) {
			root, paths, proof := greenfieldActivityFixture(t, "fast")
			payload := greenfieldActivityPayload(t, proof)
			// Reproduce the durable v0.8.17 input (and old audit-only update),
			// bypassing the new admission callback exactly as an old runtime did.
			intent, _, _, err := ensureCloseoutIntentWithBindings(paths, proof.Workflow, proof.Scope, "workflow-finalize", payload, "", "", proof.OwnedDelta, nil, &proof)
			if err != nil {
				t.Fatal(err)
			}
			updateID := ""
			if committed {
				applied, err := update.RunUpdate(paths, closeoutIntentUpdateInput(intent))
				if err != nil || applied.ResultState != update.ResultNeedsRebuild {
					t.Fatalf("expected old audit-only update, got %+v %v", applied, err)
				}
				updateID = applied.UpdateID
				// Deliberately leave pending_update to model a crash immediately
				// after SQLite commit; the runtime must find the actual journal.
			}
			var out bytes.Buffer
			if code := runCognitionCloseoutInspectCLI([]string{"--project-root", root, "--intent-id", intent.ID, "--format", "json"}, &out); code != 0 {
				t.Fatalf("inspect legacy intent: %s", out.String())
			}
			var env Envelope
			if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.Data["recommended_next_action"] != "replay_closeout_intent" || env.Data["closeout_status"] != "greenfield_debt_replay_available" {
				t.Fatalf("no exact replay recommendation: %s %v", out.String(), err)
			}
			out.Reset()
			if code := runCognitionCloseoutReplayCLI([]string{"--project-root", root, "--intent-id", intent.ID, "--expected-digest", intent.InputDigest}, &out); code != 0 {
				t.Fatalf("recover exact stale queue head: %s", out.String())
			}
			receipt := assertBoundGreenfieldDebt(t, paths, root, proof.Workflow, proof.OwnedDelta)
			if receipt.IntentID != intent.ID || receipt.IntentDigest != intent.InputDigest || receipt.UpdateID != updateID {
				t.Fatalf("legacy recovery discarded historical identity: %+v", receipt)
			}
			journal, err := closeoutCommittedUpdate(paths, intent.ID)
			if err != nil || journal != updateID {
				t.Fatalf("legacy recovery changed the original journal: %s %v", journal, err)
			}
		})
	}
}

func TestLegacyCommittedGreenfieldWithoutNativeProofRetainsExactIntent(t *testing.T) {
	root := t.TempDir()
	paths := seedCloseoutGreenfield(t, root)
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "app.go"), "package fixture\n")
	payload := `{"workflow":"sp-fast","changed_paths":["src/app.go"],"boundary":{"scope_mode":"explicit","workflow_owned_paths":["src/app.go"]},"verification":[{"command":"old check","result":"passed"}]}`
	intent, _, _, err := ensureCloseoutIntent(paths, "sp-fast", ".", "workflow-finalize", payload, "", "", []string{"src/app.go"})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := update.RunUpdate(paths, closeoutIntentUpdateInput(intent))
	if err != nil || audit.ResultState != update.ResultNeedsRebuild {
		t.Fatalf("legacy audit unavailable: %+v %v", audit, err)
	}
	var out bytes.Buffer
	if code := runCognitionCloseoutInspectCLI([]string{"--project-root", root, "--intent-id", intent.ID}, &out); code != 0 {
		t.Fatalf("inspect: %s", out.String())
	}
	var env Envelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.Data["recommended_next_action"] != "reconcile_committed_intent_through_runtime_maintainer" || env.Data["replay_argv"] != nil || env.Data["recovery_workflow_routes"] != nil {
		t.Fatalf("unproven committed intent should not suggest destructive rebuild or blind replay: %s %v", out.String(), err)
	}
	out.Reset()
	if code := runCognitionCloseoutReplayCLI([]string{"--project-root", root, "--intent-id", intent.ID, "--expected-digest", intent.InputDigest}, &out); code == 0 {
		t.Fatal("unproven committed intent was consumed")
	}
	intents, err := listCloseoutIntents(paths)
	if err != nil || len(intents) != 1 || intents[0].ID != intent.ID {
		t.Fatalf("legacy native owner was discarded: %v %v", intents, err)
	}
	if id, err := closeoutCommittedUpdate(paths, intent.ID); err != nil || id != audit.UpdateID {
		t.Fatalf("legacy journal changed: %s %v", id, err)
	}
	if _, err := os.Stat(mutationCognitionReceiptPath(root)); !os.IsNotExist(err) {
		t.Fatalf("legacy unbound audit produced a terminal receipt: %v", err)
	}
}

func TestBoundDoGreenfieldDebtAllowsNativeContinuation(t *testing.T) {
	var paths rt.Paths
	root, _, session := doSourceMutationFixtureWithSetup(t, func(root string) { paths = seedCloseoutGreenfield(t, root) })
	validation := doValidate(root, session, false)
	if validation.Status != "passed" || len(validation.ChangedSourcePaths) == 0 {
		t.Fatalf("fixture did not execute its required source mutation and checks: %+v", validation)
	}
	code, env := doApplyCognitionPayload(t, root, session, doCognitionPlannerPayload(t, root, session))
	if code != 0 || env.Data["allowed_close"] != true || env.Data["closeout_state"] != "mark-dirty" || env.Data["do_continuation"] == nil {
		t.Fatalf("native Do closeout did not produce bound debt and continuation: %d %+v", code, env)
	}
	scope := filepath.Join(root, ".specify", "do", "sessions", session.ID)
	receipt := assertBoundGreenfieldDebt(t, paths, scope, "sp-do", validation.ChangedSourcePaths)
	if receipt.DoBinding == nil || receipt.DoBinding.SourceFingerprint != validation.SourceFingerprint || receipt.IntentID != "" {
		t.Fatalf("incorrect native Do binding: %+v", receipt)
	}
	current, _, err := loadDoSession(root, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if validation := doValidate(root, current, true); validation.Status != "passed" || validation.CognitionCloseout != "mark-dirty" {
		t.Fatalf("Do terminal verification was not preserved: %+v", validation)
	}
}

func TestGreenfieldQuickRequiresJoinedOwnerForGraphDebt(t *testing.T) {
	for _, itemOwner := range []bool{false, true} {
		t.Run(fmt.Sprintf("item=%t", itemOwner), func(t *testing.T) {
			root, workspace, id := newUnboundQuickOptimizationFixture(t)
			paths := seedCloseoutGreenfield(t, root)
			scope := projectRelativeSlash(root, workspace)
			writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "integration.json"), map[string]any{"integration": "codex"})
			if itemOwner {
				claims := []string{"src/a.go", scope, ".specify/project-cognition"}
				code, announced := invokeCoordinationCLI(t, "execution", "announce", "--project-root", root, "--activity-id", "greenfield-quick-q1", "--workflow", "quick", "--subject-id", id, "--item-id", "Q1", "--summary", "first code", "--agent-id", "leader", "--adapter-id", "codex", "--planned-write-scope-json", marshalWorkBoardCLIJSON(t, claims), "--format", "json")
				if code != 0 {
					t.Fatalf("announce: %+v", announced)
				}
				registration := requireObject(t, requireObject(t, announced, "data"), "execution_activity")
				workID := stringValue(registration["work_id"])
				guard := guardExecutionCLI(t, root, registration, executionOverviewCLI(t, root, workID), claims, nil)
				t.Setenv("SPECIFY_WORK_ID", workID)
				t.Setenv("SPECIFY_WORK_FENCE", executionJSONNumberString(guard["fence"]))
			} else {
				bindQuickExecutionWork(t, root, id)
			}
			if env := runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "item-start", id, "--item", "Q1"}); env.Status != "ok" {
				t.Fatalf("start: %+v", env)
			}
			mustWriteScriptDomainTest(t, filepath.Join(root, "src", "a.go"), "package fixture\n")
			result := map[string]any{"task_id": "Q1", "status": "success", "summary": "accepted source", "cognition_delta": workerDeltaFixture("Q1", "accepted source", []string{"src/a.go"}), "validation_results": []any{map[string]any{"command": "required check", "status": "passed"}}}
			if code, got := runResultInProject(t, root, []string{"submit", "--command", "quick", "--workspace", workspace, "--lane-id", "Q1", "--result-json", marshalJSONForCLI(t, result)}); code != 0 {
				t.Fatal(got)
			}
			if env := runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "item-accept", id, "--item", "Q1", "--evidence", "current readback"}); env.Status != "ok" {
				t.Fatal(env)
			}
			work := os.Getenv("SPECIFY_WORK_ID")
			if !itemOwner {
				r3Claim(t, root, work, []string{scope, ".specify/project-cognition"})
			}
			proof := r3Seal(t, root, r3Begin(t, root, scope, "quick", work, nil, nil))
			if (proof.ItemID != "") != itemOwner {
				t.Fatalf("wrong owner shape: %+v", proof)
			}
			var out bytes.Buffer
			code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", root, "--workflow", "sp-quick", "--scope-dir", scope, "--payload-json", "-", "--binding-id", proof.ID, "--format", "json"}, strings.NewReader(greenfieldActivityPayload(t, proof)), &out)
			var env Envelope
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if itemOwner {
				if code == 0 || env.Data["allowed_close"] != false || env.Data["current_intent_admitted"] != false || env.Data["binding_scope"] != "item" || env.Data["recommended_next_action"] != "run_map_scan_build" {
					t.Fatalf("item receipt bypassed native join requirement: %s", out.String())
				}
				if pending, err := listCloseoutIntents(paths); err != nil || len(pending) != 0 {
					t.Fatalf("blocked item poisoned queue: %v %v", pending, err)
				}
				if env := runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "close", id, "resolved"}); env.Status == "ok" {
					t.Fatal("unjoined item bypassed terminal gate")
				}
				return
			}
			if code != 0 || env.Data["allowed_close"] != true || env.Data["binding_scope"] != "joined" {
				t.Fatalf("joined Quick debt not accepted: %s", out.String())
			}
			assertBoundGreenfieldDebt(t, paths, workspace, "sp-quick", proof.OwnedDelta)
			if env := runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "close", id, "resolved"}); env.Status != "ok" {
				t.Fatalf("joined Quick terminal refused exact debt: %+v", env)
			}
		})
	}
}
