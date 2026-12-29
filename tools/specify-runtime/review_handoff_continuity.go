package main

import (
	"encoding/json"
	"path/filepath"
)

// A Review interruption advances workflow CAS but does not issue a new Implement
// handoff. Keep its identity only in the existing private mutation receipt.
type reviewHandoffBinding struct {
	Revision int    `json:"revision"`
	SHA256   string `json:"sha256"`
}

func validReviewHandoffBinding(receipt workflowMutationReceipt) bool {
	b := receipt.ReviewHandoff
	if b == nil {
		return true
	}
	if receipt.Stage != "review" || b.Revision < 1 || b.Revision >= receipt.Revision || !isLowerSHA256(b.SHA256) {
		return false
	}
	switch receipt.Operation {
	case "block", "reconcile-blocker":
		return receipt.Status == "blocked"
	case "resolve":
		return receipt.Status == "active"
	}
	return false
}

func resolvedReviewBlock(state workflowState) bool {
	return state.Stage == "review" && state.Status == "active" &&
		stringField(state.LastBlockerResolution, "stage") == "review" &&
		intField(state.LastBlockerResolution, "resolved_revision") == state.Revision
}

func reviewHandoffForMutation(root string, feature workflowFeature, previous workflowState, next workflowMutationReceipt) *reviewHandoffBinding {
	if previous.Stage != "review" || next.Stage != "review" {
		return nil
	}
	switch next.Operation {
	case "block":
		if previous.Status != "active" {
			return nil
		}
		if !resolvedReviewBlock(previous) {
			raw, err := secureProjectReadFile(root, feature.Rel+"/"+implementationHandoffFilename)
			var handoff map[string]any
			if err != nil || json.Unmarshal(raw, &handoff) != nil {
				return nil
			}
			if intField(handoff, "source_revision") != previous.Revision && !reviewIsAcceptanceRepair(previous) {
				return nil
			}
			return &reviewHandoffBinding{Revision: previous.Revision, SHA256: fileContentSHA256(raw)}
		}
	case "reconcile-blocker", "resolve":
		if previous.Status != "blocked" {
			return nil
		}
	default:
		return nil
	}
	receipt, _, _, err := readWorkflowMutationReceipt(root, feature.Rel)
	if err != nil || receipt.Revision != previous.Revision || receipt.Status != previous.Status || receipt.WorkflowSHA256 != next.PreviousWorkflowSHA256 {
		return nil
	}
	return receipt.ReviewHandoff
}

func reviewIsAcceptanceRepair(state workflowState) bool {
	return stringField(state.LastReopen, "source_stage") == "accept" && stringField(state.LastReopen, "target_stage") == "review"
}

// A resolution note alone is not proof. Match both live files to the current
// runtime receipt before accepting a different source revision.
func reviewOriginRevision(root string, feature workflowFeature, state workflowState, handoffSHA string) int {
	if !resolvedReviewBlock(state) {
		return state.Revision
	}
	receipt, _, _, err := readWorkflowMutationReceipt(root, feature.Rel)
	if err != nil || receipt.Operation != "resolve" || receipt.Revision != state.Revision || receipt.ReviewHandoff == nil ||
		receipt.ReviewHandoff.SHA256 != handoffSHA || receipt.WorkflowSHA256 != optionalFileSHA256(filepath.Join(feature.Abs, "workflow.json")) {
		return 0
	}
	return receipt.ReviewHandoff.Revision
}
