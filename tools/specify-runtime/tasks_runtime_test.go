package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTaskControlWriteScopeRejectsFilenameGlobsBeforePacketCompilation(t *testing.T) {
	for _, scope := range []string{
		"backend/internal/projectlifecycle/*_test.go",
		"backend/internal/projectlifecycle/test_?.go",
		"backend/internal/projectlifecycle/[ab]_test.go",
		"backend/**/pause_metadata_test.go",
		"backend/internal/projectlifecycle/*",
		"../outside.go",
		"/outside.go",
		"C:/outside.go",
		`C:\outside.go`,
		"C:relative.go",
		"z:relative/subtree/**",
	} {
		t.Run(scope, func(t *testing.T) {
			_, err := normalizeTaskControlTask(map[string]any{
				"id": "T001", "objective": "Implement pause metadata",
				"expected_write_scope": []any{scope},
			}, false)
			if err == nil || !strings.Contains(err.Error(), "exact future file path or bounded directory subtree") {
				t.Fatalf("scope %q error = %v, want actionable early rejection", scope, err)
			}
		})
	}
}

func TestTaskControlWriteScopeAllowsExactFutureFileAndBoundedSubtree(t *testing.T) {
	for _, scope := range []string{
		"backend/internal/projectlifecycle/pause_metadata_test.go",
		"backend/internal/projectlifecycle",
		"backend/internal/projectlifecycle/**",
	} {
		t.Run(scope, func(t *testing.T) {
			task, err := normalizeTaskControlTask(map[string]any{
				"id": "T001", "objective": "Implement pause metadata",
				"expected_write_scope": []any{scope},
			}, false)
			if err != nil {
				t.Fatalf("scope %q rejected: %v", scope, err)
			}
			if got := anyStringSlice(task["expected_write_scope"]); len(got) != 1 || got[0] != scope {
				t.Fatalf("scope round trip = %#v, want %q", got, scope)
			}
		})
	}
}

