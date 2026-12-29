package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReviewPrepareRestartStaleArchivesExactState(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "106-review-restart")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "106-review-restart", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	args := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(args, &out); code != 0 {
		t.Fatalf("initial prepare exit = %d output = %s", code, out.String())
	}
	statePath := filepath.Join(featureDir, reviewStateFilename)
	stale := readReviewAcceptJSON(t, statePath)
	stale["source"].(map[string]any)["workflow_revision"] = 3
	mustWriteReviewAcceptJSON(t, statePath, stale)
	previousRaw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	previousDigest := fmt.Sprintf("%x", sha256.Sum256(previousRaw))

	out.Reset()
	if code := runReview(args, &out); code != 10 {
		t.Fatalf("stale prepare without restart exit = %d output = %s", code, out.String())
	}
	afterBlocked, _ := os.ReadFile(statePath)
	if !bytes.Equal(afterBlocked, previousRaw) {
		t.Fatal("blocked stale prepare changed review-state.json")
	}

	out.Reset()
	restartArgs := append(append([]string{}, args...), "--restart-stale")
	if code := runReview(restartArgs, &out); code != 0 {
		t.Fatalf("restart stale exit = %d output = %s", code, out.String())
	}
	restarted := readReviewAcceptEnvelope(t, out.Bytes())
	if restarted.Data["archived_review_state_ref"] != "review-history/review-state-"+previousDigest+".json" {
		t.Fatalf("restart archive ref = %#v", restarted.Data["archived_review_state_ref"])
	}
	archived, err := os.ReadFile(filepath.Join(featureDir, "review-history", "review-state-"+previousDigest+".json"))
	if err != nil || !bytes.Equal(archived, previousRaw) {
		t.Fatalf("archived state mismatch: err=%v", err)
	}
	state := readReviewAcceptJSON(t, statePath)
	source := state["source"].(map[string]any)
	if int(source["review_cycle"].(float64)) != 2 || source["previous_review_state_sha256"] != previousDigest || source["restart_reason"] != "stale-review-restart" {
		t.Fatalf("restarted source = %#v", source)
	}
}

func TestReviewPrepareRejectsNonCanonicalImplementationHandoff(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "108-review-handoff-contract")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "108-review-handoff-contract", 4, "review", "active", nil)
	handoff := reviewAcceptHandoffFixture(projectRoot, featureDir, 4)
	handoff["implementation_fingerprint"] = "not-a-sha256"
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), handoff)

	var out bytes.Buffer
	args := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(args, &out); code != 10 {
		t.Fatalf("invalid handoff exit = %d output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "implementation handoff contract is invalid") {
		t.Fatalf("invalid handoff output = %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(featureDir, reviewStateFilename)); !os.IsNotExist(err) {
		t.Fatalf("invalid handoff created review state: %v", err)
	}

	handoff = reviewAcceptHandoffFixture(projectRoot, featureDir, 4)
	delete(handoff, "official_entrypoints")
	handoff["entrypoints"] = []any{"legacy-web"}
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), handoff)
	out.Reset()
	if code := runReview(args, &out); code != 10 {
		t.Fatalf("legacy handoff exit = %d output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "legacy field entrypoints") {
		t.Fatalf("legacy handoff output = %s", out.String())
	}
}

func TestReviewPrepareSucceedsFromCanonicalImplementationHandoff(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "111-review-prepare-success")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "111-review-prepare-success", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	writeTextFile(t, filepath.Join(projectRoot, "src", "product.txt"), "before review\n")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))
	writeTextFile(t, filepath.Join(featureDir, "workflow-state.md"), "# Review transition projection\n")
	writeTextFile(t, filepath.Join(projectRoot, ".specify", "memory", "project-rules.md"), "# cognition closeout\n")
	writeTextFile(t, filepath.Join(projectRoot, ".specify", "features", "999-unrelated", "notes.md"), "unrelated feature drift\n")

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	prepared := readReviewAcceptEnvelope(t, out.Bytes())
	if prepared.Status != "ok" {
		t.Fatalf("prepare = %#v", prepared)
	}
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	source := state["source"].(map[string]any)
	if source["implementation_fingerprint"] != sourceTreeFingerprint(projectRoot, featureDir) {
		t.Fatalf("prepared source fingerprint = %#v", source)
	}
}

func TestReviewPrepareRestartStaleReconcilesReviewOwnedProductRepairAndContinues(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "112-review-reconcile-after-repair")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "112-review-reconcile-after-repair", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before review repair\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	prepareArgs := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(prepareArgs, &out); code != 0 {
		t.Fatalf("initial prepare exit = %d output = %s", code, out.String())
	}

	authorizeReviewAcceptRepair(t, featureDir, "src/product.txt")
	writeTextFile(t, productPath, "after review-owned repair\n")
	expectedFingerprint := sourceTreeFingerprint(projectRoot, featureDir)
	out.Reset()
	if code := runReview(append(append([]string{}, prepareArgs...), "--restart-stale"), &out); code != 0 {
		t.Fatalf("restart-stale should reconcile review-owned repair: exit=%d output=%s", code, out.String())
	}
	restarted := readReviewAcceptEnvelope(t, out.Bytes())
	if restarted.Status != "ok" {
		t.Fatalf("restart-stale prepare = %#v", restarted)
	}
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	source := state["source"].(map[string]any)
	if source["implementation_fingerprint"] != expectedFingerprint {
		t.Fatalf("reconciled source fingerprint = %#v, want %s", source, expectedFingerprint)
	}
	if int(source["review_cycle"].(float64)) != 2 {
		t.Fatalf("reconciled review cycle = %#v", source)
	}

	bound := bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	target := bound.Data["target"].(map[string]any)
	if target["reviewed_snapshot_sha256"] != expectedFingerprint {
		t.Fatalf("bound target snapshot = %#v, want %s", target, expectedFingerprint)
	}

	out.Reset()
	if code := runReview([]string{"validate", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("validate exit = %d output = %s", code, out.String())
	}
	validated := readReviewAcceptEnvelope(t, out.Bytes())
	if validated.Data["valid"] != true || validated.Data["fresh"] != true || validated.Data["current_fingerprint"] != expectedFingerprint {
		t.Fatalf("reconciled validate = %#v", validated)
	}
}

func TestReviewPrepareRebasesInitialLegacyProductDriftWithoutUserBlocker(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "113-review-reconcile-no-state")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "113-review-reconcile-no-state", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before review prepare\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt")
	handoffPath := filepath.Join(featureDir, implementationHandoffFilename)
	handoff := reviewAcceptHandoffFixture(projectRoot, featureDir, 4)
	handoff["fingerprint_algorithm"] = "git-working-tree-v1"
	mustWriteReviewAcceptJSON(t, handoffPath, handoff)
	originalHandoff, err := os.ReadFile(handoffPath)
	if err != nil {
		t.Fatal(err)
	}
	handoffFingerprint := stringField(handoff, "implementation_fingerprint")
	writeTextFile(t, productPath, "after review-owned repair\n")
	currentFingerprint := sourceTreeFingerprint(projectRoot, featureDir)
	if currentFingerprint == handoffFingerprint {
		t.Fatal("fixture did not create initial implementation drift")
	}
	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("initial Review should rebase legacy drift: exit=%d output=%s", code, out.String())
	}
	prepared := readReviewAcceptEnvelope(t, out.Bytes())
	if prepared.Status != "ok" {
		t.Fatalf("initial Review rebase = %#v", prepared)
	}
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	source := state["source"].(map[string]any)
	if source["implementation_fingerprint"] != currentFingerprint || source["handoff_implementation_fingerprint"] != handoffFingerprint {
		t.Fatalf("initial Review rebase source = %#v", source)
	}
	if source["snapshot_reconciliation"] != "initial-review-rebaseline" || intField(source, "review_cycle") != 1 {
		t.Fatalf("initial Review rebase provenance = %#v", source)
	}
	manifestRef := stringField(source, "implementation_snapshot_manifest_ref")
	if manifestRef == "" || optionalFileSHA256(filepath.Join(featureDir, filepath.FromSlash(manifestRef))) != source["implementation_snapshot_manifest_sha256"] {
		t.Fatalf("initial Review rebase manifest = %#v", source)
	}
	currentHandoff, err := os.ReadFile(handoffPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(currentHandoff, originalHandoff) {
		t.Fatal("initial Review rebase mutated the immutable implementation handoff")
	}
}

