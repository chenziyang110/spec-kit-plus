package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const doIssue163OldResult = "out/old.txt"
const doIssue163FreshResult = "out/fresh.txt"

func doIssue163Decode[T any](t *testing.T, value any) T {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func doIssue163Call(t *testing.T, root, privateFile, command, sessionID string, input any, blocked string) Envelope {
	t.Helper()
	argv := []string{command}
	if sessionID != "" {
		argv = append(argv, sessionID)
	}
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		argv = append(argv, "--input-json", string(raw))
	}
	argv = append(argv, "--project-root", root, "--format", "json")
	var output bytes.Buffer
	code := runDo(argv, &output)
	doProtectedNoLeak(t, privateFile, output.String())
	if blocked == "" && code != 0 || blocked != "" && (code == 0 || !strings.Contains(output.String(), blocked)) {
		t.Fatalf("public do %s exit=%d, want blocker %q: %s", command, code, blocked, output.String())
	}
	var envelope Envelope
	if err := json.Unmarshal(output.Bytes(), &envelope); err != nil {
		t.Fatalf("public do %s envelope: %v", command, err)
	}
	return envelope
}

func doIssue163Packet(t *testing.T, root, privateFile, sessionID, list, target string) map[string]any {
	t.Helper()
	envelope := doIssue163Call(t, root, privateFile, "next", sessionID, nil, "")
	packets := doIssue163Decode[[]map[string]any](t, envelope.Data[list])
	if len(packets) != 1 || packets[0]["target_id"] != target {
		t.Fatalf("expected only %s in %s; got %+v", target, list, packets)
	}
	return packets[0]
}

