package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
)

func TestQuickSharedIndexDoesNotBlockIndependentRecoveryWork(t *testing.T) {
	root, workspace, id := newUnboundQuickOptimizationFixture(t)
	const oldID, oldActivity = "260913", "quick-legacy-interrupted"
	const oldProduct, newProduct = "src/legacy.go", "src/a.go"
	const oldScope = ".planning/quick/260913-fixture"
	oldWorkspace := filepath.Join(root, filepath.FromSlash(oldScope))
	indexPath := filepath.Join(root, filepath.FromSlash(quickDerivedIndexRef))
	writeQuickCoordinationFixture(t, root, oldID, "Old quick", "ready", []string{oldProduct})
	oldStatusPath := filepath.Join(oldWorkspace, "STATUS.md")
	mustWriteScriptDomainTest(t, oldStatusPath, string(readQuickIndex164Fixture(t, oldStatusPath))+`
## Understanding Checkpoint

Confirmed before interruption.

## Execution

Q1 not yet run.

## Summary Pointer

changed_code_paths: []
project_cognition_refresh:
  status: not-needed
  evidence: []
`)
	mustWriteScriptDomainTest(t, filepath.Join(root, filepath.FromSlash(oldProduct)), "package fixture\n")
	mustWriteScriptDomainTest(t, filepath.Join(root, filepath.FromSlash(newProduct)), "package fixture\n")
	r3SeedGraph(t, root, []string{oldProduct, newProduct})
	writeTaskRuntimeFixture(t, filepath.Join(root, ".specify", "integration.json"), map[string]any{"integration": "codex"})
	quickIndex164Command(t, root, "list", "--all")
	gitRun(t, root, "config", "user.name", "Quick index fixture")
	gitRun(t, root, "config", "user.email", "quick-index@example.invalid")
	gitRun(t, root, "config", "commit.gpgsign", "false")
	gitRun(t, root, "add", "src", ".planning")
	gitRun(t, root, "commit", "-m", "seed both Quick workspaces")

	ctx := context.Background()
	// Seed the registered claim via the Work owner so that the old intent is
	// present even when the current CLI no longer claims this shared path.
	legacy := seedLegacyQuickIndexClaim(t, root, oldID, oldActivity, []string{oldProduct, oldScope, quickDerivedIndexRef})
	t.Setenv("SPECIFY_WORK_ID", legacy.Work.WorkID)
	t.Setenv("SPECIFY_WORK_FENCE", executionJSONNumberString(legacy.Work.Fence))
	quickIndex164Command(t, root, "item-start", oldID, "--item", "Q1")
	mustWriteScriptDomainTest(t, filepath.Join(root, filepath.FromSlash(oldProduct)), "package fixture\n// preserved unfinished change\n")
	oldConfirmation := readQuickIndex164Fixture(t, filepath.Join(oldWorkspace, quickConfirmationFileName))
	oldStatus := readQuickIndex164Fixture(t, filepath.Join(oldWorkspace, "STATUS.md"))
	oldSource := readQuickIndex164Fixture(t, filepath.Join(root, filepath.FromSlash(oldProduct)))
	store, err := runcontrol.OpenForRepository(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.ReconcileRepositoryWork(ctx, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	before, err := store.GetExecutionActivity(ctx, oldActivity)
	if err != nil {
		t.Fatal(err)
	}
	if before.Work.Status != runcontrol.WorkInterrupted || !before.Work.RecoveryHold || !slices.ContainsFunc(before.WriteIntents, func(intent runcontrol.WriteIntent) bool {
		return intent.Status == runcontrol.WriteIntentRecovery && intent.Path == quickDerivedIndexRef
	}) {
		t.Fatalf("legacy work did not keep its recovery-held index claim: %+v", before)
	}

	scope := projectRelativeSlash(root, workspace)
	legacyArguments := []string{newProduct, scope, quickDerivedIndexRef, ".specify/project-cognition"}
	reg := announceExecutionCLI(t, root, "quick-new-independent", "quick", id, "", legacyArguments, nil)
	reg = quickIndex164Checkpoint(t, root, reg, "selected")
	workID := stringValue(reg["work_id"])
	overview := executionOverviewCLI(t, root, workID)
	quickCoordinationObjectByField(t, requireObjectSlice(t, overview, "signals"), "code", "work_recovery_hold")
	guarded := guardExecutionCLI(t, root, reg, overview, legacyArguments, nil)
	if slices.Contains(anyStringSlice(guarded["write_scope"]), quickDerivedIndexRef) {
		t.Fatalf("new Work acquired exclusive scope on its shared index: %#v", guarded)
	}
	// A shape-valid hand edit must not borrow the shared index exemption.
	// Use the stable registered Work to exercise a second guard without
	// interfering with the primary fresh-guard reproduction above.
	priorIndex := readQuickIndex164Fixture(t, indexPath)
	tampered := corruptQuickIndex164(t, indexPath)
	code, blocked := quickIndex164Guard(t, root, guarded, executionOverviewCLI(t, root, workID), legacyArguments)
	rebuild := requireQuickIndex164Block(t, code, blocked, tampered)
	staleRebuild := slices.Clone(rebuild)
	staleRebuild[4] = fileContentSHA256(priorIndex)
	code, blocked = invokeCoordinationCLI(t, staleRebuild[1:]...)
	refresh := anyStringSlice(blocked["next_argv"])
	if code != 10 || len(refresh) < 3 || !slices.Equal(refresh, anyStringSlice(blocked["show_argv"])) ||
		!slices.Equal(refresh[1:3], []string{"artifact", "show"}) || requireObject(t, blocked, "data")["actual_digest"] != fileContentSHA256(tampered) {
		t.Fatalf("stale rebuild must re-inspect the index, not retry the write: %#v", blocked)
	}
	if code, result := proactiveRun(t, refresh[1:]); code != 0 {
		t.Fatal(result)
	}
	if !bytes.Equal(tampered, readQuickIndex164Fixture(t, indexPath)) {
		t.Fatal("a refused rebuild changed the index")
	}
	rebuildQuickIndex164(t, rebuild)

	t.Setenv("SPECIFY_WORK_ID", workID)
	t.Setenv("SPECIFY_WORK_FENCE", executionJSONNumberString(guarded["fence"]))
	quickIndex164Command(t, root, "item-start", id, "--item", "Q1")
	mustWriteScriptDomainTest(t, filepath.Join(root, filepath.FromSlash(newProduct)), "package fixture\n// independent accepted change\n")
	result := map[string]any{
		"task_id": "Q1", "status": "success", "summary": "accepted source",
		"cognition_delta":    workerDeltaFixture("Q1", "accepted source", []string{newProduct}),
		"validation_results": []any{map[string]any{"command": "read back source", "status": "passed"}},
	}
	if code, got := runResultInProject(t, root, []string{"submit", "--command", "quick", "--workspace", workspace, "--lane-id", "Q1", "--result-json", marshalJSONForCLI(t, result)}); code != 0 {
		t.Fatal(got)
	}
	quickIndex164Command(t, root, "item-accept", id, "--item", "Q1", "--evidence", "read back source")
	proof := r3Seal(t, root, r3Begin(t, root, scope, "quick", workID, nil, nil))
	applyQuickIndex164Closeout(t, root, proof)
	closeArgs := []string{"quick", "close", id, "resolved", "--project-root", root, "--format", "json"}
	newStatusPath := filepath.Join(workspace, "STATUS.md")
	statusBefore := readQuickIndex164Fixture(t, newStatusPath)
	tampered = corruptQuickIndex164(t, indexPath)
	code, blocked = invokeCoordinationCLI(t, closeArgs...)
	rebuild = requireQuickIndex164Block(t, code, blocked, tampered)
	if !bytes.Equal(statusBefore, readQuickIndex164Fixture(t, newStatusPath)) || !bytes.Equal(tampered, readQuickIndex164Fixture(t, indexPath)) {
		t.Fatal("a blocked close changed STATUS.md or the unverified index")
	}
	rebuildQuickIndex164(t, rebuild)
	quickIndex164Command(t, root, "close", id, "resolved")
	code, shown := invokeCoordinationCLI(t, "execution", "show", stringValue(reg["activity_id"]), "--project-root", root, "--format", "json")
	if code != 0 {
		t.Fatalf("show independent execution: %d %#v", code, shown)
	}
	reg = requireObject(t, requireObject(t, shown, "data"), "execution_activity")
	completionArgs := []string{"execution", "complete", stringValue(reg["activity_id"]),
		"--project-root", root, "--expected-revision", executionJSONNumberString(reg["work_revision"]), "--fence", executionJSONNumberString(reg["fence"]),
		"--validation-json", `[{"command":"read back source","result":"passed"}]`, "--reason", "finish independent Quick", "--format", "json"}
	tampered = corruptQuickIndex164(t, indexPath)
	code, blocked = invokeCoordinationCLI(t, completionArgs...)
	rebuildQuickIndex164(t, requireQuickIndex164Block(t, code, blocked, tampered))
	// A good working file must not hide a different, unchecked Git blob.
	verified := readQuickIndex164Fixture(t, indexPath)
	corruptQuickIndex164(t, indexPath)
	gitRun(t, root, "add", "--", quickDerivedIndexRef)
	mustWriteScriptDomainTest(t, indexPath, string(verified))
	code, blocked = invokeCoordinationCLI(t, completionArgs...)
	if code != ExitCodeForStatus("blocked") {
		t.Fatalf("unverified staged Quick index was not blocked: %d %#v", code, blocked)
	}
	indexBlock := quickCoordinationObjectByField(t, requireObjectSlice(t, blocked, "blockers"), "code", "quick_index_unverified")
	if indexBlock["path"] != quickDerivedIndexRef || !slices.Contains(anyStringSlice(blocked["show_argv"]), "--cached") {
		t.Fatalf("missing exact Git diagnostic for a staged index: %#v", blocked)
	}
	gitRun(t, root, "restore", "--staged", "--", quickDerivedIndexRef)
	code, completed := invokeCoordinationCLI(t, completionArgs...)
	if code != 0 || completed["status"] != "ok" {
		t.Fatalf("complete independent Quick: %d %#v", code, completed)
	}
	changed := anyStringSlice(requireObject(t, requireObject(t, completed, "data"), "execution_completion")["actual_changed_paths"])
	if !slices.Contains(changed, newProduct) || slices.Contains(changed, oldProduct) {
		t.Fatalf("completion confused old and current product deltas: %v", changed)
	}
	pin := requireObject(t, requireObject(t, completed, "data"), "verified_quick_index")
	if pin["path"] != quickDerivedIndexRef || pin["sha256"] != fileContentSHA256(verified) {
		t.Fatalf("completion did not pin the runtime-owned bytes: %#v", pin)
	}
	index := decodeJSONObject(t, readQuickIndex164Fixture(t, indexPath))
	rows := requireObjectSlice(t, index, "tasks")
	oldFrontmatter, _ := parseFrontmatter(string(oldStatus))
	if len(rows) != 2 || quickCoordinationObjectByField(t, rows, "id", oldID)["status"] != oldFrontmatter["status"] || quickCoordinationObjectByField(t, rows, "id", id)["status"] != "resolved" {
		t.Fatalf("index did not retain both task rows: %#v", rows)
	}
	after, err := store.GetExecutionActivity(ctx, oldActivity)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("independent completion rewrote older Work or its intent receipts: before=%+v after=%+v err=%v", before, after, err)
	}
	for path, want := range map[string][]byte{
		filepath.Join(oldWorkspace, quickConfirmationFileName): oldConfirmation,
		filepath.Join(oldWorkspace, "STATUS.md"):               oldStatus,
		filepath.Join(root, filepath.FromSlash(oldProduct)):    oldSource,
	} {
		if got := readQuickIndex164Fixture(t, path); string(got) != string(want) {
			t.Fatalf("independent completion rewrote recovery-owned %s", path)
		}
	}

	overlap := []string{oldProduct, quickDerivedIndexRef}
	reg = announceExecutionCLI(t, root, "quick-overlap-recovery", "quick", "260915", "", overlap, nil)
	reg = quickIndex164Checkpoint(t, root, reg, "selected")
	overview = executionOverviewCLI(t, root, stringValue(reg["work_id"]))
	code, blocked = quickIndex164Guard(t, root, reg, overview, overlap)
	if code == 0 || blocked["status"] != "blocked" {
		t.Fatalf("real product overlap was not blocked: %d %#v", code, blocked)
	}
	quickCoordinationObjectByField(t, requireObjectSlice(t, blocked, "blockers"), "code", "write_scope_conflict")
	code, resumed := invokeCoordinationCLI(t, "work", "resume", before.Work.WorkID, "--project-root", root,
		"--expected-revision", executionJSONNumberString(before.Work.Revision), "--agent-id", "old-agent-resumed", "--adapter-id", "codex", "--lease-seconds", "1800", "--format", "json")
	if code != 0 || requireObject(t, requireObject(t, resumed, "data"), "work")["status"] != "active" {
		t.Fatalf("older Work could not resume with its preserved revision: %d %#v", code, resumed)
	}
}

func TestQuickSharedIndexMigratesVerifiedLegacyAndRepairsStaleLegacyRows(t *testing.T) {
	root := initCoordinationCLIRepository(t)
	const old, added = "260916", "260917"
	writeQuickCoordinationFixture(t, root, old, "Old task", "gathering", nil)
	args := []string{"quick", "list", "--all", "--project-root", root, "--format", "json"}
	if code, payload := invokeCoordinationCLI(t, args...); code != 0 {
		t.Fatalf("write initial runtime index: %d %#v", code, payload)
	}
	indexPath := filepath.Join(root, filepath.FromSlash(quickDerivedIndexRef))
	proofPath := filepath.Join(root, filepath.FromSlash(quickIndexProofRef))
	legacy := readQuickIndex164Fixture(t, indexPath)
	if err := os.Remove(proofPath); err != nil {
		t.Fatal(err)
	}
	reg := announceExecutionCLI(t, root, "quick-legacy-index-adoption", "quick", old, "", []string{"src/old.go", quickDerivedIndexRef}, nil)
	reg = quickIndex164Checkpoint(t, root, reg, "selected")
	guardExecutionCLI(t, root, reg, executionOverviewCLI(t, root, stringValue(reg["work_id"])), []string{"src/old.go", quickDerivedIndexRef}, nil)
	if !bytes.Equal(legacy, readQuickIndex164Fixture(t, indexPath)) {
		t.Fatal("guard did not adopt the matching legacy index in place")
	}
	if err := os.Remove(proofPath); err != nil {
		t.Fatal(err)
	}
	// With no runtime proof, a previously valid index may be stale relative
	// to STATUS.md. Reporting it is safe; assuming it is current is not.
	writeQuickCoordinationFixture(t, root, added, "New task", "gathering", nil)
	code, payload := invokeCoordinationCLI(t, args...)
	rebuildQuickIndex164(t, requireQuickIndex164Block(t, code, payload, legacy))
	rows := requireObjectSlice(t, decodeJSONObject(t, readQuickIndex164Fixture(t, indexPath)), "tasks")
	if len(rows) != 2 {
		t.Fatalf("rebuild from canonical STATUS.md did not restore both task rows: %#v", rows)
	}
	quickCoordinationObjectByField(t, rows, "id", old)
	quickCoordinationObjectByField(t, rows, "id", added)
}

func TestQuickSharedIndexConcurrentCloseRetainsBothRows(t *testing.T) {
	root := t.TempDir()
	const first, second = "260918", "260919"
	writeQuickCoordinationFixture(t, root, first, "First task", "gathering", nil)
	writeQuickCoordinationFixture(t, root, second, "Second task", "gathering", nil)
	indexRoot := quickService{projectRoot: root}
	if _, err := indexRoot.refreshIndex(); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, id := range []string{first, second} {
		go func(id string) {
			_, err := indexRoot.run("close", id, "blocked", false, "")
			results <- err
		}(id)
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	indexPath := filepath.Join(root, filepath.FromSlash(quickDerivedIndexRef))
	rows := requireObjectSlice(t, decodeJSONObject(t, readQuickIndex164Fixture(t, indexPath)), "tasks")
	if len(rows) != 2 || quickCoordinationObjectByField(t, rows, "id", first)["status"] != "blocked" ||
		quickCoordinationObjectByField(t, rows, "id", second)["status"] != "blocked" {
		t.Fatalf("concurrent closes lost a Quick row or status: %#v", rows)
	}
}

func seedLegacyQuickIndexClaim(t *testing.T, root, id, activity string, paths []string) runcontrol.GuardedExecution {
	t.Helper()
	ctx := context.Background()
	store, err := runcontrol.OpenForRepository(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	baseline, err := runcontrol.CaptureWorkspaceBaseline(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	baselineJSON, err := runcontrol.EncodeWorkspaceBaseline(baseline)
	if err != nil {
		t.Fatal(err)
	}
	intents := make([]runcontrol.WriteIntentSpec, 0, len(paths))
	for _, path := range paths {
		intents = append(intents, runcontrol.WriteIntentSpec{Path: path, Operation: runcontrol.WriteModify, Reason: "legacy Quick scope", Confidence: runcontrol.IntentCandidate})
	}
	reg, err := store.AnnounceExecution(ctx, runcontrol.AnnounceExecutionParams{
		ActivityID: activity, Workflow: runcontrol.ExecutionWorkflowQuick, SubjectID: id, Summary: "old Quick",
		AgentID: "old-agent", AdapterID: "codex", WorkspaceRoot: root, BaseCommit: baseline.HeadCommit,
		LeaseUntil: time.Now().UTC().Add(30 * time.Minute), BaselineJSON: baselineJSON, NextAction: "finish old Quick", PlannedWriteIntents: intents,
	})
	if err != nil {
		t.Fatal(err)
	}
	overview := executionOverviewCLI(t, root, reg.Work.WorkID)
	for i := range intents {
		intents[i].Confidence = runcontrol.IntentConfirmed
	}
	claim, err := store.GuardExecution(ctx, runcontrol.GuardExecutionParams{
		ActivityID: activity, ExpectedWorkRevision: reg.Work.Revision, Fence: reg.Work.Fence,
		ExpectedCoordinationRevision: executionInt64(overview["coordination_revision"]), OverviewSHA256: stringValue(overview["snapshot_sha256"]),
		WriteIntents: intents, Reason: "old Quick begins",
	})
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func quickIndex164Command(t *testing.T, root string, args ...string) Envelope {
	t.Helper()
	env := runScriptDomainEnvelope(t, runQuick, append([]string{"--project-root", root}, args...))
	if env.Status != "ok" {
		t.Fatalf("quick %v: %+v", args, env)
	}
	return env
}

func quickIndex164Checkpoint(t *testing.T, root string, reg map[string]any, phase string) map[string]any {
	t.Helper()
	code, payload := invokeCoordinationCLI(t, "execution", "checkpoint", stringValue(reg["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(reg["work_revision"]), "--fence", executionJSONNumberString(reg["fence"]),
		"--phase", phase, "--next-action", "continue Quick", "--lease-seconds", "1800", "--format", "json")
	if code != 0 || payload["status"] != "ok" {
		t.Fatalf("checkpoint Quick %s: %d %#v", phase, code, payload)
	}
	return requireObject(t, requireObject(t, payload, "data"), "execution_activity")
}

func quickIndex164Guard(t *testing.T, root string, reg, overview map[string]any, scope []string) (int, map[string]any) {
	t.Helper()
	return invokeCoordinationCLI(t, "execution", "guard", stringValue(reg["activity_id"]), "--project-root", root,
		"--expected-revision", executionJSONNumberString(reg["work_revision"]), "--fence", executionJSONNumberString(reg["fence"]),
		"--expected-overview-revision", executionJSONNumberString(overview["coordination_revision"]), "--expected-overview-sha256", stringValue(overview["snapshot_sha256"]),
		"--write-scope-json", marshalWorkBoardCLIJSON(t, scope), "--reason", "start guarded Quick", "--format", "json")
}

func readQuickIndex164Fixture(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func corruptQuickIndex164(t *testing.T, path string) []byte {
	t.Helper()
	payload := decodeJSONObject(t, readQuickIndex164Fixture(t, path))
	items := requireObjectSlice(t, payload, "tasks")
	items[0]["title"] = "manual index edit"
	if err := writeScriptJSONFile(path, payload); err != nil {
		t.Fatal(err)
	}
	return readQuickIndex164Fixture(t, path)
}

func requireQuickIndex164Block(t *testing.T, code int, payload map[string]any, modified []byte) []string {
	t.Helper()
	if code != 10 || payload["status"] != "blocked" {
		t.Fatalf("unverified index not blocked: %d %#v", code, payload)
	}
	blocker := quickCoordinationObjectByField(t, requireObjectSlice(t, payload, "blockers"), "code", "quick_index_unverified")
	digest := fileContentSHA256(modified)
	if blocker["path"] != quickDerivedIndexRef || blocker["owner"] != "specify-runtime quick" || blocker["observed_sha256"] != digest {
		t.Fatalf("index blocker lacks exact owner, path, or observed bytes: %#v", blocker)
	}
	argv := requireStringArray(t, payload, "next_argv")
	if len(argv) < 5 || !slices.Equal(argv[1:5], []string{"quick", "rebuild-index", "--expected-index-sha256", digest}) {
		t.Fatalf("expected digest-bound rebuild command: %#v", argv)
	}
	return argv
}

func rebuildQuickIndex164(t *testing.T, argv []string) {
	t.Helper()
	if code, payload := invokeCoordinationCLI(t, argv[1:]...); code != 0 || payload["status"] != "ok" {
		t.Fatalf("advertised Quick recovery failed: %d %#v", code, payload)
	}
}

func applyQuickIndex164Closeout(t *testing.T, root string, proof closeoutBinding) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"workflow": proof.Workflow, "reason": "finalize independent Quick", "changed_paths": proof.OwnedDelta, "scope_paths": proof.OwnedDelta,
		"boundary":     map[string]any{"scope_mode": "explicit", "workflow_owned_paths": proof.OwnedDelta},
		"verification": []map[string]string{{"command": "read back source", "result": "passed"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := runCognitionCloseoutApplyCLIWithInput([]string{"--project-root", root, "--workflow", "quick", "--scope-dir", proof.Scope, "--payload-json", "-", "--binding-id", proof.ID}, strings.NewReader(string(raw)), &out)
	var payload Envelope
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode Quick closeout: %v: %s", err, &out)
	}
	if code != 0 || payload.Status != "ok" || payload.Data["allowed_close"] != true {
		t.Fatalf("apply independent Quick closeout: %d %+v", code, payload)
	}
}
