package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func proactiveTempDir(t *testing.T) string {
	t.Helper()
	// macOS temp paths can use /var as an alias for /private/var. Tests of
	// canonical command responses should not require the lexical alias.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func proactiveChdir(t *testing.T, directory string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(directory); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Error(err)
		}
	})
}

func proactiveWorkflowTasks(t *testing.T, root string, revision int, status string) (string, string) {
	t.Helper()
	_, feature, featureRef := newWorkflowFeatureAtRoot(t, root, "001-build")
	writeWorkflowStateFixture(t, feature, "001-build", revision, "tasks", status, nil)
	index := map[string]any{
		"version": 2, "status": "ready",
		"tasks": []any{map[string]any{
			"id": "T001", "objective": "Build product",
			"dependencies": []any{}, "expected_write_scope": []any{"src/product.go"},
			"status": "pending",
		}},
		"transition": map[string]any{"status": "ready"},
	}
	writeTaskRuntimeFixture(t, filepath.Join(feature, "task-index.json"), index)
	markdown, err := renderTaskControlMarkdown(index, "Build")
	if err != nil {
		t.Fatal(err)
	}
	mustWriteHookText(t, filepath.Join(feature, "tasks.md"), markdown)
	mustWriteHookText(t, filepath.Join(feature, "workflow-state.md"), "# Workflow State\n")
	return feature, featureRef
}

func proactiveRun(t *testing.T, args []string) (int, map[string]any) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, "proactive-owner")
	t.Logf("argv=%q exit=%d stdout=%s stderr=%s", args, code, stdout.String(), stderr.String())
	return code, decodeJSONObject(t, stdout.Bytes())
}

func TestProactiveWorkflowReturnedArgvTargetsActualProject(t *testing.T) {
	for _, mode := range []string{"absolute", "relative"} {
		t.Run(mode, func(t *testing.T) {
			base := proactiveTempDir(t)
			caller, target := filepath.Join(base, "caller"), filepath.Join(base, "目标 project")
			decoyFeature, _ := proactiveWorkflowTasks(t, caller, 2, "completed")
			feature, featureRef := proactiveWorkflowTasks(t, target, 1, "active")
			for _, root := range []string{caller, target} {
				name := "specify-runtime"
				if filepath.Separator == '\\' {
					name += ".exe"
				}
				writeTextFile(t, filepath.Join(root, ".specify", "bin", name), "stub: launcher selection only")
			}
			proactiveChdir(t, caller)
			rootArg := target
			if mode == "relative" {
				rootArg = filepath.Join("..", filepath.Base(target))
			}
			before, err := os.ReadFile(filepath.Join(decoyFeature, "workflow.json"))
			if err != nil {
				t.Fatal(err)
			}
			code, payload := proactiveRun(t, []string{"workflow", "complete-stage", "--feature-dir", featureRef, "--expected-revision", "1", "--project-root", rootArg, "--format", "json"})
			if code != 0 {
				t.Fatal("target completion failed")
			}
			next := anyStringSlice(payload["next_argv"])
			if len(next) < 3 {
				t.Fatalf("missing transition argv: %v", payload)
			}
			code, nextPayload := proactiveRun(t, next[1:])
			if code != 0 {
				t.Fatalf("returned transition failed: %v", nextPayload)
			}
			state := readWorkflowStateMap(t, filepath.Join(feature, "workflow.json"))
			actualDecoy := readWorkflowStateMap(t, filepath.Join(decoyFeature, "workflow.json"))
			after, err := os.ReadFile(filepath.Join(decoyFeature, "workflow.json"))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("target=%s %v caller=%s %v", target, state, caller, actualDecoy)
			if state["stage"] != "implement" || state["revision"] != float64(3) || !bytes.Equal(before, after) {
				t.Fatalf("returned transition selected the wrong project")
			}
			for _, key := range []string{"next_argv", "show_argv"} {
				argv := anyStringSlice(payload[key])
				if argv[0] != fixedProjectRuntime(target) || optionValue(argv, "--project-root", "") != target {
					t.Fatalf("%s does not bind the exact project and its launcher: %q", key, argv)
				}
			}
		})
	}
}