func doIssue163RunProducer(t *testing.T) (string, string, DoSession, doRecordEvent, time.Time) {
	t.Helper()
	python, err := exec.LookPath("python")
	if err != nil {
		t.Skip("Python native process helper unavailable")
	}
	root, privateFile, input := doProtectedFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, filepath.FromSlash(doIssue163OldResult))
	if err := os.WriteFile(old, []byte("preexisting unrelated artifact\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-time.Minute)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	oldTime = oldInfo.ModTime() // Respect the filesystem's actual timestamp precision.
	// Exclusive creation makes a second producer invocation fail. The second
	// file is fresh and in output_scope, but has no recorded result receipt.
	script := "from pathlib import Path\nimport sys\nassert Path(sys.argv[1]).read_bytes()\nwith Path('out/fresh.txt').open('xb') as f:\n    f.write(b'actual producer result')\nPath('out/unbound.txt').write_text('fresh but unbound', encoding='utf-8')\n"
	if err := os.WriteFile(filepath.Join(root, "operation.py"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	input.SessionID = "protected-file-replan-163"
	input.Command.Argv = []string{"python", "operation.py", "{{external:official_config}}"}
	input.Command.Checks[0].ResultPath = doIssue163OldResult
	compact := doIssue163Decode[map[string]any](t, input)
	delete(compact, "definition")
	prepared := doIssue163Call(t, root, privateFile, "prepare", "", compact, "")
	doIssue163Call(t, root, privateFile, "start", "", prepared.Data["start_input"], "")

	ready := doIssue163Packet(t, root, privateFile, input.SessionID, "ready", "run")
	doIssue163Call(t, root, privateFile, "record", input.SessionID, ready["started_input"], "")
	running := doIssue163Packet(t, root, privateFile, input.SessionID, "running", "run")
	packet, err := json.Marshal(running["protected_execution"])
	if err != nil {
		t.Fatal(err)
	}
	helper, err := filepath.Abs(filepath.Join("..", "..", "scripts", "shared", "do_protected_process.py"))
	if err != nil {
		t.Fatal(err)
	}
	native := exec.Command(python, helper, "--input-json", "-")
	native.Dir, native.Stdin = root, bytes.NewReader(packet)
	started := doNow()
	output, err := native.CombinedOutput()
	finished := doNow()
	doProtectedNoLeak(t, privateFile, string(output))
	if err != nil {
		t.Fatalf("protected process fixture failed: %v: %s", err, output)
	}
	var result struct {
		Outcome  string `json:"outcome"`
		ExitCode int    `json:"exit_code"`
	}
	if err := json.Unmarshal(output, &result); err != nil || result.Outcome != "passed" || result.ExitCode != 0 {
		t.Fatalf("invalid native safe process receipt: %s", output)
	}
	producer := doIssue163Decode[doRecordEvent](t, running["completion_event"])
	producer.Status, producer.ToolCallID, producer.StartedAt, producer.FinishedAt = "passed", "protected-build-163", started, finished
	producer.ExitCode = &result.ExitCode
	producer.ResultRefs = []DoResultRef{{Path: doIssue163FreshResult, Kind: "file"}}
	session, _, err := loadDoSession(root, input.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	doIssue163Call(t, root, privateFile, "record", input.SessionID, doRecordInput{ExpectedRevision: session.Revision, RequestID: "finish-producer-163", Events: []doRecordEvent{producer}}, "")

	ready = doIssue163Packet(t, root, privateFile, input.SessionID, "ready", "check-1")
	doIssue163Call(t, root, privateFile, "record", input.SessionID, ready["started_input"], "")
	event := doIssue163Decode[doRecordEvent](t, ready["completion_event"])
	if len(event.Argv) != 0 || event.ExitCode != nil {
		t.Fatal("fixture check should have no process")
	}
	now := doNow()
	event.ToolCallID, event.StartedAt, event.FinishedAt = "metadata-check-163", now, now
	session, _, err = loadDoSession(root, input.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	return root, privateFile, session, event, oldTime
}

func doIssue163ReplanInput(t *testing.T, session DoSession, failedAttempt string, replacement string) doResumeInput {
	t.Helper()
	definition := doReplanCopyDefinition(t, session.Definition)
	definition.Checks[0].ResultPath = replacement
	return doResumeInput{
		ExpectedRevision: session.Revision, AttemptID: failedAttempt,
		Recovery: DoRecovery{
			Reason: "Selected the wrong file during local verification", ProcessesStopped: true, SideEffectsInspected: true,
			EvidenceText: "Inspected the exact prior output and the completed producer. The failed file inspection started no process and did not alter workspace files.",
		},
		Replan: &doReplanInput{Mode: "failed", RetainVerified: true, RequestID: "correct-file-check-163", Definition: definition},
	}
}

func doIssue163TemporaryFileChange(t *testing.T, file string, change func([]byte) []byte) {
	t.Helper()
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, change(original), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(file, original, 0o600); err != nil {
			t.Error(err)
		}
	})
}

func TestDoIssue163ProtectedFileCheckCanReplanWithoutRepeatingProducer(t *testing.T) {
	root, privateFile, running, event, oldTime := doIssue163RunProducer(t)
	wrongPass := event
	wrongPass.Status = "passed"
	wrongPass.ResultRefs = []DoResultRef{{Path: doIssue163OldResult, Kind: "file"}}
	doIssue163Call(t, root, privateFile, "record", running.ID, doRecordInput{ExpectedRevision: running.Revision, RequestID: "try-stale-file-163", Events: []doRecordEvent{wrongPass}}, "evidence file predates this attempt")

	event.Status = "failed" // Real failed inspection, with no command exit, report, or log.
	doIssue163Call(t, root, privateFile, "record", running.ID, doRecordInput{ExpectedRevision: running.Revision, RequestID: "record-failed-file-163", Events: []doRecordEvent{event}}, "")
	failed, beforeDigest, err := loadDoSession(root, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed.Attempts) != 2 || len(failed.Attempts[0].Results) != 1 || failed.Attempts[0].Status != "passed" || failed.Attempts[1].Status != "failed" {
		t.Fatalf("initial attempt evidence not as expected: %+v", failed.Attempts)
	}
	action, err := doFindAction(failed, "check", event.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	withWrongRef := failed.Attempts[1]
	withWrongRef.Results = append([]DoResultRef{}, failed.Attempts[0].Results...)
	if _, err := doVerifyFailedFileInspection(root, failed, withWrongRef, action); err == nil {
		t.Fatal("an unrelated artifact receipt was accepted as evidence of the frozen failure")
	}
	for _, negative := range []struct {
		name   string
		cause  string
		change func(t *testing.T, input *doResumeInput)
	}{
		{"fresh original is not a verified failure", "frozen file currently satisfies the check", func(t *testing.T, _ *doResumeInput) {
			old := filepath.Join(root, filepath.FromSlash(doIssue163OldResult))
			now := time.Now()
			if err := os.Chtimes(old, now, now); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chtimes(old, oldTime, oldTime); err != nil {
					t.Error(err)
				}
			})
		}},
		{"fresh but unbound replacement cannot be used", "bound producer file receipt", func(_ *testing.T, input *doResumeInput) {
			input.Replan.Definition.Checks[0].ResultPath = "out/unbound.txt"
		}},
		{"changed producer output cannot be retained", "exact producer receipt cannot be retained", func(t *testing.T, _ *doResumeInput) {
			doIssue163TemporaryFileChange(t, filepath.Join(root, filepath.FromSlash(doIssue163FreshResult)), func(_ []byte) []byte {
				return []byte("changed bytes after the producer")
			})
		}},
		{"cannot weaken file assertion to exit code", "keep the original file assertion", func(_ *testing.T, input *doResumeInput) {
			check := &input.Replan.Definition.Checks[0]
			check.Kind, check.ResultPath, check.Argv = "exit_code", "", []string{"python", "--version"}
		}},
		{"cannot use file failure to weaken a nonretained replan", "operation cannot advance", func(_ *testing.T, input *doResumeInput) {
			input.Replan.RetainVerified = false
			check := &input.Replan.Definition.Checks[0]
			check.Kind, check.ResultPath, check.Argv = "exit_code", "", []string{"python", "--version"}
		}},
		{"cannot revise the method while keeping the failed path", "operation cannot advance", func(_ *testing.T, input *doResumeInput) {
			input.Replan.Definition.Checks[0].ResultPath = doIssue163OldResult
			input.Replan.Definition.Title = "A revised package description"
		}},
		{"cannot remove the producer dependency", "can change only its result_path", func(_ *testing.T, input *doResumeInput) {
			input.Replan.Definition.Checks[0].DependsOn = []string{}
		}},
		{"cannot reuse obsolete source fingerprint", "stale or unavailable source/protected inputs", func(t *testing.T, _ *doResumeInput) {
			doIssue163TemporaryFileChange(t, filepath.Join(root, "operation.py"), func(raw []byte) []byte {
				return append(append([]byte{}, raw...), []byte("# independent source change\n")...)
			})
		}},
		{"cannot reuse obsolete protected input fingerprint", "stale or unavailable source/protected inputs", func(t *testing.T, _ *doResumeInput) {
			doIssue163TemporaryFileChange(t, privateFile, func(_ []byte) []byte {
				return []byte("synthetic-rotated-config")
			})
		}},
	} {
		t.Run(negative.name, func(t *testing.T) {
			request := doIssue163ReplanInput(t, failed, event.AttemptID, doIssue163FreshResult)
			negative.change(t, &request)
			doIssue163Call(t, root, privateFile, "resume", failed.ID, request, negative.cause)
			if _, after, err := loadDoSession(root, failed.ID); err != nil || after != beforeDigest {
				t.Fatalf("refused replan changed the checkpoint: %v", err)
			}
		})
	}
	replan := doIssue163ReplanInput(t, failed, event.AttemptID, doIssue163FreshResult)
	doIssue163Call(t, root, privateFile, "resume", failed.ID, replan, "")

	recovered, replanDigest, err := loadDoSession(root, failed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if replanDigest == beforeDigest || recovered.DefinitionEpoch != 2 || len(recovered.Attempts) != 2 || recovered.Definition.Checks[0].ResultPath != doIssue163FreshResult {
		t.Fatal("failed check was not corrected in a new epoch")
	}
	retained := recovered.DefinitionHistory[1].RetainedAttempts
	if len(retained) != 1 || retained[0].AttemptID != failed.Attempts[0].ID || retained[0].AttemptDigest != doDigest(failed.Attempts[0]) {
		t.Fatalf("producer evidence was not retained: %+v", retained)
	}
	recordedEpoch := doIssue163Decode[map[string]any](t, recovered.DefinitionHistory[1])
	metadata := doIssue163Decode[map[string]any](t, recordedEpoch["file_check_failure"])
	if metadata["attempt_id"] != event.AttemptID || metadata["path"] != doIssue163OldResult ||
		metadata["cause"] != "predates" || metadata["replacement_path"] != doIssue163FreshResult ||
		metadata["producer_attempt_id"] != failed.Attempts[0].ID || metadata["source_fingerprint"] != failed.Attempts[1].SourceFingerprint {
		t.Fatalf("runtime readback was not bound to the exact failed check and retained producer: %+v", metadata)
	}
	doIssue163Call(t, root, privateFile, "resume", failed.ID, replan, "")
	if _, afterReplay, err := loadDoSession(root, failed.ID); err != nil || afterReplay != replanDigest {
		t.Fatalf("exact recovery replay rewrote the immutable observation: %v", err)
	}
	oldFailure := recovered.Attempts[1]
	oldFailure.Recovery = nil // Only the independently inspected recovery is new.
	if !reflect.DeepEqual(recovered.Attempts[0], failed.Attempts[0]) || !reflect.DeepEqual(oldFailure, failed.Attempts[1]) {
		t.Fatal("replan mutated historical observations")
	}
	ready := doIssue163Packet(t, root, privateFile, failed.ID, "ready", "check-1")
	doIssue163Call(t, root, privateFile, "record", failed.ID, ready["started_input"], "")
	corrected := doIssue163Decode[doRecordEvent](t, ready["completion_event"])
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(doIssue163FreshResult))); err != nil || !bytes.Equal(data, []byte("actual producer result")) {
		t.Fatalf("actual output readback failed: %v", err)
	}
	now := doNow()
	corrected.Status, corrected.ToolCallID, corrected.StartedAt, corrected.FinishedAt = "passed", "readback-file-163", now, now
	corrected.ResultRefs = []DoResultRef{{Path: doIssue163FreshResult, Kind: "file"}}
	current, _, err := loadDoSession(root, recovered.ID)
	if err != nil {
		t.Fatal(err)
	}
	doIssue163Call(t, root, privateFile, "record", failed.ID, doRecordInput{ExpectedRevision: current.Revision, RequestID: "record-corrected-file-163", Events: []doRecordEvent{corrected}}, "")
	current, _, err = loadDoSession(root, recovered.ID)
	if err != nil {
		t.Fatal(err)
	}
	doIssue163Call(t, root, privateFile, "validate", failed.ID, nil, "")
	doIssue163Call(t, root, privateFile, "complete", failed.ID, doCompleteInput{ExpectedRevision: current.Revision, ChangeSummary: "Confirm the exact generated package output"}, "")
	closed, _, err := loadDoSession(root, failed.ID)
	if err != nil || closed.ExecutionOutcome != "passed" || closed.KnowledgeStatus != "saved" || len(closed.Attempts) != 3 || !reflect.DeepEqual(closed.Attempts[0], failed.Attempts[0]) {
		t.Fatalf("real operation did not close without a second producer attempt: %v", err)
	}
	doProtectedNoLeak(t, privateFile, closed)
	if old, err := os.Stat(filepath.Join(root, filepath.FromSlash(doIssue163OldResult))); err != nil || !old.ModTime().Equal(oldTime) {
		t.Fatalf("the stale file was altered or consumed as acceptance: %v", err)
	}
}

func TestDoIssue163AbsentFileReadbackDoesNotRequireReportContent(t *testing.T) {
	root := t.TempDir()
	p := "missing.txt"
	notBefore := time.Now().Add(-doObservationClockTolerance)
	if cause, modified, err := doFileCheckReadback(root, p, notBefore); err != nil || cause != "missing" || modified != "" {
		t.Fatalf("missing frozen file: cause %q, mtime %q, err %v", cause, modified, err)
	}
	if err := os.WriteFile(filepath.Join(root, p), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if cause, _, err := doFileCheckReadback(root, p, notBefore); err != nil || cause != "empty" {
		t.Fatalf("empty frozen file: cause %q, err %v", cause, err)
	}
}
