package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/specvalidate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/workerdelta"
)

var implementTaskTerminalStatuses = map[string]bool{"accepted": true, "deferred": true}

type implementResultScopeError struct {
	Paths         []string
	ProjectRoot   string
	WorkID        string
	PacketBound   bool
	RuntimeReason string
}

func (err *implementResultScopeError) Error() string {
	if err == nil {
		return "changed_files outside expected_write_scope"
	}
	message := "changed_files outside expected_write_scope: " + strings.Join(err.Paths, ", ")
	if strings.TrimSpace(err.RuntimeReason) != "" {
		message += "; no matching confirmed execution scope amendment: " + err.RuntimeReason
	}
	return message
}

type implementWorkflowSnapshot struct {
	Present          bool
	Raw              []byte
	Revision         int
	Stage            string
	Status           string
	Summary          string
	Blocker          any
	ResolutionAction any
}

// Preserve the exact snapshot that failed the precondition through the shared
// Tasks/Implement error writer. A re-read must not rebind or reopen anything.
type taskSnapshotConflict struct {
	message, root, resource string
	expected, actual        int
	show                    []string
}

func (e *taskSnapshotConflict) Error() string { return e.message }

func taskArtifactQuery(ref string) []string {
	return []string{"specify-runtime", "artifact", "show", "--path", ref, "--view", "summary", "--format", "json"}
}

func taskWorkflowConflict(root, featureRef string, expected int, state implementWorkflowSnapshot) error {
	show := workflowShowArgv(workflowFeature{Rel: featureRef})
	if !state.Present {
		// No workflow is legal for this operation (revision zero). Show the
		// existing package rather than advertising a missing workflow.json.
		show = taskArtifactQuery(featureRef + "/task-index.json")
	}
	return &taskSnapshotConflict{
		message: fmt.Sprintf("workflow revision is stale: expected %d but current revision is %d", expected, state.Revision),
		root:    root, resource: "workflow", expected: expected, actual: state.Revision, show: show,
	}
}

