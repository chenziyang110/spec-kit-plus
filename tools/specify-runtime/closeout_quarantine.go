package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

const closeoutQuarantineDir = ".specify/runtime/receipts/cognition-closeout-quarantine"
const closeoutQuarantineDebtReason = "closeout-intent-quarantined"

// The archive is an audit decision, not a graph update or closeout receipt.
// Retain the exact original bytes outside the rebuildable map.
type closeoutQuarantineRecord struct {
	Version           int      `json:"version"`
	IntentID          string   `json:"intent_id"`
	InputDigest       string   `json:"input_digest"`
	OriginalJSON      string   `json:"original_json"`
	OriginalSHA256    string   `json:"original_sha256"`
	Cause             string   `json:"cause"`
	Diagnostic        string   `json:"diagnostic,omitempty"`
	DebtPaths         []string `json:"debt_paths"`
	Reason            string   `json:"reason"`
	RecordedAt        string   `json:"recorded_at"`
	PreviousReceiptID string   `json:"previous_receipt_id,omitempty"`
}

func closeoutQuarantinePath(paths rt.Paths, id string) string {
	return filepath.Join(paths.Root, filepath.FromSlash(closeoutQuarantineDir), id+".json")
}

func closeoutQuarantineOriginal(record closeoutQuarantineRecord) (closeoutIntent, error) {
	var intent closeoutIntent
	if record.Version != 1 || record.Cause == "" || record.Reason == "" ||
		doBytesDigest([]byte(record.OriginalJSON)) != record.OriginalSHA256 ||
		json.Unmarshal([]byte(record.OriginalJSON), &intent) != nil ||
		intent.ID != record.IntentID || intent.InputDigest != record.InputDigest ||
		intent.Workflow != "sp-do" || intent.State != "pending_update" || intent.UpdateID != "" {
		return intent, fmt.Errorf("invalid closeout quarantine record")
	}
	if _, err := time.Parse(time.RFC3339Nano, record.RecordedAt); err != nil {
		return intent, fmt.Errorf("invalid closeout quarantine time")
	}
	owned := closeoutPathSet(intent.ChangedPaths)
	for _, path := range record.DebtPaths {
		if !owned[path] {
			return intent, fmt.Errorf("quarantine graph debt escapes original scope")
		}
	}
	return intent, validateCloseoutIntentIdentity(intent)
}