func TestImplementResultChangedFilesMustStayInsideTaskWriteScope(t *testing.T) {
	task := map[string]any{"expected_write_scope": []any{
		"backend/internal/projectlifecycle/service.go",
		"backend/internal/projectlifecycle/tests/**",
	}}
	if err := validateImplementResultWriteScope(task, map[string]any{"changed_files": []any{
		"backend/internal/projectlifecycle/service.go",
		"backend/internal/projectlifecycle/tests/pause_metadata_test.go",
	}}); err != nil {
		t.Fatalf("bounded test subtree rejected a future test file: %v", err)
	}
	err := validateImplementResultWriteScope(task, map[string]any{"changed_files": []any{
		"backend/internal/projectlifecycle/pause_metadata_test.go",
	}})
	if err == nil || !strings.Contains(err.Error(), "changed_files outside expected_write_scope") {
		t.Fatalf("out-of-scope result error = %v", err)
	}
	for name, taskAndResult := range map[string][2]map[string]any{
		"no-write-task": {
			{"expected_write_scope": []any{}},
			{"changed_files": []any{"backend/internal/projectlifecycle/service.go"}},
		},
		"non-concrete-result": {
			{"expected_write_scope": []any{"backend/internal/projectlifecycle/**"}},
			{"changed_files": []any{"backend/internal/projectlifecycle/**"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateImplementResultWriteScope(taskAndResult[0], taskAndResult[1]); err == nil {
				t.Fatal("changed_files without concrete declared write authority was accepted")
			}
		})
	}
}

func TestImplementResultScopeAcceptsSameWorkManualGuardWithoutPacket(t *testing.T) {
	root := initCoordinationCLIRepository(t)
	feature := filepath.Join(root, ".specify", "features", "manual-scope-feature")
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	announced := announceExecutionCLI(
		t, root, "manual-implement-scope", "implement", "manual-scope-feature", "T001",
		[]string{"src/original.go"}, nil,
	)
	first := guardExecutionCLI(t, root, announced, executionOverviewCLI(t, root, stringValue(announced["work_id"])), []string{"src/original.go"}, nil)
	second := guardExecutionCLI(t, root, first, executionOverviewCLI(t, root, stringValue(first["work_id"])), []string{
		"src/original.go", "tests/manual_scope_test.go",
	}, nil)
	t.Setenv("SPECIFY_WORK_ID", stringValue(second["work_id"]))
	t.Setenv("SPECIFY_WORK_FENCE", executionJSONNumberString(second["fence"]))
	packetBound, err := validateImplementResultAgainstCurrentExecutionScope(
		root, feature, "T001", nil,
		map[string]any{"changed_files": []any{"tests/manual_scope_test.go"}},
	)
	if err != nil || packetBound {
		t.Fatalf("manual same-Work guarded scope = packetBound %v, err %v", packetBound, err)
	}
}

func TestImplementPacketBookkeepingIncludesWorkflowControlPlane(t *testing.T) {
	featureRef := ".specify/features/issue-111"
	scope := implementTaskBookkeepingScope(featureRef, "T001")
	want := featureRef + "/workflow.json"
	found := false
	for _, path := range scope {
		if path == want {
			found = true
		}
		if strings.HasSuffix(path, "/.workflow.lock") {
			t.Fatalf("private workflow lock must not become packet bookkeeping: %#v", scope)
		}
	}
	if !found {
		t.Fatalf("bookkeeping scope = %#v, missing %s", scope, want)
	}
}

func TestTaskMarkdownProjectsProfessionalUIContractWithoutBreakingTable(t *testing.T) {
	payload := map[string]any{
		"tasks": []any{
			map[string]any{
				"id": "T001", "objective": "Implement settings UI", "status": "pending",
				"parallel": false, "story_id": "US1", "read_scope": []any{},
				"expected_write_scope": []any{"src/settings.tsx"}, "required_refs": []any{},
				"test_case_refs": []any{}, "test_data_refs": []any{}, "dependencies": []any{},
				"acceptance": []any{}, "verification": []any{}, "consequence_obligation_ids": []any{},
				"ui_contract": map[string]any{
					"fidelity_level":           "high",
					"interaction_matrix":       []any{map[string]any{"immediate_feedback": "screen | dialog"}},
					"editing_matrix":           []any{map[string]any{"surface": "settings | form"}},
					"required_states":          []any{"ready"},
					"data_state_matrix":        []any{map[string]any{"state": "ready"}},
					"accessibility_matrix":     []any{map[string]any{"surface": "settings form"}},
					"navigation_matrix":        []any{map[string]any{"entry": "settings index"}},
					"content_matrix":           []any{map[string]any{"copy": "Saved | retry"}},
					"component_contracts":      []any{map[string]any{"component": "settings form"}},
					"responsive_matrix":        []any{map[string]any{"viewport": "390"}},
					"motion_contract":          map[string]any{"purpose": "feedback | continuity"},
					"usability_validation":     map[string]any{"risk_level": "medium"},
					"visual_acceptance_matrix": []any{map[string]any{"viewport": "390"}},
					"required_evidence":        []any{"visual_capture"},
				},
			},
		},
	}

	markdown, err := renderTaskControlMarkdown(payload, "Settings")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{
		"accessibility_matrix", "navigation_matrix", "content_matrix",
		"motion_contract", "usability_validation",
	} {
		if !strings.Contains(markdown, "| "+field+" |") {
			t.Fatalf("missing %s projection:\n%s", field, markdown)
		}
	}
	if !strings.Contains(markdown, `screen \| dialog`) || !strings.Contains(markdown, `Saved \| retry`) {
		t.Fatalf("markdown table cell pipes were not escaped:\n%s", markdown)
	}
}

func TestUnifiedTaskControlPlaneOwnsAuthoringAndLifecycle(t *testing.T) {
	root := initCoordinationCLIRepository(t)
	templates := filepath.Join(root, ".specify", "templates")
	feature := filepath.Join(root, ".specify", "features", "001-runtime-tasks")
	if err := os.MkdirAll(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(templates, "task-index-template.json"), map[string]any{
		"version": 2, "status": "draft", "source_contract": "plan-contract.json",
		"source_revision": nil, "policy_refs": []any{}, "user_confirmed_deferral_refs": []any{},
		"implementation_target_ref": nil, "acceptance_refs": []any{}, "official_entrypoints": []any{},
		"system_review_scenarios": []any{}, "review_obligations": []any{},
		"human_acceptance_obligations": []any{}, "human_acceptance_scenarios": []any{},
		"validation_policy": map[string]any{
			"mode": "feature_epochs", "max_epochs": 3, "budget_scope": "implement-review",
			"budget_ref": "implementation-review/validation-runs.json", "heavy_gate_owner": "leader",
		},
		"tasks": []any{}, "parallel_batches": []any{}, "join_points": []any{},
		"validation": []any{}, "transition": map[string]any{},
	})
	writeTaskRuntimeFixture(t, filepath.Join(templates, "task-packet-template.json"), map[string]any{
		"version": 2, "task_id": nil, "source_task_ref": nil, "source_revision": nil,
		"objective": nil, "policy_refs": []any{}, "user_confirmed_deferral_refs": []any{},
		"implementation_target_ref": nil, "authoritative_refs": []any{}, "read_scope": []any{},
		"write_scope": []any{}, "forbidden_drift": []any{}, "acceptance_refs": []any{},
		"must_preserve_refs": []any{}, "consequence_obligation_refs": []any{},
		"capability_operation_refs": []any{}, "fidelity_refs": []any{}, "ui_contract": map[string]any{
			"fidelity_level": "none", "interaction_matrix": []any{}, "editing_matrix": []any{}, "required_states": []any{}, "data_state_matrix": []any{}, "required_evidence": []any{}, "must_not": []any{},
		},
		"validation_policy": map[string]any{}, "task_checks": []any{}, "required_validation": []any{},
		"required_consumer_evidence": []any{}, "done_condition": []any{},
		"stop_and_reopen_conditions": []any{}, "recovery": nil,
	})
	writeTaskRuntimeFixture(t, filepath.Join(templates, "task-lifecycle-template.json"), map[string]any{
		"version": 1, "revision": 0, "task_id": nil, "task_ref": nil, "source_revision": nil,
		"execution_mode": "leader-direct", "packet_ref": nil, "result_ref": nil, "status": "pending",
		"changed_paths": []any{}, "validation": []any{}, "review": nil,
		"ui_verification": map[string]any{"applicable": false}, "obligation_evidence": []any{},
		"blockers": []any{}, "recovery": nil,
	})

	oldCWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCWD) })

	featureRef := filepath.ToSlash(filepath.Join(".specify", "features", "001-runtime-tasks"))
	definition := `{"title":"Runtime task","tasks":[{"id":"T001","title":"Implement runtime ownership","dependencies":[],"expected_write_scope":["src/runtime.go"],"required_refs":["plan-contract.json#/acceptance_refs/0"],"done_condition":["Runtime owns state"],"verification":["go test ./..."],"task_checks":["gofmt check"],"ui_contract":{"fidelity_level":"high"}}]}`
	assertTaskRuntimeCommandOK(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", definition, "--format", "json"})
	assertTaskRuntimeCommandOK(t, []string{"tasks", "finalize", "--feature-dir", featureRef, "--format", "json"})
	assertTaskRuntimeCommandOK(t, []string{"tasks", "handoff", "--feature-dir", featureRef, "--target", "tasks", "--format", "json"})
	assertTaskRuntimeCommandOK(t, []string{"tasks", "handoff", "--feature-dir", featureRef, "--target", "implement", "--format", "json"})

	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	indexedTasks, _ := index["tasks"].([]any)
	indexedTask, _ := indexedTasks[0].(map[string]any)
	ui, _ := indexedTask["ui_contract"].(map[string]any)
	if ui["fidelity_level"] != "high" || ui["interaction_matrix"] == nil || ui["editing_matrix"] == nil || ui["required_states"] == nil || ui["data_state_matrix"] == nil || ui["must_not"] == nil {
		t.Fatalf("CLI did not expand stable UI defaults: %#v", ui)
	}

	next := assertTaskRuntimeCommandOK(t, []string{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"})
	task, ok := next["task"].(map[string]any)
	if !ok || task["task_id"] != "T001" {
		t.Fatalf("unexpected next task: %#v", next)
	}
	compiled := assertTaskRuntimeCommandOK(t, []string{"implement", "packet-compile", "--feature-dir", featureRef, "--task-id", "T001", "--format", "json"})
	packetRef, _ := compiled["packet_ref"].(string)
	if packetRef == "" {
		t.Fatalf("missing packet ref: %#v", compiled)
	}
	t.Setenv("SPECIFY_WORK_ID", "")
	t.Setenv("SPECIFY_WORK_FENCE", "")
	exit, unclaimed := runTaskRuntimeCommand(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T001", "--execution-mode", "delegated", "--packet-ref", packetRef, "--format", "json"})
	if exit == 0 || unclaimed.Status != "blocked" || !strings.Contains(strings.ToLower(unclaimed.Summary), "work identity") {
		t.Fatalf("task-start without Work identity = exit %d env=%#v, want blocked", exit, unclaimed)
	}
	if pathExists(filepath.Join(feature, "implementation-review", "tasks", "T001.json")) {
		t.Fatal("blocked task-start mutated lifecycle state")
	}
	packet := readImplementJSONFile(t, filepath.Join(root, filepath.FromSlash(stringValue(compiled["path"]))))
	packetUI, err := json.Marshal(packet["ui_contract"])
	if err != nil {
		t.Fatal(err)
	}
	indexUI, err := json.Marshal(ui)
	if err != nil || !bytes.Equal(packetUI, indexUI) {
		t.Fatalf("compiled packet changed the task-local UI contract: %s / %s, %v", packetUI, indexUI, err)
	}
	writeWorkflowStateFixture(t, feature, "001-runtime-tasks", 13, "implement", "active", nil)
	announcedPayload := assertTaskRuntimeCommandOK(t, []string{
		"execution", "announce", "--project-root", root,
		"--activity-id", "implement-guarded-task", "--workflow", "implement",
		"--agent-id", "test-worker", "--adapter-id", "codex",
		"--work-packet-file", stringValue(compiled["path"]),
		"--work-packet-sha256", stringValue(compiled["sha256"]), "--format", "json",
	})
	announced := announcedPayload["execution_activity"].(map[string]any)
	workflowRef := filepath.ToSlash(filepath.Join(featureRef, "workflow.json"))
	foundWorkflowScope := false
	for _, path := range anyStringSlice(announced["planned_write_scope"]) {
		if path == workflowRef {
			foundWorkflowScope = true
			break
		}
	}
	if !foundWorkflowScope {
		t.Fatalf("packet bookkeeping scope omitted runtime-owned workflow state: %#v", announced["planned_write_scope"])
	}
	t.Setenv("SPECIFY_WORK_ID", stringValue(announced["work_id"]))
	t.Setenv("SPECIFY_WORK_FENCE", executionJSONNumberString(announced["fence"]))
	assertEmptyScopeStartBlocked := func(stage string) {
		t.Helper()
		indexPath := filepath.Join(feature, "task-index.json")
		original, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		changedIndex := readImplementJSONFile(t, indexPath)
		changedTasks := changedIndex["tasks"].([]any)
		changedTasks[0].(map[string]any)["expected_write_scope"] = []any{}
		writeTaskRuntimeFixture(t, indexPath, changedIndex)
		exit, rejected := runTaskRuntimeCommand(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T001", "--execution-mode", "delegated", "--packet-ref", packetRef, "--format", "json"})
		if exit == 0 || rejected.Status != "blocked" || pathExists(filepath.Join(feature, "implementation-review", "tasks", "T001.json")) {
			t.Fatalf("%s task-start bypassed the pinned packet with an empty scope: %d %#v", stage, exit, rejected)
		}
		if err := os.WriteFile(indexPath, original, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assertEmptyScopeStartBlocked("unguarded")
	exit, unguarded := runTaskRuntimeCommand(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T001", "--execution-mode", "delegated", "--packet-ref", packetRef, "--format", "json"})
	if exit == 0 || unguarded.Status != "blocked" {
		t.Fatalf("task-start accepted an announced but unguarded Activity: %d %#v", exit, unguarded)
	}
	guarded := guardExecutionCLI(t, root, announced, executionOverviewCLI(t, root, stringValue(announced["work_id"])), anyStringSlice(announced["planned_write_scope"]), nil)
	assertEmptyScopeStartBlocked("guarded")
	alternativePacketRef := "implementation-review/packets/T001-alternative.json"
	packetBytes, err := os.ReadFile(filepath.Join(feature, filepath.FromSlash(packetRef)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feature, filepath.FromSlash(alternativePacketRef)), packetBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	exit, mismatched := runTaskRuntimeCommand(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T001", "--execution-mode", "delegated", "--packet-ref", alternativePacketRef, "--format", "json"})
	if exit == 0 || mismatched.Status != "blocked" || pathExists(filepath.Join(feature, "implementation-review", "tasks", "T001.json")) {
		t.Fatalf("task-start accepted a different packet than announcement: %d %#v", exit, mismatched)
	}
	if err := os.Remove(filepath.Join(feature, filepath.FromSlash(alternativePacketRef))); err != nil {
		t.Fatal(err)
	}
	assertTaskRuntimeCommandOK(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T001", "--execution-mode", "delegated", "--packet-ref", packetRef, "--format", "json"})
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "runtime.go"), "package runtime\n")
	mustWriteScriptDomainTest(t, filepath.Join(root, "tests", "pause_metadata_test.go"), "package tests\n")
	// A rejected submission is retained for cognition accounting, never as
	// the task's current result or its acceptance evidence.
	resultPath := filepath.Join(feature, "worker-results", "T001.json")
	var rejections []any
	assertRejected := func(input, reason string) {
		t.Helper()
		lifecycle := readImplementJSONFile(t, filepath.Join(feature, "implementation-review", "tasks", "T001.json"))
		if lifecycle["status"] != "in_progress" || intFromAny(lifecycle["revision"]) != 1 || lifecycle["result_ref"] != nil || len(listValue(lifecycle["validation"])) != 0 {
			t.Fatalf("rejection promoted the task or its evidence: %#v", lifecycle)
		}
		stored := readWorkerStored(t, resultPath)
		history := listValue(stored["submission_history"])
		if _, bound := stored["cognition_result_binding"]; bound || stored["status"] != "pending" || stored["validation_results"] != nil || len(history) != len(rejections)+1 {
			t.Fatalf("rejection must preserve only pending audit history: %#v", stored)
		}
		row := requireObjectValue(t, history[len(rejections)])
		if row["status"] != "rejected" || row["result_json"] != input || !strings.Contains(stringValue(row["rejection_reason"]), reason) {
			t.Fatalf("missing rejected input or cause: %#v", row)
		}
		rejections = append(rejections, row)
	}
	unamendedResult := `{"task_id":"T001","status":"success","changed_files":["src/runtime.go","tests/pause_metadata_test.go"],"validation_results":[{"command":"gofmt check","status":"passed","output":"PASS"}],"blockers":[],"suggested_recovery_actions":[]}`
	exit, rejected := runTaskRuntimeCommand(t, []string{"implement", "result-merge", "--feature-dir", featureRef, "--task-id", "T001", "--result-json", unamendedResult, "--format", "json"})
	if exit == 0 || rejected.Status != "blocked" || !strings.Contains(rejected.Summary, "changed_files outside expected_write_scope") {
		t.Fatalf("unamended companion file should block result promotion: exit=%d env=%#v", exit, rejected)
	}
	assertRejected(unamendedResult, "changed_files outside expected_write_scope")
	recovery := requireObject(t, rejected.Data, "resolution_action")
	if recovery["owner"] != "agent" || recovery["human_action_required"] != false || recovery["packet_bound"] != true {
		t.Fatalf("result scope recovery = %#v", recovery)
	}
	if argv := requireStringArray(t, recovery, "overview_argv"); len(argv) < 4 || argv[1] != "execution" || argv[2] != "overview" {
		t.Fatalf("result scope overview argv = %#v", argv)
	}
	amendmentOverview := executionOverviewCLI(t, root, stringValue(announced["work_id"]))
	amendmentScope := append(anyStringSlice(announced["planned_write_scope"]), "tests/pause_metadata_test.go")
	amendedPayload := assertTaskRuntimeCommandOK(t, []string{
		"execution", "guard", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(guarded["work_revision"]),
		"--fence", executionJSONNumberString(guarded["fence"]),
		"--expected-overview-revision", executionJSONNumberString(amendmentOverview["coordination_revision"]),
		"--expected-overview-sha256", stringValue(amendmentOverview["snapshot_sha256"]),
		"--write-scope-json", marshalWorkBoardCLIJSON(t, amendmentScope), "--resources-json", "[]",
		"--scope-amendments-json", `[{"path":"tests/pause_metadata_test.go","operation":"create","reason":"causally required companion test"}]`,
		"--reason", "amend packet scope inside the active implementation recovery lane", "--format", "json",
	})
	guarded = amendedPayload["execution_guard"].(map[string]any)
	amendments := guarded["scope_amendments"].([]any)
	if len(amendments) != 1 || requireObjectValue(t, amendments[0])["late_discovery"] != true {
		t.Fatalf("scope amendment timing/audit = %#v", amendments)
	}
	incompleteResult := `{"task_id":"T001","status":"success","changed_files":["src/runtime.go"],"validation_results":[{"command":"go test ./...","status":"passed","output":"PASS"}],"blockers":[],"suggested_recovery_actions":[]}`
	exit, rejected = runTaskRuntimeCommand(t, []string{"implement", "result-merge", "--feature-dir", featureRef, "--task-id", "T001", "--result-json", incompleteResult, "--format", "json"})
	if exit == 0 || rejected.Status != "blocked" || !strings.Contains(rejected.Summary, "gofmt check") {
		t.Fatalf("incomplete success result should fail before promotion: exit=%d env=%#v", exit, rejected)
	}
	assertRejected(incompleteResult, "gofmt check")
	failedFollowup := `{"task_id":"T001","status":"success","changed_files":["src/runtime.go"],"validation_results":[{"command":"gofmt check","status":"passed","output":"PASS"},{"kind":"known-followup","status":"failed","summary":"refresh a downstream baseline"}],"blockers":[],"suggested_recovery_actions":[]}`
	exit, rejected = runTaskRuntimeCommand(t, []string{"implement", "result-merge", "--feature-dir", featureRef, "--task-id", "T001", "--result-json", failedFollowup, "--format", "json"})
	if exit == 0 || rejected.Status != "blocked" || !strings.Contains(rejected.Summary, "known-followup has status \"failed\"") {
		t.Fatalf("failed follow-up should not become current-task success: exit=%d env=%#v", exit, rejected)
	}
	assertRejected(failedFollowup, "known-followup")
	code, premature := runTaskRuntimeCommand(t, []string{"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T001", "--format", "json"})
	if code != 10 || premature.Status != "blocked" || !strings.Contains(premature.Summary, "T001 must be implemented before acceptance") {
		t.Fatalf("expected acceptance to reject the unimplemented task: exit=%d env=%#v", code, premature)
	}
	result := `{"task_id":"T001","status":"success","changed_files":["src/runtime.go","tests/pause_metadata_test.go"],"validation_results":[{"command":"gofmt check","status":"passed","output":"PASS"}],"blockers":[],"suggested_recovery_actions":[]}`
	assertTaskRuntimeCommandOK(t, []string{"implement", "result-merge", "--feature-dir", featureRef, "--task-id", "T001", "--result-json", result, "--format", "json"})
	accepted := assertTaskRuntimeCommandOK(t, []string{"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T001", "--format", "json"})
	if accepted["task_status"] != "accepted" || accepted["next_task_id"] != nil {
		t.Fatalf("unexpected acceptance: %#v", accepted)
	}
	stored := readWorkerStored(t, resultPath)
	history := listValue(stored["submission_history"])
	binding := requireObject(t, stored, "cognition_result_binding")
	if len(history) != 4 || !reflect.DeepEqual(history[:3], rejections) || stored["status"] != "success" || intFromAny(binding["sequence"]) != 4 || binding["acceptance_state"] != "accepted" {
		t.Fatalf("only the corrected result should be accepted, retaining the rejected submissions: %#v", stored)
	}
	workflowPath := filepath.Join(feature, "workflow.json")
	validWorkflowBytes, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workflowPath, []byte("{invalid-json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exit, invalidWorkflowCompletion := runTaskRuntimeCommand(t, []string{
		"execution", "complete", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(guarded["work_revision"]),
		"--fence", executionJSONNumberString(guarded["fence"]),
		"--validation-json", `[{"command":"gofmt check","result":"passed"},{"command":"scope-drift-review","result":"passed","reviewer":"independent-test-reviewer","independent":true}]`,
		"--reason", "must reject malformed workflow control-plane state", "--format", "json",
	})
	if exit == 0 || invalidWorkflowCompletion.Status != "blocked" || invalidWorkflowCompletion.Data["error_code"] != "workflow_control_plane_invalid" {
		t.Fatalf("malformed workflow state bypassed execution completion: exit=%d env=%#v", exit, invalidWorkflowCompletion)
	}
	if err := os.WriteFile(workflowPath, validWorkflowBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	manuallyEditedWorkflow := readWorkflowStateMap(t, workflowPath)
	manuallyEditedWorkflow["summary"] = "manually edited without the workflow runtime"
	writeTaskRuntimeFixture(t, workflowPath, manuallyEditedWorkflow)
	exit, unprovenWorkflowCompletion := runTaskRuntimeCommand(t, []string{
		"execution", "complete", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(guarded["work_revision"]),
		"--fence", executionJSONNumberString(guarded["fence"]),
		"--validation-json", `[{"command":"gofmt check","result":"passed"},{"command":"scope-drift-review","result":"passed","reviewer":"independent-test-reviewer","independent":true}]`,
		"--reason", "must reject a valid-shaped workflow edit without runtime provenance", "--format", "json",
	})
	if exit == 0 || unprovenWorkflowCompletion.Status != "blocked" || unprovenWorkflowCompletion.Data["error_code"] != "workflow_control_plane_invalid" {
		t.Fatalf("valid-shaped workflow edit bypassed runtime provenance: exit=%d env=%#v", exit, unprovenWorkflowCompletion)
	}
	if err := os.WriteFile(workflowPath, validWorkflowBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	workflowService := NewWorkflowService(root)
	blockedWorkflow := workflowService.Block(WorkflowBlockRequest{
		FeatureDir: featureRef, ExpectedRevision: 13, Category: "technical-failure", Owner: "agent",
		Cause: "A local runtime check required recovery.", Evidence: []string{"focused check reproduced the local failure"},
		AttemptedRecovery: []WorkflowRecoveryAttempt{{Action: "repair local runtime state", Result: "repair completed"}},
		AffectedScope:     []string{"T001 execution closeout"}, ExactNextAction: "Verify the repair and resolve the blocker.",
		UnblockCriteria: "The focused local check passes.",
	})
	if blockedWorkflow.Status != "blocked" || blockedWorkflow.Data["revision"] != 14 {
		t.Fatalf("official workflow block = %#v", blockedWorkflow)
	}
	exit, unresolvedWorkflowCompletion := runTaskRuntimeCommand(t, []string{
		"execution", "complete", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(guarded["work_revision"]),
		"--fence", executionJSONNumberString(guarded["fence"]),
		"--validation-json", `[{"command":"gofmt check","result":"passed"},{"command":"scope-drift-review","result":"passed","reviewer":"independent-test-reviewer","independent":true}]`,
		"--reason", "workflow blocker must resolve before completion", "--format", "json",
	})
	if exit == 0 || unresolvedWorkflowCompletion.Status != "blocked" || unresolvedWorkflowCompletion.Data["error_code"] != "workflow_control_plane_blocked" {
		t.Fatalf("unresolved workflow blocker bypassed execution completion: exit=%d env=%#v", exit, unresolvedWorkflowCompletion)
	}
	resolvedWorkflow := workflowService.Resolve(WorkflowResolveRequest{
		FeatureDir: featureRef, ExpectedRevision: 14,
		ResolutionEvidence: []string{"focused local check passed after repair"},
	})
	if resolvedWorkflow.Status != "ok" || resolvedWorkflow.Data["revision"] != 15 {
		t.Fatalf("official workflow resolve = %#v", resolvedWorkflow)
	}
	workflowState := readWorkflowStateMap(t, filepath.Join(feature, "workflow.json"))
	if workflowState["blocker"] != nil || workflowState["last_blocker_resolution"] == nil {
		t.Fatalf("workflow audit was not preserved: %#v", workflowState)
	}
	checkedPayload := assertTaskRuntimeCommandOK(t, []string{
		"execution", "checkpoint", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(guarded["work_revision"]),
		"--fence", executionJSONNumberString(guarded["fence"]), "--phase", "validating",
		"--next-action", "verify completed task", "--reason", "task accepted", "--format", "json",
	})
	checked := checkedPayload["execution_activity"].(map[string]any)
	completedPayload := assertTaskRuntimeCommandOK(t, []string{
		"execution", "complete", stringValue(announced["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(checked["work_revision"]),
		"--fence", executionJSONNumberString(checked["fence"]),
		"--validation-json", `[{"command":"gofmt check","result":"passed"},{"command":"scope-drift-review","result":"passed","reviewer":"independent-test-reviewer","independent":true}]`, "--reason", "verified task and bookkeeping", "--format", "json",
	})
	completed := completedPayload["execution_completion"].(map[string]any)
	if completed["phase"] != "completed" || completed["work_status"] != "completed" {
		t.Fatalf("packet execution did not close through the shared board: %#v", completed)
	}
	if got := anyStringSlice(completed["workflow_control_plane_paths"]); len(got) != 1 || got[0] != workflowRef || completed["workflow_audit_preserved"] != true {
		t.Fatalf("workflow control-plane completion accounting = %#v", completed)
	}
	if receiptRef := stringValue(completed["workflow_mutation_receipt_ref"]); !strings.HasPrefix(receiptRef, ".specify/runtime/workflow-mutations/") || len(stringValue(completed["workflow_mutation_receipt_sha256"])) != 64 {
		t.Fatalf("workflow mutation receipt accounting = %#v", completed)
	}

	for _, ref := range []string{
		"task-index.json", "tasks.md", "workflow.json", "handoff-to-tasks.json", "handoff-to-implement.json", "implement-tracker.md",
		"implementation-review/execution-state.json", "implementation-review/tasks/T001.json",
		"implementation-review/packets/T001.json", "worker-results/T001.json",
	} {
		if _, err := os.Stat(filepath.Join(feature, filepath.FromSlash(ref))); err != nil {
			t.Fatalf("expected CLI-owned artifact %s: %v", ref, err)
		}
	}
	projected, err := os.ReadFile(filepath.Join(feature, "tasks.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(projected), "- [x] T001") {
		t.Fatalf("task projection was not accepted:\n%s", projected)
	}
	if _, err := os.Stat(filepath.Join(root, "result.json")); !os.IsNotExist(err) {
		t.Fatal("inline result path unexpectedly created a temporary result file")
	}
}

func TestEvidenceVisualCompareDerivesStableReportFromTaskContract(t *testing.T) {
	root := t.TempDir()
	featureRef := filepath.ToSlash(filepath.Join(".specify", "features", "003-visual-report"))
	feature := filepath.Join(root, filepath.FromSlash(featureRef))
	templates := filepath.Join(root, ".specify", "templates")
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	templateRaw, err := os.ReadFile(filepath.Join("..", "..", "templates", "visual-comparison-template.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates, "visual-comparison-template.json"), templateRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), map[string]any{
		"version": 2, "status": "ready",
		"tasks": []any{map[string]any{
			"id": "T001", "ui_contract": map[string]any{
				"fidelity_level": "high", "approved_visual_ref": ".specify/design/previews/round-01.html#direction-a",
				"approved_preview_sha256": strings.Repeat("a", 64), "approved_manifest_sha256": strings.Repeat("b", 64),
				"approved_handoff_ref": ".specify/design/handoffs/direction-a.json", "approved_handoff_sha256": strings.Repeat("c", 64),
				"design_decision_ids": []any{"DS-1", "DS-2"}, "handoff_contract_ids": []any{"DH-1"},
				"comparison_tolerance": map[string]any{"pixel_delta": 0.05}, "accepted_deviations": []any{},
			},
		}},
	})
	input := map[string]any{
		"entry_point": "EP-1", "implementation_revision": "git:abc123",
		"capture_refs":            []any{"evidence://capture/mobile"},
		"structure_snapshot_refs": []any{"evidence://structure/mobile"},
		"runtime_diagnostic_refs": []any{"evidence://runtime/mobile"},
		"matrix": []any{map[string]any{
			"viewport": "390x844", "color_mode": "light", "motion_mode": "reduced", "state": "default",
			"implementation_capture_ref": "evidence://capture/mobile",
			"covered_decision_ids":       []any{"DS-1", "DS-2"}, "covered_handoff_contract_ids": []any{"DH-1"},
			"structural_differences": []any{}, "visual_differences": []any{}, "result": "matched",
		}},
		"verdict": "passed", "reviewer": "agent:visual-reviewer",
	}
	inputRaw, _ := json.Marshal(input)
	exit, env := runTaskRuntimeCommand(t, []string{
		"evidence", "visual-compare", "--project-root", root, "--feature-dir", featureRef,
		"--task-id", "T001", "--input-json", string(inputRaw), "--format", "json",
	})
	if exit != 0 || env.Status != "ok" {
		t.Fatalf("visual-compare failed: exit=%d env=%#v", exit, env)
	}
	reportRef := env.Data["comparison_report_ref"].(string)
	report := readImplementJSONFile(t, filepath.Join(feature, filepath.FromSlash(reportRef)))
	approved := report["approved"].(map[string]any)
	if report["schema"] != visualComparisonSchema || report["task_id"] != "T001" || report["verdict"] != "passed" || approved["preview_sha256"] != strings.Repeat("a", 64) {
		t.Fatalf("derived visual comparison report = %#v", report)
	}
	if env.Data["comparison_report_sha256"] != optionalFileSHA256(filepath.Join(feature, filepath.FromSlash(reportRef))) {
		t.Fatalf("visual comparison digest = %#v", env.Data)
	}
	input["schema"] = visualComparisonSchema
	invalidRaw, _ := json.Marshal(input)
	exit, invalid := runTaskRuntimeCommand(t, []string{
		"evidence", "visual-compare", "--project-root", root, "--feature-dir", featureRef,
		"--task-id", "T001", "--input-json", string(invalidRaw), "--format", "json",
	})
	if exit != 2 || !strings.Contains(invalid.Summary, "runtime-owned") {
		t.Fatalf("runtime-owned visual comparison input should block: exit=%d env=%#v", exit, invalid)
	}
	exit, generic := runTaskRuntimeCommand(t, []string{
		"artifact", "prepare", "--project-root", root, "--path", filepath.ToSlash(filepath.Join(featureRef, reportRef)), "--format", "json",
	})
	if exit != 2 || generic.Data["owner"] != "specify-runtime evidence visual-compare" {
		t.Fatalf("generic report mutation should block: exit=%d env=%#v", exit, generic)
	}
}

func TestUnifiedTaskControlPlaneRejectsDirectlyAuthoredReadinessAndUnvalidatedAcceptance(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".specify", "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	feature := filepath.Join(root, ".specify", "features", "002-guard")
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "templates", "task-index-template.json"), map[string]any{
		"version": 2, "status": "draft", "acceptance_refs": []any{}, "tasks": []any{}, "transition": map[string]any{},
	})
	oldCWD, _ := os.Getwd()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCWD) })
	featureRef := filepath.ToSlash(filepath.Join(".specify", "features", "002-guard"))
	exit, env := runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"status":"ready","tasks":[]}`})
	if exit == 0 || env.Status != "blocked" {
		t.Fatalf("CLI-owned readiness was not rejected: exit=%d env=%#v", exit, env)
	}
	exit, env = runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"tasks":[{"id":"T001","objective":"Bypass lifecycle","status":"accepted"}]}`})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "CLI-owned") {
		t.Fatalf("CLI-owned task lifecycle was not rejected: exit=%d env=%#v", exit, env)
	}
	exit, env = runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"tasks":[{"id":"T001","objective":"Inject payload","arbitrary_blob":{"value":"unexpected"}}]}`})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "unsupported field") {
		t.Fatalf("unsupported task field was not rejected: exit=%d env=%#v", exit, env)
	}
	exit, env = runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"tasks":[{"id":"T001","objective":"Read runtime storage","read_scope":[".specify/project-cognition/status.json"]}]}`})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "CLI-owned workflow artifact") {
		t.Fatalf("CLI-owned read scope was not rejected: exit=%d env=%#v", exit, env)
	}
	exit, env = runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"tasks":[{"id":"T001","objective":"Read canonical spec directly","read_scope":["SPEC.md"]}]}`})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "specify-runtime artifact") {
		t.Fatalf("feature-relative workflow read scope was not rejected: exit=%d env=%#v", exit, env)
	}
	exit, env = runTaskRuntimeCommand(t, []string{"tasks", "build", "--feature-dir", featureRef, "--definition-json", `{"tasks":[{"id":"T001","objective":"Write workflow state","expected_write_scope":["task-index.json"]}]}`})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "specify-runtime tasks") {
		t.Fatalf("CLI-owned write scope was not rejected: exit=%d env=%#v", exit, env)
	}
}

func TestTasksBuildAcceptsAtPathAndAcceptancePointerRewrite(t *testing.T) {
	root := t.TempDir()
	templates := filepath.Join(root, ".specify", "templates")
	feature := filepath.Join(root, ".specify", "features", "003-atpath")
	if err := os.MkdirAll(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(templates, "task-index-template.json"), map[string]any{
		"version": 2, "status": "draft", "source_contract": "plan-contract.json",
		"acceptance_refs": []any{}, "official_entrypoints": []any{},
		"system_review_scenarios": []any{}, "review_obligations": []any{},
		"human_acceptance_obligations": []any{}, "human_acceptance_scenarios": []any{},
		"tasks": []any{}, "transition": map[string]any{},
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "plan-contract.json"), map[string]any{
		"version": 2, "status": "ready",
		"acceptance_refs": []any{"spec-contract.json#/acceptance_criteria/0"},
	})
	definitionPath := filepath.Join(root, "task-package.json")
	definition := map[string]any{
		"title":           "At-path package",
		"acceptance_refs": []any{"plan-contract.json#/acceptance_refs/0"},
		"official_entrypoints": []any{
			map[string]any{"id": "EP-1", "command": "app", "ready_signal": "ready"},
		},
		"system_review_scenarios": []any{
			map[string]any{
				"id": "SR-1", "entrypoint_id": "EP-1", "required": true,
				"acceptance_refs": []any{"plan-contract.json#/acceptance_refs/0"},
			},
		},
		"review_obligations": []any{
			map[string]any{
				"id": "RO-1", "source_ref": "plan-contract.json#/acceptance_refs/0",
				"required": true, "scenario_ids": []any{"SR-1"},
			},
		},
		"human_acceptance_obligations": []any{
			map[string]any{
				"id": "HAO-1", "source_ref": "plan-contract.json#/acceptance_refs/0",
				"required": true, "scenario_ids": []any{"HA-1"},
			},
		},
		"human_acceptance_scenarios": []any{
			map[string]any{
				"id": "HA-1", "actor": "user", "entrypoint_id": "EP-1", "required": true,
				"acceptance_refs": []any{"plan-contract.json#/acceptance_refs/0"},
			},
		},
		"tasks": []any{
			map[string]any{
				"id": "T001", "title": "Ship platform scaffold",
				"done_condition":       []any{"scaffold exists"},
				"dependencies":         []any{},
				"expected_write_scope": []any{"src/platform"},
			},
		},
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definitionPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	oldCWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCWD) })
	featureRef := filepath.ToSlash(filepath.Join(".specify", "features", "003-atpath"))
	assertTaskRuntimeCommandOK(t, []string{
		"tasks", "build", "--feature-dir", featureRef,
		"--definition-json", "@task-package.json", "--format", "json",
	})
	assertTaskRuntimeCommandOK(t, []string{"tasks", "finalize", "--feature-dir", featureRef, "--format", "json"})
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	refs, _ := index["acceptance_refs"].([]any)
	if len(refs) != 1 || refs[0] != "spec-contract.json#/acceptance_criteria/0" {
		t.Fatalf("acceptance_refs not rewritten to plan values: %#v", refs)
	}
	tasks, _ := index["tasks"].([]any)
	task, _ := tasks[0].(map[string]any)
	if task["objective"] != "Ship platform scaffold" {
		t.Fatalf("title alias not applied: %#v", task)
	}
	acceptance, _ := task["acceptance"].([]any)
	if len(acceptance) != 1 || acceptance[0] != "scaffold exists" {
		t.Fatalf("done_condition alias not applied: %#v", task)
	}
	if _, hasTitle := task["title"]; hasTitle {
		t.Fatalf("title should be normalized away: %#v", task)
	}
	exit, env := runTaskRuntimeCommand(t, []string{
		"tasks", "set-root", "--feature-dir", featureRef,
		"--patch-json", `{"transition":{"next_action":"/sp.implement"}}`,
		"--format", "json",
	})
	if exit == 0 || !strings.Contains(fmt.Sprint(env.Blockers)+env.Summary, "CLI-owned field") {
		t.Fatalf("set-root transition should be rejected: exit=%d env=%#v", exit, env)
	}
}

func TestImplementTaskResultRequiresRecoverableBlocksAndTaskCheckCoverage(t *testing.T) {
	result, _, err := normalizeImplementTaskResult(map[string]any{
		"task_id":                    "T001",
		"status":                     "blocked",
		"blockers":                   []any{"missing dependency"},
		"suggested_recovery_actions": []any{},
	}, "T001")
	if err != nil || len(anyStringSlice(result["suggested_recovery_actions"])) == 0 {
		t.Fatalf("blocked result did not receive deterministic recovery: result=%#v err=%v", result, err)
	}

	err = validateImplementTaskCheckCoverage(
		map[string]any{"task_checks": []any{"go test ./..."}},
		[]any{map[string]any{"command": "gofmt check", "status": "passed"}},
	)
	if err == nil || !strings.Contains(err.Error(), "go test ./...") {
		t.Fatalf("missing task check was accepted: %v", err)
	}

	normalized, _, err := normalizeImplementTaskResult(map[string]any{
		"task_id": "T001", "status": "success",
		"validation_results": []any{map[string]any{
			"kind": "known-followup", "status": "failed", "summary": "refresh baseline",
		}},
	}, "T001")
	if err != nil {
		t.Fatalf("known-followup result was not normalized: %v", err)
	}
	validation := normalized["validation_results"].([]any)[0].(map[string]any)
	if validation["command"] != "known-followup" || validation["output"] != "refresh baseline" || validation["status"] != "failed" {
		t.Fatalf("known-followup evidence was lost during normalization: %#v", validation)
	}
}

func TestImplementTaskReopenPreservesAuditAndRestoresOnlyTheStuckTask(t *testing.T) {
	root, feature, featureRef := newImplementedTaskRecoveryFixture(t)

	exit, next := runTaskRuntimeCommand(t, []string{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"})
	if exit == 0 || next.Status != "blocked" || next.Data["reason_code"] != "task-reopen-required" {
		t.Fatalf("stuck implemented task should expose task-reopen: exit=%d env=%#v", exit, next)
	}
	exit, audit := runTaskRuntimeCommand(t, []string{"implement", "resume-audit", "--feature-dir", featureRef, "--format", "json"})
	if exit == 0 || audit.Status != "blocked" || audit.Data["resume_classification"] != "task-recovery-required" {
		t.Fatalf("resume audit should agree on task recovery: exit=%d env=%#v", exit, audit)
	}

	exit, stale := runTaskRuntimeCommand(t, []string{
		"implement", "task-reopen", "--feature-dir", featureRef, "--task-id", "T002",
		"--expected-task-revision", "1", "--expected-workflow-revision", "7",
		"--reason", "Replace incomplete acceptance evidence.", "--evidence", "task-accept rejected the recorded result", "--format", "json",
	})
	if exit == 0 || stale.Status != "blocked" || !strings.Contains(stale.Summary, "revision") {
		t.Fatalf("stale task revision should block without mutation: exit=%d env=%#v", exit, stale)
	}

	reopened := assertTaskRuntimeCommandOK(t, []string{
		"implement", "task-reopen", "--feature-dir", featureRef, "--task-id", "T002",
		"--expected-task-revision", "2", "--expected-workflow-revision", "7",
		"--reason", "Replace incomplete acceptance evidence.", "--evidence", "task-accept rejected the recorded result", "--format", "json",
	})
	if reopened["task_status"] != "ready" || reopened["revision"] != float64(3) {
		t.Fatalf("unexpected reopen result: %#v", reopened)
	}
	historyRef, _ := reopened["history_ref"].(string)
	history := readImplementJSONFile(t, filepath.Join(feature, filepath.FromSlash(historyRef)))
	previous := history["previous"].(map[string]any)
	validation := previous["validation"].([]any)
	if history["task_id"] != "T002" || previous["status"] != "implemented" || len(validation) != 1 {
		t.Fatalf("reopen history did not preserve prior validation: %#v", history)
	}
	marker := readImplementJSONFile(t, filepath.Join(feature, "worker-results", "T002.json"))
	if marker["status"] != "superseded" || marker["history_ref"] != historyRef {
		t.Fatalf("current result was not explicitly superseded: %#v", marker)
	}
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	tasks := index["tasks"].([]any)
	statuses := map[string]any{}
	for _, raw := range tasks {
		task := raw.(map[string]any)
		statuses[anyString(task["id"])] = task["status"]
	}
	if statuses["T001"] != "accepted" || statuses["T006"] != "accepted" || statuses["T002"] != "ready" || statuses["T003"] != "pending" {
		t.Fatalf("task-local reopen changed sibling/dependent state: %#v", statuses)
	}

	next = Envelope{}
	exit, next = runTaskRuntimeCommand(t, []string{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"})
	if exit != 0 || next.Status != "ok" || next.Data["task"].(map[string]any)["task_id"] != "T002" {
		t.Fatalf("reopened task should be dependency-ready: exit=%d env=%#v", exit, next)
	}
	bindImplementTestWork(t, root, featureRef, []string{"src/t002.go"})
	assertTaskRuntimeCommandOK(t, []string{"implement", "task-start", "--feature-dir", featureRef, "--task-id", "T002", "--execution-mode", "leader-direct", "--format", "json"})
	corrected := `{"task_id":"T002","status":"success","changed_files":["src/t002.go"],"validation_results":[{"command":"required check","status":"passed"}],"blockers":[],"suggested_recovery_actions":[]}`
	assertTaskRuntimeCommandOK(t, []string{"implement", "result-merge", "--feature-dir", featureRef, "--task-id", "T002", "--result-json", corrected, "--format", "json"})
	assertTaskRuntimeCommandOK(t, []string{"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json"})
	next = Envelope{}
	exit, next = runTaskRuntimeCommand(t, []string{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"})
	if exit != 0 || next.Status != "ok" || next.Data["task"].(map[string]any)["task_id"] != "T003" {
		t.Fatalf("dependent task should unlock only after repaired acceptance: exit=%d env=%#v", exit, next)
	}

	_ = root
}

func TestImplementTaskReopenRejectsSymlinkedWorkerResult(t *testing.T) {
	root, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	outside := filepath.Join(root, "outside-result.json")
	if err := os.WriteFile(outside, []byte(`{"task_id":"T002","status":"success"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(feature, "worker-results", "T002.json")
	if err := os.Remove(resultPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, resultPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	exit, env := runTaskRuntimeCommand(t, []string{
		"implement", "task-reopen", "--feature-dir", featureRef, "--task-id", "T002",
		"--expected-task-revision", "2", "--expected-workflow-revision", "7",
		"--reason", "Replace incomplete acceptance evidence.", "--evidence", "task-accept rejected the recorded result", "--format", "json",
	})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(strings.ToLower(env.Summary), "symlink") {
		t.Fatalf("symlinked worker result should fail closed: exit=%d env=%#v", exit, env)
	}
}

func TestImplementTaskReopenRejectsIndexLifecycleStatusMismatch(t *testing.T) {
	_, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	tasks := index["tasks"].([]any)
	tasks[1].(map[string]any)["status"] = "accepted"
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), index)

	exit, env := runTaskRuntimeCommand(t, []string{
		"implement", "task-reopen", "--feature-dir", featureRef, "--task-id", "T002",
		"--expected-task-revision", "2", "--expected-workflow-revision", "7",
		"--reason", "Attempt unsafe rollback.", "--evidence", "index and lifecycle disagree", "--format", "json",
	})
	if exit == 0 || env.Status != "blocked" || !strings.Contains(env.Summary, "task-index.json records status") {
		t.Fatalf("index/lifecycle mismatch should block: exit=%d env=%#v", exit, env)
	}
}

