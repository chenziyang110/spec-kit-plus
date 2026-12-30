package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
)

const (
	issue178TailPath    = "independent-a.txt"
	issue178CurrentPath = "independent-b.txt"
	issue178Reason      = "historical Do source no longer available; preserve graph debt"
)

func issue178DoFixture(t *testing.T, olderReceipt, interruptAfterCommit bool) (string, DoSession, rt.Paths, closeoutIntent) {
	t.Helper()
	root, _, session := doSourceMutationFixtureWithSetup(t, func(root string) {
		for _, name := range []string{issue178TailPath, issue178CurrentPath} {
			if err := os.WriteFile(filepath.Join(root, name), []byte("original independent source\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitRun(t, root, "add", "--", issue178TailPath, issue178CurrentPath)
		gitRun(t, root, "-c", "user.name=Do Test", "-c", "user.email=do@example.test", "commit", "-m", "independent source")
		paths := doSeedCognitionBaseline(t, root)
		if olderReceipt {
			// A real scope_ready receipt with unrelated project debt is
			// stronger than a globally finalized receipt: simply marking the
			// graph dirty cannot invalidate it.
			if _, err := update.MarkDirty(paths, update.DirtyInput{Reason: "unrelated pre-existing graph debt", ScopePaths: []string{issue178TailPath}}); err != nil {
				t.Fatal(err)
			}
		}
	})
	payload := doCognitionPlannerPayload(t, root, session)
	if olderReceipt {
		code, result := doApplyCognitionPayload(t, root, session, payload)
		if code != 0 || result.Data["allowed_close"] != true || result.Data["closeout_state"] != "scope_ready" {
			t.Fatalf("fixture failed to establish an older exact Do receipt: %d %+v", code, result)
		}
		// Preserve the same native source basis while producing a second input
		// identity. The older receipt must not be mistaken for this retry.
		var draft map[string]any
		if err := json.Unmarshal(payload, &draft); err != nil {
			t.Fatal(err)
		}
		draft["confidence_notes"] = []string{"a later closeout attempt for the same Do scope"}
		var err error
		payload, err = json.Marshal(draft)
		if err != nil {
			t.Fatal(err)
		}
	}
	interrupt := func(string) error { return errors.New("fixture interruption while writing the exact Do closeout") }
	if interruptAfterCommit {
		closeoutApplyAfterUpdateHook = interrupt
	} else {
		closeoutApplyAfterIntentPersistHook = interrupt
	}
	defer func() {
		closeoutApplyAfterIntentPersistHook = nil
		closeoutApplyAfterUpdateHook = nil
	}()
	if code, result := doApplyCognitionPayload(t, root, session, payload); code == 0 {
		t.Fatalf("expected interrupted Do publication: %+v", result)
	}
	paths, err := rt.ResolvePaths(root)
	if err != nil {
		t.Fatal(err)
	}
	intents, err := listCloseoutIntents(paths)
	if err != nil || len(intents) != 1 || intents[0].Workflow != "sp-do" || intents[0].DoBinding == nil {
		t.Fatalf("fixture must leave the bound Do intent, got %#v err=%v", intents, err)
	}
	committed, err := closeoutCommittedUpdate(paths, intents[0].ID)
	if err != nil || (committed != "") != interruptAfterCommit {
		t.Fatalf("unexpected interrupted intent commit %q err=%v", committed, err)
	}
	session, _, err = loadDoSession(root, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	return root, session, paths, intents[0]
}

func issue178RemoveDoInput(t *testing.T, root string, intent closeoutIntent) {
	t.Helper()
	// Model removal of a historical playbook source file. The previously
	// recorded execution really succeeded, but its old input cannot replay.
	if err := os.Remove(filepath.Join(root, "generate.patch")); err != nil {
		t.Fatal(err)
	}
	if err := doCheckCognitionBinding(root, intent.Scope, intent.DoBinding); err == nil || !strings.Contains(err.Error(), "playbook_source_missing_nonregular_or_oversized") {
		t.Fatalf("fixture must reproduce the reported native Do refusal, got %v", err)
	}
}

func issue178Read(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func issue178Quarantine(t *testing.T, root string, intent closeoutIntent, digest string) (int, map[string]any) {
	t.Helper()
	return closeoutRecoveryRun(t, root, "quarantine", "--intent-id", intent.ID, "--expected-digest", digest, "--reason", issue178Reason)
}

func TestIssue178QuarantineDeadDoHeadKeepsEvidenceAndUnblocksIndependentCloseout(t *testing.T) {
	for _, olderReceipt := range []bool{false, true} {
		t.Run(fmt.Sprintf("older-receipt=%t", olderReceipt), func(t *testing.T) {
			root, session, paths, dead := issue178DoFixture(t, olderReceipt, false)
			issue178RemoveDoInput(t, root, dead)
			original := issue178Read(t, closeoutIntentPath(paths, dead.ID))
			sessionPath := filepath.Join(root, filepath.FromSlash(doSessionRef(session.ID)))
			sessionBefore := issue178Read(t, sessionPath)
			receiptPath := mutationCognitionReceiptPath(filepath.Join(root, filepath.FromSlash(dead.Scope)))
			receiptBefore, receiptErr := os.ReadFile(receiptPath)
			if olderReceipt && receiptErr != nil || !olderReceipt && !os.IsNotExist(receiptErr) {
				t.Fatalf("fixture receipt mismatch: %v", receiptErr)
			}
			oldStatus := issue178Read(t, paths.StatusPath)
			code, inspected := closeoutRecoveryRun(t, root, "inspect", "--intent-id", dead.ID)
			if inspected["input_digest"] != dead.InputDigest || inspected["recommended_next_action"] != "quarantine_closeout_intent" || inspected["closeout_status"] != "do_replay_unavailable" || inspected["quarantine_argv"] == nil {
				t.Fatalf("inspect did not identify a safe dead-Do recovery: %d %#v", code, inspected)
			}
			if !bytes.Equal(oldStatus, issue178Read(t, paths.StatusPath)) || !bytes.Equal(original, issue178Read(t, closeoutIntentPath(paths, dead.ID))) {
				t.Fatal("read-only inspection mutated its exact input or graph status")
			}
			argv := stringSliceValue(t, inspected["quarantine_argv"])
			if len(argv) < 4 || argv[1] != "cognition" || argv[2] != "closeout" || argv[3] != "quarantine" || !containsAll(argv, []string{"--intent-id", dead.ID, "--expected-digest", dead.InputDigest, "--reason"}) {
				t.Fatalf("inspect emitted unusable recovery argv: %#v", argv)
			}
			queue := inspectCloseoutQueueStatus(paths)
			if queue["status"] != "blocked" || queue["blocked_intent_id"] != dead.ID || queue["recommended_next_action"] != "quarantine_closeout_intent" {
				t.Fatalf("project-wide status hid the dead closeout owner: %#v", queue)
			}

			// Preserve an already-stuck unrelated queued intent, then attempt
			// a different fresh closeout before recovering the dead head.
			tailScope := ".planning/quick/issue178-old-tail"
			currentScope := ".planning/quick/issue178-new-work"
			for name, scope := range map[string]string{issue178TailPath: tailScope, issue178CurrentPath: currentScope} {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(scope)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte("updated independent source\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			tail, _, _, err := ensureCloseoutIntent(paths, "sp-quick", tailScope, "workflow-finalize", issue173Payload(t, "sp-quick", issue178TailPath, "modify", "adoptable"), "", "", []string{issue178TailPath})
			if err != nil {
				t.Fatal(err)
			}
			currentPayload := issue173Payload(t, "sp-quick", issue178CurrentPath, "modify", "adoptable")
			for i := 0; i < 2; i++ {
				code, refused := applyIssue173Closeout(t, root, "sp-quick", currentScope, currentPayload)
				if code == 0 || refused["blocked_intent_id"] != dead.ID || refused["current_intent_admitted"] != false {
					t.Fatalf("new closeout did not identify the dead FIFO head: %d %#v", code, refused)
				}
				intents, err := listCloseoutIntents(paths)
				if err != nil || len(intents) != 2 || intents[0].ID != dead.ID || intents[1].ID != tail.ID {
					t.Fatalf("blocked retry accumulated or removed an intent: %#v err=%v", intents, err)
				}
			}
			if code, refused := issue178Quarantine(t, root, dead, strings.Repeat("0", 64)); code == 0 {
				t.Fatalf("wrong digest unexpectedly quarantined a Do intent: %#v", refused)
			}
			if !bytes.Equal(original, issue178Read(t, closeoutIntentPath(paths, dead.ID))) {
				t.Fatal("wrong-digest quarantine mutated the original")
			}
			// Execute the actual returned recovery argv, rather than guessing
			// which subcommand and project directory the runtime intended.
			code, quarantined := runIssue173Closeout(t, argv[1:]...)
			if code != 0 || quarantined["allowed_close"] != false || quarantined["closeout_status"] != "intent_quarantined" || quarantined["quarantined"] != true {
				t.Fatalf("quarantine failed or laundered a successful closeout: %d %#v", code, quarantined)
			}
			archiveRef := ".specify/runtime/receipts/cognition-closeout-quarantine/" + dead.ID + ".json"
			if quarantined["quarantine_record_ref"] != archiveRef {
				t.Fatalf("quarantine did not identify its audit record: %#v", quarantined)
			}
			archive := issue178Read(t, filepath.Join(root, filepath.FromSlash(archiveRef)))
			var audited map[string]any
			if err := json.Unmarshal(archive, &audited); err != nil || audited["original_json"] != string(original) || audited["original_sha256"] != fileContentSHA256(original) || audited["input_digest"] != dead.InputDigest || audited["cause"] == "" || audited["reason"] == "" {
				t.Fatalf("quarantine did not preserve the original bytes, reason and blocker: %#v err=%v", audited, err)
			}
			if _, err := os.Stat(closeoutIntentPath(paths, dead.ID)); !os.IsNotExist(err) {
				t.Fatalf("quarantined intent is still in the active queue: %v", err)
			}
			if committed, err := closeoutCommittedUpdate(paths, dead.ID); err != nil || committed != "" {
				t.Fatalf("quarantine committed the dead Do update: %q err=%v", committed, err)
			}
			if code, replay := closeoutRecoveryRun(t, root, "replay", "--intent-id", dead.ID, "--expected-digest", dead.InputDigest); code == 0 || replay["allowed_close"] == true {
				t.Fatalf("archived intent unexpectedly replayed: %d %#v", code, replay)
			}
			if _, archived := closeoutRecoveryRun(t, root, "inspect", "--intent-id", dead.ID); archived["closeout_status"] != "intent_quarantined" || archived["quarantine_record_ref"] != archiveRef || archived["replay_argv"] != nil {
				t.Fatalf("inspect lost the quarantined owner's audit route: %#v", archived)
			}
			status, err := rt.ReadStatus(paths)
			if err != nil || !status.Dirty || !containsAll(status.DirtyScopePaths, dead.ChangedPaths) {
				t.Fatalf("quarantine lost bounded graph debt: %#v err=%v", status, err)
			}
			found := false
			for _, debt := range status.DirtyDebts {
				if debt.OriginCommand == "sp-do" && debt.OriginFeatureDir == dead.Scope && debt.OriginLaneID == dead.ID && equalCloseoutPaths(debt.Paths, dead.ChangedPaths) {
					found = true
				}
			}
			if !found {
				t.Fatalf("quarantine did not record the exact Do-owned paths: %#v", status.DirtyDebts)
			}
			if !bytes.Equal(sessionBefore, issue178Read(t, sessionPath)) {
				t.Fatal("quarantine altered native Do execution/session")
			}
			workView, err := runcontrol.OpenViewForRepository(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			work, _, err := workView.GetWork(context.Background(), session.WorkID)
			_ = workView.Close()
			if err != nil || work.Fence != session.WorkFence || work.Status != runcontrol.WorkActive {
				t.Fatalf("quarantine released or retargeted native Work: %+v err=%v", work, err)
			}
			if oldReceiptAfter, err := os.ReadFile(receiptPath); olderReceipt && (err != nil || !bytes.Equal(receiptBefore, oldReceiptAfter)) || !olderReceipt && !os.IsNotExist(err) {
				t.Fatal("quarantine overwrote an older receipt or fabricated a new one")
			}
			if gate := mutationCognitionStatus(filepath.Join(root, filepath.FromSlash(dead.Scope))); gate["allowed_close"] == true {
				t.Fatalf("quarantine made the failed Do scope appear complete: %#v", gate)
			}

			// Repeating the returned action must not create a second debt or
			// allow the historical closeout to advertise success.
			code, repeated := runIssue173Closeout(t, argv[1:]...)
			afterRepeat, err := rt.ReadStatus(paths)
			if code != 0 || repeated["allowed_close"] == true || err != nil || !reflect.DeepEqual(status.DirtyDebts, afterRepeat.DirtyDebts) {
				t.Fatalf("quarantine retry was not idempotent: %d %#v debts=%#v err=%v", code, repeated, afterRepeat.DirtyDebts, err)
			}
			if !bytes.Equal(archive, issue178Read(t, filepath.Join(root, filepath.FromSlash(archiveRef)))) {
				t.Fatal("quarantine retry replaced its audit history")
			}
			// Simulate the exact crash boundary after the durable archive
			// but before removing the original active intent. Recovery may
			// remove only bytes matching that decision, never replay them.
			if err := os.WriteFile(closeoutIntentPath(paths, dead.ID), original, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, pending := closeoutRecoveryRun(t, root, "inspect", "--intent-id", dead.ID); pending["closeout_status"] != "quarantine_pending" || pending["quarantine_argv"] == nil || pending["replay_argv"] != nil {
				t.Fatalf("inspect did not recover the durable quarantine decision: %#v", pending)
			}
			if code, replay := closeoutRecoveryRun(t, root, "replay", "--intent-id", dead.ID, "--expected-digest", dead.InputDigest); code == 0 {
				t.Fatalf("replay overtook an interrupted quarantine decision: %#v", replay)
			}
			if code, repair := closeoutRecoveryRun(t, root, "repair", "--intent-id", dead.ID, "--expected-digest", dead.InputDigest, "--verification-json", `[{"command":"fixture check","result":"passed"}]`); code == 0 {
				t.Fatalf("repair overtook an interrupted quarantine decision: %#v", repair)
			}
			if !bytes.Equal(original, issue178Read(t, closeoutIntentPath(paths, dead.ID))) {
				t.Fatal("refused replay/repair altered the archived pending input")
			}
			code, repeated = runIssue173Closeout(t, argv[1:]...)
			afterRepeat, err = rt.ReadStatus(paths)
			if code != 0 || repeated["quarantined"] != true || err != nil || !reflect.DeepEqual(status.DirtyDebts, afterRepeat.DirtyDebts) {
				t.Fatalf("interrupted quarantine was not resumed exactly: %d %#v err=%v", code, repeated, err)
			}
			if _, err := os.Stat(closeoutIntentPath(paths, dead.ID)); !os.IsNotExist(err) {
				t.Fatalf("resumed quarantine left an active intent: %v", err)
			}
			// The already queued tail should drain in FIFO order and the new
			// unrelated Work should become closeable without clearing Do debt.
			code, next := applyIssue173Closeout(t, root, "sp-quick", currentScope, currentPayload)
			if code != 0 || next["allowed_close"] != true {
				t.Fatalf("independent later closeout stayed blocked after quarantine: %d %#v", code, next)
			}
			if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 {
				t.Fatalf("active queue was not drained: %#v err=%v", intents, err)
			}
			tailReceipt, err := loadMutationCognitionReceipt(filepath.Join(root, filepath.FromSlash(tailScope)))
			if err != nil || tailReceipt == nil || tailReceipt.IntentID != tail.ID || tailReceipt.IntentDigest != tail.InputDigest {
				t.Fatalf("old independent intent lost its exact successful receipt: %#v err=%v", tailReceipt, err)
			}
			status, err = rt.ReadStatus(paths)
			if err != nil || !status.Dirty || !containsAll(status.DirtyScopePaths, dead.ChangedPaths) {
				t.Fatalf("successful unrelated closeout hid historical Do debt: %#v err=%v", status, err)
			}
			// A legitimate map refresh may subsequently cover the abandoned
			// paths. Repeating quarantine must not recreate resolved debt.
			payload := map[string]any{
				"workflow": "sp-map-update", "changed_paths": dead.ChangedPaths, "scope_paths": dead.ChangedPaths,
				"boundary":     map[string]any{"scope_mode": "explicit", "workflow_owned_paths": dead.ChangedPaths},
				"verification": []map[string]string{{"command": "fixture retained-source verification", "result": "passed"}},
			}
			changes := []map[string]string{}
			for _, name := range dead.ChangedPaths {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err != nil {
					t.Fatal(err)
				}
				changes = append(changes, map[string]string{"path": name, "operation": "modify", "disposition": "adoptable"})
			}
			payload["path_changes"] = changes
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			code, refreshed := applyIssue173Closeout(t, root, "sp-map-update", ".specify/project-cognition", string(raw))
			if code != 0 || refreshed["allowed_close"] != true {
				t.Fatalf("legitimate map refresh failed: %d %#v", code, refreshed)
			}
			status, err = rt.ReadStatus(paths)
			if err != nil {
				t.Fatal(err)
			}
			for _, debt := range status.DirtyDebts {
				if debt.OriginLaneID == dead.ID {
					t.Fatalf("legitimate map refresh left its covered graph debt: %#v", debt)
				}
			}
			code, repeated = runIssue173Closeout(t, argv[1:]...)
			afterRepeat, err = rt.ReadStatus(paths)
			if code != 0 || repeated["allowed_close"] == true || err != nil || !reflect.DeepEqual(status.DirtyDebts, afterRepeat.DirtyDebts) {
				t.Fatalf("repeating archived intent resurrected resolved debt: %d %#v debts=%#v err=%v", code, repeated, afterRepeat.DirtyDebts, err)
			}
		})
	}
}

func TestIssue178QuarantineRejectsReplayableOrCommittedDo(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("already-committed=%t", committed), func(t *testing.T) {
			root, _, paths, intent := issue178DoFixture(t, false, committed)
			if committed {
				issue178RemoveDoInput(t, root, intent)
			}
			source := issue178Read(t, closeoutIntentPath(paths, intent.ID))
			before := issue178Read(t, paths.StatusPath)
			if _, inspected := closeoutRecoveryRun(t, root, "inspect", "--intent-id", intent.ID); inspected["quarantine_argv"] != nil {
				t.Fatalf("inspect incorrectly offered quarantine for a valid or committed Do intent: %#v", inspected)
			}
			if code, rejected := issue178Quarantine(t, root, intent, intent.InputDigest); code == 0 {
				t.Fatalf("quarantine accepted a replayable or committed intent: %#v", rejected)
			}
			if !bytes.Equal(source, issue178Read(t, closeoutIntentPath(paths, intent.ID))) || !bytes.Equal(before, issue178Read(t, paths.StatusPath)) {
				t.Fatal("rejected quarantine mutated the pending owner or graph")
			}
			if !committed {
				code, replay := closeoutRecoveryRun(t, root, "replay", "--intent-id", intent.ID, "--expected-digest", intent.InputDigest)
				if code != 0 || replay["allowed_close"] != true {
					t.Fatalf("refused quarantine destroyed a valid replay route: %d %#v", code, replay)
				}
			}
		})
	}
}

func TestIssue178LeaseExpiredDoMustRecoverWorkNotQuarantine(t *testing.T) {
	root, session, paths, intent := issue178DoFixture(t, false, false)
	repo, err := runcontrol.ResolveRepository(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", repo.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	// Advance just the simulated lease boundary in the fixture; preserve its
	// Work fence, scope and still-valid native execution/source evidence.
	_, err = db.Exec("UPDATE work_items SET lease_until_ms = 1 WHERE work_id = ?", session.WorkID)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("expire fixture Work lease: %v %v", err, closeErr)
	}
	if err := doCheckCognitionBinding(root, intent.Scope, intent.DoBinding); err != nil {
		t.Fatalf("lease expiry must not imply stale source evidence: %v", err)
	}
	code, inspected := closeoutRecoveryRun(t, root, "inspect", "--intent-id", intent.ID)
	if code != 0 || inspected["recommended_next_action"] != "recover_original_do_owner" || inspected["quarantine_argv"] != nil || inspected["replay_argv"] != nil {
		t.Fatalf("expired Work was not distinguished from dead source binding: %d %#v", code, inspected)
	}
	if code, data := issue178Quarantine(t, root, intent, intent.InputDigest); code == 0 {
		t.Fatalf("quarantine discarded recoverable Work due only to lease expiry: %#v", data)
	}
	if retained, err := loadCloseoutIntent(paths, intent.ID); err != nil || retained.InputDigest != intent.InputDigest {
		t.Fatalf("lease refusal lost the exact intent: %#v err=%v", retained, err)
	}
}

func TestIssue178QuarantineAllowsFreshExactDoCloseoutNotArchivedReplay(t *testing.T) {
	root, session, paths, intent := issue178DoFixture(t, false, false)
	inputPath := filepath.Join(root, "generate.patch")
	before := issue178Read(t, inputPath)
	issue178RemoveDoInput(t, root, intent)
	if code, data := issue178Quarantine(t, root, intent, intent.InputDigest); code != 0 || data["quarantined"] != true {
		t.Fatalf("quarantine failed: %d %#v", code, data)
	}
	archivePath := filepath.Join(root, ".specify/runtime/receipts/cognition-closeout-quarantine", intent.ID+".json")
	archived := issue178Read(t, archivePath)
	// The original input becomes available again, without rerunning a native
	// source-writing operation or changing any execution attempt.
	if err := os.WriteFile(inputPath, before, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doCheckCognitionBinding(root, intent.Scope, intent.DoBinding); err != nil {
		t.Fatalf("restored exact source binding could not recover native evidence: %v", err)
	}
	if code, data := doApplyCognitionPayload(t, root, session, []byte(intent.PayloadJSON)); code == 0 || data.Data["allowed_close"] == true {
		t.Fatalf("exact archived input identity was re-admitted: %d %#v", code, data)
	}
	_, inspected := closeoutRecoveryRun(t, root, "inspect", "--intent-id", intent.ID)
	reason, _ := inspected["fresh_do_closeout_reason"].(string)
	if reason == "" {
		t.Fatalf("archive supplied no fresh Do recovery identity: %#v", inspected)
	}
	code, refreshed := closeoutRecoveryRun(t, root, "apply", "--workflow", "sp-do", "--scope-dir", intent.Scope, "--payload-json", intent.PayloadJSON, "--reason", reason)
	if code != 0 || refreshed["allowed_close"] != true {
		t.Fatalf("fresh Do closeout after exact source recovery was blocked: %d %#v", code, refreshed)
	}
	scope := filepath.Join(root, filepath.FromSlash(intent.Scope))
	receipt, err := loadMutationCognitionReceipt(scope)
	if err != nil || receipt == nil || receipt.IntentID == intent.ID || receipt.DoBinding == nil || !reflect.DeepEqual(receipt.DoBinding, intent.DoBinding) || mutationCognitionStatus(scope)["allowed_close"] != true {
		t.Fatalf("fresh proof did not supersede archive safely: %#v err=%v", receipt, err)
	}
	if !bytes.Equal(archived, issue178Read(t, archivePath)) {
		t.Fatal("fresh Do closeout removed or rewrote quarantine history")
	}
	status, err := rt.ReadStatus(paths)
	if err != nil || status.Dirty || len(status.DirtyDebts) != 0 || len(status.StaleReasons) != 0 {
		t.Fatalf("fresh Do receipt left graph debt despite verified exact paths: %#v err=%v", status, err)
	}
}
