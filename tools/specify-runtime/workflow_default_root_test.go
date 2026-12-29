package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkflowTasksArtifactGateAcceptsDefaultProjectRoot(t *testing.T) {
	for _, command := range []struct {
		name, before, stage, status string
		extra                       []string
	}{
		{"complete-stage", "active", "tasks", "completed", nil},
		{"transition", "completed", "implement", "active", []string{"--to", "implement"}},
	} {
		t.Run(command.name, func(t *testing.T) {
			for _, mode := range []string{"absolute", "omitted", "relative"} {
				t.Run(mode, func(t *testing.T) {
					root := filepath.Join(t.TempDir(), "项目 with spaces")
					_, feature, featureRef := newWorkflowFeatureAtRoot(t, root, "001-build")
					writeWorkflowStateFixture(t, feature, "001-build", 1, "tasks", command.before, nil)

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

					cwd, err := os.Getwd()
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := os.Chdir(cwd); err != nil {
							t.Error(err)
						}
					})
					args := []string{"workflow", command.name, "--feature-dir", featureRef, "--expected-revision", "1", "--format", "json"}
					args = append(args, command.extra...)
					workingDir := root
					switch mode {
					case "absolute":
						args = append(args, "--project-root", root)
					case "relative":
						workingDir = filepath.Dir(root)
						args = append(args, "--project-root", filepath.Base(root))
					}
					if err := os.Chdir(workingDir); err != nil {
						t.Fatal(err)
					}

					var stdout, stderr bytes.Buffer
					code := Run(args, &stdout, &stderr, "test")
					t.Logf("cwd=%s args=%q exit=%d stdout=%s stderr=%s", workingDir, args, code, stdout.String(), stderr.String())
					payload := decodeJSONObject(t, stdout.Bytes())
					if code != 0 || payload["status"] != "ok" {
						t.Fatalf("valid task artifacts must pass with %s project root: %s", mode, stdout.String())
					}
					state := readWorkflowStateMap(t, filepath.Join(feature, "workflow.json"))
					if state["revision"] != float64(2) || state["stage"] != command.stage || state["status"] != command.status {
						t.Fatalf("unexpected workflow state after %s: %#v", command.name, state)
					}
				})
			}
		})
	}
}