func TestImplementTaskNextDoesNotOfferReopenWithoutValidLifecycleRevision(t *testing.T) {
	_, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	if err := os.Remove(filepath.Join(feature, "implementation-review", "tasks", "T002.json")); err != nil {
		t.Fatal(err)
	}

	for _, command := range [][]string{
		{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"},
		{"implement", "resume-audit", "--feature-dir", featureRef, "--format", "json"},
	} {
		exit, env := runTaskRuntimeCommand(t, command)
		if exit == 0 || env.Status != "blocked" || env.Data["reason_code"] != "task-state-invalid" {
			t.Fatalf("%v should report invalid task state: exit=%d env=%#v", command, exit, env)
		}
		if env.Data["recovery_action"] != nil || strings.Contains(fmt.Sprint(env.Data), "--expected-task-revision 0") {
			t.Fatalf("%v exposed an impossible task-reopen action: %#v", command, env)
		}
	}
}

func TestImplementTaskNextRejectsSymlinkedLifecycle(t *testing.T) {
	root, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	lifecyclePath := filepath.Join(feature, "implementation-review", "tasks", "T002.json")
	outside := filepath.Join(root, "outside-lifecycle.json")
	if err := os.Rename(lifecyclePath, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, lifecyclePath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	exit, env := runTaskRuntimeCommand(t, []string{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"})
	if exit == 0 || env.Status != "blocked" || env.Data["reason_code"] != "task-state-invalid" {
		t.Fatalf("symlinked lifecycle should fail closed: exit=%d env=%#v", exit, env)
	}
	if !strings.Contains(strings.ToLower(anyString(env.Data["state_error"])), "symlink") || env.Data["recovery_action"] != nil {
		t.Fatalf("symlinked lifecycle should not expose task-reopen: %#v", env)
	}
}

func TestImplementReadersAgreeThatAnEmptyTaskGraphIsInvalid(t *testing.T) {
	_, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	index["tasks"] = []any{}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), index)
	if err := os.WriteFile(filepath.Join(feature, "tasks.md"), []byte("# Tasks\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, command := range [][]string{
		{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"},
		{"implement", "resume-audit", "--feature-dir", featureRef, "--format", "json"},
	} {
		exit, env := runTaskRuntimeCommand(t, command)
		if exit == 0 || env.Status != "blocked" || env.Data["reason_code"] != "task-graph-invalid" || env.Data["task"] != nil {
			t.Fatalf("%v should report one empty-graph blocker: exit=%d env=%#v", command, exit, env)
		}
	}
}

func TestImplementReadersSurfacePersistedWorkflowBlockerFirst(t *testing.T) {
	root, _, featureRef := newImplementedTaskRecoveryFixture(t)
	blocked := NewWorkflowService(root).Block(WorkflowBlockRequest{
		FeatureDir:       featureRef,
		ExpectedRevision: 7,
		Category:         "workflow-validation",
		Owner:            "agent",
		Cause:            "Task acceptance evidence requires repair.",
		Evidence:         []string{"T002 cannot pass task-accept"},
		AttemptedRecovery: []WorkflowRecoveryAttempt{{
			Action: "Inspected task lifecycle", Result: "A task-local reopen is required",
		}},
		AffectedScope:   []string{"T002 and its dependents"},
		ExactNextAction: "Reopen T002, then resolve this workflow blocker with the recovery receipt.",
		UnblockCriteria: "T002 is ready with an immutable reopen history record.",
	})
	if blocked.Status != "blocked" {
		t.Fatalf("fixture workflow block failed: %#v", blocked)
	}
	for _, command := range [][]string{
		{"implement", "task-next", "--feature-dir", featureRef, "--format", "json"},
		{"implement", "resume-audit", "--feature-dir", featureRef, "--format", "json"},
	} {
		exit, env := runTaskRuntimeCommand(t, command)
		if exit == 0 || env.Status != "blocked" || env.Data["reason_code"] != "workflow-blocked" {
			t.Fatalf("%v did not preserve authoritative workflow blocker: exit=%d env=%#v", command, exit, env)
		}
		if env.Data["resolution_action"] == nil {
			t.Fatalf("%v omitted workflow resolution action: %#v", command, env)
		}
	}
}

func newImplementedTaskRecoveryFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	featureID := "003-task-recovery"
	feature := filepath.Join(root, ".specify", "features", featureID)
	for _, path := range []string{
		feature,
		filepath.Join(feature, "implementation-review", "tasks"),
		filepath.Join(feature, "worker-results"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tasks := []any{
		map[string]any{"id": "T001", "objective": "accepted sibling", "status": "accepted", "dependencies": []any{}, "task_checks": []any{"sibling check"}},
		map[string]any{"id": "T002", "objective": "repair evidence", "status": "implemented", "dependencies": []any{"T001"}, "expected_write_scope": []any{"src/t002.go"}, "task_checks": []any{"required check"}, "result_ref": "worker-results/T002.json"},
		map[string]any{"id": "T003", "objective": "dependent task", "status": "pending", "dependencies": []any{"T002"}, "task_checks": []any{"dependent check"}},
		map[string]any{"id": "T006", "objective": "accepted sibling", "status": "accepted", "dependencies": []any{}, "task_checks": []any{"other sibling check"}},
	}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), map[string]any{
		"version": 2, "status": "ready", "source_revision": "fixture-r1", "tasks": tasks,
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "implementation-review", "tasks", "T001.json"), map[string]any{
		"version": 1, "revision": 3, "task_id": "T001", "status": "accepted", "validation": []any{map[string]any{"command": "sibling check", "status": "passed"}}, "blockers": []any{},
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "implementation-review", "tasks", "T002.json"), map[string]any{
		"version": 1, "revision": 2, "task_id": "T002", "task_ref": "task-index.json#/tasks/1", "source_revision": "fixture-r1",
		"execution_mode": "leader-direct", "packet_ref": nil, "result_ref": "worker-results/T002.json", "status": "implemented",
		"changed_paths": []any{"src/t002.go"}, "validation": []any{map[string]any{"command": "other check", "status": "passed"}},
		"review": nil, "ui_verification": map[string]any{"applicable": false}, "obligation_evidence": []any{}, "blockers": []any{}, "recovery": nil,
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "implementation-review", "tasks", "T006.json"), map[string]any{
		"version": 1, "revision": 4, "task_id": "T006", "status": "accepted", "validation": []any{map[string]any{"command": "other sibling check", "status": "passed"}}, "blockers": []any{},
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "worker-results", "T002.json"), map[string]any{
		"version": 1, "task_id": "T002", "status": "success", "changed_files": []any{"src/t002.go"},
		"validation_results": []any{map[string]any{"command": "other check", "status": "passed"}}, "blockers": []any{}, "suggested_recovery_actions": []any{},
	})
	state := map[string]any{
		"version": 3, "revision": 5, "status": "validating", "source_contract": "task-index.json", "source_revision": "fixture-r1",
		"current_batch": nil, "current_task": "T002", "next_action": "Validate and accept T002.",
		"completed_task_ids": []any{"T001", "T006"}, "failed_task_ids": []any{}, "retry_count": 0,
		"active_packet_refs": []any{}, "blockers": []any{}, "recovery": nil, "open_gaps": []any{}, "validation": []any{},
	}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "implementation-review", "execution-state.json"), state)
	if err := os.WriteFile(filepath.Join(feature, "implement-tracker.md"), renderImplementTaskTracker(feature, state), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feature, "tasks.md"), []byte("# Tasks\n\n- [x] T001 accepted sibling\n- [ ] T002 repair evidence\n- [ ] T003 dependent task\n- [x] T006 accepted sibling\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "workflow.json"), map[string]any{
		"schema_version": 1, "feature_id": featureID, "revision": 7, "stage": "implement", "status": "active",
		"summary": "Implement tasks.", "blocker": nil, "last_resolution_evidence": []any{}, "last_reopen": nil,
		"last_blocker_resolution": nil, "acceptance_sha256": nil,
	})
	oldCWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCWD) })
	return root, feature, filepath.ToSlash(filepath.Join(".specify", "features", featureID))
}