func TestReviewPrepareQuarantinesLegacyStateWithoutManifestAndAutoRestarts(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "120-review-legacy-state-rebase")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "120-review-legacy-state-rebase", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before legacy Review drift\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt")
	handoffPath := filepath.Join(featureDir, implementationHandoffFilename)
	mustWriteReviewAcceptJSON(t, handoffPath, reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	prepareArgs := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	var out bytes.Buffer
	if code := runReview(prepareArgs, &out); code != 0 {
		t.Fatalf("initial prepare exit=%d output=%s", code, out.String())
	}
	statePath := filepath.Join(featureDir, reviewStateFilename)
	legacyState := readReviewAcceptJSON(t, statePath)
	legacySource := legacyState["source"].(map[string]any)
	manifestRef := stringField(legacySource, "implementation_snapshot_manifest_ref")
	delete(legacySource, "implementation_snapshot_manifest_ref")
	delete(legacySource, "implementation_snapshot_manifest_sha256")
	mustWriteReviewAcceptJSON(t, statePath, legacyState)
	if err := os.Remove(filepath.Join(featureDir, filepath.FromSlash(manifestRef))); err != nil {
		t.Fatal(err)
	}
	writeTextFile(t, productPath, "after legacy Review drift\n")
	currentFingerprint := sourceTreeFingerprint(projectRoot, featureDir)
	legacyDigest := optionalFileSHA256(statePath)

	out.Reset()
	if code := runReview(prepareArgs, &out); code != 10 {
		t.Fatalf("legacy state should request automatic quarantine restart: exit=%d output=%s", code, out.String())
	}
	recovery := readReviewAcceptEnvelope(t, out.Bytes())
	if recovery.Data["recovery_owner"] != "review" || recovery.Data["recovery_reason"] != "legacy-snapshot-quarantine" {
		t.Fatalf("legacy state recovery metadata = %#v", recovery.Data)
	}
	wantNext := []string{"review", "prepare", "--feature-dir", featureRel, "--expected-revision", "4", "--restart-stale", "--format", "json", "--project-root", projectRoot}
	if len(recovery.NextArgv) < 1 || !equalStringSlices(recovery.NextArgv[1:], wantNext) {
		t.Fatalf("legacy state recovery next argv = %#v, want %#v", recovery.NextArgv, wantNext)
	}
	if legacyDigest == "" || optionalFileSHA256(statePath) != legacyDigest {
		t.Fatal("blocked prepare changed the legacy Review state")
	}

	out.Reset()
	var stderr bytes.Buffer
	if code := Run(recovery.NextArgv[1:], &out, &stderr, "test"); code != 0 {
		t.Fatalf("legacy state quarantine restart exit=%d output=%s stderr=%s", code, out.String(), stderr.String())
	}
	if optionalFileSHA256(filepath.Join(featureDir, "review-history", "review-state-"+legacyDigest+".json")) != legacyDigest {
		t.Fatal("recovery did not archive the original Review state intact")
	}
	restarted := readReviewAcceptJSON(t, statePath)
	source := restarted["source"].(map[string]any)
	if source["implementation_fingerprint"] != currentFingerprint || source["snapshot_reconciliation"] != "legacy-review-rebaseline" {
		t.Fatalf("legacy state quarantine source = %#v", source)
	}
	if source["handoff_implementation_fingerprint"] != stringField(readReviewAcceptJSON(t, handoffPath), "implementation_fingerprint") || intField(source, "review_cycle") != 2 {
		t.Fatalf("legacy state quarantine provenance = %#v", source)
	}
}

func TestReviewPrepareRestartStaleRejectsConcurrentChangeOutsideAcceptedRepair(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "117-review-reconcile-scope")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "117-review-reconcile-scope", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	concurrentPath := filepath.Join(projectRoot, "src", "concurrent.txt")
	writeTextFile(t, productPath, "before review repair\n")
	writeTextFile(t, concurrentPath, "before concurrent edit\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt", "src/concurrent.txt")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	prepareArgs := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(prepareArgs, &out); code != 0 {
		t.Fatalf("initial prepare exit = %d output = %s", code, out.String())
	}
	authorizeReviewAcceptRepair(t, featureDir, "src/product.txt")
	writeTextFile(t, productPath, "after review-owned repair\n")
	writeTextFile(t, concurrentPath, "after concurrent edit\n")

	out.Reset()
	if code := runReview(append(append([]string{}, prepareArgs...), "--restart-stale"), &out); code != 10 {
		t.Fatalf("concurrent drift should block restart: exit=%d output=%s", code, out.String())
	}
	blocked := readReviewAcceptEnvelope(t, out.Bytes())
	if blocked.Data["recovery_owner"] == "review" || !strings.Contains(out.String(), "outside accepted Review fix assignments") {
		t.Fatalf("concurrent drift = %#v", blocked)
	}
}

func TestReviewPrepareRestartStaleRejectsUnboundFixAssignmentArtifacts(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "119-review-reconcile-artifacts")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "119-review-reconcile-artifacts", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before review repair\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	prepareArgs := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(prepareArgs, &out); code != 0 {
		t.Fatalf("initial prepare exit = %d output = %s", code, out.String())
	}
	authorizeReviewAcceptRepair(t, featureDir, "src/product.txt")
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	assignment := state["fix_assignments"].([]any)[0].(map[string]any)
	writeTextFile(t, filepath.Join(featureDir, filepath.FromSlash(stringField(assignment, "result_ref"))), "{\"tampered\":true}\n")
	writeTextFile(t, productPath, "after review-owned repair\n")

	out.Reset()
	if code := runReview(append(append([]string{}, prepareArgs...), "--restart-stale"), &out); code != 10 {
		t.Fatalf("unbound fix artifact should block restart: exit=%d output=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "result artifact is missing, stale") {
		t.Fatalf("unbound fix artifact output = %s", out.String())
	}
}

func TestReviewResumeAuditRoutesSnapshotDriftToAutomaticReconciliation(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "114-review-resume-reconcile")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "114-review-resume-reconcile", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before review repair\n")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	authorizeReviewAcceptRepair(t, featureDir, "src/product.txt")
	writeTextFile(t, productPath, "after review-owned repair\n")

	out.Reset()
	if code := runReview([]string{"resume-audit", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("resume-audit exit = %d output = %s", code, out.String())
	}
	resumed := readReviewAcceptEnvelope(t, out.Bytes())
	wantNext := []string{"review", "prepare", "--feature-dir", featureRel, "--expected-revision", "4", "--restart-stale", "--format", "json", "--project-root", projectRoot}
	if !equalStringSlices(resumed.NextArgv[1:], wantNext) {
		t.Fatalf("resume-audit next argv = %#v, want %#v", resumed.NextArgv, wantNext)
	}
	if resumed.Data["recovery_owner"] != "review" {
		t.Fatalf("resume-audit recovery owner = %#v", resumed.Data)
	}
}

func TestReviewValidateRoutesSnapshotDriftToAutomaticReconciliation(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "116-review-validate-reconcile")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "116-review-validate-reconcile", 4, "review", "active", nil)
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	productPath := filepath.Join(projectRoot, "src", "product.txt")
	writeTextFile(t, productPath, "before review repair\n")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	authorizeReviewAcceptRepair(t, featureDir, "src/product.txt")
	writeTextFile(t, productPath, "after review-owned repair\n")

	out.Reset()
	if code := runReview([]string{"validate", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("validate exit = %d output = %s", code, out.String())
	}
	validated := readReviewAcceptEnvelope(t, out.Bytes())
	wantNext := []string{"review", "prepare", "--feature-dir", featureRel, "--expected-revision", "4", "--restart-stale", "--format", "json", "--project-root", projectRoot}
	if len(validated.NextArgv) < 1 || !equalStringSlices(validated.NextArgv[1:], wantNext) {
		t.Fatalf("validate next argv = %#v, want %#v", validated.NextArgv, wantNext)
	}
	if validated.Data["recovery_owner"] != "review" || validated.Data["recovery_reason"] != "implementation-snapshot-drift" {
		t.Fatalf("validate recovery metadata = %#v", validated.Data)
	}
}

func TestReviewCloseoutRejectsUnitOnlyDeliveryWithoutRealEntrypointProof(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "115-review-unit-only-delivery")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "115-review-unit-only-delivery", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	fingerprint := sourceTreeFingerprint(projectRoot, featureDir)
	started, err := reserveImplementValidationEpoch(projectRoot, featureDir, "review", "delivery", fingerprint, []string{"go test ./..."}, []string{"T001"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := completeImplementValidationEpoch(projectRoot, featureDir, implementValidationFinishRequest{
		RunID: started["run_id"].(string), Status: "passed",
		EvidenceRefs: []string{"implementation-review/validation-evidence/V1.txt"}, Summary: "unit tests passed",
	}); err != nil {
		t.Fatal(err)
	}
	bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	statePath := filepath.Join(featureDir, reviewStateFilename)
	state := readReviewAcceptJSON(t, statePath)
	state["status"] = "approved"
	final := state["final"].(map[string]any)
	final["verdict"] = "pass"
	final["coverage_verdict"] = "pass"
	final["repair_verdict"] = "pass"
	final["integration_verdict"] = "pass"
	final["all_packets_joined"] = true
	mustWriteReviewAcceptJSON(t, statePath, state)

	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 10 {
		t.Fatalf("unit-only closeout exit = %d output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "official real-entrypoint delivery proof") {
		t.Fatalf("unit-only closeout output = %s", out.String())
	}
}

func TestReviewCloseoutRejectsStatusOnlyRealEntrypointClaimWithoutEvidence(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "118-review-status-only-entrypoint")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "118-review-status-only-entrypoint", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	statePath := filepath.Join(featureDir, reviewStateFilename)
	state := readReviewAcceptJSON(t, statePath)
	scenario := findObjectByID(state["scenarios"], "RS-1")
	scenario["evidence"] = []any{}
	state["status"] = "approved"
	final := state["final"].(map[string]any)
	final["verdict"] = "pass"
	final["coverage_verdict"] = "pass"
	final["repair_verdict"] = "pass"
	final["integration_verdict"] = "pass"
	final["all_packets_joined"] = true
	markReviewDeliveryProofPassed(state)
	mustWriteReviewAcceptJSON(t, statePath, state)

	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 10 {
		t.Fatalf("status-only closeout exit = %d output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "missing runtime_diagnostics integrated evidence") {
		t.Fatalf("status-only closeout output = %s", out.String())
	}
}

func TestReviewPrepareRejectsMutationOfFrozenValidationLedgerPrefix(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "109-review-frozen-ledger")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "109-review-frozen-ledger", 2, "implement", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, "task-index.json"), map[string]any{
		"version": 2,
		"status":  "ready",
		"validation_policy": map[string]any{
			"mode": "feature_epochs", "max_epochs": 3, "budget_scope": "implement-review",
			"budget_ref": "implementation-review/validation-runs.json", "heavy_gate_owner": "leader",
		},
	})
	started, err := reserveImplementValidationEpoch(projectRoot, featureDir, "implement", "convergence", "source-a", []string{"go test ./..."}, []string{"T001"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := completeImplementValidationEpoch(projectRoot, featureDir, implementValidationFinishRequest{
		RunID: started["run_id"].(string), Status: "passed",
		EvidenceRefs: []string{"implementation-review/validation-evidence/V1.txt"}, Summary: "convergence passed",
	}); err != nil {
		t.Fatal(err)
	}
	status, err := implementValidationBudgetStatus(projectRoot, featureDir)
	if err != nil {
		t.Fatal(err)
	}
	handoff := reviewAcceptHandoffFixture(projectRoot, featureDir, 4)
	handoff["validation_budget"] = map[string]any{
		"mode": "feature_epochs", "ledger_ref": "implementation-review/validation-runs.json",
		"max_epochs": 3, "used_epochs": status["used_epochs"], "remaining_epochs": status["remaining_epochs"],
		"consumed_runs_sha256": status["runs_sha256"],
	}
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), handoff)

	ledgerPath := filepath.Join(featureDir, "implementation-review", "validation-runs.json")
	ledger := readReviewAcceptJSON(t, ledgerPath)
	gate := ledger["runs"].([]any)[0].(map[string]any)
	attempt := gate["attempts"].([]any)[0].(map[string]any)
	attempt["summary"] = "mutated after freeze"
	gate["summary"] = "mutated after freeze"
	mustWriteReviewAcceptJSON(t, ledgerPath, ledger)
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "109-review-frozen-ledger", 4, "review", "active", nil)

	var out bytes.Buffer
	args := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(args, &out); code != 10 {
		t.Fatalf("mutated frozen ledger exit = %d output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "consumed_runs_sha256") {
		t.Fatalf("mutated frozen ledger output = %s", out.String())
	}
}