func runImplementTaskNext(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	workflow, err := loadImplementWorkflowSnapshot(root, feature)
	if err != nil {
		return nil, err
	}
	if workflow.Status == "blocked" {
		return implementWorkflowBlockedDecision(workflow), nil
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	return resolveImplementTaskNext(root, feature, index, workflow), nil
}

func runImplementPacketCompile(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	featureRef, err := filepath.Rel(root, feature)
	if err != nil || featureRef == "." || featureRef == ".." || strings.HasPrefix(featureRef, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("feature directory must stay below the project root")
	}
	featureRef = filepath.ToSlash(featureRef)
	featureID := strings.TrimSpace(filepath.Base(filepath.Clean(feature)))
	if featureID == "" || featureID == "." || featureID == string(filepath.Separator) {
		return nil, fmt.Errorf("feature directory must have a stable feature id")
	}
	taskID, err := normalizeTaskControlID(optionValue(args, "--task-id", ""))
	if err != nil {
		return nil, err
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	position, task, err := findImplementTask(index, taskID)
	if err != nil {
		return nil, err
	}
	packet, err := buildImplementTaskPacket(root, feature, taskID, index, position, task)
	if err != nil {
		return nil, err
	}
	packetBytes, err := marshalTaskControlJSON(packet)
	if err != nil {
		return nil, err
	}
	packetRef := filepath.ToSlash(filepath.Join("implementation-review", "packets", taskID+".json"))
	task["packet_ref"] = packetRef
	indexBytes, err := marshalTaskControlJSON(index)
	if err != nil {
		return nil, err
	}
	receipt, err := applyFileTransaction(root, "implement.packet.compile", []fileTransactionUpdate{
		{Path: filepath.Join(feature, filepath.FromSlash(packetRef)), Content: packetBytes, Perm: 0o644},
		{Path: filepath.Join(feature, "task-index.json"), Content: indexBytes, Perm: 0o644},
	})
	if err != nil {
		return nil, err
	}
	result := fileTransactionReceiptMap(receipt)
	result["status"] = "ok"
	result["task_id"] = taskID
	result["packet_ref"] = packetRef
	result["path"] = filepath.ToSlash(filepath.Join(featureRef, packetRef))
	result["sha256"] = taskControlSHA256(packetBytes)
	return result, nil
}

// buildImplementTaskPacket is shared by compilation and read-only receipt verification.
func buildImplementTaskPacket(root, feature, taskID string, index map[string]any, position int, task map[string]any) (map[string]any, error) {
	featureID := filepath.Base(filepath.Clean(feature))
	featureRef, err := filepath.Rel(root, feature)
	if err != nil || featureRef == "." || featureRef == ".." || strings.HasPrefix(featureRef, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("feature directory must stay below the project root")
	}
	template, err := readImplementJSONMap(filepath.Join(root, ".specify", "templates", "task-packet-template.json"))
	if err != nil {
		return nil, fmt.Errorf("task-packet template is invalid or missing: %w", err)
	}
	packet := cloneJSONMap(template)
	packet["version"] = 2
	packet["cognition_delta_contract"] = workerdelta.Contract(taskID)
	packet["feature_id"] = featureID
	packet["task_id"] = taskID
	packet["source_task_ref"] = fmt.Sprintf("task-index.json#/tasks/%d", position)
	packet["source_revision"] = index["source_revision"]
	packet["objective"] = task["objective"]
	packet["policy_refs"] = mergeImplementTaskLists(index["policy_refs"], task["policy_refs"])
	packet["user_confirmed_deferral_refs"] = mergeImplementTaskLists(index["user_confirmed_deferral_refs"], task["user_confirmed_deferral_refs"])
	packet["implementation_target_ref"] = firstImplementTaskValue(task["implementation_target_ref"], index["implementation_target_ref"])
	packet["authoritative_refs"] = mergeImplementTaskLists(task["authoritative_refs"], task["required_refs"])
	readScope := anyStringSlice(task["read_scope"])
	if err := validateTaskControlProductScope(taskID, "read_scope", readScope); err != nil {
		return nil, err
	}
	writeScope := anyStringSlice(task["expected_write_scope"])
	if err := validateTaskControlProductScope(taskID, "expected_write_scope", writeScope); err != nil {
		return nil, err
	}
	packet["read_scope"] = stringsToAny(readScope)
	packet["write_scope"] = stringsToAny(writeScope)
	packet["bookkeeping_write_scope"] = stringsToAny(implementTaskBookkeepingScope(filepath.ToSlash(featureRef), taskID))
	packet["forbidden_drift"] = stringsToAny(anyStringSlice(task["forbidden_drift"]))
	packetAcceptanceRefs := mergeImplementTaskLists(task["acceptance_refs"], task["required_refs"])
	if specvalidate.HasSourceRequirementCoverage(index) {
		packetAcceptanceRefs = mergeImplementTaskLists(task["acceptance_refs"])
		requirementRefs, err := specvalidate.SourceRequirementRefsForTask(index, task)
		if err != nil {
			return nil, err
		}
		packet["source_requirement_refs"] = stringsToAny(requirementRefs)
	} else if len(packetAcceptanceRefs) == 0 {
		packetAcceptanceRefs = mergeImplementTaskLists(index["acceptance_refs"])
	}
	packet["acceptance_refs"] = packetAcceptanceRefs
	packet["must_preserve_refs"] = mergeImplementTaskLists(task["must_preserve_refs"], task["must_preserve_ids"])
	packet["consequence_obligation_refs"] = mergeImplementTaskLists(task["consequence_obligation_refs"], task["consequence_obligation_ids"])
	packet["capability_operation_refs"] = mergeImplementTaskLists(task["capability_operation_refs"], task["capability_operations"])
	packet["fidelity_refs"] = mergeImplementTaskLists(task["fidelity_refs"])
	if ui, ok := task["ui_contract"].(map[string]any); ok {
		packet["ui_contract"] = cloneJSONValue(ui)
	}
	if policy, ok := index["validation_policy"].(map[string]any); ok {
		packet["validation_policy"] = cloneJSONValue(policy)
	}
	packet["task_checks"] = stringsToAny(anyStringSlice(task["task_checks"]))
	packet["required_validation"] = stringsToAny(anyStringSlice(task["verification"]))
	packet["required_consumer_evidence"] = stringsToAny(anyStringSlice(task["consumer_surfaces"]))
	packet["test_case_refs"] = stringsToAny(anyStringSlice(task["test_case_refs"]))
	packet["test_data_refs"] = stringsToAny(anyStringSlice(task["test_data_refs"]))
	packet["test_design_handoff_ref"] = cloneJSONValue(index["test_design_handoff_ref"])
	packet["test_design_handoff_sha256"] = cloneJSONValue(index["test_design_handoff_sha256"])
	packet["test_design_source_fingerprint"] = cloneJSONValue(index["test_design_source_fingerprint"])
	packet["test_design_state_revision"] = cloneJSONValue(index["test_design_state_revision"])
	packet["test_design_artifact_digests"] = cloneJSONValue(index["test_design_artifact_digests"])
	packet["done_condition"] = stringsToAny(anyStringSlice(task["acceptance"]))
	packet["stop_and_reopen_conditions"] = stringsToAny(anyStringSlice(task["stop_and_reopen_conditions"]))
	packet["recovery"] = cloneJSONValue(task["recovery"])
	if strings.TrimSpace(anyString(packet["objective"])) == "" {
		return nil, fmt.Errorf("task %s has no objective", taskID)
	}
	return packet, nil
}

// These are the exact canonical artifacts updated by task start/result/accept.
// They are declared separately from product source and remain CLI-owned.
func implementTaskBookkeepingScope(featureRef, taskID string) []string {
	feature := filepath.FromSlash(featureRef)
	paths := []string{
		"task-index.json", "tasks.md", "workflow.json", "implement-tracker.md",
		"implementation-review/execution-state.json",
		"implementation-review/tasks/" + taskID + ".json",
		"worker-results/" + taskID + ".json",
	}
	for i, path := range paths {
		paths[i] = filepath.ToSlash(filepath.Join(feature, filepath.FromSlash(path)))
	}
	return paths
}

func runImplementTaskStart(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	taskID, err := normalizeTaskControlID(optionValue(args, "--task-id", ""))
	if err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(optionValue(args, "--execution-mode", "leader-direct")))
	if mode != "leader-direct" && mode != "delegated" && mode != "managed-team" {
		return nil, fmt.Errorf("execution_mode must be leader-direct, delegated, or managed-team")
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	position, task, err := findImplementTask(index, taskID)
	if err != nil {
		return nil, err
	}
	status := taskControlStatus(task)
	if status != "pending" && status != "ready" && status != "blocked" && status != "failed" {
		return nil, fmt.Errorf("task %s cannot start from status %s", taskID, status)
	}
	if unmet := unmetImplementTaskDependencies(index, task); len(unmet) > 0 {
		return nil, fmt.Errorf("task %s has unmet dependencies: %s", taskID, strings.Join(unmet, ", "))
	}
	lifecycleRef := filepath.ToSlash(filepath.Join("implementation-review", "tasks", taskID+".json"))
	lifecyclePath := filepath.Join(feature, filepath.FromSlash(lifecycleRef))
	var lifecycle map[string]any
	if pathExists(lifecyclePath) {
		lifecycle, err = readImplementJSONMap(lifecyclePath)
		if err != nil {
			return nil, fmt.Errorf("task lifecycle is invalid: %w", err)
		}
	} else {
		lifecycle, err = newImplementTaskLifecycle(root, index, position, taskID)
		if err != nil {
			return nil, err
		}
	}
	revision := intFromAny(lifecycle["revision"]) + 1
	packetRef := strings.TrimSpace(optionValue(args, "--packet-ref", ""))
	if packetRef == "" {
		packetRef = strings.TrimSpace(anyString(task["packet_ref"]))
	}
	if mode != "leader-direct" && packetRef == "" {
		return nil, fmt.Errorf("%s execution requires a CLI-compiled packet_ref", mode)
	}
	if mode != "leader-direct" {
		packetRef, err = validateImplementTaskPacketRef(root, feature, packetRef, taskID)
		if err != nil {
			return nil, err
		}
	}
	featureID := strings.TrimSpace(anyString(index["feature_id"]))
	if featureID == "" {
		featureID = strings.TrimSpace(filepath.Base(filepath.Clean(feature)))
	}
	taskPacketProjectRef := ""
	if packetRef != "" {
		taskPacketProjectRef = projectRelativeSlash(root, filepath.Join(feature, filepath.FromSlash(packetRef)))
	}
	workClaim, err := claimCurrentWorkScope(currentWorkScopeClaimRequest{
		ProjectRoot: root,
		Args:        args,
		AllowedTaskRef: []string{
			"implement:" + featureID,
			featureID + "#" + taskID,
		},
		WriteScope:                           anyStringSlice(task["expected_write_scope"]),
		Reason:                               "claim-before-start for implement:" + featureID + "#" + taskID,
		UseCurrentConfirmedScopeWhenEmpty:    true,
		AllowDeclaredNoWriteWhenScopeIsEmpty: true,
		AllowExecutionGuardReceipt:           true,
		PacketRef:                            taskPacketProjectRef,
	})
	if err != nil {
		return nil, err
	}
	lifecycle["revision"] = revision
	lifecycle["execution_mode"] = mode
	lifecycle["packet_ref"] = nullableImplementTaskString(packetRef)
	lifecycle["status"] = "in_progress"
	lifecycle["blockers"] = []any{}
	lifecycle["recovery"] = nil
	task["status"] = "in_progress"
	task["lifecycle_ref"] = lifecycleRef
	state, err := loadImplementExecutionState(feature, index)
	if err != nil {
		return nil, err
	}
	state["revision"] = intFromAny(state["revision"]) + 1
	state["status"] = "executing"
	state["current_task"] = taskID
	state["next_action"] = fmt.Sprintf("Complete %s and record its structured result.", taskID)
	payload, err := commitImplementTaskState(root, feature, "implement.task.start", index, state, map[string]map[string]any{lifecycleRef: lifecycle}, nil, nil)
	if err != nil {
		return nil, err
	}
	payload["task_id"] = taskID
	payload["task_status"] = "in_progress"
	payload["revision"] = revision
	payload["work_claim"] = workClaim
	return payload, nil
}

func runImplementResultMerge(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	taskID, err := normalizeTaskControlID(optionValue(args, "--task-id", ""))
	if err != nil {
		return nil, err
	}
	rawResult, inputBytes, err := readImplementTaskResultWithInput(args, root)
	inputErr := err
	if err != nil && len(inputBytes) == 0 {
		return nil, err
	}
	conditions, err := implementResultOwnerPreconditions(root, feature, taskID)
	if err != nil {
		return nil, err
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	_, task, err := findImplementTask(index, taskID)
	if err != nil {
		return nil, err
	}
	resultPath := filepath.Join(feature, "worker-results", taskID+".json")

	reject := func(cause error) error {
		if saveErr := persistImplementRejectedSubmission(root, feature, taskID, inputBytes, cause.Error(), conditions); saveErr != nil {
			return fmt.Errorf("%w; rejected submission accounting could not be saved: %v", cause, saveErr)
		}
		return cause
	}
	if inputErr != nil {
		return nil, reject(inputErr)
	}
	result, workerStatus, err := normalizeImplementTaskResult(rawResult, taskID)
	if err != nil {
		return nil, reject(err)
	}
	if scopeErr := validateImplementResultWriteScope(task, result); scopeErr != nil {
		packetBound, amendmentErr := validateImplementResultAgainstCurrentExecutionScope(root, feature, taskID, args, result)
		if amendmentErr != nil {
			if typed, ok := scopeErr.(*implementResultScopeError); ok {
				typed.ProjectRoot = root
				typed.WorkID = strings.TrimSpace(optionValue(args, "--current-work-id", os.Getenv("SPECIFY_WORK_ID")))
				typed.PacketBound = packetBound
				typed.RuntimeReason = amendmentErr.Error()
				return nil, reject(typed)
			}
			return nil, reject(scopeErr)
		}
	}
	lifecycleRef := filepath.ToSlash(filepath.Join("implementation-review", "tasks", taskID+".json"))
	lifecycle, err := readImplementJSONMap(filepath.Join(feature, filepath.FromSlash(lifecycleRef)))
	if err != nil {
		return nil, fmt.Errorf("task lifecycle is missing or invalid: %w", err)
	}
	lifecycleStatus := strings.ToLower(strings.TrimSpace(anyString(lifecycle["status"])))
	if lifecycleStatus != "in_progress" && lifecycleStatus != "blocked" && lifecycleStatus != "failed" {
		return nil, fmt.Errorf("task %s cannot record a result from status %s", taskID, lifecycleStatus)
	}
	if workerStatus == "success" {
		validation, _ := result["validation_results"].([]any)
		blockers, _ := result["blockers"].([]any)
		if err := validateImplementTaskAcceptanceEvidence(task, validation, blockers); err != nil {
			return nil, reject(fmt.Errorf("successful worker result is not acceptance-ready: %w; required field validation_results is an array of objects with command and status (passed|failed|skipped); example: {\"task_id\":%q,\"status\":\"success\",\"changed_files\":[],\"validation_results\":[{\"command\":\"go test ./...\",\"status\":\"passed\",\"summary\":\"ok\"}],\"blockers\":[]}; task %s remains %s", err, taskID, taskID, lifecycleStatus))
		}
	}
	statusMap := map[string]string{"success": "implemented", "blocked": "blocked", "failed": "failed"}
	taskStatus := statusMap[workerStatus]
	resultRef := filepath.ToSlash(filepath.Join("worker-results", taskID+".json"))
	revision := intFromAny(lifecycle["revision"]) + 1
	previous, resultCondition, err := loadCanonicalWorkerResult(root, resultPath)
	if err != nil {
		return nil, err
	}
	attempt := fmt.Sprintf("%s:revision-%d", taskID, intFromAny(lifecycle["revision"]))
	result, err = workerdelta.Append(previous, result, inputBytes, workerStatus, "", projectRelativeSlash(root, resultPath), attempt, revision)
	if err != nil {
		return nil, err
	}
	conditions = append(conditions, resultCondition)
	lifecycle["revision"] = revision
	lifecycle["status"] = taskStatus
	lifecycle["result_ref"] = resultRef
	lifecycle["changed_paths"] = stringsToAny(workerdelta.HistoryPaths(result))
	lifecycle["cognition_pending_submission_sequences"] = workerdelta.PendingSequences(result)
	lifecycle["validation"] = cloneJSONValue(result["validation_results"])
	lifecycle["blockers"] = cloneJSONValue(result["blockers"])
	recoveryActions := anyStringSlice(result["suggested_recovery_actions"])
	if len(recoveryActions) > 0 {
		lifecycle["recovery"] = map[string]any{"actions": stringsToAny(recoveryActions)}
	} else {
		lifecycle["recovery"] = nil
	}
	if ui, ok := result["ui_verification"].(map[string]any); ok {
		lifecycle["ui_verification"] = cloneJSONValue(ui)
	}
	if evidence, ok := result["obligation_evidence"].([]any); ok {
		lifecycle["obligation_evidence"] = cloneJSONValue(evidence)
	}
	task["status"] = taskStatus
	task["result_ref"] = resultRef
	state, err := loadImplementExecutionState(feature, index)
	if err != nil {
		return nil, err
	}
	state["revision"] = intFromAny(state["revision"]) + 1
	state["status"] = taskStatus
	if workerStatus == "success" {
		state["status"] = "validating"
	}
	state["current_task"] = taskID
	if workerStatus == "success" {
		state["next_action"] = fmt.Sprintf("Validate and accept %s.", taskID)
	} else {
		state["next_action"] = fmt.Sprintf("Recover %s before continuing.", taskID)
	}
	failed := anyStringSlice(state["failed_task_ids"])
	failed = removeImplementTaskString(failed, taskID)
	if workerStatus == "failed" {
		failed = append(failed, taskID)
	}
	state["failed_task_ids"] = stringsToAny(failed)
	resultBytes, err := marshalTaskControlJSON(result)
	if err != nil {
		return nil, err
	}
	payload, err := commitImplementTaskStateWithPreconditions(root, feature, "implement.result.merge", index, state, map[string]map[string]any{lifecycleRef: lifecycle}, map[string][]byte{resultRef: resultBytes}, nil, conditions)
	if err != nil {
		return nil, err
	}
	payload["task_id"] = taskID
	payload["task_status"] = taskStatus
	payload["worker_status"] = workerStatus
	payload["result_ref"] = resultRef
	payload["revision"] = revision
	return payload, nil
}

func implementResultOwnerPreconditions(root, feature, taskID string) ([]fileTransactionPrecondition, error) {
	refs := []string{"task-index.json", "implementation-review/execution-state.json", "implementation-review/tasks/" + taskID + ".json"}
	conditions := []fileTransactionPrecondition{}
	for _, ref := range refs {
		target := filepath.Join(feature, filepath.FromSlash(ref))
		raw, err := secureProjectReadFile(root, projectRelativeSlash(root, target))
		if os.IsNotExist(err) {
			conditions = append(conditions, fileTransactionPrecondition{Path: target, MustNotExist: true})
			continue
		}
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, fileTransactionPrecondition{Path: target, ExpectedSHA256: workerdelta.Digest(raw)})
	}
	return conditions, nil
}

func persistImplementRejectedSubmission(root, feature, taskID string, raw []byte, reason string, conditions []fileTransactionPrecondition) error {
	target := filepath.Join(feature, "worker-results", taskID+".json")
	previous, condition, err := loadCanonicalWorkerResult(root, target)
	if err != nil {
		return err
	}
	stored, err := workerdelta.Append(previous, nil, raw, "rejected", reason, projectRelativeSlash(root, target), "", 0)
	if err != nil {
		return err
	}
	resultBytes, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	updates := []fileTransactionUpdate{{Path: target, Content: append(resultBytes, '\n'), Perm: 0o644}}
	lifecyclePath := filepath.Join(feature, "implementation-review", "tasks", taskID+".json")
	if lifecycle, readErr := readImplementJSONMap(lifecyclePath); readErr == nil {
		lifecycle["changed_paths"] = stringsToAny(workerdelta.HistoryPaths(stored))
		lifecycle["cognition_pending_submission_sequences"] = workerdelta.PendingSequences(stored)
		bytes, err := marshalTaskControlJSON(lifecycle)
		if err != nil {
			return err
		}
		updates = append(updates, fileTransactionUpdate{Path: lifecyclePath, Content: bytes, Perm: 0o644})
	} else if !os.IsNotExist(readErr) {
		return readErr
	}
	_, err = applyFileTransactionWithPreconditions(root, "implement.result.rejected", updates, append(conditions, condition))
	return err
}

func runImplementTaskAccept(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	taskID, err := normalizeTaskControlID(optionValue(args, "--task-id", ""))
	if err != nil {
		return nil, err
	}
	conditions, err := implementResultOwnerPreconditions(root, feature, taskID)
	if err != nil {
		return nil, err
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	_, task, err := findImplementTask(index, taskID)
	if err != nil {
		return nil, err
	}
	if taskControlStatus(task) != "implemented" {
		return nil, fmt.Errorf("task %s must be implemented before acceptance", taskID)
	}
	lifecycleRef := filepath.ToSlash(filepath.Join("implementation-review", "tasks", taskID+".json"))
	lifecycle, err := readImplementJSONMap(filepath.Join(feature, filepath.FromSlash(lifecycleRef)))
	if err != nil {
		return nil, fmt.Errorf("task lifecycle is missing or invalid: %w", err)
	}
	if lifecycle["status"] != "implemented" {
		return nil, fmt.Errorf("task %s must be implemented before acceptance", taskID)
	}
	validation, _ := lifecycle["validation"].([]any)
	blockers, _ := lifecycle["blockers"].([]any)
	if err := validateImplementTaskAcceptanceEvidence(task, validation, blockers); err != nil {
		return nil, err
	}
	if err := validateImplementTaskUIAcceptance(feature, task, lifecycle); err != nil {
		return nil, err
	}
	revision := intFromAny(lifecycle["revision"]) + 1
	resultRef := filepath.ToSlash(filepath.Join("worker-results", taskID+".json"))
	stored, resultCondition, err := loadCanonicalWorkerResult(root, filepath.Join(feature, filepath.FromSlash(resultRef)))
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, fmt.Errorf("task result is unavailable before acceptance")
	}
	if binding, present := stored["cognition_result_binding"].(map[string]any); present {
		if binding["result_ref"] != projectRelativeSlash(root, filepath.Join(feature, filepath.FromSlash(resultRef))) || intFromAny(binding["lifecycle_revision"]) != intFromAny(lifecycle["revision"]) || stored["task_id"] != taskID || !workerdelta.Same(stored["validation_results"], lifecycle["validation"]) || !workerdelta.Same(stored["blockers"], lifecycle["blockers"]) {
			return nil, fmt.Errorf("worker result is not the exact current lifecycle submission; merge it through implement result-merge before acceptance")
		}
	}
	if err := workerdelta.Accept(stored, projectRelativeSlash(root, filepath.Join(feature, filepath.FromSlash(lifecycleRef))), revision); err != nil {
		return nil, err
	}
	resultBytes, err := marshalTaskControlJSON(stored)
	if err != nil {
		return nil, err
	}
	conditions = append(conditions, resultCondition)
	lifecycle["revision"] = revision
	lifecycle["status"] = "accepted"
	task["status"] = "accepted"
	tasksPath := filepath.Join(feature, "tasks.md")
	rawTasks, err := os.ReadFile(tasksPath)
	if err != nil {
		return nil, fmt.Errorf("tasks.md is missing: %w", err)
	}
	projected, err := projectImplementTaskCheckbox(string(rawTasks), taskID, true)
	if err != nil {
		return nil, err
	}
	state, err := loadImplementExecutionState(feature, index)
	if err != nil {
		return nil, err
	}
	state["revision"] = intFromAny(state["revision"]) + 1
	completed := removeImplementTaskString(anyStringSlice(state["completed_task_ids"]), taskID)
	completed = append(completed, taskID)
	state["completed_task_ids"] = stringsToAny(completed)
	state["current_task"] = nil
	next := nextImplementTaskFromIndex(index)
	if next == nil {
		state["status"] = "resolved"
		state["next_action"] = "Run implementation convergence and closeout."
	} else {
		state["status"] = "executing"
		state["next_action"] = fmt.Sprintf("Start %s.", next["task_id"])
	}
	payload, err := commitImplementTaskStateWithPreconditions(root, feature, "implement.task.accept", index, state, map[string]map[string]any{lifecycleRef: lifecycle}, map[string][]byte{resultRef: resultBytes}, []byte(projected), conditions)
	if err != nil {
		return nil, err
	}
	payload["task_id"] = taskID
	payload["task_status"] = "accepted"
	payload["revision"] = revision
	if next == nil {
		payload["next_task_id"] = nil
	} else {
		payload["next_task_id"] = next["task_id"]
	}
	return payload, nil
}

func runImplementTaskReopen(args []string) (map[string]any, error) {
	root, feature, err := taskControlFeature(args)
	if err != nil {
		return nil, err
	}
	featureRel, err := filepath.Rel(root, feature)
	if err != nil {
		return nil, err
	}
	featureRef := filepath.ToSlash(featureRel)
	taskID, err := normalizeTaskControlID(optionValue(args, "--task-id", ""))
	if err != nil {
		return nil, err
	}
	expectedTaskRevision, ok := intOption(args, "--expected-task-revision")
	if !ok || expectedTaskRevision < 1 {
		return nil, fmt.Errorf("task-reopen requires --expected-task-revision as a positive integer")
	}
	expectedWorkflowRevision, ok := intOption(args, "--expected-workflow-revision")
	if !ok || expectedWorkflowRevision < 0 {
		return nil, fmt.Errorf("task-reopen requires --expected-workflow-revision as a non-negative integer")
	}
	reason := strings.TrimSpace(optionValue(args, "--reason", ""))
	if reason == "" {
		return nil, fmt.Errorf("task-reopen requires --reason")
	}
	evidence, err := uniqueStrings(optionValues(args, "--evidence"), "evidence", true)
	if err != nil {
		return nil, err
	}

	indexPath := filepath.Join(feature, "task-index.json")
	indexBefore, err := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, "task-index.json")))
	if err != nil {
		return nil, fmt.Errorf("task-index.json is invalid or missing: %w", err)
	}
	index, err := loadReadyImplementTaskIndex(root, feature)
	if err != nil {
		return nil, err
	}
	_, task, err := findImplementTask(index, taskID)
	if err != nil {
		return nil, err
	}
	if taskControlStatus(task) != "implemented" {
		return nil, fmt.Errorf("task %s can reopen only when task-index.json records status implemented", taskID)
	}
	lifecycleRef := filepath.ToSlash(filepath.Join("implementation-review", "tasks", taskID+".json"))
	lifecyclePath := filepath.Join(feature, filepath.FromSlash(lifecycleRef))
	lifecycleBefore, err := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, lifecycleRef)))
	if err != nil {
		return nil, fmt.Errorf("task lifecycle is missing or invalid: %w", err)
	}
	var lifecycle map[string]any
	if err := json.Unmarshal(lifecycleBefore, &lifecycle); err != nil || lifecycle == nil {
		return nil, fmt.Errorf("task lifecycle is missing or invalid")
	}
	if strings.ToLower(strings.TrimSpace(anyString(lifecycle["status"]))) != "implemented" {
		return nil, fmt.Errorf("task %s can reopen only from status implemented", taskID)
	}
	if strings.ToUpper(strings.TrimSpace(anyString(lifecycle["task_id"]))) != taskID {
		return nil, fmt.Errorf("task lifecycle identity does not match %s", taskID)
	}
	currentTaskRevision := intFromAny(lifecycle["revision"])
	if currentTaskRevision != expectedTaskRevision {
		return nil, &taskSnapshotConflict{
			message: fmt.Sprintf("task revision is stale: expected %d but current revision is %d", expectedTaskRevision, currentTaskRevision),
			root:    root, resource: "task", expected: expectedTaskRevision, actual: currentTaskRevision,
			show: taskArtifactQuery(featureRef + "/" + lifecycleRef),
		}
	}

	workflow, err := loadImplementWorkflowSnapshot(root, feature)
	if err != nil {
		return nil, err
	}
	if workflow.Revision != expectedWorkflowRevision {
		return nil, taskWorkflowConflict(root, featureRef, expectedWorkflowRevision, workflow)
	}
	if workflow.Present && workflow.Stage != "tasks" && workflow.Stage != "implement" {
		return nil, fmt.Errorf("task-reopen requires workflow stage tasks or implement, found %s", workflow.Stage)
	}
	if workflow.Present && workflow.Status != "active" && workflow.Status != "completed" && workflow.Status != "blocked" {
		return nil, fmt.Errorf("task-reopen cannot run from workflow status %s", workflow.Status)
	}

	validation, _ := lifecycle["validation"].([]any)
	blockers, _ := lifecycle["blockers"].([]any)
	acceptanceErr := validateImplementTaskAcceptanceEvidence(task, validation, blockers)
	uiAcceptanceErr := validateImplementTaskUIAcceptance(feature, task, lifecycle)
	resultRef := strings.TrimSpace(anyString(lifecycle["result_ref"]))
	expectedResultRef := filepath.ToSlash(filepath.Join("worker-results", taskID+".json"))
	indexedResultRef := strings.TrimSpace(anyString(task["result_ref"]))
	if indexedResultRef != "" && indexedResultRef != expectedResultRef {
		return nil, fmt.Errorf("task %s task-index result_ref must be %s before it can be reopened", taskID, expectedResultRef)
	}
	if resultRef == "" {
		resultRef = expectedResultRef
	} else if resultRef != expectedResultRef {
		return nil, fmt.Errorf("task %s result_ref must be %s before it can be reopened", taskID, expectedResultRef)
	}
	resultPath := filepath.Join(feature, filepath.FromSlash(resultRef))
	resultBefore, resultReadErr := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, resultRef)))
	var previousResult any
	if resultReadErr == nil {
		var resultPayload map[string]any
		resultPayload, unmarshalErr := workerdelta.Decode(resultBefore)
		if unmarshalErr != nil || resultPayload == nil {
			return nil, fmt.Errorf("current worker result is invalid and cannot be archived safely")
		}
		if err := workerdelta.ValidateStored(resultPayload); err != nil {
			return nil, fmt.Errorf("current worker result cannot be archived safely: %w", err)
		}
		previousResult = resultPayload
	} else if !os.IsNotExist(resultReadErr) {
		return nil, fmt.Errorf("current worker result cannot be read: %w", resultReadErr)
	}
	if acceptanceErr == nil && uiAcceptanceErr == nil {
		return nil, fmt.Errorf("task %s is acceptance-ready; use implement task-accept instead of reopening it", taskID)
	}

	tasksPath := filepath.Join(feature, "tasks.md")
	tasksBefore, err := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, "tasks.md")))
	if err != nil {
		return nil, fmt.Errorf("tasks.md is missing: %w", err)
	}
	projectedTasks, err := projectImplementTaskCheckbox(string(tasksBefore), taskID, false)
	if err != nil {
		return nil, err
	}
	statePath := filepath.Join(feature, "implementation-review", "execution-state.json")
	stateBefore, stateReadErr := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, "implementation-review", "execution-state.json")))
	state, err := loadImplementExecutionState(feature, index)
	if err != nil {
		return nil, err
	}
	if stateReadErr != nil && !os.IsNotExist(stateReadErr) {
		return nil, stateReadErr
	}

	historyRef := filepath.ToSlash(filepath.Join("implementation-review", "task-reopen-history", taskID, fmt.Sprintf("revision-%d.json", currentTaskRevision)))
	historyPath := filepath.Join(feature, filepath.FromSlash(historyRef))
	previous := map[string]any{
		"revision": currentTaskRevision, "status": lifecycle["status"], "result_ref": lifecycle["result_ref"],
		"changed_paths": cloneJSONValue(lifecycle["changed_paths"]), "validation": cloneJSONValue(lifecycle["validation"]),
		"review": cloneJSONValue(lifecycle["review"]), "ui_verification": cloneJSONValue(lifecycle["ui_verification"]),
		"obligation_evidence": cloneJSONValue(lifecycle["obligation_evidence"]), "blockers": cloneJSONValue(lifecycle["blockers"]),
		"recovery": cloneJSONValue(lifecycle["recovery"]), "worker_result": previousResult,
	}
	if resultReadErr == nil {
		previous["result_sha256"] = taskControlSHA256(resultBefore)
	} else {
		previous["result_sha256"] = nil
	}
	history := map[string]any{
		"version": 1, "task_id": taskID, "superseded_task_revision": currentTaskRevision,
		"workflow_revision": workflow.Revision, "workflow_stage": nullableImplementTaskString(workflow.Stage),
		"workflow_status": nullableImplementTaskString(workflow.Status), "reason": reason,
		"evidence": stringsToAny(evidence), "previous": previous,
	}
	historyBytes, err := marshalTaskControlJSON(history)
	if err != nil {
		return nil, err
	}
	historySHA256 := taskControlSHA256(historyBytes)
	reopenHistory, _ := lifecycle["reopen_history"].([]any)
	lifecycle["revision"] = currentTaskRevision + 1
	lifecycle["status"] = "ready"
	lifecycle["result_ref"] = nil
	lifecycle["changed_paths"] = []any{}
	lifecycle["validation"] = []any{}
	lifecycle["review"] = nil
	lifecycle["ui_verification"] = resetImplementTaskUIVerification(lifecycle["ui_verification"])
	lifecycle["obligation_evidence"] = []any{}
	lifecycle["blockers"] = []any{}
	lifecycle["recovery"] = map[string]any{
		"history_ref": historyRef, "history_sha256": historySHA256,
		"reason": reason, "evidence": stringsToAny(evidence),
	}
	lifecycle["reopen_history"] = append(reopenHistory, map[string]any{
		"superseded_task_revision": currentTaskRevision, "history_ref": historyRef,
		"history_sha256": historySHA256, "workflow_revision": workflow.Revision,
		"reason": reason, "evidence": stringsToAny(evidence),
	})
	task["status"] = "ready"
	task["result_ref"] = nil
	state["revision"] = intFromAny(state["revision"]) + 1
	state["status"] = "executing"
	state["current_task"] = nil
	state["next_action"] = fmt.Sprintf("Start %s and submit corrected acceptance-ready validation evidence.", taskID)
	state["retry_count"] = intFromAny(state["retry_count"]) + 1
	state["completed_task_ids"] = stringsToAny(removeImplementTaskString(anyStringSlice(state["completed_task_ids"]), taskID))
	state["failed_task_ids"] = stringsToAny(removeImplementTaskString(anyStringSlice(state["failed_task_ids"]), taskID))
	marker := map[string]any{
		"version": 1, "task_id": taskID, "status": "superseded", "history_ref": historyRef,
		"history_sha256": historySHA256, "superseded_task_revision": currentTaskRevision,
	}
	markerBytes, err := marshalTaskControlJSON(marker)
	if err != nil {
		return nil, err
	}
	preconditions := []fileTransactionPrecondition{
		{Path: indexPath, ExpectedSHA256: taskControlSHA256(indexBefore)},
		{Path: lifecyclePath, ExpectedSHA256: taskControlSHA256(lifecycleBefore)},
		{Path: tasksPath, ExpectedSHA256: taskControlSHA256(tasksBefore)},
		{Path: historyPath, MustNotExist: true},
	}
	if stateReadErr == nil {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: statePath, ExpectedSHA256: taskControlSHA256(stateBefore)})
	} else {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: statePath, MustNotExist: true})
	}
	if resultReadErr == nil {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: resultPath, ExpectedSHA256: taskControlSHA256(resultBefore)})
	} else {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: resultPath, MustNotExist: true})
	}
	workflowPath := filepath.Join(feature, "workflow.json")
	if workflow.Present {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: workflowPath, ExpectedSHA256: taskControlSHA256(workflow.Raw)})
	} else {
		preconditions = append(preconditions, fileTransactionPrecondition{Path: workflowPath, MustNotExist: true})
	}
	payload, err := commitImplementTaskStateWithPreconditions(
		root, feature, "implement.task.reopen", index, state,
		map[string]map[string]any{lifecycleRef: lifecycle},
		map[string][]byte{historyRef: historyBytes, resultRef: markerBytes},
		[]byte(projectedTasks), preconditions,
	)
	if err != nil {
		return nil, err
	}
	payload["task_id"] = taskID
	payload["task_status"] = "ready"
	payload["revision"] = currentTaskRevision + 1
	payload["workflow_revision"] = workflow.Revision
	payload["history_ref"] = historyRef
	payload["history_sha256"] = historySHA256
	payload["workflow_resolution_required"] = workflow.Status == "blocked"
	if workflow.Status == "blocked" {
		payload["resolution_action"] = cloneJSONValue(workflow.ResolutionAction)
	}
	return payload, nil
}

