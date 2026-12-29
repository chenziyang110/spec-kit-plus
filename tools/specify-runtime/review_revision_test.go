package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func reviewWorkflowShowMatches(env Envelope, root, rel string) bool {
	want := []string{"workflow", "show", "--feature-dir", rel, "--format", "json", "--project-root", root}
	return len(env.ShowArgv) > 0 && len(env.NextArgv) > 0 && equalStringSlices(env.ShowArgv[1:], want) && equalStringSlices(env.NextArgv[1:], want)
}

func assertReviewWorkflowConflict(t *testing.T, code int, out *bytes.Buffer, root, rel, stage string, expected, actual int) {
	t.Helper()
	env := readReviewAcceptEnvelope(t, out.Bytes())
	if code != 10 || env.Data["error_code"] != "revision-conflict" || env.Data["expected_revision"] != float64(expected) || env.Data["actual_revision"] != float64(actual) || env.Data["stage"] != stage || !reviewWorkflowShowMatches(env, root, rel) {
		t.Errorf("revision conflict must expose authoritative versions and read-only project-bound workflow show (exit %d): %s", code, out.String())
	}
}

func TestProactiveReviewRevisionRecovery(t *testing.T) {
	root, dir, rel := newReviewAcceptWorkflowFeature(t, "104-review-revision")
	writeReviewAcceptWorkflowStateFixture(t, dir, "104-review-revision", 4, "review", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(dir, implementationHandoffFilename), reviewAcceptHandoffFixture(root, dir, 4))
	workflowPath := filepath.Join(dir, "workflow.json")
	handoffPath := filepath.Join(dir, implementationHandoffFilename)
	beforeWorkflow, beforeHandoff := optionalFileSHA256(workflowPath), optionalFileSHA256(handoffPath)
	for _, command := range []string{"prepare", "closeout"} {
		t.Run(command, func(t *testing.T) {
			var out bytes.Buffer
			code := runReview([]string{command, "--project-root", root, "--feature-dir", rel, "--expected-revision", "3", "--format", "json"}, &out)
			assertReviewWorkflowConflict(t, code, &out, root, rel, "review", 3, 4)
			if optionalFileSHA256(workflowPath) != beforeWorkflow || optionalFileSHA256(handoffPath) != beforeHandoff {
				t.Fatal("revision conflict changed workflow or handoff")
			}
			if _, err := os.Stat(filepath.Join(dir, reviewStateFilename)); !os.IsNotExist(err) {
				t.Fatalf("stale review created a state: %v", err)
			}
		})
	}
	t.Run("missing state audit", func(t *testing.T) {
		var out bytes.Buffer
		if code := runReview([]string{"resume-audit", "--project-root", root, "--feature-dir", rel, "--format", "json"}, &out); code != 0 {
			t.Fatalf("audit exit=%d %s", code, out.String())
		}
		env := readReviewAcceptEnvelope(t, out.Bytes())
		if !reviewWorkflowShowMatches(env, root, rel) {
			t.Fatalf("missing review state must not suggest placeholder revision: %s", out.String())
		}
	})
	t.Run("different handoff source", func(t *testing.T) {
		mustWriteReviewAcceptJSON(t, handoffPath, reviewAcceptHandoffFixture(root, dir, 3))
		digest := optionalFileSHA256(handoffPath)
		var out bytes.Buffer
		code := runReview([]string{"prepare", "--project-root", root, "--feature-dir", rel, "--expected-revision", "4", "--format", "json"}, &out)
		env := readReviewAcceptEnvelope(t, out.Bytes())
		if code != 10 || env.Data["error_code"] != "implementation-handoff-revision-conflict" || env.Data["source_revision"] != float64(3) || env.Data["workflow_revision"] != float64(4) || !reviewWorkflowShowMatches(env, root, rel) || optionalFileSHA256(handoffPath) != digest {
			t.Fatalf("handoff revision is not caller CAS (exit %d): %s", code, out.String())
		}
	})
	t.Run("current revision but wrong stage", func(t *testing.T) {
		writeReviewAcceptWorkflowStateFixture(t, dir, "104-review-revision", 4, "implement", "active", nil)
		var out bytes.Buffer
		code := runReview([]string{"prepare", "--project-root", root, "--feature-dir", rel, "--expected-revision", "4", "--format", "json"}, &out)
		env := readReviewAcceptEnvelope(t, out.Bytes())
		if code != 10 || env.Data["error_code"] != "invalid-review-stage" || env.Data["required_stage"] != "review" || env.Data["stage"] != "implement" || !reviewWorkflowShowMatches(env, root, rel) {
			t.Fatalf("wrong owner stage must expose actual stage (exit %d): %s", code, out.String())
		}
	})
	t.Run("stale audit cannot reuse an old source revision", func(t *testing.T) {
		root, dir, rel := newReviewAcceptWorkflowFeature(t, "106-review-recovery")
		writeReviewAcceptWorkflowStateFixture(t, dir, "106-review-recovery", 4, "review", "active", nil)
		mustMkdir(t, filepath.Join(root, "src"))
		productPath := filepath.Join(root, "src", "product.txt")
		writeTextFile(t, productPath, "before Review repair\n")
		mustWriteReviewAcceptJSON(t, filepath.Join(dir, implementationHandoffFilename), reviewAcceptHandoffFixture(root, dir, 4))
		var out bytes.Buffer
		if code := runReview([]string{"prepare", "--project-root", root, "--feature-dir", rel, "--expected-revision", "4", "--format", "json"}, &out); code != 0 {
			t.Fatalf("prepare failed (exit %d): %s", code, out.String())
		}
		authorizeReviewAcceptRepair(t, dir, "src/product.txt")
		writeTextFile(t, productPath, "after review-owned repair\n")
		writeReviewAcceptWorkflowStateFixture(t, dir, "106-review-recovery", 5, "review", "active", nil)
		before := optionalFileSHA256(filepath.Join(dir, reviewStateFilename))
		for _, command := range []string{"resume-audit", "validate"} {
			out.Reset()
			code := runReview([]string{command, "--project-root", root, "--feature-dir", rel, "--format", "json"}, &out)
			env := readReviewAcceptEnvelope(t, out.Bytes())
			if code != 0 || env.Data["recovery_owner"] != "workflow" || env.Data["review_source_revision"] != float64(4) || env.Data["workflow_revision"] != float64(5) || !reviewWorkflowShowMatches(env, root, rel) || optionalFileSHA256(filepath.Join(dir, reviewStateFilename)) != before {
				t.Errorf("%s repeated stale mutation advice (exit %d): %s", command, code, out.String())
			}
		}
	})
}