func TestReviewPrepareRestartStalePreservesMalformedState(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "107-review-restart-malformed")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "107-review-restart-malformed", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))
	statePath := filepath.Join(featureDir, reviewStateFilename)
	malformed := []byte("{not-json\n")
	if err := os.WriteFile(statePath, malformed, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(args, &out); code != 10 {
		t.Fatalf("malformed prepare without restart exit = %d output = %s", code, out.String())
	}
	if current, _ := os.ReadFile(statePath); !bytes.Equal(current, malformed) {
		t.Fatal("blocked malformed prepare changed review-state.json")
	}

	out.Reset()
	if code := runReview(append(args, "--restart-stale"), &out); code != 0 {
		t.Fatalf("malformed restart exit = %d output = %s", code, out.String())
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(malformed))
	archived, err := os.ReadFile(filepath.Join(featureDir, "review-history", "review-state-"+digest+".json"))
	if err != nil || !bytes.Equal(archived, malformed) {
		t.Fatalf("malformed archive mismatch: err=%v", err)
	}
	state := readReviewAcceptJSON(t, statePath)
	rounds := state["rounds"].([]any)
	if len(rounds) != 1 || strings.TrimSpace(fmt.Sprint(rounds[0].(map[string]any)["restart_error"])) == "" {
		t.Fatalf("malformed restart rounds = %#v", rounds)
	}
}

func TestReviewPrepareValidateAndCloseout(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "101-review")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "101-review", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))
	writeTextFile(t, filepath.Join(featureDir, humanAcceptanceSummaryFilename), "stale summary\n")

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	prepared := readReviewAcceptEnvelope(t, out.Bytes())
	if prepared.Status != "ok" {
		t.Fatalf("prepare = %#v", prepared)
	}
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	if state["status"] != "gathering" || int(state["version"].(float64)) != reviewStateVersion {
		t.Fatalf("prepared state = %#v", state)
	}
	if targets := state["reviewed_runtime_targets"].([]any); len(targets) != 0 {
		t.Fatalf("prepared Review inherited unreviewed runtime targets: %#v", targets)
	}
	if summarySHA := state["final"].(map[string]any)["implementation_summary_sha256"]; summarySHA != "" {
		t.Fatalf("prepared Review inherited stale implementation summary digest: %#v", summarySHA)
	}

	out.Reset()
	if code := runReview([]string{"validate", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("validate exit = %d output = %s", code, out.String())
	}
	validated := readReviewAcceptEnvelope(t, out.Bytes())
	if validated.Data["valid"] != true || validated.Data["fresh"] != true {
		t.Fatalf("validate draft = %#v", validated)
	}

	// Draft validity is not authorization to complete Review.
	statePath := filepath.Join(featureDir, reviewStateFilename)
	beforeDraftClose := optionalFileSHA256(statePath)
	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 10 {
		t.Fatalf("draft closeout must block: exit=%d output=%s", code, out.String())
	}
	if optionalFileSHA256(statePath) != beforeDraftClose {
		t.Fatal("blocked draft closeout rewrote the Review state")
	}
	blocked := readReviewAcceptEnvelope(t, out.Bytes())
	assertCloseoutConclusion(t, blocked, "BLOCKED", "No current terminal Review", "status=approved")
	if hook := validateHookArtifactSemantics(projectRoot, featureDir, featureRel, "review"); hook.Status == "ok" {
		t.Fatalf("draft Review bypassed terminal workflow artifact gate: %#v", hook)
	}

	bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	state = readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	state["status"] = "approved"
	final := state["final"].(map[string]any)
	final["verdict"] = "pass"
	final["coverage_verdict"] = "pass"
	final["repair_verdict"] = "pass"
	final["integration_verdict"] = "pass"
	final["all_packets_joined"] = true
	markReviewDeliveryProofPassed(state)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename), state)

	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("closeout exit = %d output = %s", code, out.String())
	}
	closed := readReviewAcceptEnvelope(t, out.Bytes())
	if closed.Status != "ok" || !equalStringSlices(closed.NextArgv[1:], []string{"workflow", "complete-stage", "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json", "--project-root", projectRoot}) {
		t.Fatalf("closeout = %#v", closed)
	}
	assertCloseoutConclusion(t, closed, "PASS", "RS-1", "Human Acceptance")
	assertCloseoutConclusion(t, closed, "PASS", "review-evidence/runtime-ready-RS-1.json", "stage-completion is still pending")
}

func TestReviewPrepareUpgradesPreExceptionV2StateInPlace(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "104-review-upgrade")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "104-review-upgrade", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))

	var out bytes.Buffer
	args := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}
	if code := runReview(args, &out); code != 0 {
		t.Fatalf("initial prepare exit = %d output = %s", code, out.String())
	}
	statePath := filepath.Join(featureDir, reviewStateFilename)
	legacy := readReviewAcceptJSON(t, statePath)
	delete(legacy, "review_exceptions")
	delete(legacy["final"].(map[string]any), "review_exceptions_sha256")
	delete(legacy["source"].(map[string]any), "review_cycle_id")
	mustWriteReviewAcceptJSON(t, statePath, legacy)

	out.Reset()
	if code := runReview(args, &out); code != 0 {
		t.Fatalf("resume prepare exit = %d output = %s", code, out.String())
	}
	upgraded := readReviewAcceptJSON(t, statePath)
	if !reflect.DeepEqual(upgraded["review_exceptions"], []any{}) {
		t.Fatalf("review_exceptions = %#v", upgraded["review_exceptions"])
	}
	final := upgraded["final"].(map[string]any)
	wantDigest := reviewExceptionsSHA256([]any{})
	if final["review_exceptions_sha256"] != wantDigest {
		t.Fatalf("review_exceptions_sha256 = %v, want %s", final["review_exceptions_sha256"], wantDigest)
	}
	upgradedSource := upgraded["source"].(map[string]any)
	wantCycleID := reviewCycleID(4, fmt.Sprint(upgradedSource["implementation_handoff_sha256"]), 1, "", "", "")
	if upgradedSource["review_cycle_id"] != wantCycleID {
		t.Fatalf("review_cycle_id = %v, want %s", upgradedSource["review_cycle_id"], wantCycleID)
	}
	legacySource := cloneAny(legacy["source"]).(map[string]any)
	legacySource["review_cycle_id"] = wantCycleID
	if !reflect.DeepEqual(upgraded["source"], legacySource) || !reflect.DeepEqual(upgraded["scenarios"], legacy["scenarios"]) {
		t.Fatal("compatibility upgrade changed existing Review evidence")
	}
}

func TestReviewFingerprintTracksProductButIgnoresReviewEvidence(t *testing.T) {
	projectRoot, featureDir, _ := newReviewAcceptWorkflowFeature(t, "105-review-fingerprint")
	mustMkdir(t, filepath.Join(projectRoot, "src"))
	writeTextFile(t, filepath.Join(projectRoot, "src", "product.txt"), "before\n")
	declareReviewAcceptImplementationPaths(t, featureDir, "src/product.txt")
	before := sourceTreeFingerprint(projectRoot, featureDir)

	mustMkdir(t, filepath.Join(featureDir, "review-evidence"))
	writeTextFile(t, filepath.Join(featureDir, "review-evidence", "diagnostic.json"), "{}\n")
	if afterEvidence := sourceTreeFingerprint(projectRoot, featureDir); afterEvidence != before {
		t.Fatalf("Review-owned evidence changed implementation fingerprint: %s != %s", afterEvidence, before)
	}

	writeTextFile(t, filepath.Join(projectRoot, "src", "product.txt"), "after repair\n")
	if afterProduct := sourceTreeFingerprint(projectRoot, featureDir); afterProduct == before {
		t.Fatal("product repair did not change implementation fingerprint")
	}
}

