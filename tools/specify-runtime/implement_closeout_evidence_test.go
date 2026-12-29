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
	"time"
)

const implementFixtureCheck = "git diff --check -- src/product.txt"

// These terminal tests need the current native task/convergence/closeout chain,
// not the legacy receipt in the lightweight budget fixture. Only the graph
// seed is fixture data: the owner, observations, sealed binding and update
// receipt are produced via their normal runtime APIs.
func prepareTrustedImplementCloseout(t *testing.T, root, feature, scope string) {
	t.Helper()
	legacyPath := mutationCognitionReceiptPath(feature)
	legacySHA := optionalFileSHA256(legacyPath)
	if err := requireMutationCognitionReceipt(feature, "sp-implement"); err == nil || !strings.Contains(err.Error(), "legacy cognition receipt") {
		t.Fatalf("legacy receipt must remain refused: %v", err)
	}
	if optionalFileSHA256(legacyPath) != legacySHA {
		t.Fatal("legacy receipt inspection changed its bytes")
	}

	gitRun(t, root, "init")
	gitRun(t, root, "config", "core.autocrlf", "false")
	gitRun(t, root, "config", "user.email", "fixture@example.test")
	gitRun(t, root, "config", "user.name", "Fixture")
	product := filepath.Join(root, "src", "product.txt")
	writeTextFile(t, product, "before implementation\n")
	gitRun(t, root, "add", "src/product.txt")
	gitRun(t, root, "commit", "-m", "baseline implementation fixture")
	r3SeedGraph(t, root, []string{"src/product.txt"})
	writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "integration.json"), map[string]any{"integration": "codex"})
	writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "templates", "task-lifecycle-template.json"), map[string]any{"version": 1, "revision": 0, "status": "pending", "validation": []any{}, "blockers": []any{}, "ui_verification": map[string]any{"applicable": false}})
	index := readImplementJSONFile(t, filepath.Join(feature, "task-index.json"))
	task := index["tasks"].([]any)[0].(map[string]any)
	task["objective"], task["status"], task["dependencies"] = "Change the fixture product", "pending", []any{}
	task["expected_write_scope"], task["task_checks"], task["read_scope"] = []any{"src/product.txt"}, []any{implementFixtureCheck}, []any{}
	index["source_revision"] = "trusted-closeout-fixture"
	writeImplementJSONFile(t, filepath.Join(feature, "task-index.json"), index)
	bindImplementTestWork(t, root, scope, []string{"src/product.txt", scope, ".specify/project-cognition"})
	assertTaskRuntimeCommandOK(t, []string{"implement", "task-start", "--feature-dir", scope, "--task-id", "T001", "--execution-mode", "leader-direct", "--format", "json"})
	writeTextFile(t, product, "after implementation\n")
	if got := strings.TrimSpace(gitRun(t, root, "diff", "--name-only", "--", "src/product.txt")); got != "src/product.txt" {
		t.Fatalf("fixture source did not actually change: %q", got)
	}
	taskEvidence := "implementation-review/validation-evidence/T001.txt"
	runImplementFixtureCheck(t, root, feature, taskEvidence)
	delta := workerDeltaFixture("T001", "retained product change", []string{"src/product.txt"})
	delta["verification_evidence"] = []any{map[string]any{"command": implementFixtureCheck, "result": "passed", "artifact": taskEvidence}}
	result := map[string]any{"task_id": "T001", "status": "success", "summary": "Implemented the fixture product change", "cognition_delta": delta, "validation_results": []any{map[string]any{"command": implementFixtureCheck, "status": "passed"}}, "blockers": []any{}}
	assertTaskRuntimeCommandOK(t, []string{"implement", "result-merge", "--feature-dir", scope, "--task-id", "T001", "--result-json", marshalJSONForCLI(t, result), "--format", "json"})
	assertTaskRuntimeCommandOK(t, []string{"implement", "task-accept", "--feature-dir", scope, "--task-id", "T001", "--format", "json"})

	binding := r3Begin(t, root, scope, "implement", os.Getenv("SPECIFY_WORK_ID"), nil, nil)
	if binding.ItemID != "" || !equalCloseoutPaths(binding.OwnedDelta, []string{"src/product.txt"}) {
		t.Fatalf("expected exact joined product delta, got %#v", binding)
	}
	var out bytes.Buffer
	if code := runImplement([]string{"validation-start", "--feature-dir", scope, "--stage", "implement", "--purpose", "convergence", "--command", implementFixtureCheck, "--task-id", "T001"}, &out); code != 0 {
		t.Fatalf("native validation start exit=%d: %s", code, out.String())
	}
	evidence := "implementation-review/validation-evidence/V1.txt"
	observation := runImplementFixtureCheck(t, root, feature, evidence)
	out.Reset()
	if code := runImplement([]string{"validation-finish", "--feature-dir", scope, "--run-id", "V1", "--status", "passed", "--evidence-ref", evidence, "--summary", "Observed git diff --check exit 0"}, &out); code != 0 {
		t.Fatalf("native validation finish exit=%d: %s", code, out.String())
	}
	out.Reset()
	if code := runImplement([]string{"closeout", "--feature-dir", scope}, &out); code != 10 || !strings.Contains(out.String(), "update_not_finalized") || optionalFileSHA256(legacyPath) != legacySHA {
		t.Fatalf("legacy receipt incorrectly closed or was rewritten (exit %d): %s", code, out.String())
	}
	for _, name := range []string{"implementation-handoff.json", "implementation-summary.md"} {
		if digest := optionalFileSHA256(filepath.Join(feature, name)); digest != "" {
			t.Fatalf("legacy receipt published %s: %s", name, digest)
		}
	}
	sealed, err := sealCloseoutBinding(root, binding.Workflow, binding.Scope, closeoutBindingInput{BindingID: binding.ID, Validation: []closeoutBindingObservation{observation}})
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"workflow": sealed.Workflow, "reason": "fixture native convergence", "changed_paths": sealed.OwnedDelta, "scope_paths": sealed.OwnedDelta, "boundary": map[string]any{"scope_mode": "explicit", "workflow_owned_paths": sealed.OwnedDelta}, "verification": []map[string]string{{"command": implementFixtureCheck, "result": "passed"}}}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	beforeDigests := implementSnapshotPathDigests(root, feature)
	out.Reset()
	code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", root, "--workflow", sealed.Workflow, "--scope-dir", sealed.Scope, "--payload-json", "-", "--binding-id", sealed.ID, "--format", "json"}, bytes.NewReader(raw), &out)
	afterDigests := implementSnapshotPathDigests(root, feature)
	if code != 0 || !reflect.DeepEqual(beforeDigests, afterDigests) {
		for path, before := range beforeDigests {
			if before != afterDigests[path] {
				t.Logf("native fingerprint path changed: %s before=%s after=%s", path, before, afterDigests[path])
			}
		}
		for path, after := range afterDigests {
			if beforeDigests[path] == "" {
				t.Logf("native fingerprint path added: %s digest=%s", path, after)
			}
		}
		t.Fatalf("native cognition apply must publish without changing source digests (exit=%d): %s", code, out.String())
	}
	receipt, err := loadMutationCognitionReceipt(feature)
	if err != nil || receipt == nil || receipt.StrongBinding == nil || receipt.StrongBinding.ID != sealed.ID || !equalCloseoutPaths(receipt.ChangedPaths, sealed.OwnedDelta) {
		t.Fatalf("missing current strong receipt: %+v %v", receipt, err)
	}
	if err := requireMutationCognitionReceipt(feature, "sp-implement"); err != nil {
		t.Fatal(err)
	}
}

func runImplementFixtureCheck(t *testing.T, root, feature, evidence string) closeoutBindingObservation {
	t.Helper()
	started := time.Now().UTC().Format(time.RFC3339Nano)
	output := gitRun(t, root, "diff", "--check", "--", "src/product.txt")
	finished := time.Now().UTC().Format(time.RFC3339Nano)
	writeTextFile(t, filepath.Join(feature, filepath.FromSlash(evidence)), fmt.Sprintf("command: %s\nexit: 0\nstdout/stderr:\n%s", implementFixtureCheck, output))
	return closeoutBindingObservation{Command: implementFixtureCheck, Result: "passed", StartedAt: started, FinishedAt: finished}
}
