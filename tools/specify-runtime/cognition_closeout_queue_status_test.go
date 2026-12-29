package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
)

func enterCloseoutQueueStatusProject(t *testing.T, project string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(project); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
}

func readCloseoutQueueStatus(t *testing.T, command string) map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run([]string{"cognition", command, "--format", "json"}, &stdout, &stderr, "test")
	env := decodeJSONObject(t, stdout.Bytes())
	data := requireObject(t, env, "data")
	if code != 0 || env["status"] != "ok" || data["readiness"] != rt.ReadyReadiness || data["dirty"] != false {
		t.Fatalf("%s changed graph readiness while reporting queue: code=%d out=%s err=%s", command, code, stdout.String(), stderr.String())
	}
	queue := requireObject(t, data, "closeout_queue")
	t.Logf("%s closeout_queue=%#v", command, queue)
	return queue
}

func TestCognitionStatusReportsEmptyAndPendingCloseoutQueue(t *testing.T) {
	project, paths, scope := seedCloseoutApplyRuntime(t)
	enterCloseoutQueueStatusProject(t, project)
	empty := readCloseoutQueueStatus(t, "status")
	if empty["status"] != "empty" || empty["pending_count"] != float64(0) {
		t.Fatalf("empty queue status = %#v", empty)
	}
	intent, _, _, err := ensureCloseoutIntent(paths, "sp-implement", scope, "workflow-finalize", closeoutApplyPayloadJSON(t, true), "", "", []string{"src/app.go"})
	if err != nil {
		t.Fatal(err)
	}
	queue := readCloseoutQueueStatus(t, "status")
	if queue["status"] != "pending" || queue["pending_count"] != float64(1) || queue["head_intent_id"] != intent.ID || queue["head_state"] != "pending_update" {
		t.Fatalf("replayable intent should be distinguishable from a blocked one: %#v", queue)
	}
	argv := requireStringArray(t, queue, "inspect_argv")
	if !strings.Contains(strings.Join(argv, " "), "closeout inspect") || !strings.Contains(strings.Join(argv, " "), intent.ID) {
		t.Fatalf("missing exact inspect route: %#v", argv)
	}
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"cognition", "doctor", "--format", "text"}, &stdout, &stderr, "test"); code != 0 || !strings.Contains(stdout.String(), "closeout_queue=pending pending_count=1") || !strings.Contains(stdout.String(), intent.ID) {
		t.Fatalf("text doctor omitted pending queue: code=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	if countCloseoutApplyUpdates(t, paths) != 0 {
		t.Fatal("queue diagnostic mutated graph")
	}
}