func loadReadyImplementTaskIndex(root, feature string) (map[string]any, error) {
	index, _, err := loadTaskControlPackage(root, feature)
	if err != nil {
		return nil, err
	}
	if index["status"] != "ready" {
		return nil, fmt.Errorf("task-index.json must use version 2 with status ready")
	}
	if err := validateTaskControlSourceRequirements(feature, index); err != nil {
		return nil, err
	}
	validateBinding := taskControlValidateTestDesignBinding
	if implementTaskIndexExecutionStarted(index) {
		validateBinding = taskControlValidateTestDesignBindingIntegrity
	}
	if err := validateBinding(root, feature, index, false, true); err != nil {
		return nil, fmt.Errorf("task-index test-design binding is not consumable: %w", err)
	}
	return index, nil
}

func implementTaskIndexExecutionStarted(index map[string]any) bool {
	tasks, _ := index["tasks"].([]any)
	for _, raw := range tasks {
		task, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch taskControlStatus(task) {
		case "in_progress", "implemented", "accepted", "blocked", "failed":
			return true
		}
	}
	return false
}

func findImplementTask(index map[string]any, taskID string) (int, map[string]any, error) {
	tasks, ok := index["tasks"].([]any)
	if !ok {
		return 0, nil, fmt.Errorf("task-index.json tasks must be an array")
	}
	for position, value := range tasks {
		task, ok := value.(map[string]any)
		if ok && strings.ToUpper(anyString(firstImplementTaskValue(task["id"], task["task_id"]))) == taskID {
			return position, task, nil
		}
	}
	return 0, nil, fmt.Errorf("task %s is not present in task-index.json", taskID)
}