func loadCloseoutQuarantine(paths rt.Paths, id string) (closeoutQuarantineRecord, error) {
	var record closeoutQuarantineRecord
	if !validCloseoutIntentID(id) {
		return record, fmt.Errorf("invalid quarantine intent ID")
	}
	file, err := secureProjectPath(paths.Root, closeoutQuarantineDir+"/"+id+".json")
	if err != nil {
		return record, err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(raw, &record); err != nil || record.IntentID != id {
		return record, fmt.Errorf("invalid closeout quarantine identity")
	}
	_, err = closeoutQuarantineOriginal(record)
	return record, err
}

// Block replay, repair and re-admission even if a crash leaves both files.
func refuseQuarantinedCloseoutIntent(paths rt.Paths, id string) error {
	_, err := loadCloseoutQuarantine(paths, id)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("intent %s has a durable quarantine decision; inspect it instead of replaying or replacing the archived input", id)
}

type doCloseoutReplayProblem struct {
	Cause, Detail string
	Quarantinable bool
}

// Read-only counterpart to doBeginCognitionReplay. No lease renewal, lock,
// native execution, or current cognition receipt is required for inspection.
func inspectDoCloseoutReplay(paths rt.Paths, intent closeoutIntent) doCloseoutReplayProblem {
	id, err := doCognitionScope(paths.Root, intent.Scope)
	if err != nil {
		return doCloseoutReplayProblem{"do_scope_invalid", err.Error(), false}
	}
	if intent.DoBinding == nil || intent.DoBinding.SessionID != id {
		return doCloseoutReplayProblem{"do_binding_missing", "intent lacks its exact native Do source binding", true}
	}
	session, _, err := loadDoSession(paths.Root, id)
	if err != nil {
		return doCloseoutReplayProblem{"do_session_unavailable", err.Error(), true}
	}
	if session.Context["os"] != runtime.GOOS || session.Context["arch"] != runtime.GOARCH {
		return doCloseoutReplayProblem{"do_platform_mismatch", "use the Do session's original runtime platform before replaying", false}
	}
	if session.KnowledgeStatus != "pending" {
		return doCloseoutReplayProblem{"do_knowledge_completed", "the Do knowledge owner no longer accepts a new cognition receipt", true}
	}
	validation := doValidate(paths.Root, session, false)
	if validation.Status != "passed" || len(validation.ChangedSourcePaths) == 0 {
		return doCloseoutReplayProblem{"do_binding_unavailable", "Do cognition requires completed source-bound execution and actual owned source changes: " + strings.Join(validation.Blockers, "; "), true}
	}
	if !reflect.DeepEqual(doCognitionBindingForValidation(session, validation), intent.DoBinding) {
		return doCloseoutReplayProblem{"do_binding_stale", "the native Do source or definition binding has changed", true}
	}
	view, err := runcontrol.OpenViewForRepository(context.Background(), paths.Root)
	if err != nil {
		return doCloseoutReplayProblem{"do_work_recovery_required", "the Do Work owner cannot be read: " + err.Error(), false}
	}
	defer view.Close()
	work, _, err := view.GetWork(context.Background(), session.WorkID)
	if err != nil {
		return doCloseoutReplayProblem{"do_work_recovery_required", "the exact Do Work owner is unavailable: " + err.Error(), false}
	}
	if work.Status == runcontrol.WorkCompleted || work.Status == runcontrol.WorkAbandoned {
		return doCloseoutReplayProblem{"do_work_terminal", "the native Do Work is already terminal and cannot replay this pending intent", true}
	}
	if work.TaskRef != "do:"+id || work.Fence != session.WorkFence || work.Status != runcontrol.WorkActive || work.RecoveryHold || work.LeaseUntilMS <= time.Now().UTC().UnixMilli() {
		return doCloseoutReplayProblem{"do_work_recovery_required", "recover the exact Do Work owner and fence before replay", false}
	}
	return doCloseoutReplayProblem{}
}

// Recompute the concrete path set from original input; ChangedPaths itself
// is not part of the legacy input digest.
func validateDoQuarantineCandidate(paths rt.Paths, intent closeoutIntent) error {
	if intent.Workflow != "sp-do" || intent.State != "pending_update" || intent.UpdateID != "" || intent.RepairsIntentID != "" {
		return fmt.Errorf("quarantine requires an original uncommitted pending Do intent")
	}
	if err := validateCloseoutIntent(paths, intent); err != nil {
		return err
	}
	id, err := doCognitionScope(paths.Root, intent.Scope)
	if err != nil {
		return err
	}
	if intent.DoBinding != nil && (intent.DoBinding.SessionID != id || !equalCloseoutPaths(intent.DoBinding.ChangedPaths, intent.ChangedPaths)) {
		return fmt.Errorf("the original Do scope or path binding differs")
	}
	prepared, err := prepareCloseoutInput(paths, intent.Workflow, intent.PayloadJSON, intent.DeltaSessionID, intent.VerificationOverride, intent.CommitRange)
	if err != nil {
		return err
	}
	for _, missing := range prepared.Missing {
		if missing != "verification[result=passed]" && missing != "delta.verification[result=passed]" {
			return fmt.Errorf("quarantine cannot establish the original concrete path boundary: %s", missing)
		}
	}
	if len(prepared.ChangedPaths) == 0 || prepared.DeltaDigest != intent.DeltaDigest || !equalCloseoutPaths(prepared.ChangedPaths, intent.ChangedPaths) {
		return fmt.Errorf("quarantine cannot establish the original verified concrete path set")
	}
	if _, err := os.Lstat(closeoutRepairPath(paths, intent.ID)); !os.IsNotExist(err) {
		return fmt.Errorf("the original intent has a repair decision or its repair state cannot be established")
	}
	committed, err := closeoutCommittedUpdate(paths, intent.ID)
	if err != nil {
		return err
	}
	if committed != "" {
		return fmt.Errorf("quarantine refused: intent already committed as %s; retain its journal and receipt recovery", committed)
	}
	return nil
}

func quarantineRecoveryArgv(paths rt.Paths, id, digest, reason string) []string {
	return append(closeoutRecoveryArgv(paths, "quarantine", id, digest), "--reason", reason)
}

func addDoCloseoutReplayProblem(paths rt.Paths, intent closeoutIntent, problem doCloseoutReplayProblem, data map[string]any) {
	data["closeout_status"], data["cause_code"], data["error"] = "do_replay_unavailable", problem.Cause, problem.Detail
	data["allowed_close"] = false
	data["recommended_next_action"] = "recover_original_do_owner"
	if id, err := doCognitionScope(paths.Root, intent.Scope); err == nil {
		data["do_show_argv"] = boundRecoveryArgvForCwd(paths, []string{"specify-runtime", "do", "show", id, "--project-root", paths.Root, "--format", "json"})
		data["recovery_argv"] = data["do_show_argv"]
		if problem.Cause == "do_work_recovery_required" {
			if session, _, err := loadDoSession(paths.Root, id); err == nil && session.WorkID != "" {
				data["work_show_argv"] = boundRecoveryArgvForCwd(paths, []string{"specify-runtime", "work", "show", session.WorkID, "--project-root", paths.Root, "--format", "json"})
				data["recovery_argv"] = data["work_show_argv"]
			}
		}
	}
	data["recovery_instruction"] = "Recover the original Do owner if it can still produce its exact bound evidence; do not replay unchanged input or uncertain side effects."
	if !problem.Quarantinable {
		return
	}
	if err := validateDoQuarantineCandidate(paths, intent); err != nil {
		data["quarantine_refusal"] = err.Error()
		return
	}
	data["recommended_next_action"] = "quarantine_closeout_intent"
	data["quarantine_argv"] = boundRecoveryArgvForCwd(paths, quarantineRecoveryArgv(paths, intent.ID, intent.InputDigest, problem.Cause))
	data["recovery_cwd"] = paths.Root
	data["recovery_argv"] = data["quarantine_argv"]
	data["recovery_instruction"] = "If the original proof cannot be recovered, execute the exact quarantine argv. It preserves the input and records bounded graph debt, not success. Then resume the requesting workflow; the old Do remains unclosed."
}

func closeoutQuarantineResult(paths rt.Paths, record closeoutQuarantineRecord, pending bool) map[string]any {
	intent, _ := closeoutQuarantineOriginal(record)
	data := map[string]any{
		"closeout_status": "intent_quarantined", "intent_id": intent.ID, "input_digest": intent.InputDigest,
		"scope": intent.Scope, "workflow": intent.Workflow, "quarantined": !pending, "allowed_close": false,
		"cause_code": record.Cause, "changed_paths": intent.ChangedPaths, "graph_debt_recorded": len(record.DebtPaths) > 0, "graph_debt_paths": record.DebtPaths,
		"quarantine_record_ref": closeoutIntentRef(paths, closeoutQuarantinePath(paths, intent.ID)),
		"original_sha256":       record.OriginalSHA256, "recommended_next_action": "retry_original_closeout_or_recover_remaining_queue",
		"fresh_do_closeout_reason": "workflow-finalize-after-quarantine-" + intent.ID,
		"recovery_instruction":     "The archived Do intent is not a successful closeout. Retry the requesting workflow; recover the original Do with fresh evidence and a new closeout reason if still needed.",
	}
	if pending {
		data["closeout_status"] = "quarantine_pending"
		data["recommended_next_action"] = "quarantine_closeout_intent"
		data["quarantine_argv"] = boundRecoveryArgvForCwd(paths, quarantineRecoveryArgv(paths, intent.ID, intent.InputDigest, record.Reason))
		data["recovery_argv"] = data["quarantine_argv"]
		data["recovery_cwd"] = paths.Root
	} else {
		data["inspect_argv"] = boundRecoveryArgvForCwd(paths, closeoutQueueInspectArgv(paths, ""))
	}
	return data
}

func runCognitionCloseoutQuarantineCLI(args []string, stdout io.Writer) int {
	if containsHelpFlag(args) {
		env := NewEnvelope("ok", "quarantine an unreplayable uncommitted Do closeout; not a successful closeout")
		env.Data["usage"] = "specify-runtime cognition closeout quarantine --intent-id <id> --expected-digest <sha256> --reason <text> [--project-root <path>] --format json"
		return writeEnvelope(stdout, env)
	}
	parsed, err := parseCoordinationCommandArgs(args, 0, "--intent-id", "--expected-digest", "--reason", "--project-root", "--format")
	if err != nil {
		return writeEnvelope(stdout, usageEnvelope(err.Error()))
	}
	if err := parsed.validateJSONFormat(); err != nil {
		return writeEnvelope(stdout, usageEnvelope(err.Error()))
	}
	paths, err := rt.ResolvePaths(parsed.option("--project-root", "."))
	if err != nil {
		return writeEnvelope(stdout, scriptDomainError("cognition", err))
	}
	id, expected, reason := parsed.option("--intent-id", ""), parsed.option("--expected-digest", ""), strings.TrimSpace(parsed.option("--reason", ""))
	if !validCloseoutIntentID(id) || !isLowerHexSHA256(expected) || reason == "" || len(reason) > 512 || strings.ContainsAny(reason, "\r\n\x00") {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", fmt.Errorf("exact intent ID, expected SHA-256 digest, and a bounded single-line audit reason are required"))
	}
	// Resolve the session before either lock; re-read inside Do -> cognition.
	intent, err := loadCloseoutIntent(paths, id)
	if os.IsNotExist(err) {
		record, archiveErr := loadCloseoutQuarantine(paths, id)
		if archiveErr == nil {
			intent, err = closeoutQuarantineOriginal(record)
		} else {
			err = archiveErr
		}
	}
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", err)
	}
	if intent.Workflow != "sp-do" || intent.InputDigest != expected {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", fmt.Errorf("quarantine expected digest or native Do owner differs"))
	}
	sessionID, err := doCognitionScope(paths.Root, intent.Scope)
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", err)
	}
	release, err := doSessionLock(paths.Root, sessionID)
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", err)
	}
	defer release()
	var record closeoutQuarantineRecord
	err = update.WithLockedRuntime(paths, func(locked *update.LockedRuntime) error {
		var err error
		record, err = quarantineDoCloseoutLocked(locked, paths, intent, reason)
		return err
	})
	if err != nil {
		return closeoutRecoveryFailure(stdout, paths, id, "quarantine_blocked", err)
	}
	env := NewEnvelope("ok", "unreplayable Do closeout quarantined; original owner and graph debt retained")
	env.Data = closeoutQuarantineResult(paths, record, false)
	return writeEnvelope(stdout, env)
}