func TestImplementTaskAcceptEnforcesRequiredHumanUsabilityValidation(t *testing.T) {
	root, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	templatesDir := filepath.Join(root, ".specify", "templates")
	if err := os.MkdirAll(templatesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(templatesDir, "task-packet-template.json"), map[string]any{
		"ui_contract": map[string]any{
			"fidelity_level": "none", "surface_catalog": []any{}, "usability_validation": map[string]any{},
		},
	})
	indexPath := filepath.Join(feature, "task-index.json")
	index := readImplementJSONFile(t, indexPath)
	tasks, _ := index["tasks"].([]any)
	task, _ := tasks[1].(map[string]any)
	index["official_entrypoints"] = []any{map[string]any{
		"id": "EP-WEB-SETTINGS", "kind": "web", "route": "/settings", "url": "http://127.0.0.1:4173/settings",
	}}
	task["ui_contract"] = map[string]any{
		"surface_catalog": []any{map[string]any{
			"id": "SURF-SETTINGS", "entrypoint_id": "EP-WEB-SETTINGS", "surface": "settings",
		}},
		"usability_validation": map[string]any{
			"risk_level": "high", "methods": []any{"moderated task-based usability test"},
			"critical_tasks":        []any{"Complete the irreversible action"},
			"success_criteria":      []any{"Complete without a critical error"},
			"human_review_required": true,
		},
	}
	writeTaskRuntimeFixture(t, indexPath, index)

	lifecyclePath := filepath.Join(feature, "implementation-review", "tasks", "T002.json")
	lifecycle := readImplementJSONFile(t, lifecyclePath)
	lifecycle["validation"] = []any{map[string]any{"command": "required check", "status": "passed"}}
	lifecycle["ui_verification"] = map[string]any{
		"applicable": true, "contract_check": "passed", "runtime_evidence": "passed",
		"visual_comparison": "passed", "fidelity_status": "passed", "reviewer": "agent",
		"human_review_ref": "evidence/usability-review.md",
	}
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)

	exit, rejected := runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "human usability validation requires a human reviewer") {
		t.Fatalf("agent-only usability approval unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	lifecycle = readImplementJSONFile(t, lifecyclePath)
	verification, _ := lifecycle["ui_verification"].(map[string]any)
	verification["reviewer"] = "human"
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)
	exit, rejected = runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "human_review_ref must reference an existing artifact") {
		t.Fatalf("missing human review artifact unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	evidenceDir := filepath.Join(feature, "evidence")
	if err := os.MkdirAll(evidenceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evidenceDir, "usability-review.md"), []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	exit, rejected = runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "human_review_ref artifact must be non-empty") {
		t.Fatalf("empty human review artifact unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}
	if err := os.WriteFile(
		filepath.Join(evidenceDir, "usability-review.md"),
		[]byte("# Human usability review\n\nPASS: critical task met the approved success criteria.\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	accepted := assertTaskRuntimeCommandOK(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if accepted["task_status"] != "accepted" {
		t.Fatalf("human usability evidence did not unblock acceptance: %#v", accepted)
	}
}

func TestImplementTaskAcceptRequiresExactSmoothnessCoverage(t *testing.T) {
	root, feature, featureRef := newImplementedTaskRecoveryFixture(t)
	templatesDir := filepath.Join(root, ".specify", "templates")
	if err := os.MkdirAll(templatesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(templatesDir, "task-packet-template.json"), map[string]any{
		"ui_contract": map[string]any{
			"fidelity_level": "none", "surface_catalog": []any{}, "usability_validation": map[string]any{},
		},
	})
	indexPath := filepath.Join(feature, "task-index.json")
	index := readImplementJSONFile(t, indexPath)
	tasks, _ := index["tasks"].([]any)
	task, _ := tasks[1].(map[string]any)
	index["official_entrypoints"] = []any{map[string]any{
		"id": "EP-WEB-SETTINGS", "kind": "web", "route": "/settings", "url": "http://127.0.0.1:4173/settings",
	}}
	task["ui_contract"] = map[string]any{
		"surface_catalog": []any{map[string]any{
			"id": "SURF-SETTINGS", "entrypoint_id": "EP-WEB-SETTINGS", "surface": "settings",
		}},
		"usability_validation": map[string]any{
			"risk_level": "low", "methods": []any{"interaction walkthrough"},
			"critical_tasks":            []any{"Preserve focus while data refreshes"},
			"success_criteria":          []any{"Focus and pending feedback remain continuous"},
			"human_review_required":     false,
			"smoothness_acceptance_ids": []any{"focus-continuity", "pending-cancel-feedback"},
		},
	}
	writeTaskRuntimeFixture(t, indexPath, index)

	lifecyclePath := filepath.Join(feature, "implementation-review", "tasks", "T002.json")
	lifecycle := readImplementJSONFile(t, lifecyclePath)
	lifecycle["validation"] = []any{map[string]any{"command": "required check", "status": "passed"}}
	lifecycle["ui_verification"] = map[string]any{
		"applicable": true, "contract_check": "passed", "runtime_evidence": "passed",
		"visual_comparison": "passed", "fidelity_status": "passed", "reviewer": "agent",
		"covered_smoothness_acceptance_ids": []any{"focus-continuity"},
	}
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)

	exit, rejected := runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "covered_smoothness_acceptance_ids must exactly cover") {
		t.Fatalf("incomplete smoothness coverage unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	lifecycle = readImplementJSONFile(t, lifecyclePath)
	verification, _ := lifecycle["ui_verification"].(map[string]any)
	verification["covered_smoothness_acceptance_ids"] = []any{"focus-continuity", "pending-cancel-feedback", "unexpected-check"}
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)
	exit, rejected = runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "covered_smoothness_acceptance_ids must exactly cover") {
		t.Fatalf("extra smoothness coverage unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	lifecycle = readImplementJSONFile(t, lifecyclePath)
	verification, _ = lifecycle["ui_verification"].(map[string]any)
	verification["covered_smoothness_acceptance_ids"] = []any{"pending-cancel-feedback", "focus-continuity"}
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)
	exit, rejected = runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "smoothness lab report") {
		t.Fatalf("missing smoothness report unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	reportRef := "implementation-review/smoothness/smoothness-lab-T002.json"
	reportPath := filepath.Join(feature, filepath.FromSlash(reportRef))
	writeTaskRuntimeFixture(t, reportPath, map[string]any{
		"schema": "spec-kit-smoothness-lab-report-v1", "task_id": "T002", "verdict": "passed",
		"covered_smoothness_acceptance_ids": []any{"focus-continuity", "pending-cancel-feedback"},
	})
	reportRaw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	verification["smoothness_lab_report_ref"] = reportRef
	verification["smoothness_lab_report_sha256"] = taskControlSHA256(reportRaw)
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)
	exit, rejected = runTaskRuntimeCommand(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if exit == 0 || !strings.Contains(rejected.Summary, "smoothness lab report") {
		t.Fatalf("forged minimal smoothness report unexpectedly passed: exit=%d env=%#v", exit, rejected)
	}

	manifestRef := "implementation-review/smoothness/smoothness-manifest-T002.json"
	manifestPath := filepath.Join(feature, filepath.FromSlash(manifestRef))
	manifest := map[string]any{
		"schema": smoothnessManifestSchema, "task_id": "T002",
		"smoothness_acceptance_ids": []any{"focus-continuity", "pending-cancel-feedback"},
		"required_evidence":         []any{"structure_snapshot", "visual_capture", "runtime_diagnostics"},
		"entrypoint":                map[string]any{"id": "EP-WEB-SETTINGS", "kind": "web", "route": "/settings", "url": "http://127.0.0.1:4173/settings"},
		"viewports":                 []any{"desktop", "mobile"},
		"performance_budgets": map[string]any{
			"inp_ms": 200, "long_task_ms": 50, "cls": 0.1,
			"animation_dropped_frame_pct": 5, "bundle_delta_kb": 30,
		},
		"source": map[string]any{
			"task_index_ref": "task-index.json", "task_index_sha256": optionalFileSHA256(indexPath),
		},
	}
	writeTaskRuntimeFixture(t, manifestPath, manifest)
	writeTaskRuntimeFixture(t, reportPath, map[string]any{
		"schema": smoothnessReportSchema, "task_id": "T002", "verdict": "passed",
		"manifest_ref": manifestRef, "manifest_sha256": optionalFileSHA256(manifestPath),
		"covered_smoothness_acceptance_ids": []any{"focus-continuity", "pending-cancel-feedback"},
		"evidence_refs": []any{
			map[string]any{"kind": "structure_snapshot", "ref": "evidence://structure"},
			map[string]any{"kind": "visual_capture", "ref": "evidence://visual"},
			map[string]any{"kind": "runtime_diagnostics", "ref": "evidence://runtime"},
		},
		"scenario_results": []any{
			map[string]any{"smoothness_acceptance_id": "focus-continuity", "verdict": "passed"},
			map[string]any{"smoothness_acceptance_id": "pending-cancel-feedback", "verdict": "passed"},
		},
		"performance": map[string]any{
			"inp_ms": 120, "long_task_ms": 40, "cls": 0.02,
			"animation_dropped_frame_pct": 1, "bundle_delta_kb": 10,
		},
		"source": map[string]any{"result_schema": smoothnessResultSchema},
	})
	reportRaw, err = os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	verification["smoothness_lab_report_sha256"] = taskControlSHA256(reportRaw)
	writeTaskRuntimeFixture(t, lifecyclePath, lifecycle)
	currentIndex := readImplementJSONFile(t, indexPath)
	_, currentTask, currentTaskErr := findImplementTask(currentIndex, "T002")
	if currentTaskErr != nil {
		t.Fatal(currentTaskErr)
	}
	currentUI, _ := currentTask["ui_contract"].(map[string]any)
	if surfaces, _ := currentUI["surface_catalog"].([]any); len(surfaces) != 1 {
		t.Fatalf("current smoothness task lost its surface entrypoint binding: %#v", currentTask)
	}
	accepted := assertTaskRuntimeCommandOK(t, []string{
		"implement", "task-accept", "--feature-dir", featureRef, "--task-id", "T002", "--format", "json",
	})
	if accepted["task_status"] != "accepted" {
		t.Fatalf("exact smoothness coverage did not unblock acceptance: %#v", accepted)
	}
}

func assertTaskRuntimeCommandOK(t *testing.T, args []string) map[string]any {
	t.Helper()
	exit, env := runTaskRuntimeCommand(t, args)
	if exit != 0 || env.Status != "ok" {
		t.Fatalf("command %v failed: exit=%d env=%#v", args, exit, env)
	}
	return env.Data
}

func bindImplementTestWork(t *testing.T, root, featureRef string, writeScope []string) {
	t.Helper()
	requireGit(t)
	gitRun(t, root, "init")
	featureID := filepath.Base(filepath.Clean(filepath.FromSlash(featureRef)))
	intents := make([]map[string]any, 0, len(writeScope))
	for _, path := range writeScope {
		intents = append(intents, map[string]any{
			"path": path, "operation": "modify", "confidence": "confirmed",
		})
	}
	code, payload := invokeCoordinationCLI(t,
		"work", "begin",
		"--project-root", root,
		"--work-id", "implement-test-work",
		"--task-ref", "implement:"+featureID,
		"--summary", "Implement test task",
		"--agent-id", "test-agent",
		"--adapter-id", "test",
		"--lease-seconds", "1800",
		"--intents-json", marshalWorkBoardCLIJSON(t, intents),
		"--format", "json",
	)
	if code != 0 || payload["status"] != "ok" {
		t.Fatalf("bind Implement test Work = code %d envelope %#v", code, payload)
	}
	work := requireObject(t, requireObject(t, payload, "data"), "work")
	t.Setenv("SPECIFY_WORK_ID", work["work_id"].(string))
	t.Setenv("SPECIFY_WORK_FENCE", fmt.Sprint(intFromAny(work["fence"])))
}

func runTaskRuntimeCommand(t *testing.T, args []string) (int, Envelope) {
	t.Helper()
	var stdout bytes.Buffer
	exit := Run(args, &stdout, &bytes.Buffer{}, "test")
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("decode runtime response for %v: %v\n%s", args, err, stdout.String())
	}
	return exit, env
}

func TestNormalizeImplementTaskResultAcceptsDoneAndClearAcceptanceErrors(t *testing.T) {
	normalized, status, err := normalizeImplementTaskResult(map[string]any{
		"task_id": "T001", "status": "DONE",
		"changed_files":      []any{"src/a.go"},
		"validation_results": []any{map[string]any{"command": "go test ./...", "status": "passed"}},
		"blockers":           []any{},
	}, "T001")
	if err != nil || status != "success" {
		t.Fatalf("DONE should normalize to success: status=%s err=%v", status, err)
	}
	if normalized["status"] != "success" {
		t.Fatalf("status = %#v", normalized["status"])
	}

	err = validateImplementTaskAcceptanceEvidence(
		map[string]any{"task_checks": []any{"go test ./..."}},
		[]any{},
		[]any{},
	)
	if err == nil || !strings.Contains(err.Error(), "validation_results") {
		t.Fatalf("empty validation should name validation_results: %v", err)
	}
}

func TestNormalizeTaskControlRootObjectListsCoercesEntrypointStrings(t *testing.T) {
	payload := map[string]any{
		"official_entrypoints": []any{"/login", map[string]any{"id": "EP-X", "command": "npm run dev"}},
		"system_review_scenarios": []any{
			"smoke login",
		},
	}
	if err := normalizeTaskControlRootObjectLists(payload); err != nil {
		t.Fatal(err)
	}
	entries := payload["official_entrypoints"].([]any)
	first := entries[0].(map[string]any)
	if first["path"] != "/login" || first["kind"] != "web" || first["id"] == "" {
		t.Fatalf("string entrypoint not normalized: %#v", first)
	}
	second := entries[1].(map[string]any)
	if second["id"] != "EP-X" {
		t.Fatalf("object entrypoint should be preserved: %#v", second)
	}
	scenario := payload["system_review_scenarios"].([]any)[0].(map[string]any)
	if scenario["label"] != "smoke login" {
		t.Fatalf("scenario string not normalized: %#v", scenario)
	}
}

func TestTasksSetRootKeepsReadyWhenEntrypointsShapeFixed(t *testing.T) {
	root := t.TempDir()
	templates := filepath.Join(root, ".specify", "templates")
	feature := filepath.Join(root, ".specify", "features", "004-entrypoints")
	if err := os.MkdirAll(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feature, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTaskRuntimeFixture(t, filepath.Join(templates, "task-index-template.json"), map[string]any{
		"version": 2, "status": "draft", "source_contract": "plan-contract.json",
		"acceptance_refs": []any{}, "official_entrypoints": []any{},
		"system_review_scenarios": []any{}, "review_obligations": []any{},
		"human_acceptance_obligations": []any{}, "human_acceptance_scenarios": []any{},
		"tasks": []any{}, "transition": map[string]any{},
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "plan-contract.json"), map[string]any{
		"version": 2, "status": "ready",
		"acceptance_refs": []any{"FR-001"},
	})
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), map[string]any{
		"version": 2, "status": "ready",
		"acceptance_refs": []any{"FR-001"},
		"official_entrypoints": []any{
			map[string]any{"id": "EP-1", "path": "/login", "kind": "web", "label": "/login"},
		},
		"system_review_scenarios": []any{
			map[string]any{"id": "SR-1", "entrypoint_id": "EP-1", "required": true, "acceptance_refs": []any{"FR-001"}},
		},
		"review_obligations": []any{
			map[string]any{"id": "RO-1", "source_ref": "FR-001", "required": true, "scenario_ids": []any{"SR-1"}},
		},
		"human_acceptance_obligations": []any{
			map[string]any{"id": "HAO-1", "source_ref": "FR-001", "required": true, "scenario_ids": []any{"HA-1"}},
		},
		"human_acceptance_scenarios": []any{
			map[string]any{"id": "HA-1", "actor": "user", "entrypoint_id": "EP-1", "required": true, "acceptance_refs": []any{"FR-001"}},
		},
		"tasks": []any{
			map[string]any{"id": "T001", "objective": "Ship", "dependencies": []any{}, "acceptance": []any{"done"}},
		},
		"transition": map[string]any{"version": 1, "status": "ready", "blockers": []any{}, "next_action": "Run sp-implement."},
	})
	if err := os.WriteFile(filepath.Join(feature, "tasks.md"), []byte("# Tasks\n\n- [ ] T001 Ship\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldCWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCWD) })
	featureRef := filepath.ToSlash(filepath.Join(".specify", "features", "004-entrypoints"))
	assertTaskRuntimeCommandOK(t, []string{
		"tasks", "set-root", "--feature-dir", featureRef,
		"--patch-json", `{"official_entrypoints":["/login","/dashboard"]}`,
		"--format", "json",
	})
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	if index["status"] != "ready" {
		t.Fatalf("set-root shape repair should keep ready status, got %#v", index["status"])
	}
	entries, _ := index["official_entrypoints"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entrypoints = %#v", entries)
	}
	first, _ := entries[0].(map[string]any)
	if first["path"] != "/login" {
		t.Fatalf("string entrypoints should normalize to objects: %#v", first)
	}
}

func writeTaskRuntimeFixture(t *testing.T, path string, payload map[string]any) {
	t.Helper()
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