func TestReviewTargetBindOwnsIdentityAndRejectsDerivedOrExcludedInputs(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "110-review-target-bind")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "110-review-target-bind", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), reviewAcceptHandoffFixture(projectRoot, featureDir, 4))
	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}

	bound := bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	target := bound.Data["target"].(map[string]any)
	identityRef := target["identity_evidence_ref"].(string)
	identity := readReviewAcceptJSON(t, filepath.Join(featureDir, filepath.FromSlash(identityRef)))
	if !reflect.DeepEqual(identity, cloneAny(reviewRuntimeIdentityClaim(target))) {
		t.Fatalf("identity claim = %#v, want %#v", identity, cloneAny(reviewRuntimeIdentityClaim(target)))
	}
	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	final := state["final"].(map[string]any)
	if final["reviewed_snapshot_sha256"] != sourceTreeFingerprint(projectRoot, featureDir) || final["runtime_targets_sha256"] != reviewRuntimeTargetsSHA256(state["reviewed_runtime_targets"].([]any)) {
		t.Fatalf("runtime-derived final target bindings = %#v", final)
	}

	before, err := os.ReadFile(filepath.Join(featureDir, reviewStateFilename))
	if err != nil {
		t.Fatal(err)
	}
	invalid := map[string]any{
		"id": "RT-RS-1", "mode": "source", "status": "ready", "entrypoint_id": "EP-1",
		"environment_ref": "local", "instance_ref": "http://localhost:3000", "configuration_ref": "test",
		"test_data_refs": []any{}, "ready_evidence_refs": []any{"review-evidence/runtime-ready-RS-1.json"},
		"review_scenario_ids": []any{"RS-1"},
	}
	invalidRaw, _ := json.Marshal(invalid)
	out.Reset()
	if code := runReview([]string{"target-bind", "--project-root", projectRoot, "--feature-dir", featureRel, "--input-json", string(invalidRaw), "--format", "json"}, &out); code != 10 || !strings.Contains(out.String(), "unsupported runtime target field") {
		t.Fatalf("derived input should block: exit=%d output=%s", code, out.String())
	}
	after, _ := os.ReadFile(filepath.Join(featureDir, reviewStateFilename))
	if !bytes.Equal(before, after) {
		t.Fatal("blocked derived target input changed review-state.json")
	}

	readyRef := "review-evidence/runtime-ready-RS-1.json"
	readySHA := optionalFileSHA256(filepath.Join(featureDir, filepath.FromSlash(readyRef)))
	excludedArtifact := map[string]any{
		"id": "RT-BUILD", "mode": "build", "entrypoint_id": "EP-1",
		"environment_ref": "local", "instance_ref": "http://localhost:3000", "configuration_ref": "test",
		"artifact_ref": readyRef, "artifact_sha256": readySHA, "test_data_refs": []any{},
		"ready_evidence_refs": []any{readyRef}, "review_scenario_ids": []any{"RS-1"},
	}
	excludedRaw, _ := json.Marshal(excludedArtifact)
	out.Reset()
	if code := runReview([]string{"target-bind", "--project-root", projectRoot, "--feature-dir", featureRel, "--input-json", string(excludedRaw), "--format", "json"}, &out); code != 10 || !strings.Contains(out.String(), "excluded from the implementation snapshot") {
		t.Fatalf("Review evidence artifact should block: exit=%d output=%s", code, out.String())
	}

	writeTextFile(t, filepath.Join(featureDir, filepath.FromSlash(identityRef)), "{}\n")
	out.Reset()
	if code := runReview([]string{"validate", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("validate exit = %d output = %s", code, out.String())
	}
	validation := readReviewAcceptEnvelope(t, out.Bytes())
	if validation.Data["valid"] != false || !strings.Contains(fmt.Sprint(validation.Data["errors"]), "identity_evidence") {
		t.Fatalf("tampered identity validation = %#v", validation)
	}
}

func TestReviewHardwareExceptionRequiresExactHumanConfirmation(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "103-review-hardware")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "103-review-hardware", 4, "review", "active", nil)
	handoff := reviewAcceptHandoffFixture(projectRoot, featureDir, 4)
	handoff["system_review_scenarios"] = []any{
		map[string]any{"id": "RS-HW-1", "required": true, "result": "pending", "evidence": []any{}, "entrypoint_id": "EP-1", "required_evidence": []any{"runtime_diagnostics"}},
		map[string]any{"id": "RS-1", "required": true, "result": "pending", "evidence": []any{}, "entrypoint_id": "EP-1", "obligation_ids": []any{"RO-1"}, "required_evidence": []any{"runtime_diagnostics"}},
	}
	handoff["review_obligations"] = []any{
		map[string]any{"id": "RO-HW-1", "required": true, "scenario_ids": []any{"RS-HW-1"}, "status": "pending", "review_assignment_ids": []any{"RA-1"}},
		map[string]any{"id": "RO-1", "required": true, "scenario_ids": []any{"RS-1"}, "status": "pending", "review_assignment_ids": []any{"RA-2"}},
	}
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), handoff)

	var out bytes.Buffer
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	mustMkdir(t, filepath.Join(featureDir, "review-evidence"))
	evidenceRef := "review-evidence/hardware-unavailable.json"
	writeTextFile(t, filepath.Join(featureDir, filepath.FromSlash(evidenceRef)), "{\"observed_devices\":[]}\n")
	proposalInput := map[string]any{
		"kind": "hardware_unavailable", "scenario_ids": []any{"RS-HW-1"},
		"obligation_ids": []any{"RO-HW-1"}, "required_resource": "USB security key model X",
		"unavailable_evidence_refs": []any{evidenceRef},
		"attempted_alternatives":    []any{"Enumerated attached USB devices."},
		"claims_withheld":           []any{"physical security key behavior verified"},
		"residual_risk":             "The physical interaction remains unobserved.", "risk_severity": "medium",
	}
	proposalRaw, err := json.Marshal(proposalInput)
	if err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if code := runReview([]string{"exception-propose", "--project-root", projectRoot, "--feature-dir", featureRel, "--input-json", string(proposalRaw), "--format", "json"}, &out); code != 0 {
		t.Fatalf("propose exit = %d output = %s", code, out.String())
	}
	proposal := readReviewAcceptEnvelope(t, out.Bytes()).Data
	if proposal["status"] != "proposed" {
		t.Fatalf("proposal = %#v", proposal)
	}

	out.Reset()
	if code := runReview([]string{"exception-confirm", "--project-root", projectRoot, "--feature-dir", featureRel, "--exception-id", proposal["exception_id"].(string), "--proposal-sha256", strings.Repeat("0", 64), "--confirmation-source", "human-reply", "--statement", "Proceed without this unavailable hardware.", "--format", "json"}, &out); code != 10 {
		t.Fatalf("wrong digest should block: exit=%d output=%s", code, out.String())
	}

	out.Reset()
	if code := runReview([]string{"exception-confirm", "--project-root", projectRoot, "--feature-dir", featureRel, "--exception-id", proposal["exception_id"].(string), "--proposal-sha256", proposal["proposal_sha256"].(string), "--confirmation-source", "human-reply", "--statement", "Proceed without this unavailable hardware.", "--format", "json"}, &out); code != 0 {
		t.Fatalf("confirm exit = %d output = %s", code, out.String())
	}

	state := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	if state["scenarios"].([]any)[0].(map[string]any)["result"] != "waived" || state["obligations"].([]any)[0].(map[string]any)["status"] != "waived" {
		t.Fatalf("confirmed exception did not mark explicit waivers: %#v", state)
	}
	bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	state = readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	state["status"] = "approved"
	final := state["final"].(map[string]any)
	final["verdict"] = "pass_with_waivers"
	final["coverage_verdict"] = "pass_with_waivers"
	final["repair_verdict"] = "pass"
	final["integration_verdict"] = "pass"
	final["all_packets_joined"] = true
	markReviewDeliveryProofPassed(state)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename), state)

	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
		t.Fatalf("waived closeout exit = %d output = %s", code, out.String())
	}
}