func quarantineDoCloseoutLocked(locked *update.LockedRuntime, paths rt.Paths, selected closeoutIntent, reason string) (closeoutQuarantineRecord, error) {
	id, expected := selected.ID, selected.InputDigest
	record, archiveErr := loadCloseoutQuarantine(paths, id)
	resuming := archiveErr == nil
	if !resuming && !os.IsNotExist(archiveErr) {
		return record, archiveErr
	}
	if resuming && (record.InputDigest != expected || record.Reason != reason) {
		return record, fmt.Errorf("quarantine already recorded with a different digest or reason; inspect the archive")
	}
	raw, err := os.ReadFile(closeoutIntentPath(paths, id))
	if resuming && os.IsNotExist(err) {
		return record, nil // Do not reintroduce debt after successful removal.
	}
	if err != nil {
		return record, err
	}
	var original closeoutIntent
	if err := json.Unmarshal(raw, &original); err != nil || original.ID != id || original.InputDigest != expected || original.Scope != selected.Scope {
		return record, fmt.Errorf("pending Do intent changed after inspection")
	}
	if err := validateDoQuarantineCandidate(paths, original); err != nil {
		return record, err
	}
	if resuming {
		if doBytesDigest(raw) != record.OriginalSHA256 {
			return record, fmt.Errorf("pending original no longer matches its quarantine decision")
		}
	} else {
		problem := inspectDoCloseoutReplay(paths, original)
		if !problem.Quarantinable {
			return record, fmt.Errorf("quarantine requires a currently unreplayable Do binding; use exact replay or recover the owner (%s)", problem.Cause)
		}
		sessionID, _ := doCognitionScope(paths.Root, original.Scope)
		diagnostic := problem.Detail
		if session, _, err := loadDoSession(paths.Root, sessionID); err == nil {
			if err := doProtectedPrivatePayload(session.Definition, reason); err != nil {
				return record, err
			}
			if doProtectedPrivatePayload(session.Definition, diagnostic) != nil {
				diagnostic = problem.Cause
			}
		} else {
			diagnostic = problem.Cause
		}
		record = closeoutQuarantineRecord{Version: 1, IntentID: id, InputDigest: expected, OriginalJSON: string(raw),
			OriginalSHA256: doBytesDigest(raw), Cause: problem.Cause, Diagnostic: diagnostic, Reason: reason, RecordedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		// Ignore-only paths were never graph mutations. Keep the complete
		// original path set in the archive, but only create graph-relevant debt.
		record.DebtPaths, err = update.CloseoutEffectiveChangeScope(paths, closeoutIntentUpdateInput(original))
		if err != nil {
			return record, err
		}
		record.DebtPaths = normalizedCloseoutPaths(record.DebtPaths)
		if _, err := closeoutQuarantineOriginal(record); err != nil {
			return record, err
		}
		if receipt, err := loadMutationCognitionReceipt(filepath.Join(paths.Root, filepath.FromSlash(original.Scope))); err == nil && receipt != nil {
			record.PreviousReceiptID = receipt.IntentID
		}
	}
	// Debt precedes durable archive, which precedes removal. A crash at
	// either boundary leaves the original pending and safely resumable.
	if len(record.DebtPaths) > 0 {
		if _, err := locked.MarkDirty(update.DirtyInput{Reason: closeoutQuarantineDebtReason, OriginCommand: original.Workflow, OriginFeatureDir: original.Scope, OriginLaneID: original.ID, ScopePaths: record.DebtPaths}); err != nil {
			return record, err
		}
	}
	if err := validateDoQuarantineCandidate(paths, original); err != nil {
		return record, err
	}
	if !resuming {
		target, err := secureProjectPath(paths.Root, closeoutQuarantineDir+"/"+id+".json")
		if err != nil {
			return record, err
		}
		encoded, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return record, err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return record, err
		}
		if err := atomicWriteFile(target, append(encoded, '\n'), 0o600); err != nil {
			return record, err
		}
	}
	if archived, err := loadCloseoutQuarantine(paths, id); err != nil || archived.OriginalSHA256 != doBytesDigest(raw) {
		return record, fmt.Errorf("quarantine record could not be verified: %v", err)
	}
	observed, err := os.ReadFile(closeoutIntentPath(paths, id))
	if err != nil || doBytesDigest(observed) != record.OriginalSHA256 {
		return record, fmt.Errorf("pending input changed before quarantine publication")
	}
	return record, removeCloseoutIntent(paths, original)
}