func TestCognitionStatusReportsBlockedCloseoutQueueHeadWithoutMutation(t *testing.T) {
	project, paths, scope := seedCloseoutApplyRuntime(t)
	enterCloseoutQueueStatusProject(t, project)
	head := seedMalformedCloseoutRecoveryIntent(t, paths, scope, "")
	head.RecordedAt = "2000-01-01T00:00:00Z"
	if err := updateCloseoutIntent(paths, head); err != nil {
		t.Fatal(err)
	}
	later, _, _, err := ensureCloseoutIntent(paths, "sp-implement", scope, "later-good-input", closeoutApplyPayloadJSON(t, true), "", "", []string{"src/app.go"})
	if err != nil {
		t.Fatal(err)
	}
	refs := []string{paths.StatusPath, closeoutIntentPath(paths, head.ID), closeoutIntentPath(paths, later.ID)}
	before := make(map[string][]byte)
	for _, ref := range refs {
		before[ref], err = os.ReadFile(ref)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, command := range []string{"status", "doctor", "check"} {
		queue := readCloseoutQueueStatus(t, command)
		if queue["status"] != "blocked" || queue["pending_count"] != float64(2) || queue["head_intent_id"] != head.ID || queue["head_state"] != "pending_update" {
			t.Fatalf("%s did not report FIFO head: %#v", command, queue)
		}
		if reason, ok := queue["blocked_reason"].(string); !ok || !strings.Contains(reason, "verification") {
			t.Fatalf("%s omitted known blockage: %#v", command, queue)
		}
		inspect := strings.Join(requireStringArray(t, queue, "inspect_argv"), " ")
		if !strings.Contains(inspect, "closeout inspect") || !strings.Contains(inspect, head.ID) {
			t.Fatalf("%s omitted exact recovery route: %s", command, inspect)
		}
	}
	for _, ref := range refs {
		actual, err := os.ReadFile(ref)
		if err != nil || !bytes.Equal(before[ref], actual) {
			t.Fatalf("queue diagnostic changed %s: %v", ref, err)
		}
	}
	if countCloseoutApplyUpdates(t, paths) != 0 {
		t.Fatal("blocked queue diagnostic mutated graph")
	}
}

func TestCognitionDoctorReportsCloseoutQueueIntegrityFailure(t *testing.T) {
	project, paths, scope := seedCloseoutApplyRuntime(t)
	enterCloseoutQueueStatusProject(t, project)
	intent, _, _, err := ensureCloseoutIntent(paths, "sp-implement", scope, "valid-record", closeoutApplyPayloadJSON(t, true), "", "", []string{"src/app.go"})
	if err != nil {
		t.Fatal(err)
	}
	corruptID := "intent-000000000000000000000000"
	corruptPath := filepath.Join(paths.RuntimeDir, "closeout-intents", corruptID+".json")
	raw := []byte("{truncated invalid json")
	if err := os.WriteFile(corruptPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	queue := readCloseoutQueueStatus(t, "doctor")
	if queue["status"] != "blocked" || queue["pending_count"] != float64(2) || queue["blocked_intent_id"] != corruptID || !strings.Contains(queue["blocked_reason"].(string), "invalid closeout intent JSON") {
		t.Fatalf("queue integrity failure was hidden or misidentified: %#v", queue)
	}
	after, err := os.ReadFile(corruptPath)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("diagnostic rewrote corrupt intent")
	}
	if _, err := os.Stat(closeoutIntentPath(paths, intent.ID)); err != nil || countCloseoutApplyUpdates(t, paths) != 0 {
		t.Fatalf("diagnostic consumed valid intent alongside corrupt one: %v", err)
	}
}

func TestCognitionDoctorReportsStructurallyBlockedCloseoutHead(t *testing.T) {
	project, paths, scope := seedCloseoutApplyRuntime(t)
	enterCloseoutQueueStatusProject(t, project)
	payload := `{
		"workflow": "sp-implement",
		"changed_paths": ["src/missing.go"],
		"scope_paths": ["src/missing.go"],
		"path_changes": [{"path":"src/missing.go","operation":"delete","disposition":"adoptable"}],
		"boundary": {"workflow_owned_paths":["src/missing.go"],"scope_mode":"explicit"},
		"verification": [{"command":"fixture verification","result":"passed"}]
	}`
	// Simulate a legacy runtime which persisted a structurally impossible
	// intent. A valid input digest alone cannot prove the queue is replayable.
	intent, _, _, err := ensureCloseoutIntent(paths, "sp-implement", scope, "legacy-delete", payload, "", "", []string{"src/missing.go"})
	if err != nil {
		t.Fatal(err)
	}
	intentPath := closeoutIntentPath(paths, intent.ID)
	before, err := os.ReadFile(intentPath)
	if err != nil {
		t.Fatal(err)
	}
	queue := readCloseoutQueueStatus(t, "doctor")
	reason, _ := queue["blocked_reason"].(string)
	if queue["status"] != "blocked" || queue["pending_count"] != float64(1) || queue["head_intent_id"] != intent.ID ||
		!strings.Contains(reason, "src/missing.go") || !strings.Contains(reason, "active path coverage") {
		t.Fatalf("known structural graph blocker was hidden: %#v", queue)
	}
	after, err := os.ReadFile(intentPath)
	if err != nil || !bytes.Equal(before, after) || countCloseoutApplyUpdates(t, paths) != 0 {
		t.Fatalf("diagnostic changed legacy intent or graph: %v", err)
	}
}