func nextImplementTaskFromIndex(index map[string]any) map[string]any {
	tasks, _ := index["tasks"].([]any)
	statuses := map[string]string{}
	for _, value := range tasks {
		task, ok := value.(map[string]any)
		if !ok {
			continue
		}
		statuses[strings.ToUpper(anyString(firstImplementTaskValue(task["id"], task["task_id"])))] = taskControlStatus(task)
	}
	for _, value := range tasks {
		task, ok := value.(map[string]any)
		if !ok {
			continue
		}
		id := strings.ToUpper(anyString(firstImplementTaskValue(task["id"], task["task_id"])))
		status := taskControlStatus(task)
		if !taskControlIDRE.MatchString(id) || (status != "pending" && status != "ready") {
			continue
		}
		dependencies := anyStringSlice(task["dependencies"])
		ready := true
		for _, dependency := range dependencies {
			if !implementTaskTerminalStatuses[statuses[strings.ToUpper(dependency)]] {
				ready = false
				break
			}
		}
		if ready {
			return map[string]any{
				"task_id":       id,
				"status":        status,
				"objective":     strings.TrimSpace(anyString(task["objective"])),
				"dependencies":  stringsToAny(dependencies),
				"lifecycle_ref": filepath.ToSlash(filepath.Join("implementation-review", "tasks", id+".json")),
			}
		}
	}
	return nil
}