// Do not revive a pre-quarantine partial or dirty receipt. A fresh, exact,
// committed Do receipt can supersede the decision without removing history.
func quarantineBlocksDoReceipt(scopeDir string, receipt *mutationCognitionReceipt) (bool, error) {
	if receipt.Workflow != "sp-do" {
		return false, nil
	}
	paths, err := rt.ResolvePaths(scopeDir)
	if err != nil {
		return false, err
	}
	entries, err := os.ReadDir(filepath.Join(paths.Root, filepath.FromSlash(closeoutQuarantineDir)))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || !validCloseoutIntentID(id) {
			continue
		}
		record, err := loadCloseoutQuarantine(paths, id)
		if err != nil {
			return false, err
		}
		original, _ := closeoutQuarantineOriginal(record)
		if !sameFilesystemPath(filepath.FromSlash(original.Scope), filepath.FromSlash(receipt.Scope)) {
			continue
		}
		recorded, recordedErr := time.Parse(time.RFC3339Nano, receipt.RecordedAt)
		quarantined, _ := time.Parse(time.RFC3339Nano, record.RecordedAt)
		if recordedErr != nil || !recorded.After(quarantined) || receipt.IntentID == id || receipt.IntentID == record.PreviousReceiptID ||
			!validCloseoutIntentID(receipt.IntentID) || receipt.UpdateID == "" || receipt.DoBinding == nil || receipt.ResultState == "mark-dirty" {
			return true, nil
		}
		committed, err := closeoutCommittedUpdate(paths, receipt.IntentID)
		if err != nil || committed != receipt.UpdateID {
			return true, err
		}
		active, err := closeoutCommitInActiveGeneration(paths, committed)
		if err != nil || !active {
			return true, err
		}
	}
	return false, nil
}
