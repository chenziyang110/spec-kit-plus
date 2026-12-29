package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProactiveReviewBlockResolveKeepsHandoff(t *testing.T) {
	for _, variant := range []string{"initial", "prepared", "repair", "changed", "rewritten", "missing-receipt", "changed-workflow", "unowned-drift"} {
		t.Run(variant, func(t *testing.T) {
			root, dir, rel := newReviewAcceptWorkflowFeature(t, "171-reentry")
			writeReviewAcceptWorkflowStateFixture(t, dir, "171-reentry", 4, "review", "active", nil)
			product := filepath.Join(root, "src", "product.txt")
			mustMkdir(t, filepath.Dir(product))
			writeTextFile(t, product, "original\n")
			declareReviewAcceptImplementationPaths(t, dir, "src/product.txt")
			handoff := filepath.Join(dir, implementationHandoffFilename)
			state := filepath.Join(dir, reviewStateFilename)
			mustWriteReviewAcceptJSON(t, handoff, reviewAcceptHandoffFixture(root, dir, 4))
			original := optionalFileSHA256(handoff)
			review := reviewAcceptService{projectRoot: root}
			workflow := NewWorkflowService(root)
			blockResolve := func(rev int) {
				t.Helper()
				block := workflow.Block(WorkflowBlockRequest{
					FeatureDir: rel, ExpectedRevision: rev, Category: "technical-failure", Owner: "agent",
					Cause: "simulator busy", Evidence: []string{"probe failed"},
					AttemptedRecovery: []WorkflowRecoveryAttempt{{Action: "retry", Result: "busy"}},
					AffectedScope:     []string{"review"}, ExactNextAction: "restore simulator", UnblockCriteria: "probe passes",
				})
				if block.Data["revision"] != rev+1 {
					t.Fatalf("block: %#v", block)
				}
				resolved := workflow.Resolve(WorkflowResolveRequest{FeatureDir: rel, ExpectedRevision: rev + 1, ResolutionEvidence: []string{"probe passed"}})
				if resolved.Status != "ok" || resolved.Data["revision"] != rev+2 {
					t.Fatalf("resolve: %#v", resolved)
				}
			}
			if variant == "prepared" || variant == "repair" {
				if event := review.prepareReview(rel, 4, false); event.Status != "ok" {
					t.Fatal(event.Summary, event.Blockers)
				}
			}
			before := optionalFileSHA256(state)
			blockResolve(4)
			if event := review.prepareReview(rel, 4, false); event.Data["error_code"] != "revision-conflict" {
				t.Fatal("stale caller was allowed")
			}
			revision := 6
			switch variant {
			case "prepared":
				blockResolve(6)
				revision = 8
			case "repair":
				authorizeReviewAcceptRepair(t, dir, "src/product.txt")
				writeTextFile(t, product, "repaired\n")
				audit := review.resumeReviewAudit(rel)
				if optionValue(audit.NextArgv, "--expected-revision", "") != "6" || !hasFlag(audit.NextArgv, "--restart-stale") {
					t.Fatalf("expected current CAS recovery: %v", audit.NextArgv)
				}
			case "changed", "rewritten":
				modified := readReviewAcceptJSON(t, handoff)
				if variant == "rewritten" {
					modified["source_revision"] = 6
				} else {
					modified["changed_after_block"] = true
				}
				mustWriteReviewAcceptJSON(t, handoff, modified)
			case "missing-receipt":
				if err := os.Remove(filepath.Join(root, workflowMutationReceiptRef(rel))); err != nil {
					t.Fatal(err)
				}
			case "changed-workflow":
				path := filepath.Join(dir, "workflow.json")
				modified := readReviewAcceptJSON(t, path)
				modified["summary"] = "changed outside workflow owner"
				mustWriteReviewAcceptJSON(t, path, modified)
			case "unowned-drift":
				writeTextFile(t, product, "unowned\n")
			}
			recoverable := variant == "initial" || variant == "prepared" || variant == "repair"
			event := review.prepareReview(rel, revision, !recoverable || variant == "repair")
			if !recoverable {
				if event.Status != "blocked" || optionalFileSHA256(state) != before {
					t.Fatalf("unproven continuation was admitted: %s", event.Summary)
				}
				return
			}
			if event.Status != "ok" || optionalFileSHA256(handoff) != original || intField(event.Data["source"].(map[string]any), "workflow_revision") != 4 {
				t.Fatalf("prepare lost original binding: %s %v", event.Summary, event.Blockers)
			}
			if variant == "prepared" && optionalFileSHA256(state) != before {
				t.Fatal("resolution discarded prepared evidence")
			}
			if validation := review.validateReviewEnvelope(rel); validation.Data["valid"] != true || validation.Data["fresh"] != true {
				t.Fatalf("validation: %v", validation.Data["errors"])
			}
		})
	}
}
