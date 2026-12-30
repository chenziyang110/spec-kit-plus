package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
)

// Match the Work Board's case-insensitive path keys on Windows.
func e2eWorkPathKey(path string) string {
	if filepath.Separator == '\\' {
		return strings.ToLower(path)
	}
	return path
}

// E2E has no Activity: its exact run owner is the Work record and the frozen
// run state. Older prompts omitted task_ref. Do not edit the Work's identity or
// fence to recover that case; the existing exclusive native claim and frozen
// leader prove the run. Keep every other source/task acceptance check.
func e2eCloseoutWorkItem(root, scope string, work runcontrol.WorkItem, intents []runcontrol.WriteIntent) (string, error) {
	const prefix = ".planning/e2e/"
	runID := strings.TrimPrefix(scope, prefix)
	ref := "e2e:" + runID
	if scope != prefix+runID || !e2eRunIDPattern.MatchString(runID) {
		return "", fmt.Errorf("E2E binding requires exact .planning/e2e/<run-id> scope")
	}
	if strings.HasPrefix(work.TaskRef, "e2e:") {
		parts := strings.SplitN(work.TaskRef, "#", 2)
		if parts[0] != ref {
			return "", fmt.Errorf("E2E binding scope differs from native run owner; expected task_ref %s", ref)
		}
		if len(parts) == 2 {
			if parts[1] == "" {
				return "", fmt.Errorf("E2E task_ref must name a run or nonempty item within it; expected %s", ref)
			}
			return parts[1], nil
		}
		return "", nil
	}
	// An explicit different workflow/run must never be relabeled. Unqualified
	// legacy refs (including absent/agent-chosen labels) and whole-run E2E
	// spelling aliases can only use the exact native run claim below.
	if work.TaskRef != "sp-e2e:"+runID && work.TaskRef != "spx-e2e:"+runID {
		owner, _ := normalizeMutationWorkflowID(work.TaskRef)
		label := strings.ToLower(work.TaskRef)
		if strings.Contains(work.TaskRef, ":") || (owner != "" && owner != "sp-e2e") ||
			(strings.HasPrefix(label, "sp-") && label != "sp-e2e") ||
			(strings.HasPrefix(label, "spx-") && label != "spx-e2e") {
			return "", fmt.Errorf("Work task_ref does not identify the exact E2E run owner; expected %s", ref)
		}
	}
	service := e2eService{projectRoot: root, rootRef: scope, runID: runID, observed: map[string]string{}, pendingBlobs: map[string][]byte{}}
	state, err := service.readState()
	if err != nil {
		return "", err
	}
	if work.AgentID != state.LeaderID {
		return "", fmt.Errorf("legacy E2E Work must match the recorded run leader; use the exact Work for %s", ref)
	}
	claimStatus := runcontrol.WriteIntentActive
	if work.Status == runcontrol.WorkCompleted && state.Status != "active" {
		// Keep an already sealed proof readable after the reported E2E run and
		// Work both complete; do not use a completed legacy Work for an active run.
		claimStatus = runcontrol.WriteIntentReleased
	} else if work.Status != runcontrol.WorkActive {
		return "", fmt.Errorf("legacy E2E binding requires current active Work for %s", ref)
	}
	exact := false
	scopeKey := e2eWorkPathKey(scope)
	for _, intent := range intents {
		if intent.Confidence != runcontrol.IntentConfirmed || intent.Status != claimStatus {
			continue
		}
		key := e2eWorkPathKey(intent.Path)
		switch {
		case key == scopeKey:
			exact = true
		case key == ".planning" || key == ".planning/e2e" ||
			(strings.HasPrefix(key, prefix) && !strings.HasPrefix(key, scopeKey+"/")):
			return "", fmt.Errorf("legacy E2E Work claims more than the exact run scope %s; use its precise native owner", scope)
		}
	}
	if !exact {
		return "", fmt.Errorf("legacy E2E Work lacks an exact confirmed run claim for %s; inspect its native owner", scope)
	}
	return "", nil
}