func loadImplementWorkflowSnapshot(root, feature string) (implementWorkflowSnapshot, error) {
	var snapshot implementWorkflowSnapshot
	featureRel, err := filepath.Rel(root, feature)
	if err != nil {
		return snapshot, err
	}
	featureRef := filepath.ToSlash(featureRel)
	raw, err := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, "workflow.json")))
	if os.IsNotExist(err) {
		return snapshot, nil
	}
	if err != nil {
		return snapshot, fmt.Errorf("workflow state is unavailable: %w", err)
	}
	env := NewWorkflowService(root).Show(WorkflowShowRequest{FeatureDir: featureRef})
	if env.Status != "ok" && env.Status != "blocked" {
		return snapshot, fmt.Errorf("workflow state is invalid: %s", env.Summary)
	}
	if env.Status == "blocked" && strings.ToLower(strings.TrimSpace(anyString(env.Data["status"]))) != "blocked" {
		return snapshot, fmt.Errorf("workflow state is invalid: %s", env.Summary)
	}
	revision, ok := jsonInteger(env.Data["revision"])
	if !ok {
		return snapshot, fmt.Errorf("workflow state has no valid revision")
	}
	snapshot = implementWorkflowSnapshot{
		Present:          true,
		Raw:              raw,
		Revision:         revision,
		Stage:            strings.ToLower(strings.TrimSpace(anyString(env.Data["stage"]))),
		Status:           strings.ToLower(strings.TrimSpace(anyString(env.Data["status"]))),
		Summary:          strings.TrimSpace(env.Summary),
		ResolutionAction: cloneJSONValue(env.Data["resolution_action"]),
	}
	if len(env.Blockers) > 0 {
		snapshot.Blocker = cloneJSONValue(env.Blockers[0])
	}
	return snapshot, nil
}

func implementWorkflowBlockedDecision(workflow implementWorkflowSnapshot) map[string]any {
	return map[string]any{
		"status":                  "blocked",
		"reason_code":             "workflow-blocked",
		"task":                    nil,
		"workflow_revision":       workflow.Revision,
		"workflow_stage":          workflow.Stage,
		"workflow_blocker":        cloneJSONValue(workflow.Blocker),
		"resolution_action":       cloneJSONValue(workflow.ResolutionAction),
		"recommended_next_action": valueOrDefault(workflow.Summary, "Resolve the persisted workflow blocker before continuing implementation."),
	}
}

func resolveImplementTaskNext(root, feature string, index map[string]any, workflow implementWorkflowSnapshot) map[string]any {
	if next := nextImplementTaskFromIndex(index); next != nil {
		return map[string]any{"status": "ok", "task": next}
	}
	tasks, _ := index["tasks"].([]any)
	featureRef, _ := filepath.Rel(root, feature)
	featureRef = filepath.ToSlash(featureRef)
	if len(tasks) == 0 {
		return map[string]any{
			"status": "blocked", "reason_code": "task-graph-invalid", "task": nil,
			"blocked_tasks":           []any{},
			"recommended_next_action": "Recover tasks.md and task-index.json before continuing implementation.",
		}
	}
	allTerminal := len(tasks) > 0
	for _, value := range tasks {
		task, ok := value.(map[string]any)
		if !ok {
			allTerminal = false
			continue
		}
		taskID := strings.ToUpper(strings.TrimSpace(anyString(firstImplementTaskValue(task["id"], task["task_id"]))))
		status := taskControlStatus(task)
		if !implementTaskTerminalStatuses[status] {
			allTerminal = false
		}
		if status != "implemented" {
			continue
		}
		lifecycleRef := filepath.ToSlash(filepath.Join("implementation-review", "tasks", taskID+".json"))
		rawLifecycle, err := secureProjectReadFile(root, filepath.ToSlash(filepath.Join(featureRef, lifecycleRef)))
		if err != nil {
			return implementTaskStateInvalidDecision(featureRef, taskID, workflow.Revision, lifecycleRef, fmt.Errorf("task lifecycle is missing or invalid: %w", err))
		}
		var lifecycle map[string]any
		if err := json.Unmarshal(rawLifecycle, &lifecycle); err != nil || lifecycle == nil {
			return implementTaskStateInvalidDecision(featureRef, taskID, workflow.Revision, lifecycleRef, fmt.Errorf("task lifecycle is missing or invalid"))
		}
		revision := intFromAny(lifecycle["revision"])
		lifecycleTaskID := strings.ToUpper(strings.TrimSpace(anyString(lifecycle["task_id"])))
		lifecycleStatus := strings.ToLower(strings.TrimSpace(anyString(lifecycle["status"])))
		if revision < 1 || lifecycleTaskID != taskID || lifecycleStatus != "implemented" {
			return implementTaskStateInvalidDecision(
				featureRef, taskID, workflow.Revision, lifecycleRef,
				fmt.Errorf("task lifecycle must identify %s at status implemented with a positive revision", taskID),
			)
		}
		validation, _ := lifecycle["validation"].([]any)
		blockers, _ := lifecycle["blockers"].([]any)
		if acceptanceErr := validateImplementTaskAcceptanceEvidence(task, validation, blockers); acceptanceErr != nil {
			return implementTaskReopenDecision(featureRef, taskID, revision, workflow.Revision, acceptanceErr)
		}
		if acceptanceErr := validateImplementTaskUIAcceptance(feature, task, lifecycle); acceptanceErr != nil {
			return implementTaskReopenDecision(featureRef, taskID, revision, workflow.Revision, acceptanceErr)
		}
		return map[string]any{
			"status":                  "blocked",
			"reason_code":             "task-accept-required",
			"task":                    map[string]any{"task_id": taskID, "status": status, "revision": revision, "lifecycle_ref": lifecycleRef},
			"workflow_revision":       workflow.Revision,
			"recommended_next_action": fmt.Sprintf("Accept %s before selecting another task.", taskID),
			"next_argv": []any{
				"specify-runtime", "implement", "task-accept", "--feature-dir", featureRef,
				"--task-id", taskID, "--format", "json",
			},
		}
	}
	if allTerminal {
		return map[string]any{
			"status": "complete", "task": nil,
			"recommended_next_action": "Run implementation convergence and closeout.",
		}
	}
	blockedBy := []any{}
	for _, value := range tasks {
		task, ok := value.(map[string]any)
		if !ok || implementTaskTerminalStatuses[taskControlStatus(task)] {
			continue
		}
		blockedBy = append(blockedBy, map[string]any{
			"task_id": strings.ToUpper(anyString(firstImplementTaskValue(task["id"], task["task_id"]))),
			"status":  taskControlStatus(task), "unmet_dependencies": stringsToAny(unmetImplementTaskDependencies(index, task)),
		})
	}
	return map[string]any{
		"status": "blocked", "reason_code": "no-dependency-ready-task", "task": nil,
		"blocked_tasks":           blockedBy,
		"recommended_next_action": "Recover the recorded in-progress, blocked, or failed task before requesting the next task.",
	}
}