func TestAcceptPrepareValidateCloseoutAndRouteRepair(t *testing.T) {
	projectRoot, featureDir, featureRel := newReviewAcceptWorkflowFeature(t, "102-accept")
	writeReviewAcceptWorkflowStateFixture(t, featureDir, "102-accept", 9, "accept", "active", nil)
	handoff := reviewAcceptHandoffFixture(projectRoot, featureDir, 8)
	frozenScenario := findObjectByID(handoff["human_acceptance_scenarios"], "HA-S-1")
	frozenScenario["obligation_ids"] = []any{"HA-O-1"}
	frozenScenario["steps"] = []any{map[string]any{"id": "step-1", "action": "Open the fixture's official entrypoint", "expected_result": "Ready view visible", "evidence_requirement": "human response", "risk": "low"}}
	handoff["human_acceptance_contract_sha256"] = canonicalJSONSHA256(map[string]any{"human_acceptance_obligations": handoff["human_acceptance_obligations"], "human_acceptance_scenarios": handoff["human_acceptance_scenarios"]})
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, implementationHandoffFilename), handoff)
	reviewState := approvedReviewStateFixture(t, projectRoot, featureDir, featureRel, 8)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename), reviewState)

	var out bytes.Buffer
	if code := runAccept([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("prepare exit = %d output = %s", code, out.String())
	}
	prepared := readReviewAcceptEnvelope(t, out.Bytes())
	if prepared.Status != "ok" {
		t.Fatalf("accept prepare = %#v", prepared)
	}
	acceptance := readReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename))
	if acceptance["status"] != "draft" || int(acceptance["version"].(float64)) != humanAcceptanceStateVersion {
		t.Fatalf("acceptance state = %#v", acceptance)
	}
	// Mere changed Review bytes without a CLI-routed acceptance finding cannot reset human evidence.
	firstReviewPath := filepath.Join(featureDir, reviewStateFilename)
	firstReviewRaw, err := os.ReadFile(firstReviewPath)
	if err != nil {
		t.Fatal(err)
	}
	unroutedReview := readReviewAcceptJSON(t, firstReviewPath)
	unroutedReview["unrouted_metadata_change"] = true
	mustWriteReviewAcceptJSON(t, firstReviewPath, unroutedReview)
	firstAcceptanceSHA := optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceFilename))
	out.Reset()
	if code := runAccept([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 10 || optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceFilename)) != firstAcceptanceSHA {
		t.Fatalf("unrouted stale Review must not reset acceptance; exit=%d %s", code, out.String())
	}
	if err := os.WriteFile(firstReviewPath, firstReviewRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	scenario := findObjectByID(acceptance["scenarios"], "HA-S-1")
	step := findObjectByID(scenario["steps"], "step-1")
	confirmationID := stringField(step, "confirmation_id")
	decisionID := nestedString(acceptance, "overall", "decision_confirmation_id")
	snapshot := nestedString(acceptance, "source", "reviewed_snapshot_sha256")
	if !strings.HasPrefix(confirmationID, "HC-") || decisionID == confirmationID || !strings.HasPrefix(decisionID, "HC-") ||
		snapshot == "" || scenario["runtime_target_id"] != "RT-RS-1" || step["result"] != "pending" {
		t.Fatalf("prepare did not create usable empty Human Acceptance proof slots: %#v", acceptance)
	}

	out.Reset()
	if code := runAccept([]string{"validate", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("validate exit = %d output = %s", code, out.String())
	}
	draftValidation := readReviewAcceptEnvelope(t, out.Bytes())
	if draftValidation.Data["valid"] != false || draftValidation.Data["accepted"] != false {
		t.Fatalf("draft validation = %#v", draftValidation)
	}

	accepted := cloneAny(acceptance).(map[string]any)
	accepted["status"] = "accepted"
	accepted["overall"] = map[string]any{
		"verdict":        "pass",
		"human_decision": "accept",
		"next_command":   "workflow closeout",
	}
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename), accepted)
	beforeUnverifiedClose := optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceFilename))
	out.Reset()
	if code := runAccept([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "9", "--format", "json"}, &out); code != 10 {
		t.Fatalf("acceptance without required human evidence must block: exit=%d output=%s", code, out.String())
	}
	if optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceFilename)) != beforeUnverifiedClose {
		t.Fatal("blocked acceptance closeout rewrote the state")
	}
	blocked := readReviewAcceptEnvelope(t, out.Bytes())
	if blocked.Data["accepted"] != false {
		t.Fatalf("unverified human acceptance flagged accepted: %#v", blocked)
	}
	assertCloseoutConclusion(t, blocked, "BLOCKED", "does not establish verified human acceptance", "HA-S-1")
	if hook := validateHookArtifactSemantics(projectRoot, featureDir, featureRel, "accept"); hook.Status == "ok" {
		t.Fatalf("unverified Human Acceptance bypassed workflow artifact gate: %#v", hook)
	}

	// Existing accept-owned artifact can record the real human results in the generated slots.
	acceptedScenario := findObjectByID(accepted["scenarios"], "HA-S-1")
	acceptedScenario["verdict"] = "pass"
	acceptedTarget := findObjectByID(accepted["runtime_targets"], "RT-RS-1")
	acceptedTarget["acceptance_status"] = "ready"
	acceptedStep := findObjectByID(acceptedScenario["steps"], "step-1")
	acceptedStep["result"] = "pass"
	acceptedStep["observed_result"] = "The human replied that the ready view was visible."
	evidence := func(id, target, actor, statement string) []any {
		return []any{map[string]any{"actor": actor, "source": "human-reply", "statement": statement, "confirmation_id": id, "runtime_target_id": target, "reviewed_snapshot_sha256": snapshot}}
	}
	acceptedStep["evidence"] = evidence(confirmationID, "RT-RS-1", "agent", "Agent saw the ready view.")
	overall := accepted["overall"].(map[string]any)
	overall["decision_confirmation_id"] = decisionID
	overall["decision_evidence"] = evidence(decisionID, "all-reviewed-targets", "human", "Human explicitly accepts.")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename), accepted)
	out.Reset()
	if code := runAccept([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "9", "--format", "json"}, &out); code != 10 || !strings.Contains(out.String(), "agent evidence cannot substitute") {
		t.Fatalf("agent observation cannot substitute for human proof: exit=%d output=%s", code, out.String())
	}
	acceptedStep["evidence"] = evidence(confirmationID, "RT-RS-1", "human", "I see the ready view.")
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename), accepted)
	out.Reset()
	if code := runAccept([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "9", "--format", "json"}, &out); code != 0 {
		t.Fatalf("closeout exit = %d output = %s", code, out.String())
	}
	closed := readReviewAcceptEnvelope(t, out.Bytes())
	if closed.Status != "ok" || !equalStringSlices(closed.NextArgv[1:], []string{"workflow", "closeout", "--feature-dir", featureRel, "--expected-revision", "9", "--format", "json", "--project-root", projectRoot}) {
		t.Fatalf("accept closeout = %#v", closed)
	}
	assertCloseoutConclusion(t, closed, "PASS", "HA-S-1", "Workflow closeout is still pending")

	// Completed legacy snapshots must remain byte-for-byte immutable on prepare.
	legacy := cloneAny(accepted).(map[string]any)
	legacySource := legacy["source"].(map[string]any)
	delete(legacySource, "reviewed_snapshot_sha256")
	delete(legacySource, "acceptance_universe_sha256")
	legacyPath := filepath.Join(featureDir, humanAcceptanceFilename)
	terminalPath := filepath.Join(featureDir, ".human-acceptance-terminal.json")
	mustWriteReviewAcceptJSON(t, legacyPath, legacy)
	mustWriteReviewAcceptJSON(t, terminalPath, legacy)
	legacySHA := optionalFileSHA256(legacyPath)
	out.Reset()
	if code := runAccept([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 0 {
		t.Fatalf("archived prepare exit = %d output = %s", code, out.String())
	}
	archived := readReviewAcceptEnvelope(t, out.Bytes())
	if optionalFileSHA256(legacyPath) != legacySHA || optionalFileSHA256(terminalPath) != legacySHA || !equalStringSlices(archived.NextArgv[1:], []string{"workflow", "show", "--feature-dir", featureRel, "--format", "json", "--project-root", projectRoot}) {
		t.Fatalf("archived prepare must preserve existing bytes and return workflow show: %#v", archived)
	}
	if err := os.Remove(legacyPath); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runAccept([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 10 {
		t.Fatalf("missing archived acceptance must block without recreating: exit=%d output=%s", code, out.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) || optionalFileSHA256(terminalPath) != legacySHA {
		t.Fatalf("archived prepare changed missing state or snapshot: %v", err)
	}
	if err := os.Remove(terminalPath); err != nil {
		t.Fatal(err)
	}

	// The previous acceptance includes actual old PASS evidence which must be reset
	// when the repair returns to human acceptance, even for an unchanged snapshot.
	rejected := cloneAny(accepted).(map[string]any)
	rejected["status"] = "rejected"
	rejected["findings"] = []any{map[string]any{
		"id": "HA-1", "route": "sp-review", "status": "open", "scenario_id": "HA-S-1", "step_id": "step-1",
		"expected": "The accepted action succeeds.", "observed": "The accepted action failed.", "evidence": []any{"sanitized failed acceptance scenario"},
	}}
	rejected["overall"] = map[string]any{"verdict": "fail", "human_decision": "reject", "next_command": "sp-review"}
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename), rejected)
	previousReviewSHA := optionalFileSHA256(filepath.Join(featureDir, reviewStateFilename))
	out.Reset()
	if code := runAccept([]string{"route-repair", "--project-root", projectRoot, "--feature-dir", featureRel, "--finding-id", "HA-1", "--route", "sp-review", "--expected-revision", "9", "--evidence", "sanitized failed acceptance scenario", "--format", "json"}, &out); code != 0 {
		t.Fatalf("route-repair exit = %d output = %s", code, out.String())
	}
	routed := readReviewAcceptEnvelope(t, out.Bytes())
	if routed.Status != "ok" || routed.Data["stage"] != "review" || routed.Data["revision"] != float64(10) {
		t.Fatalf("route-repair = %#v", routed)
	}
	if _, err := os.Stat(filepath.Join(featureDir, humanAcceptanceRepairJournalName)); err != nil {
		t.Fatalf("missing repair journal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(featureDir, humanAcceptanceRepairBackupName)); err != nil {
		t.Fatalf("missing repair backup: %v", err)
	}
	invalidated := readReviewAcceptJSON(t, filepath.Join(featureDir, humanAcceptanceFilename))
	if invalidated["status"] != "draft" {
		t.Fatalf("invalidated acceptance = %#v", invalidated)
	}
	// A blocked Review can still contain the old approved Review bytes. A retry
	// of accept prepare must not fill proof slots into the invalidated journal data.
	blockedOwner := NewWorkflowService(projectRoot)
	if env := blockedOwner.Block(WorkflowBlockRequest{FeatureDir: featureRel, ExpectedRevision: 10, Category: "external-system", Owner: "external-system", Cause: "fixture environment unavailable", Evidence: []string{"environment probe failed"}, AffectedScope: []string{featureRel}, ExactNextAction: "retry the environment probe", UnblockCriteria: "environment ready"}); env.Status != "blocked" {
		t.Fatalf("block repair Review: %#v", env)
	}
	pendingPath := filepath.Join(featureDir, humanAcceptanceFilename)
	pendingSHA, pendingJournal := optionalFileSHA256(pendingPath), optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceRepairJournalName))
	out.Reset()
	if code := runAccept([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}, &out); code != 10 || optionalFileSHA256(pendingPath) != pendingSHA || optionalFileSHA256(filepath.Join(featureDir, humanAcceptanceRepairJournalName)) != pendingJournal {
		t.Fatalf("accept prepare while repair Review blocked must not mutate journal-bound state (exit %d): %s", code, out.String())
	}
	if env := blockedOwner.Resolve(WorkflowResolveRequest{FeatureDir: featureRel, ExpectedRevision: 11, ResolutionEvidence: []string{"environment now ready"}}); env.Status != "ok" {
		t.Fatalf("resolve repair Review: %#v", env)
	}
	handoffPath := filepath.Join(featureDir, implementationHandoffFilename)
	originalHandoff, err := os.ReadFile(handoffPath)
	if err != nil {
		t.Fatal(err)
	}
	changedHandoff := readReviewAcceptJSON(t, handoffPath)
	changedHandoff["post_acceptance_change"] = true
	mustWriteReviewAcceptJSON(t, handoffPath, changedHandoff)
	out.Reset()
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "12", "--format", "json"}, &out); code != 10 {
		t.Fatalf("stale acceptance repair handoff exit = %d output = %s", code, out.String())
	}
	if err := os.WriteFile(handoffPath, originalHandoff, 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if code := runReview([]string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "12", "--format", "json"}, &out); code != 0 {
		t.Fatalf("acceptance repair review prepare exit = %d output = %s", code, out.String())
	}
	repairReview := readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	repairSource := repairReview["source"].(map[string]any)
	if int(repairSource["review_cycle"].(float64)) != 2 || repairSource["previous_review_state_sha256"] != previousReviewSHA || repairSource["acceptance_finding_id"] != "HA-1" {
		t.Fatalf("acceptance repair review source = %#v", repairSource)
	}
	if findings := repairReview["findings"].([]any); len(findings) != 1 || findings[0].(map[string]any)["origin_acceptance_finding_id"] != "HA-1" {
		t.Fatalf("acceptance repair findings = %#v", findings)
	}

	// Return a genuinely fresh, approved second Review cycle after an environment-only repair.
	// The product snapshot may remain unchanged; prior human confirmations still cannot carry over.
	bindReadyReviewTarget(t, projectRoot, featureDir, featureRel, "RS-1")
	repairReview = readReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename))
	repairReview["status"] = "approved"
	findObjectByID(repairReview["findings"], stringField(repairReview["findings"].([]any)[0].(map[string]any), "id"))["status"] = "fixed"
	final := repairReview["final"].(map[string]any)
	final["verdict"], final["coverage_verdict"], final["repair_verdict"], final["integration_verdict"], final["all_packets_joined"] = "pass", "pass", "pass", "pass", true
	markReviewDeliveryProofPassed(repairReview)
	mustWriteReviewAcceptJSON(t, filepath.Join(featureDir, reviewStateFilename), repairReview)
	out.Reset()
	if code := runReview([]string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "12", "--format", "json"}, &out); code != 0 {
		t.Fatalf("fresh repair Review closeout exit=%d: %s", code, out.String())
	}
	// Simulate the already completed cognition gate in this workflow-state fixture,
	// preserving the real route history. Exercise the normal Review -> Accept
	// transition and its real semantic gate (no full cognition build in this test).
	owner := NewWorkflowService(projectRoot)
	wf, err := owner.resolveFeature(featureRel, "")
	if err != nil {
		t.Fatal(err)
	}
	workflowState, err := owner.readState(wf)
	if err != nil {
		t.Fatal(err)
	}
	workflowState.Revision++
	workflowState.Status = "completed"
	if err := owner.writeState(wf, workflowState, "complete-stage"); err != nil {
		t.Fatal(err)
	}
	writeTextFile(t, filepath.Join(featureDir, "workflow-state.md"), "# Workflow state\n\nReview completed.\n")
	writeTextFile(t, filepath.Join(featureDir, humanAcceptanceSummaryFilename), "# Implementation summary\n\nEnvironment-only repair.\n")
	if transitioned := owner.Transition(WorkflowTransitionRequest{FeatureDir: featureRel, To: "accept", ExpectedRevision: 13}); transitioned.Status != "ok" {
		t.Fatalf("repair Review -> Accept transition = %#v", transitioned)
	}
	prepareArgs := []string{"prepare", "--project-root", projectRoot, "--feature-dir", featureRel, "--format", "json"}
	acceptancePath := filepath.Join(featureDir, humanAcceptanceFilename)
	invalidatedRaw, err := os.ReadFile(acceptancePath)
	if err != nil {
		t.Fatal(err)
	}
	backupPath, journalPath := filepath.Join(featureDir, humanAcceptanceRepairBackupName), filepath.Join(featureDir, humanAcceptanceRepairJournalName)
	backupSHA, journalSHA := optionalFileSHA256(backupPath), optionalFileSHA256(journalPath)
	backupRaw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	corruptBackup := readReviewAcceptJSON(t, backupPath)
	corruptBackup["tampered"] = true
	mustWriteReviewAcceptJSON(t, backupPath, corruptBackup)
	invalidatedSHA := optionalFileSHA256(acceptancePath)
	out.Reset()
	if code := runAccept(prepareArgs, &out); code != 10 || optionalFileSHA256(acceptancePath) != invalidatedSHA || optionalFileSHA256(journalPath) != journalSHA {
		t.Fatalf("modified repair backup must refuse without resetting acceptance (exit %d): %s", code, out.String())
	}
	if err := os.WriteFile(backupPath, backupRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	corruptState := readReviewAcceptJSON(t, acceptancePath)
	findAcceptanceFinding(corruptState, "HA-1")["observed"] = "tampered evidence"
	mustWriteReviewAcceptJSON(t, acceptancePath, corruptState)
	corruptSHA := optionalFileSHA256(acceptancePath)
	out.Reset()
	if code := runAccept(prepareArgs, &out); code != 10 || optionalFileSHA256(acceptancePath) != corruptSHA || optionalFileSHA256(backupPath) != backupSHA || optionalFileSHA256(journalPath) != journalSHA {
		t.Fatalf("modified invalidated acceptance must refuse without overwriting (exit %d): %s", code, out.String())
	}
	if err := os.WriteFile(acceptancePath, invalidatedRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runAccept(prepareArgs, &out); code != 0 {
		t.Fatalf("authorized acceptance repair must prepare new Human Acceptance evidence (exit %d): %s", code, out.String())
	}
	resumed := readReviewAcceptJSON(t, acceptancePath)
	newScenario := findObjectByID(resumed["scenarios"], "HA-S-1")
	newStep := findObjectByID(newScenario["steps"], "step-1")
	newTarget := findObjectByID(resumed["runtime_targets"], "RT-RS-1")
	newOverall := resumed["overall"].(map[string]any)
	newConfirmationID, newDecisionID := stringField(newStep, "confirmation_id"), stringField(newOverall, "decision_confirmation_id")
	newSnapshot := nestedString(resumed, "source", "reviewed_snapshot_sha256")
	if resumed["status"] != "draft" || newScenario["verdict"] != "pending" || newStep["result"] != "pending" || newStep["observed_result"] != nil || len(listValue(newStep["evidence"])) != 0 || newTarget["acceptance_status"] != "pending" || newOverall["verdict"] != "pending" || newOverall["human_decision"] != "pending" || len(listValue(newOverall["decision_evidence"])) != 0 || newConfirmationID == confirmationID || newDecisionID == decisionID || newSnapshot != snapshot {
		t.Fatalf("fresh Review must reset all old human proof even for the same snapshot: %#v", resumed)
	}
	if nestedString(resumed, "source", "review_state_sha256") != optionalFileSHA256(filepath.Join(featureDir, reviewStateFilename)) || nestedString(resumed, "repair_resume", "previous_review_state_sha256") != previousReviewSHA || nestedString(resumed, "repair_resume", "new_review_state_sha256") != nestedString(resumed, "source", "review_state_sha256") || nestedString(resumed, "cursor", "scenario_id") != "HA-S-1" || nestedString(resumed, "cursor", "step_id") != "step-1" || findAcceptanceFinding(resumed, "HA-1")["status"] != "resolved" || len(listValue(resumed["repair_history"])) != 1 || optionalFileSHA256(backupPath) != backupSHA || optionalFileSHA256(journalPath) != journalSHA {
		t.Fatalf("rollover did not preserve history/finding/failed cursor or backup and journal: %#v", resumed)
	}
	preparedSHA := optionalFileSHA256(acceptancePath)
	out.Reset()
	if code := runAccept(prepareArgs, &out); code != 0 || optionalFileSHA256(acceptancePath) != preparedSHA {
		t.Fatalf("repeated prepare must be byte-idempotent (exit %d): %s", code, out.String())
	}
	resumed["status"] = "accepted"
	newScenario["verdict"], newStep["result"], newStep["observed_result"], newTarget["acceptance_status"] = "pass", "pass", "Old observation copied back.", "ready"
	newStep["confirmation_id"], newStep["evidence"] = confirmationID, evidence(confirmationID, "RT-RS-1", "human", "Old observation")
	newOverall["verdict"], newOverall["human_decision"], newOverall["decision_confirmation_id"], newOverall["decision_evidence"] = "pass", "accept", decisionID, evidence(decisionID, "all-reviewed-targets", "human", "Old decision")
	mustWriteReviewAcceptJSON(t, acceptancePath, resumed)
	closeoutArgs := []string{"closeout", "--project-root", projectRoot, "--feature-dir", featureRel, "--expected-revision", "14", "--format", "json"}
	out.Reset()
	if code := runAccept(closeoutArgs, &out); code != 10 || !strings.Contains(out.String(), "structured human confirmation") {
		t.Fatalf("old same-snapshot human proof must fail new cycle (exit %d): %s", code, out.String())
	}
	newStep["confirmation_id"], newStep["evidence"], newStep["observed_result"] = newConfirmationID, evidence(newConfirmationID, "RT-RS-1", "human", "New actual observation"), "New actual observation"
	newOverall["decision_confirmation_id"], newOverall["decision_evidence"] = newDecisionID, evidence(newDecisionID, "all-reviewed-targets", "human", "New explicit decision")
	mustWriteReviewAcceptJSON(t, acceptancePath, resumed)
	out.Reset()
	if code := runAccept(closeoutArgs, &out); code != 0 {
		t.Fatalf("fresh confirmations must authorize acceptance after repair (exit %d): %s", code, out.String())
	}
	assertCloseoutConclusion(t, readReviewAcceptEnvelope(t, out.Bytes()), "PASS", "HA-S-1", "Workflow closeout is still pending")

	t.Run("empty frozen acceptance universe still requires human decision", func(t *testing.T) {
		root, dir, rel := newReviewAcceptWorkflowFeature(t, "103-accept-empty")
		writeReviewAcceptWorkflowStateFixture(t, dir, "103-accept-empty", 9, "accept", "active", nil)
		h := reviewAcceptHandoffFixture(root, dir, 8)
		h["human_acceptance_obligations"], h["human_acceptance_scenarios"] = []any{}, []any{}
		h["human_acceptance_contract_sha256"] = canonicalJSONSHA256(map[string]any{"human_acceptance_obligations": h["human_acceptance_obligations"], "human_acceptance_scenarios": h["human_acceptance_scenarios"]})
		mustWriteReviewAcceptJSON(t, filepath.Join(dir, implementationHandoffFilename), h)
		mustWriteReviewAcceptJSON(t, filepath.Join(dir, reviewStateFilename), approvedReviewStateFixture(t, root, dir, rel, 8))
		var result bytes.Buffer
		if code := runAccept([]string{"prepare", "--project-root", root, "--feature-dir", rel, "--format", "json"}, &result); code != 0 {
			t.Fatalf("empty-universe prepare = %d: %s", code, result.String())
		}
		path := filepath.Join(dir, humanAcceptanceFilename)
		state := readReviewAcceptJSON(t, path)
		state["status"] = "accepted"
		overall := state["overall"].(map[string]any)
		overall["verdict"], overall["human_decision"] = "pass", "accept"
		mustWriteReviewAcceptJSON(t, path, state)
		args := []string{"closeout", "--project-root", root, "--feature-dir", rel, "--expected-revision", "9", "--format", "json"}
		result.Reset()
		if code := runAccept(args, &result); code != 10 || !strings.Contains(result.String(), "separate explicit structured human acceptance confirmation") {
			t.Fatalf("empty-universe still requires decision, exit=%d: %s", code, result.String())
		}
		overall["decision_evidence"] = []any{map[string]any{"actor": "human", "source": "human-reply", "statement": "I accept the non-user-facing change.", "confirmation_id": overall["decision_confirmation_id"], "runtime_target_id": "all-reviewed-targets", "reviewed_snapshot_sha256": nestedString(state, "source", "reviewed_snapshot_sha256")}}
		mustWriteReviewAcceptJSON(t, path, state)
		result.Reset()
		if code := runAccept(args, &result); code != 0 {
			t.Fatalf("empty-universe with human decision must closeout, exit=%d: %s", code, result.String())
		}
		assertCloseoutConclusion(t, readReviewAcceptEnvelope(t, result.Bytes()), "PASS", "scenarios: none", "Workflow closeout is still pending")
	})
}

func declareReviewAcceptImplementationPaths(t *testing.T, featureDir string, paths ...string) {
	t.Helper()
	taskDir := filepath.Join(featureDir, "implementation-review", "tasks")
	mustMkdir(t, taskDir)
	mustWriteReviewAcceptJSON(t, filepath.Join(taskDir, "T001.json"), map[string]any{
		"changed_paths": stringSliceToAny(paths),
	})
}

func authorizeReviewAcceptRepair(t *testing.T, featureDir string, paths ...string) {
	t.Helper()
	statePath := filepath.Join(featureDir, reviewStateFilename)
	state := readReviewAcceptJSON(t, statePath)
	source := state["source"].(map[string]any)
	cycle := intField(source, "review_cycle")
	resultRoot := "review-results"
	if cycle > 1 {
		resultRoot = filepath.ToSlash(filepath.Join(resultRoot, fmt.Sprintf("cycle-%d", cycle)))
	}
	mustMkdir(t, filepath.Join(featureDir, filepath.FromSlash(resultRoot)))
	writeArtifact := func(name string) (string, string) {
		ref := filepath.ToSlash(filepath.Join(resultRoot, name))
		path := filepath.Join(featureDir, filepath.FromSlash(ref))
		writeTextFile(t, path, "{}\n")
		return ref, optionalFileSHA256(path)
	}
	reviewPacketRef, reviewPacketSHA := writeArtifact("RA-1.packet.json")
	reviewResultRef, reviewResultSHA := writeArtifact("RA-1.result.json")
	fixPacketRef, fixPacketSHA := writeArtifact("FX-1.packet.json")
	fixResultRef, fixResultSHA := writeArtifact("FX-1.result.json")
	state["status"] = "repairing"
	state["review_assignments"] = []any{map[string]any{
		"id": "RA-1", "kind": "wiring_audit", "worker_id": "review-auditor",
		"obligation_ids": []any{"RO-1"}, "scenario_ids": []any{"RS-1"}, "read_only": true,
		"packet_ref": reviewPacketRef, "result_ref": reviewResultRef,
		"packet_sha256": reviewPacketSHA, "result_sha256": reviewResultSHA,
		"review_cycle_id": source["review_cycle_id"], "observed_snapshot_sha256": source["implementation_fingerprint"],
		"status": "accepted", "leader_verdict": "accepted",
	}}
	state["findings"] = []any{map[string]any{
		"id": "F-1", "scenario_id": "RS-1", "obligation_ids": []any{"RO-1"},
		"classification": "wiring", "gap_classification": "implementation_gap", "summary": "Review-owned repair",
		"status": "fixed", "discovered_by_review_assignment_id": "RA-1", "fix_assignment_id": "FX-1",
	}}
	state["fix_assignments"] = []any{map[string]any{
		"id": "FX-1", "finding_ids": []any{"F-1"}, "worker_id": "review-fixer",
		"allowed_write_paths": stringSliceToAny(paths), "changed_paths": stringSliceToAny(paths),
		"packet_ref": fixPacketRef, "result_ref": fixResultRef,
		"packet_sha256": fixPacketSHA, "result_sha256": fixResultSHA,
		"review_cycle_id": source["review_cycle_id"], "status": "accepted", "leader_verdict": "accepted",
	}}
	mustWriteReviewAcceptJSON(t, statePath, state)
}

func bindReadyReviewTarget(t *testing.T, projectRoot, featureDir, featureRel, scenarioID string) Envelope {
	t.Helper()
	statePath := filepath.Join(featureDir, reviewStateFilename)
	state := readReviewAcceptJSON(t, statePath)
	scenario := findObjectByID(state["scenarios"], scenarioID)
	if scenario == nil {
		t.Fatalf("missing Review scenario %s", scenarioID)
	}
	entrypointID := stringField(scenario, "entrypoint_id")
	if entrypointID == "" {
		t.Fatalf("Review scenario %s has no entrypoint", scenarioID)
	}
	cycle := intField(state["source"].(map[string]any), "review_cycle")
	source := state["source"].(map[string]any)
	evidenceDir := "review-evidence"
	if cycle > 1 {
		evidenceDir = filepath.ToSlash(filepath.Join(evidenceDir, fmt.Sprintf("cycle-%d", cycle)))
	}
	mustMkdir(t, filepath.Join(featureDir, filepath.FromSlash(evidenceDir)))
	readyRef := filepath.ToSlash(filepath.Join(evidenceDir, "runtime-ready-"+scenarioID+".json"))
	readyPath := filepath.Join(featureDir, filepath.FromSlash(readyRef))
	writeTextFile(t, readyPath, "{\"ready\":true}\n")
	scenario["result"] = "pass"
	scenario["evidence"] = []any{map[string]any{
		"kind": "runtime_diagnostics", "path": readyRef, "evidence_scope": "integrated",
		"snapshot_sha256": source["implementation_fingerprint"], "review_cycle_id": source["review_cycle_id"],
		"artifact_sha256": optionalFileSHA256(readyPath),
	}}
	mustWriteReviewAcceptJSON(t, statePath, state)
	input := map[string]any{
		"id": "RT-" + scenarioID, "mode": "source", "entrypoint_id": entrypointID,
		"environment_ref": "local", "instance_ref": "http://localhost:3000", "configuration_ref": "test",
		"test_data_refs": []any{}, "ready_evidence_refs": []any{readyRef}, "review_scenario_ids": []any{scenarioID},
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := runReview([]string{"target-bind", "--project-root", projectRoot, "--feature-dir", featureRel, "--input-json", string(raw), "--format", "json"}, &out); code != 0 {
		t.Fatalf("target-bind exit = %d output = %s", code, out.String())
	}
	return readReviewAcceptEnvelope(t, out.Bytes())
}

func approvedReviewStateFixture(t *testing.T, projectRoot, featureDir, featureRel string, revision int) map[string]any {
	t.Helper()
	handoffPath := filepath.Join(featureDir, implementationHandoffFilename)
	handoff := readReviewAcceptJSON(t, handoffPath)
	fingerprint := sourceTreeFingerprint(projectRoot, featureDir)
	feature := reviewAcceptFeature{id: filepath.Base(featureDir), abs: featureDir, rel: featureRel}
	state := newReviewState(feature, handoff, revision, optionalFileSHA256(handoffPath), fingerprint, 1, "", "", nil, nil)
	mustMkdir(t, filepath.Join(featureDir, "review-evidence"))
	readyRef := "review-evidence/runtime-ready-RS-1.json"
	readyPath := filepath.Join(featureDir, filepath.FromSlash(readyRef))
	writeTextFile(t, readyPath, "{\"ready\":true}\n")
	scenario := findObjectByID(state["scenarios"], "RS-1")
	scenario["result"] = "pass"
	source := state["source"].(map[string]any)
	scenario["evidence"] = []any{map[string]any{
		"kind": "runtime_diagnostics", "path": readyRef, "evidence_scope": "integrated",
		"snapshot_sha256": source["implementation_fingerprint"], "review_cycle_id": source["review_cycle_id"],
		"artifact_sha256": optionalFileSHA256(readyPath),
	}}
	target, err := normalizeReviewRuntimeTarget(feature, state, map[string]any{
		"id": "RT-RS-1", "mode": "source", "entrypoint_id": "EP-1",
		"environment_ref": "local", "instance_ref": "http://localhost:3000", "configuration_ref": "test",
		"test_data_refs": []any{}, "ready_evidence_refs": []any{readyRef}, "review_scenario_ids": []any{"RS-1"},
	}, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	identityRef := reviewRuntimeTargetIdentityRef("RT-RS-1", 1)
	identity := reviewRuntimeIdentityClaim(target)
	identityRaw, err := marshalReviewAcceptJSON(identity)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(featureDir, filepath.FromSlash(identityRef)), identityRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	target["identity_evidence_ref"] = identityRef
	target["identity_evidence_sha256"] = fileContentSHA256(identityRaw)
	state["reviewed_runtime_targets"] = []any{target}
	state["status"] = "approved"
	final := state["final"].(map[string]any)
	final["verdict"] = "pass"
	final["coverage_verdict"] = "pass"
	final["repair_verdict"] = "pass"
	final["integration_verdict"] = "pass"
	final["all_packets_joined"] = true
	final["reviewed_snapshot_sha256"] = fingerprint
	final["runtime_targets_sha256"] = reviewRuntimeTargetsSHA256([]any{target})
	markReviewDeliveryProofPassed(state)
	return state
}

func markReviewDeliveryProofPassed(state map[string]any) {
	state["validation"] = map[string]any{
		"startup": "pass", "real_entrypoint_journeys": "pass",
		"regression": "pass", "ui_verification": "pass",
	}
}

func reviewAcceptHandoffFixture(projectRoot, featureDir string, revision int) map[string]any {
	humanAcceptanceObligations := []any{map[string]any{"id": "HA-O-1", "required": true, "scenario_ids": []any{"HA-S-1"}, "acceptance_ref": "FR-001"}}
	humanAcceptanceScenarios := []any{map[string]any{"id": "HA-S-1", "required": true, "review_scenario_ids": []any{"RS-1"}, "entrypoint_id": "EP-1", "actor": "user"}}
	userConfirmedDeferrals := []any{}
	return map[string]any{
		"version":                          1,
		"status":                           "ready_for_review",
		"source_revision":                  revision,
		"source_stage":                     "implement",
		"feature_dir":                      filepath.ToSlash(featureDir),
		"implementation_fingerprint":       sourceTreeFingerprint(projectRoot, featureDir),
		"fingerprint_algorithm":            implementationFingerprintAlgorithm,
		"official_entrypoints":             []any{map[string]any{"id": "EP-1", "command": "npm run dev", "ready_signal": "http://localhost:3000/health"}},
		"runtime_targets":                  []any{"http://localhost:3000"},
		"system_review_scenarios":          []any{map[string]any{"id": "RS-1", "required": true, "obligation_ids": []any{"RO-1"}, "entrypoint_id": "EP-1", "required_evidence": []any{"runtime_diagnostics"}}},
		"review_obligations":               []any{map[string]any{"id": "RO-1", "required": true, "scenario_ids": []any{"RS-1"}}},
		"human_acceptance_scenarios":       humanAcceptanceScenarios,
		"human_acceptance_obligations":     humanAcceptanceObligations,
		"human_acceptance_contract_sha256": canonicalJSONSHA256(map[string]any{"human_acceptance_obligations": humanAcceptanceObligations, "human_acceptance_scenarios": humanAcceptanceScenarios}),
		"human_acceptance_contract_origin": "task-index-v2",
		"acceptance_refs":                  []any{"FR-001"},
		"task_ids":                         []any{"T001"},
		"user_confirmed_deferrals":         userConfirmedDeferrals,
		"user_confirmed_deferral_refs":     []any{},
		"user_confirmed_deferrals_sha256":  canonicalJSONSHA256(map[string]any{"user_confirmed_deferrals": userConfirmedDeferrals}),
		"validation_policy": map[string]any{
			"mode": "feature_epochs", "max_epochs": 3, "budget_scope": "implement-review",
			"budget_ref": "implementation-review/validation-runs.json", "heavy_gate_owner": "leader",
		},
		"validation_budget": map[string]any{
			"mode": "feature_epochs", "ledger_ref": "implementation-review/validation-runs.json",
			"max_epochs": 3, "used_epochs": 0, "remaining_epochs": 3,
			"consumed_runs_sha256": canonicalJSONSHA256([]any{}),
		},
	}
}

func mustWriteReviewAcceptJSON(t *testing.T, path string, payload any) {
	t.Helper()
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readReviewAcceptJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func readReviewAcceptEnvelope(t *testing.T, raw []byte) Envelope {
	t.Helper()
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("parse envelope %q: %v", string(raw), err)
	}
	return env
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func newReviewAcceptWorkflowFeature(t *testing.T, featureID string) (string, string, string) {
	t.Helper()
	projectRoot := proactiveTempDir(t)
	featureRel := filepath.ToSlash(filepath.Join(".specify", "features", featureID))
	featureDir := filepath.Join(projectRoot, filepath.FromSlash(featureRel))
	if err := os.MkdirAll(featureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return projectRoot, featureDir, featureRel
}

func writeReviewAcceptWorkflowStateFixture(t *testing.T, featureDir, featureID string, revision int, stage, status string, acceptanceSHA256 *string) {
	t.Helper()
	payload := map[string]any{
		"schema_version":           1,
		"feature_id":               featureID,
		"revision":                 revision,
		"stage":                    stage,
		"status":                   status,
		"summary":                  stage + " fixture",
		"blocker":                  nil,
		"last_resolution_evidence": []string{},
		"last_reopen":              nil,
		"last_blocker_resolution":  nil,
		"acceptance_sha256":        acceptanceSHA256,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(featureDir, "workflow.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertCloseoutConclusion(t *testing.T, env Envelope, level, doneContains, gapsContain string) {
	t.Helper()
	conclusion, _ := env.Data["final_conclusion"].(map[string]any)
	verdict, _ := conclusion["verdict"].(map[string]any)
	if stringField(verdict, "level") != level || stringField(verdict, "scope_boundary") == "" ||
		!strings.Contains(stringField(conclusion, "done_summary"), doneContains) ||
		!strings.Contains(stringField(conclusion, "not_done_and_gaps"), gapsContain) {
		t.Fatalf("unexpected %s final conclusion: %#v", level, conclusion)
	}
	actions := listValue(conclusion["next_actions"])
	if len(actions) != 1 {
		t.Fatalf("expected one actionable next step: %#v", actions)
	}
	action, _ := actions[0].(map[string]any)
	if !equalStringSlices(listStrings(action["resume_argv"]), env.NextArgv) || stringField(action, "owner") == "" || stringField(action, "unblock") == "" {
		t.Fatalf("conclusion resume argv or owner inconsistent with actual response: %#v vs %#v", action, env.NextArgv)
	}
}
