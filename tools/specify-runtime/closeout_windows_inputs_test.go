package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue173CloseoutApplyAcceptsUTF8BOMFromStdin(t *testing.T) {
	project, _, scope := seedCloseoutApplyRuntime(t)
	payload := "\ufeff" + closeoutApplyPayloadJSON(t, true)
	var out bytes.Buffer
	code := runCognitionCloseoutApplyCLIWithInput([]string{
		"--project-root", project, "--workflow", "sp-implement", "--scope-dir", scope,
		"--payload-json", "-", "--format", "json",
	}, strings.NewReader(payload), &out)
	if code != 0 {
		t.Fatalf("UTF-8 BOM closeout input failed: code=%d, stdout=%s", code, out.String())
	}
	data := requireObject(t, decodeJSONObject(t, out.Bytes()), "data")
	if data["allowed_close"] != true {
		t.Fatalf("closeout did not finalize: %#v", data)
	}
}

func TestIssue173QuickBindingSnapshotsDeclaredDirectorySubtree(t *testing.T) {
	root, workspace, id := newUnboundQuickOptimizationFixture(t, "src/**")
	work := bindQuickExecutionWork(t, root, id)
	r3SeedGraph(t, root, []string{"src/a.go"})
	writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "integration.json"), map[string]any{"integration": "codex"})
	env := runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "item-start", id, "--item", "Q1"})
	if env.Status != "ok" {
		t.Fatalf("item start: %+v", env)
	}
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "a.go"), "accepted source\n")
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "nested", "b.go"), "nested source\n")
	result := map[string]any{
		"task_id": "Q1", "status": "success", "summary": "current native result",
		"cognition_delta":    workerDeltaFixture("Q1", "accepted Quick source", []string{"src/a.go", "src/nested/b.go"}),
		"validation_results": []any{map[string]any{"command": "required check", "status": "passed"}},
	}
	if code, got := runResultInProject(t, root, []string{"submit", "--command", "quick", "--workspace", workspace, "--lane-id", "Q1", "--result-json", marshalJSONForCLI(t, result)}); code != 0 {
		t.Fatal(got)
	}
	env = runScriptDomainEnvelope(t, runQuick, []string{"--project-root", root, "item-accept", id, "--item", "Q1", "--evidence", "current readback"})
	if env.Status != "ok" {
		t.Fatal(env)
	}
	scope := projectRelativeSlash(root, workspace)
	r3Claim(t, root, work, []string{scope, ".specify/project-cognition"})

	raw := marshalJSONForCLI(t, map[string]any{"work_id": work})
	var out bytes.Buffer
	code := runCognitionCloseoutBindingCLIWithInput([]string{
		"begin", "--project-root", root, "--workflow", "sp-quick", "--scope-dir", scope,
		"--input-json", "-", "--format", "json",
	}, strings.NewReader(raw), &out)
	if code != 0 {
		t.Fatalf("bounded Quick directory scope could not begin binding: code=%d, stdout=%s", code, out.String())
	}
	bindingID := requireObject(t, requireObject(t, decodeJSONObject(t, out.Bytes()), "data"), "binding")["binding_id"].(string)
	binding, err := loadCloseoutBinding(root, bindingID)
	if err != nil {
		t.Fatal(err)
	}
	for _, refs := range []map[string]string{binding.Source, binding.Dependencies} {
		if refs["src"] != "directory" || !strings.HasPrefix(refs["src/nested/b.go"], "file:") || refs["src/**"] != "" {
			t.Fatalf("declared subtree not captured as real paths: %#v", refs)
		}
	}
	if !equalCloseoutPaths(binding.OwnedDelta, []string{"src/a.go", "src/nested/b.go"}) {
		t.Fatalf("bounded source delta lost: %#v", binding.OwnedDelta)
	}
	binding = r3Seal(t, root, binding)
	if err := r3Check(root, binding); err != nil {
		t.Fatal(err)
	}
	mustWriteScriptDomainTest(t, filepath.Join(root, "src", "nested", "b.go"), "changed after seal\n")
	if err := r3Check(root, binding); err == nil {
		t.Fatal("nested source changed without invalidating proof")
	}
}

func TestIssue173BindingRefusesLiteralWildcardWorkClaim(t *testing.T) {
	root, scope, guard := r3BindingFixture(t, "fast", "screenshots/**")
	work := stringValue(guard["work_id"])
	// Older/manual Work may have persisted a raw wildcard. The Work Board's
	// literal PathKey does not confer recursive ownership of its parent.
	mustWriteScriptDomainTest(t, filepath.Join(root, "screenshots", "fixture.png"), "fixture")
	var out bytes.Buffer
	raw := marshalJSONForCLI(t, map[string]any{"work_id": work})
	code := runCognitionCloseoutBindingCLIWithInput([]string{
		"begin", "--project-root", root, "--workflow", "sp-fast", "--scope-dir", scope,
		"--input-json", "-", "--format", "json",
	}, strings.NewReader(raw), &out)
	if code == 0 || !strings.Contains(out.String(), "exact directory") || !strings.Contains(out.String(), "screenshots/**") {
		t.Fatalf("literal Work wildcard lacks actionable refusal: code=%d stdout=%s", code, out.String())
	}
	entries, _ := os.ReadDir(closeoutBindingDir(root))
	if len(entries) != 0 {
		t.Fatal("invalid native scope created a binding")
	}
	// Recover via the actual guard rather than pretending the literal star
	// had directory-wide authority. The old Work record remains present.
	guardExecutionCLI(t, root, guard, executionOverviewCLI(t, root, work), []string{"screenshots"}, nil)
	out.Reset()
	code = runCognitionCloseoutBindingCLIWithInput([]string{
		"begin", "--project-root", root, "--workflow", "sp-fast", "--scope-dir", scope,
		"--input-json", "-", "--format", "json",
	}, strings.NewReader(raw), &out)
	if code != 0 {
		t.Fatalf("real bounded guard did not recover legacy claim: code=%d stdout=%s", code, out.String())
	}
	bindingID := requireObject(t, requireObject(t, decodeJSONObject(t, out.Bytes()), "data"), "binding")["binding_id"].(string)
	binding, err := loadCloseoutBinding(root, bindingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := binding.Source["screenshots/**"]; exists || !strings.HasPrefix(binding.Source["screenshots/fixture.png"], "file:") {
		t.Fatalf("literal wildcard replaced actual claimed source: %#v", binding.Source)
	}
	binding = r3Seal(t, root, binding)
	if err := r3Check(root, binding); err != nil {
		t.Fatal(err)
	}
}