func implementTaskStateInvalidDecision(featureRef, taskID string, workflowRevision int, lifecycleRef string, stateErr error) map[string]any {
	return map[string]any{
		"status": "blocked", "reason_code": "task-state-invalid", "task": nil,
		"blocked_task_id": taskID, "workflow_revision": workflowRevision,
		"lifecycle_ref": lifecycleRef, "state_error": stateErr.Error(),
		"recommended_next_action": fmt.Sprintf(
			"Recover %s from a trusted backup or CLI transaction history before continuing; task-reopen requires a valid revisioned implemented lifecycle.",
			lifecycleRef,
		),
	}
}

func implementTaskReopenDecision(featureRef, taskID string, taskRevision, workflowRevision int, acceptanceErr error) map[string]any {
	baseArgv := []any{
		"specify-runtime", "implement", "task-reopen", "--feature-dir", featureRef,
		"--task-id", taskID, "--expected-task-revision", fmt.Sprint(taskRevision),
		"--expected-workflow-revision", fmt.Sprint(workflowRevision), "--format", "json",
	}
	return map[string]any{
		"status": "blocked", "reason_code": "task-reopen-required", "task": nil,
		"blocked_task_id": taskID, "task_revision": taskRevision, "workflow_revision": workflowRevision,
		"acceptance_error":        acceptanceErr.Error(),
		"recommended_next_action": fmt.Sprintf("Reopen %s with an explicit reason and evidence, then submit corrected validation evidence.", taskID),
		"recovery_action": map[string]any{
			"capability_id": "implement.task-reopen", "base_argv": baseArgv,
			"required_inputs": []any{
				map[string]any{"field": "reason", "flag": "--reason", "min_items": 1},
				map[string]any{"field": "evidence", "flag": "--evidence", "repeatable": true, "min_items": 1},
			},
		},
	}
}

func resetImplementTaskUIVerification(value any) map[string]any {
	applicable := false
	if current, ok := value.(map[string]any); ok {
		applicable, _ = current["applicable"].(bool)
	}
	fidelityStatus := "not-applicable"
	if applicable {
		fidelityStatus = "pending-human-review"
	}
	return map[string]any{
		"applicable": applicable, "contract_check": "not-run", "runtime_evidence": "not-run",
		"visual_comparison": "unavailable", "fidelity_status": fidelityStatus, "reviewer": "agent",
		"human_review_ref": "",
		"evidence":         []any{}, "comparison_report_ref": "", "comparison_report_sha256": "",
		"smoothness_lab_report_ref": "", "smoothness_lab_report_sha256": "",
		"source_continuity_lab_report_ref": "", "source_continuity_lab_report_sha256": "",
		"source_continuity_adapter_plan_ref": "", "source_continuity_adapter_plan_sha256": "",
		"source_continuity_adapter_execution_ref": "", "source_continuity_adapter_execution_sha256": "",
		"implementation_capture_refs": []any{}, "structural_differences": []any{}, "visual_differences": []any{},
		"covered_source_continuity_surface_ids": []any{}, "covered_source_continuity_interaction_ids": []any{}, "covered_source_continuity_component_ids": []any{},
	}
}

func unmetImplementTaskDependencies(index map[string]any, task map[string]any) []string {
	tasks, _ := index["tasks"].([]any)
	statuses := map[string]string{}
	for _, value := range tasks {
		item, ok := value.(map[string]any)
		if ok {
			statuses[strings.ToUpper(anyString(item["id"]))] = taskControlStatus(item)
		}
	}
	unmet := []string{}
	for _, dependency := range anyStringSlice(task["dependencies"]) {
		dependency = strings.ToUpper(dependency)
		if !implementTaskTerminalStatuses[statuses[dependency]] {
			unmet = append(unmet, dependency)
		}
	}
	return unmet
}

func newImplementTaskLifecycle(root string, index map[string]any, position int, taskID string) (map[string]any, error) {
	path := filepath.Join(root, ".specify", "templates", "task-lifecycle-template.json")
	payload, err := readImplementJSONMap(path)
	if err != nil {
		return nil, fmt.Errorf("task-lifecycle template is invalid or missing: %w", err)
	}
	payload["version"] = 1
	payload["revision"] = 0
	payload["task_id"] = taskID
	payload["task_ref"] = fmt.Sprintf("task-index.json#/tasks/%d", position)
	payload["source_revision"] = index["source_revision"]
	payload["execution_mode"] = "leader-direct"
	payload["packet_ref"] = nil
	payload["result_ref"] = nil
	payload["status"] = "pending"
	return payload, nil
}

func loadImplementExecutionState(feature string, index map[string]any) (map[string]any, error) {
	path := filepath.Join(feature, "implementation-review", "execution-state.json")
	if pathExists(path) {
		payload, err := readImplementJSONMap(path)
		if err != nil {
			return nil, fmt.Errorf("execution-state.json is invalid: %w", err)
		}
		if intFromAny(payload["version"]) != 3 {
			return nil, fmt.Errorf("execution-state.json must use version 3")
		}
		return payload, nil
	}
	return map[string]any{
		"version": 3, "revision": 0, "status": "gathering",
		"source_contract": "task-index.json", "source_revision": index["source_revision"],
		"current_batch": nil, "current_task": nil,
		"next_action":        "Start the next dependency-ready task.",
		"completed_task_ids": []any{}, "failed_task_ids": []any{}, "retry_count": 0,
		"active_packet_refs": []any{}, "blockers": []any{}, "recovery": nil,
		"open_gaps": []any{}, "validation": []any{},
	}, nil
}

func commitImplementTaskState(root, feature, kind string, index, state map[string]any, lifecycles map[string]map[string]any, extra map[string][]byte, tasksProjection []byte) (map[string]any, error) {
	return commitImplementTaskStateWithPreconditions(root, feature, kind, index, state, lifecycles, extra, tasksProjection, nil)
}

func commitImplementTaskStateWithPreconditions(root, feature, kind string, index, state map[string]any, lifecycles map[string]map[string]any, extra map[string][]byte, tasksProjection []byte, preconditions []fileTransactionPrecondition) (map[string]any, error) {
	indexBytes, err := marshalTaskControlJSON(index)
	if err != nil {
		return nil, err
	}
	stateBytes, err := marshalTaskControlJSON(state)
	if err != nil {
		return nil, err
	}
	updates := []fileTransactionUpdate{
		{Path: filepath.Join(feature, "task-index.json"), Content: indexBytes, Perm: 0o644},
		{Path: filepath.Join(feature, "implementation-review", "execution-state.json"), Content: stateBytes, Perm: 0o644},
		{Path: filepath.Join(feature, "implement-tracker.md"), Content: renderImplementTaskTracker(feature, state), Perm: 0o644},
	}
	for ref, payload := range lifecycles {
		raw, marshalErr := marshalTaskControlJSON(payload)
		if marshalErr != nil {
			return nil, marshalErr
		}
		updates = append(updates, fileTransactionUpdate{Path: filepath.Join(feature, filepath.FromSlash(ref)), Content: raw, Perm: 0o644})
	}
	for ref, raw := range extra {
		updates = append(updates, fileTransactionUpdate{Path: filepath.Join(feature, filepath.FromSlash(ref)), Content: raw, Perm: 0o644})
	}
	if tasksProjection != nil {
		updates = append(updates, fileTransactionUpdate{Path: filepath.Join(feature, "tasks.md"), Content: tasksProjection, Perm: 0o644})
	}
	receipt, err := applyFileTransactionWithPreconditions(root, kind, updates, preconditions)
	if err != nil {
		return nil, err
	}
	result := fileTransactionReceiptMap(receipt)
	result["status"] = "ok"
	return result, nil
}