func TestProactiveReviewReturnedArgvTargetsActualProject(t *testing.T) {
	base := proactiveTempDir(t)
	caller, target := filepath.Join(base, "caller"), filepath.Join(base, "目标 project")
	_, _, _ = newWorkflowFeatureAtRoot(t, caller, "111-review")
	_, feature, featureRef := newWorkflowFeatureAtRoot(t, target, "111-review")
	writeReviewAcceptWorkflowStateFixture(t, feature, "111-review", 4, "review", "active", nil)
	writeTextFile(t, filepath.Join(target, "src", "product.txt"), "before review\n")
	mustWriteReviewAcceptJSON(t, filepath.Join(feature, implementationHandoffFilename), reviewAcceptHandoffFixture(target, feature, 4))
	writeTextFile(t, filepath.Join(feature, "workflow-state.md"), "# Review transition projection\n")
	proactiveChdir(t, caller)
	code, payload := proactiveRun(t, []string{"review", "prepare", "--project-root", target, "--feature-dir", featureRef, "--expected-revision", "4", "--format", "json"})
	if code != 0 {
		t.Fatal("target review prepare failed")
	}
	argv := anyStringSlice(payload["show_argv"])
	if len(argv) < 3 {
		t.Fatalf("missing review show argv: %v", payload)
	}
	code, result := proactiveRun(t, argv[1:])
	// The target now has a review state, unlike the decoy feature.
	data := requireObject(t, result, "data")
	if code != 0 || optionValue(argv, "--project-root", "") != target || data["fresh"] != true {
		t.Fatalf("review follow-up does not address the exact owner: %q %v", argv, result)
	}
}

func TestProactiveWorkflowNestedBlockerRoutesStayPortableOnDisk(t *testing.T) {
	base := proactiveTempDir(t)
	caller, target := filepath.Join(base, "caller"), filepath.Join(base, "目标 project")
	_, _, _ = newWorkflowFeatureAtRoot(t, caller, "001-build")
	_, feature, featureRef := newWorkflowFeatureAtRoot(t, target, "001-build")
	proactiveChdir(t, caller)
	code, _ := proactiveRun(t, []string{"workflow", "enter", "--feature-dir", featureRef, "--project-root", target, "--command", "specify", "--format", "json"})
	if code != 0 {
		t.Fatal("target enter failed")
	}
	raw, err := json.Marshal(map[string]any{
		"feature_dir": featureRef, "expected_revision": 1,
		"category": "technical-failure", "owner": "agent",
		"cause": "compiler failed", "evidence": []string{"test failed"},
		"attempted_recovery": []any{map[string]any{"action": "reran test", "result": "failure persisted"}},
		"affected_scope":     []string{"plan handoff"}, "exact_next_action": "repair compiler error",
		"unblock_criteria": "focused test passes",
	})
	if err != nil {
		t.Fatal(err)
	}
	code, blocked := proactiveRun(t, []string{"workflow", "block", "--feature-dir", featureRef, "--project-root", target, "--input-json", string(raw), "--format", "json"})
	if code != 10 || blocked["status"] != "blocked" {
		t.Fatalf("target workflow did not block: %v", blocked)
	}
	data := requireObject(t, blocked, "data")
	resume := requireObject(t, requireObject(t, data, "blocker"), "resume")
	argv := anyStringSlice(resume["argv"])
	action := requireObject(t, data, "resolution_action")
	for _, nested := range [][]string{argv, anyStringSlice(action["base_argv"])} {
		if optionValue(nested, "--project-root", "") != target {
			t.Fatalf("nested recovery route is not rooted: %q", nested)
		}
	}
	statePath := filepath.Join(feature, "workflow.json")
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	code, follow := proactiveRun(t, argv[1:])
	if code != 10 || requireObject(t, follow, "data")["status"] != "blocked" {
		t.Fatalf("nested resume did not inspect blocked target: %v", follow)
	}
	if err := os.Chdir(target); err != nil {
		t.Fatal(err)
	}
	code, local := proactiveRun(t, []string{"workflow", "show", "--feature-dir", featureRef, "--format", "json"})
	if code != 10 || optionValue(anyStringSlice(local["show_argv"]), "--project-root", "") != "" {
		t.Fatalf("same-project route is no longer short: %v", local)
	}
	after, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("--project-root")) {
		t.Fatalf("response binding changed portable persisted blocker: %v", err)
	}
}

