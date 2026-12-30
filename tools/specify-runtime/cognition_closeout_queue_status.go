package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
)

// Scoped task-packet availability has its own contract. Only augment the
// project-wide status, check and doctor responses with queue diagnostics.
func isCloseoutQueueStatusCommand(args []string) bool {
	if len(args) == 0 || (args[0] != "status" && args[0] != "check" && args[0] != "doctor") {
		return false
	}
	for _, arg := range args[1:] {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "task-packet" || name == "availability-json" {
			return false
		}
	}
	return true
}

func closeoutQueueInspectArgv(paths rt.Paths, id string) []string {
	if validCloseoutIntentID(id) {
		return closeoutRecoveryArgv(paths, "inspect", id, "")
	}
	return []string{"specify-runtime", "cognition", "closeout", "inspect", "--project-root", paths.Root, "--format", "json"}
}

// The durable intent queue is distinct from the graph's readiness/freshness.
// Observe it without acquiring an update/Do lock, replaying, or repairing.
// Reuse exact recovery inspection for the FIFO head, including source proof
// and committed-generation checks, instead of claiming that every pending
// intent is either blocked or proven replayable.
func inspectCloseoutQueueStatus(paths rt.Paths) map[string]any {
	intents, err := listCloseoutIntents(paths)
	if err != nil {
		result := map[string]any{
			"status": "blocked", "pending_count": nil, "blocked_reason": err.Error(),
			"recommended_next_action": "inspect_closeout_intent",
			"inspect_argv":            closeoutQueueInspectArgv(paths, ""),
		}
		// listCloseoutIntents fails closed on any unreadable or invalid entry.
		// Preserve the actual file count where it is observable, even though
		// such a queue has no safely determined FIFO head.
		if entries, readErr := os.ReadDir(filepath.Join(paths.RuntimeDir, "closeout-intents")); readErr == nil {
			count := 0
			for _, entry := range entries {
				if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
					count++
				}
			}
			result["pending_count"] = count
		}
		var replayErr *closeoutReplayError
		if errors.As(err, &replayErr) {
			result["blocked_intent_id"] = replayErr.IntentID
			result["inspect_argv"] = closeoutQueueInspectArgv(paths, replayErr.IntentID)
		}
		return result
	}
	if len(intents) == 0 {
		return map[string]any{"status": "empty", "pending_count": 0}
	}

	head := intents[0]
	result := map[string]any{
		"status": "pending", "pending_count": len(intents),
		"head_intent_id": head.ID, "head_state": head.State,
		"head_workflow": head.Workflow, "head_scope": head.Scope,
		"recommended_next_action": "inspect_closeout_intent",
		"inspect_argv":            closeoutQueueInspectArgv(paths, head.ID),
	}
	var stdout bytes.Buffer
	code := runCognitionCloseoutInspectCLI([]string{"--project-root", paths.Root, "--intent-id", head.ID, "--format", "json"}, &stdout)
	var inspected Envelope
	if err := json.Unmarshal(stdout.Bytes(), &inspected); err != nil {
		result["status"] = "blocked"
		result["blocked_intent_id"] = head.ID
		result["blocked_reason"] = "could not inspect the closeout queue head"
		return result
	}
	nextAction, _ := inspected.Data["recommended_next_action"].(string)
	if nextAction != "" {
		result["recommended_next_action"] = nextAction
	}
	if state, _ := inspected.Data["closeout_status"].(string); state != "" {
		result["head_closeout_status"] = state
	}
	for _, key := range []string{"quarantine_argv", "recovery_argv", "recovery_cwd", "recovery_instruction", "cause_code"} {
		if value, ok := inspected.Data[key]; ok {
			result[key] = value
		}
	}
	if code == 0 && ((nextAction == "replay_closeout_intent" && inspected.Data["replay_argv"] != nil) ||
		(nextAction == "resume_closeout_repair" && inspected.Data["repair_argv"] != nil)) {
		return result
	}
	result["status"] = "blocked"
	result["blocked_intent_id"] = head.ID
	result["blocked_reason"] = closeoutQueueBlockedReason(inspected)
	return result
}

func closeoutQueueBlockedReason(inspected Envelope) string {
	if detail, _ := inspected.Data["error"].(string); detail != "" {
		return detail
	}
	if issues, _ := inspected.Data["input_issues"].([]any); len(issues) > 0 {
		var messages []string
		for _, issue := range issues {
			if text, ok := issue.(string); ok && text != "" {
				messages = append(messages, text)
			}
		}
		if len(messages) > 0 {
			return strings.Join(messages, "; ")
		}
	}
	if state, _ := inspected.Data["closeout_status"].(string); state != "" {
		return state
	}
	if inspected.Summary != "" {
		return inspected.Summary
	}
	return "closeout queue head has no confirmed replay or repair route"
}

func writeCloseoutQueueStatusText(stdout io.Writer, queue map[string]any) {
	if queue == nil || queue["status"] == "empty" {
		return
	}
	pendingCount := queue["pending_count"]
	if pendingCount == nil {
		pendingCount = "unknown"
	}
	fmt.Fprintf(stdout, "closeout_queue=%s pending_count=%v", queue["status"], pendingCount)
	id, _ := queue["head_intent_id"].(string)
	if id == "" {
		id, _ = queue["blocked_intent_id"].(string)
	}
	if id != "" {
		fmt.Fprintf(stdout, " intent_id=%s", id)
	}
	fmt.Fprintln(stdout)
	if reason, _ := queue["blocked_reason"].(string); reason != "" {
		fmt.Fprintf(stdout, "closeout_queue_reason: %s\n", reason)
	}
	fmt.Fprint(stdout, "Inspect with the project-local runtime: cognition closeout inspect")
	if validCloseoutIntentID(id) {
		fmt.Fprintf(stdout, " --intent-id %s", id)
	}
	fmt.Fprintln(stdout, " --format json")
}