func TestProactiveAcceptRevisionRecovery(t *testing.T) {
	root, dir, rel := newReviewAcceptWorkflowFeature(t, "105-accept-revision")
	writeReviewAcceptWorkflowStateFixture(t, dir, "105-accept-revision", 9, "accept", "active", nil)
	mustWriteReviewAcceptJSON(t, filepath.Join(dir, implementationHandoffFilename), reviewAcceptHandoffFixture(root, dir, 8))
	reviewState := approvedReviewStateFixture(t, root, dir, rel, 8)
	reviewPath, acceptancePath := filepath.Join(dir, reviewStateFilename), filepath.Join(dir, humanAcceptanceFilename)
	mustWriteReviewAcceptJSON(t, reviewPath, reviewState)
	state := newHumanAcceptanceState(reviewAcceptFeature{id: "105-accept-revision", abs: dir, rel: rel}, readReviewAcceptJSON(t, filepath.Join(dir, implementationHandoffFilename)), reviewState, optionalFileSHA256(filepath.Join(dir, implementationHandoffFilename)), optionalFileSHA256(reviewPath))
	state["status"] = "rejected"
	state["findings"] = []any{map[string]any{"id": "HA-1", "route": "sp-review", "status": "open", "scenario_id": "HA-S-1", "step_id": "step-1", "expected": "Action succeeds.", "observed": "Action failed.", "evidence": []any{"sanitized fixture failure"}}}
	state["overall"] = map[string]any{"verdict": "fail", "human_decision": "reject", "next_command": "sp-review"}
	mustWriteReviewAcceptJSON(t, acceptancePath, state)
	beforeState, beforeWorkflow, beforeReview := optionalFileSHA256(acceptancePath), optionalFileSHA256(filepath.Join(dir, "workflow.json")), optionalFileSHA256(reviewPath)
	for _, command := range []string{"closeout", "route-repair"} {
		t.Run(command, func(t *testing.T) {
			var out bytes.Buffer
			args := []string{command, "--project-root", root, "--feature-dir", rel, "--expected-revision", "8", "--format", "json"}
			if command == "route-repair" {
				args = append(args, "--finding-id", "HA-1", "--route", "sp-review", "--evidence", "sanitized fixture failure")
			}
			code := runAccept(args, &out)
			assertReviewWorkflowConflict(t, code, &out, root, rel, "accept", 8, 9)
			if optionalFileSHA256(acceptancePath) != beforeState || optionalFileSHA256(filepath.Join(dir, "workflow.json")) != beforeWorkflow || optionalFileSHA256(reviewPath) != beforeReview {
				t.Errorf("stale acceptance command mutated source artifacts (acceptance before=%s after=%s)", beforeState, optionalFileSHA256(acceptancePath))
			}
			for _, name := range []string{humanAcceptanceRepairBackupName, humanAcceptanceRepairJournalName} {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Errorf("stale acceptance created %s: %v", name, err)
				}
			}
		})
	}
	t.Run("current revision but wrong stage", func(t *testing.T) {
		writeReviewAcceptWorkflowStateFixture(t, dir, "105-accept-revision", 9, "review", "active", nil)
		var out bytes.Buffer
		code := runAccept([]string{"route-repair", "--project-root", root, "--feature-dir", rel, "--expected-revision", "9", "--finding-id", "HA-1", "--route", "sp-review", "--evidence", "sanitized fixture failure", "--format", "json"}, &out)
		env := readReviewAcceptEnvelope(t, out.Bytes())
		if code != 10 || env.Data["error_code"] != "invalid-acceptance-repair-stage" || env.Data["stage"] != "review" || !reviewWorkflowShowMatches(env, root, rel) || optionalFileSHA256(acceptancePath) != beforeState {
			t.Fatalf("route repair must be refused before writing wrong-stage artifacts (exit %d): %s", code, out.String())
		}
		for _, name := range []string{humanAcceptanceRepairBackupName, humanAcceptanceRepairJournalName} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Errorf("wrong-stage acceptance created %s: %v", name, err)
			}
		}
	})
	t.Run("malformed explicit revision", func(t *testing.T) {
		var out bytes.Buffer
		code := runAccept([]string{"closeout", "--project-root", root, "--feature-dir", rel, "--expected-revision", "bogus", "--format", "json"}, &out)
		env := readReviewAcceptEnvelope(t, out.Bytes())
		if code == 0 || env.Status != "usage-error" {
			t.Fatalf("malformed explicit revision must not become current revision (exit %d): %s", code, out.String())
		}
	})
}