func renderImplementTaskTracker(feature string, state map[string]any) []byte {
	status := defaultString(strings.TrimSpace(anyString(state["status"])), "executing")
	resume := "continue"
	if status == "resolved" {
		resume = "resolved"
	} else if status == "blocked" {
		resume = "blocked"
	}
	current := defaultString(strings.TrimSpace(anyString(state["current_task"])), "none")
	lines := []string{
		"---", "status: " + status, "feature: " + filepath.Base(feature), "resume_decision: " + resume,
		"---", "", "## Current Focus", "current_batch: " + defaultString(anyString(state["current_batch"]), "canonical task graph"),
		"goal: execute " + current, "next_action: " + defaultString(anyString(state["next_action"]), "Resume the canonical task state."),
		"", "## Execution State", "completed_tasks:",
	}
	for _, id := range anyStringSlice(state["completed_task_ids"]) {
		lines = append(lines, "  - "+id)
	}
	lines = append(lines, "in_progress_tasks:")
	if current != "none" {
		lines = append(lines, "  - "+current)
	}
	lines = append(lines, "failed_tasks:")
	for _, id := range anyStringSlice(state["failed_task_ids"]) {
		lines = append(lines, "  - "+id)
	}
	lines = append(lines, fmt.Sprintf("retry_attempts: %d", intFromAny(state["retry_count"])), "", "## Open Gaps")
	for _, gap := range anyStringSlice(state["open_gaps"]) {
		lines = append(lines, "- "+gap)
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func readImplementTaskResult(args []string, root string) (map[string]any, error) {
	result, _, err := readImplementTaskResultWithInput(args, root)
	return result, err
}

func readImplementTaskResultWithInput(args []string, root string) (map[string]any, []byte, error) {
	hasInline := hasFlag(args, "--result-json")
	hasFile := hasFlag(args, "--result-file")
	if hasInline == hasFile {
		return nil, nil, fmt.Errorf("provide exactly one of --result-json or --result-file")
	}
	var raw []byte
	if hasInline {
		var err error
		raw, err = resolveJSONInputBytesFrom(optionValue(args, "--result-json", ""), root, "implement result-merge", "--result-json", os.Stdin)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) == 0 {
			return nil, nil, fmt.Errorf("--result-json must not be empty")
		}
	} else {
		path, err := resolveProjectContainedPath(root, optionValue(args, "--result-file", ""))
		if err != nil {
			return nil, nil, fmt.Errorf("result file must stay inside the project: %w", err)
		}
		if !strings.EqualFold(filepath.Ext(path), ".json") {
			return nil, nil, fmt.Errorf("result file must be JSON")
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, nil, fmt.Errorf("result file must stay inside the project: %w", err)
		}
		metadata, registered := LookupArtifactType(filepath.ToSlash(relative))
		if !registered || (metadata.Schema != "json/worker-result" && metadata.TypeID != "teams-runtime-state") {
			return nil, nil, fmt.Errorf("--result-file may reference only a CLI-owned canonical worker-result artifact; pass new bounded semantic results with --result-json (inline, @path, or - for stdin)")
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxAgentJSONInputBytes {
			return nil, nil, fmt.Errorf("result file is unavailable, non-regular, or too large")
		}
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
	}
	payload, err := workerdelta.Decode(raw)
	if err != nil {
		return nil, raw, fmt.Errorf("worker result must be a JSON object: %w", err)
	}
	if hasFile {
		candidate, candidateErr := workerdelta.CandidateFromStored(payload)
		return candidate, raw, candidateErr
	}
	return payload, raw, nil
}

func normalizeImplementTaskResult(raw map[string]any, taskID string) (map[string]any, string, error) {
	delta, deltaPaths, err := workerdelta.Normalize(raw)
	if err != nil {
		return nil, "", err
	}
	payload := workerdelta.Clone(raw)
	resultTaskID := strings.ToUpper(strings.TrimSpace(anyString(firstImplementTaskValue(payload["task_id"], payload["taskId"]))))
	if resultTaskID == "" {
		resultTaskID = taskID
	}
	if resultTaskID != taskID {
		return nil, "", fmt.Errorf("worker result task_id %s does not match %s", resultTaskID, taskID)
	}
	status := strings.ToLower(strings.TrimSpace(anyString(payload["status"])))
	switch status {
	case "success", "succeeded", "completed", "complete", "passed", "pass", "done", "done_with_concerns":
		status = "success"
	case "blocked", "needs_context", "needs-context":
		status = "blocked"
	case "failed", "failure", "error":
		status = "failed"
	case "pending", "":
		return nil, "", fmt.Errorf("pending worker results cannot be merged; use status success|blocked|failed (not DONE)")
	default:
		return nil, "", fmt.Errorf("worker result status is invalid: %s (use success|blocked|failed; DONE is not accepted)", status)
	}
	changed := stringsToAny(deltaPaths)
	changedFiles, err := taskControlStringList(changed, "changed_files")
	if err != nil {
		return nil, "", err
	}
	validationRaw := firstImplementTaskValue(payload["validation_results"], payload["validationResults"])
	validation := []any{}
	if validationRaw != nil {
		items, ok := validationRaw.([]any)
		if !ok {
			return nil, "", fmt.Errorf("validation_results must be an array")
		}
		for _, value := range items {
			item, ok := value.(map[string]any)
			if !ok {
				return nil, "", fmt.Errorf("validation_results entries must be objects")
			}
			item = cloneJSONMap(item)
			command := strings.TrimSpace(anyString(firstImplementTaskValue(item["command"], item["cmd"], item["check"], item["kind"])))
			if command == "" {
				return nil, "", fmt.Errorf("validation result command is required")
			}
			itemStatus := strings.ToLower(strings.TrimSpace(anyString(item["status"])))
			switch itemStatus {
			case "pass", "passed", "success", "succeeded":
				itemStatus = "passed"
			case "fail", "failed", "failure", "error":
				itemStatus = "failed"
			case "skipped", "not_run", "not-run", "interrupted":
				itemStatus = "skipped"
			default:
				return nil, "", fmt.Errorf("validation_results[].status is invalid: %q (use passed|failed|skipped)", itemStatus)
			}
			item["command"] = command
			item["status"] = itemStatus
			if strings.TrimSpace(anyString(item["output"])) == "" {
				item["output"] = strings.TrimSpace(anyString(firstImplementTaskValue(item["details"], item["message"], item["summary"])))
			}
			validation = append(validation, item)
		}
	}
	blockers, err := taskControlStringList(firstImplementTaskValue(payload["blockers"], []any{}), "blockers")
	if err != nil {
		return nil, "", err
	}
	recovery, err := taskControlStringList(firstImplementTaskValue(payload["suggested_recovery_actions"], payload["suggestedRecoveryActions"], []any{}), "suggested_recovery_actions")
	if err != nil {
		return nil, "", err
	}
	if status == "blocked" && len(blockers) == 0 {
		return nil, "", fmt.Errorf("blocked worker results require at least one blocker")
	}
	if status == "blocked" && len(recovery) == 0 {
		recovery = []string{"inspect the blocker details and resubmit the delegated task"}
	}
	if status == "success" && len(blockers) > 0 {
		return nil, "", fmt.Errorf("successful worker results cannot contain blockers")
	}
	payload["version"] = intFromAny(payload["version"])
	if intFromAny(payload["version"]) == 0 {
		payload["version"] = 1
	}
	payload["task_id"] = taskID
	payload["status"] = status
	payload["changed_files"] = stringsToAny(changedFiles)
	if len(delta) > 0 {
		payload["cognition_delta"] = delta
	}
	payload["validation_results"] = validation
	payload["blockers"] = stringsToAny(blockers)
	payload["suggested_recovery_actions"] = stringsToAny(recovery)
	delete(payload, "taskId")
	delete(payload, "changedFiles")
	delete(payload, "files_changed")
	delete(payload, "validationResults")
	delete(payload, "suggestedRecoveryActions")
	return payload, status, nil
}

func validateImplementTaskCheckCoverage(task map[string]any, validation []any) error {
	required := anyStringSlice(task["task_checks"])
	if len(required) == 0 {
		return nil
	}
	passed := map[string]bool{}
	for _, value := range validation {
		item, ok := value.(map[string]any)
		if !ok || strings.ToLower(strings.TrimSpace(anyString(item["status"]))) != "passed" {
			continue
		}
		command := strings.TrimSpace(anyString(firstImplementTaskValue(item["command"], item["check"])))
		if command != "" {
			passed[command] = true
		}
	}
	missing := []string{}
	for _, check := range required {
		if !passed[check] {
			missing = append(missing, check)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("task acceptance is missing passed task_checks: %s", strings.Join(missing, ", "))
	}
	return nil
}

func validateImplementTaskAcceptanceEvidence(task map[string]any, validation, blockers []any) error {
	if len(validation) == 0 {
		return fmt.Errorf("task acceptance requires validation_results with at least one passed entry (field name is validation_results, not validation or evidence CAS alone)")
	}
	passed := 0
	for index, value := range validation {
		item, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("validation_results[%d] must be an object with command and status", index)
		}
		status := strings.ToLower(strings.TrimSpace(anyString(item["status"])))
		if status == "passed" {
			passed++
			continue
		}
		command := strings.TrimSpace(anyString(firstImplementTaskValue(item["command"], item["check"], item["kind"])))
		if command == "" {
			command = fmt.Sprintf("entry[%d]", index)
		}
		return fmt.Errorf("task acceptance requires every validation_results entry to be passed; %s has status %q", command, status)
	}
	if passed == 0 {
		return fmt.Errorf("task acceptance requires at least one validation_results entry with status passed")
	}
	if err := validateImplementTaskCheckCoverage(task, validation); err != nil {
		return err
	}
	if len(blockers) > 0 {
		return fmt.Errorf("task acceptance is blocked by unresolved blockers; status success requires blockers:[]")
	}
	return nil
}

func validateImplementResultWriteScope(task, result map[string]any) error {
	writeScope := anyStringSlice(task["expected_write_scope"])
	changedFiles := anyStringSlice(result["changed_files"])
	if len(changedFiles) == 0 {
		return nil
	}
	outside := []string{}
	for _, changed := range changedFiles {
		covered := false
		for _, scope := range writeScope {
			if taskControlExpectedWriteScopeCoversPath(scope, changed) {
				covered = true
				break
			}
		}
		if !covered {
			outside = append(outside, changed)
		}
	}
	if len(outside) > 0 {
		return &implementResultScopeError{Paths: outside}
	}
	return nil
}

func validateImplementResultAgainstCurrentExecutionScope(root, feature, taskID string, args []string, result map[string]any) (bool, error) {
	workID := strings.TrimSpace(optionValue(args, "--current-work-id", os.Getenv("SPECIFY_WORK_ID")))
	fenceRaw := strings.TrimSpace(optionValue(args, "--current-work-fence", os.Getenv("SPECIFY_WORK_FENCE")))
	if workID == "" || fenceRaw == "" {
		return false, fmt.Errorf("current Work identity is unavailable")
	}
	fence, err := strconv.ParseInt(fenceRaw, 10, 64)
	if err != nil || fence < 1 {
		return false, fmt.Errorf("current Work fence is invalid")
	}
	changedFiles := anyStringSlice(result["changed_files"])
	specs := make([]runcontrol.WriteIntentSpec, 0, len(changedFiles))
	for _, changed := range changedFiles {
		path, subtree, pathErr := normalizeTaskControlExpectedWriteScopeEntry(changed)
		if pathErr != nil || subtree || strings.Contains(path, "*") || taskControlWriteScopePatternCharsRE.MatchString(path) {
			return false, fmt.Errorf("changed_files must contain concrete repository-relative paths")
		}
		specs = append(specs, runcontrol.WriteIntentSpec{Path: path, Operation: runcontrol.WriteModify, Confidence: runcontrol.IntentConfirmed})
	}
	store, err := runcontrol.OpenForRepository(context.Background(), root)
	if err != nil {
		return false, fmt.Errorf("open current execution scope: %w", err)
	}
	defer func() { _ = store.Close() }()
	work, _, err := store.GetWork(context.Background(), workID)
	if err != nil {
		return false, fmt.Errorf("load current Work: %w", err)
	}
	if work.Fence != fence {
		return false, fmt.Errorf("current Work fence is stale")
	}
	featureID := filepath.Base(filepath.Clean(feature))
	if work.TaskRef != featureID+"#"+taskID && work.TaskRef != "implement:"+featureID && work.TaskRef != "implement:"+featureID+"#"+taskID {
		return false, fmt.Errorf("current Work task_ref %q does not match %s", work.TaskRef, taskID)
	}
	activity, registered, err := store.GetExecutionActivityForWork(context.Background(), work.WorkID)
	if err != nil {
		return false, fmt.Errorf("load current execution Activity: %w", err)
	}
	if !registered {
		return false, fmt.Errorf("current Work has no guarded execution Activity")
	}
	packetRef := ""
	packetSHA256 := ""
	packetBound := false
	var baseline runcontrol.WorkspaceBaseline
	if err := json.Unmarshal([]byte(activity.BaselineJSON), &baseline); err != nil {
		return false, fmt.Errorf("decode current execution baseline: %w", err)
	}
	if baseline.WorkerPacket != nil {
		packetBound = true
		packetRef = baseline.WorkerPacket.Path
		packetBytes, readErr := secureProjectReadFile(root, packetRef)
		if readErr != nil {
			return true, fmt.Errorf("read compiled packet: %w", readErr)
		}
		packetSHA256 = fmt.Sprintf("%x", sha256.Sum256(packetBytes))
	}
	_, _, err = store.VerifyExecutionWorkClaim(context.Background(), runcontrol.ClaimWorkIntentsParams{
		WorkID: work.WorkID, ExpectedRevision: work.Revision, Fence: work.Fence,
		PacketRef: packetRef, PacketSHA256: packetSHA256, Specs: specs,
	})
	if err != nil {
		return packetBound, err
	}
	return packetBound, nil
}

func validateImplementTaskUIAcceptance(feature string, task, lifecycle map[string]any) error {
	uiContract, ok := task["ui_contract"].(map[string]any)
	if !ok {
		return nil
	}
	verification, hasVerification := lifecycle["ui_verification"].(map[string]any)
	sourceContinuity, sourceContinuityApplies := uiContract["source_continuity"].(map[string]any)
	if sourceContinuityApplies && strings.TrimSpace(anyString(sourceContinuity["applicability"])) == "required" {
		if !hasVerification {
			return fmt.Errorf("source continuity lab report requires ui_verification")
		}
		coverage, _ := sourceContinuity["coverage"].(map[string]any)
		for _, item := range []struct {
			contractField     string
			verificationField string
			label             string
		}{
			{"surface_ids", "covered_source_continuity_surface_ids", "surface"},
			{"interaction_ids", "covered_source_continuity_interaction_ids", "interaction"},
			{"component_ids", "covered_source_continuity_component_ids", "component"},
		} {
			expected := anyStringSlice(coverage[item.contractField])
			covered := anyStringSlice(verification[item.verificationField])
			if !sourceContinuityLabExactIDs(covered, expected) {
				return fmt.Errorf("ui_verification source continuity %s coverage must exactly cover the task contract", item.label)
			}
		}
		reportRef := filepath.ToSlash(strings.TrimSpace(anyString(verification["source_continuity_lab_report_ref"])))
		reportSHA256 := strings.TrimSpace(anyString(verification["source_continuity_lab_report_sha256"]))
		if reportRef == "" || reportSHA256 == "" {
			return fmt.Errorf("ui_verification source continuity lab report ref and SHA-256 digest are required")
		}
		adapterPlanRef := filepath.ToSlash(strings.TrimSpace(anyString(verification["source_continuity_adapter_plan_ref"])))
		adapterPlanSHA256 := strings.TrimSpace(anyString(verification["source_continuity_adapter_plan_sha256"]))
		if adapterPlanRef == "" || adapterPlanSHA256 == "" {
			return fmt.Errorf("ui_verification source continuity adapter plan ref and SHA-256 digest are required")
		}
		adapterExecutionRef := filepath.ToSlash(strings.TrimSpace(anyString(verification["source_continuity_adapter_execution_ref"])))
		adapterExecutionSHA256 := strings.TrimSpace(anyString(verification["source_continuity_adapter_execution_sha256"]))
		if adapterExecutionRef == "" || adapterExecutionSHA256 == "" {
			return fmt.Errorf("ui_verification source continuity adapter execution ref and SHA-256 digest are required")
		}
		if err := validatePersistedSourceContinuityLabReport(feature, task, reportRef, reportSHA256, adapterPlanRef, adapterPlanSHA256, adapterExecutionRef, adapterExecutionSHA256); err != nil {
			return fmt.Errorf("ui_verification %w", err)
		}
	}
	usability, ok := uiContract["usability_validation"].(map[string]any)
	if !ok {
		return nil
	}
	expectedSmoothness := anyStringSlice(usability["smoothness_acceptance_ids"])
	if len(expectedSmoothness) > 0 {
		coveredSmoothness := []string{}
		if hasVerification {
			coveredSmoothness = anyStringSlice(verification["covered_smoothness_acceptance_ids"])
		}
		expectedSet := stringSliceSet(expectedSmoothness)
		coveredSet := stringSliceSet(coveredSmoothness)
		exactCoverage := len(expectedSmoothness) == len(expectedSet) &&
			len(coveredSmoothness) == len(coveredSet) &&
			len(expectedSet) == len(coveredSet)
		if exactCoverage {
			for smoothnessID := range expectedSet {
				if !coveredSet[smoothnessID] {
					exactCoverage = false
					break
				}
			}
		}
		if !exactCoverage {
			return fmt.Errorf("ui_verification.covered_smoothness_acceptance_ids must exactly cover the task contract")
		}
		if !hasVerification {
			return fmt.Errorf("smoothness lab report requires ui_verification")
		}
		reportRef := filepath.ToSlash(strings.TrimSpace(anyString(verification["smoothness_lab_report_ref"])))
		reportSHA256 := strings.TrimSpace(anyString(verification["smoothness_lab_report_sha256"]))
		if err := validatePersistedSmoothnessReport(feature, task, expectedSmoothness, reportRef, reportSHA256); err != nil {
			return fmt.Errorf("ui_verification %w", err)
		}
	}
	if !boolValue(usability["human_review_required"]) {
		return nil
	}
	if !hasVerification {
		return fmt.Errorf("human usability validation requires ui_verification")
	}
	reviewer := strings.NewReplacer("-", "_", " ", "_").Replace(
		strings.ToLower(strings.TrimSpace(anyString(verification["reviewer"]))),
	)
	humanReviewers := map[string]bool{
		"human": true, "human_review": true, "human_reviewer": true,
		"manual": true, "manual_review": true, "manual_reviewer": true,
	}
	if !humanReviewers[reviewer] {
		return fmt.Errorf("human usability validation requires a human reviewer")
	}
	humanReviewRef := filepath.ToSlash(strings.TrimSpace(anyString(verification["human_review_ref"])))
	if humanReviewRef == "" || filepath.IsAbs(filepath.FromSlash(humanReviewRef)) {
		return fmt.Errorf("ui_verification.human_review_ref must reference an existing artifact")
	}
	humanReviewPath, err := secureProjectPath(feature, humanReviewRef)
	if err != nil {
		return fmt.Errorf("ui_verification.human_review_ref must reference an existing artifact")
	}
	info, err := os.Stat(humanReviewPath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("ui_verification.human_review_ref must reference an existing artifact")
	}
	if info.Size() == 0 {
		return fmt.Errorf("ui_verification.human_review_ref artifact must be non-empty")
	}
	return nil
}

func projectImplementTaskCheckbox(content, taskID string, checked bool) (string, error) {
	pattern := regexp.MustCompile(`(?m)^(\s*-\s*\[)[ xX](\]\s+` + regexp.QuoteMeta(taskID) + `\b)`)
	replacement := "${1} ${2}"
	if checked {
		replacement = "${1}x${2}"
	}
	matches := pattern.FindAllStringIndex(content, -1)
	if len(matches) != 1 {
		return "", fmt.Errorf("tasks.md has no unique checkbox for %s", taskID)
	}
	return pattern.ReplaceAllString(content, replacement), nil
}

func mergeImplementTaskLists(values ...any) []any {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		for _, item := range anyStringSlice(value) {
			if !seen[item] {
				result = append(result, item)
				seen[item] = true
			}
		}
	}
	return stringsToAny(result)
}

func firstImplementTaskValue(values ...any) any {
	for _, value := range values {
		if value == nil {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
			continue
		}
		return value
	}
	return nil
}

func nullableImplementTaskString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func validateImplementTaskPacketRef(root, feature, packetRef, taskID string) (string, error) {
	packetRef = filepath.ToSlash(strings.TrimSpace(packetRef))
	if packetRef == "" || filepath.IsAbs(filepath.FromSlash(packetRef)) || strings.HasPrefix(packetRef, "../") {
		return "", fmt.Errorf("packet_ref must be a feature-relative CLI-owned path")
	}
	featureRelative, err := filepath.Rel(root, feature)
	if err != nil {
		return "", err
	}
	projectRef := filepath.ToSlash(filepath.Join(featureRelative, filepath.FromSlash(packetRef)))
	packetPath, err := resolveProjectContainedPath(root, projectRef)
	if err != nil {
		return "", fmt.Errorf("packet_ref is invalid: %w", err)
	}
	expectedRoot := filepath.Join(feature, "implementation-review", "packets")
	rel, err := filepath.Rel(expectedRoot, packetPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("packet_ref must name a CLI-owned implementation packet")
	}
	packet, err := readImplementJSONMap(packetPath)
	if err != nil {
		return "", fmt.Errorf("packet_ref is missing or invalid: %w", err)
	}
	if strings.ToUpper(strings.TrimSpace(anyString(packet["task_id"]))) != taskID {
		return "", fmt.Errorf("packet_ref is not bound to task %s", taskID)
	}
	return packetRef, nil
}

func removeImplementTaskString(values []string, target string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != target {
			result = append(result, value)
		}
	}
	return result
}