func TestProactiveMissingCloseoutPathsUsesNativeReadOnlyRecovery(t *testing.T) {
	base := proactiveTempDir(t)
	caller, target := filepath.Join(base, "caller"), filepath.Join(base, "目标 project")
	mustMkdir(t, filepath.Join(caller, ".specify"))
	_, scopeDir, _ := newWorkflowFeatureAtRoot(t, target, "001-build")
	gitRun(t, target, "init")
	proactiveChdir(t, caller)
	for _, workflow := range []string{"sp-implement", "sp-quick", "sp-e2e", "sp-fast", "sp-debug", "sp-review", "sp-do", "sp-map-update"} {
		t.Run(workflow, func(t *testing.T) {
			argv := mutationCognitionRecoveryArgv(scopeDir, workflow, []string{" "})
			code, payload := proactiveRun(t, argv[1:])
			if code != 0 || payload["status"] != "ok" || optionValue(argv, "--project-root", "") != target {
				t.Fatalf("recovery is not an executable read-only route in the target project: %q", argv)
			}
			if argv[2] == "closeout-plan" {
				t.Fatalf("planner cannot use empty explicit paths: %q", argv)
			}
		})
	}
}

func TestProactiveRuntimeArgvSelectedRootAliasIsSameProject(t *testing.T) {
	base := proactiveTempDir(t)
	root, alias := filepath.Join(base, "project"), filepath.Join(base, "project alias")
	name := "specify-runtime"
	if filepath.Separator == '\\' {
		name += ".exe"
	}
	writeTextFile(t, filepath.Join(root, ".specify", "bin", name), "stub: launcher selection only")
	if filepath.Separator == '\\' {
		if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", alias, root).CombinedOutput(); err != nil {
			t.Fatalf("create isolated project junction: %v %s", err, output)
		}
	} else if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(alias) })
	local := "." + string(filepath.Separator) + filepath.Join(".specify", "bin", name)
	argv := []string{"specify-runtime", "workflow", "show", "--project-root", alias}
	if got := runtimeArgvExecutable(argv, root, local, "process"); got != local {
		t.Fatalf("same physical root through alias selected %q, want local %q", got, local)
	}
}

func TestProactiveQuickRecoveryRetainsNativeResultPaths(t *testing.T) {
	root, _, _ := seedCloseoutApplyRuntime(t)
	scope := filepath.Join(root, ".planning", "quick", "001-recovery")
	writeJSONFixture(t, filepath.Join(scope, "confirmation.json"), map[string]any{
		"execution": map[string]any{"work_item_status": []any{}},
	})
	// Legacy failed results retain reported edits in the exact native workspace
	// even when no successful result was accepted. They are path accounting,
	// not write authority or replacement for a fresh bound verification.
	writeJSONFixture(t, filepath.Join(scope, "worker-results", "Q1.json"), map[string]any{
		"task_id": "Q1", "status": "failed", "changed_paths": []string{"src/app.go"},
	})
	argv := mutationCognitionRecoveryArgv(scope, "sp-quick", nil)
	if len(argv) < 3 || argv[2] != "closeout-plan" || optionValue(argv, "--project-root", "") != root || optionValue(argv, "--changed-path", "") != "src/app.go" {
		t.Fatalf("exact retained Quick result was not recovered: %q", argv)
	}
}
