package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	changemodel "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes/model"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/delta"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
)

const issue173MissingPath = "src-tauri/Cargo.lock"

func seedIssue173Closeout(t *testing.T) (string, rt.Paths, string) {
	t.Helper()
	requireGit(t)
	root, paths, scope := seedCloseoutApplyRuntime(t)
	for name, body := range map[string]string{
		"src/app.go":        "package app\n",
		issue173MissingPath: "# Tracked but not in path_index\nversion = 3\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, root, "init", "--quiet")
	gitRun(t, root, "add", "--", "src/app.go", issue173MissingPath)
	gitRun(t, root, "-c", "user.name=Regression Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Tracked source and lockfile")
	return root, paths, scope
}

func runIssue173Closeout(t *testing.T, args ...string) (int, map[string]any) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, "test")
	if !json.Valid(stdout.Bytes()) {
		t.Fatalf("command %v: code=%d stdout=%s stderr=%s", args, code, stdout.String(), stderr.String())
	}
	return code, requireObject(t, decodeJSONObject(t, stdout.Bytes()), "data")
}

func issue173Payload(t *testing.T, workflow, path, operation, disposition string) string {
	t.Helper()
	payload := map[string]any{
		"workflow":      workflow,
		"reason":        "workflow-finalize",
		"changed_paths": []string{path},
		"scope_paths":   []string{path},
		"path_changes": []any{map[string]any{
			"path": path, "operation": operation, "disposition": disposition,
		}},
		"boundary": map[string]any{
			"workflow_owned_paths": []string{path}, "scope_mode": "explicit",
		},
		"verification": []any{map[string]any{
			"command": "fixture verification", "result": "passed",
		}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func applyIssue173Closeout(t *testing.T, root, workflow, scope, payload string) (int, map[string]any) {
	t.Helper()
	return runIssue173Closeout(t, "cognition", "closeout", "apply",
		"--project-root", root, "--workflow", workflow, "--scope-dir", scope,
		"--payload-json", payload, "--format", "json")
}

func assertIssue173ProvisionalPath(t *testing.T, paths rt.Paths) {
	t.Helper()
	st, err := store.OpenExisting(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var count int
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT count(*) FROM path_index WHERE generation_id = 'GEN-closeout' AND path = ?`, issue173MissingPath).Scan(&count); err != nil || count != 1 {
		t.Fatalf("active coverage count = %d, err = %v; want exactly one provisional path", count, err)
	}
	var relation, confidence, nodeID string
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT relation, confidence, node_id FROM path_index WHERE generation_id = 'GEN-closeout' AND path = ?`, issue173MissingPath).Scan(&relation, &confidence, &nodeID); err != nil {
		t.Fatalf("tracked file was not adopted: %v", err)
	}
	if relation != "provisional_path" || confidence != "partial" || nodeID == "" {
		t.Fatalf("coverage = %q, %q, %q; want a provisional node, not invented verified coverage", relation, confidence, nodeID)
	}
	var aliases int
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT count(*) FROM alias_index WHERE generation_id = 'GEN-closeout' AND source = 'workflow_update_path' AND target_id = ? AND alias = ?`, nodeID, issue173MissingPath).Scan(&aliases); err != nil || aliases == 0 {
		t.Fatalf("provisional path alias count = %d, err = %v; want discoverable path", aliases, err)
	}
}

func TestIssue173PlannerAdoptsTrackedUnindexedPath(t *testing.T) {
	root, paths, scope := seedIssue173Closeout(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(cwd); err != nil {
			t.Fatal(err)
		}
	}()
	code, plan := runIssue173Closeout(t, "cognition", "closeout-plan", "--workflow", "sp-map-update",
		"--scope-dir", scope, "--scope-mode", "explicit", "--changed-path", issue173MissingPath, "--format", "json")
	if code != 0 {
		t.Fatalf("planner exit = %d, data = %#v", code, plan)
	}
	draft := requireObject(t, plan, "payload_draft")
	changes := requireObjectSlice(t, plan, "changes")
	if len(changes) != 1 || changes[0]["path"] != issue173MissingPath ||
		changes[0]["tracked"] != true || changes[0]["known_to_runtime"] != false ||
		changes[0]["change_level"] != "unknown_path" {
		t.Fatalf("planner changes = %#v; want tracked file with missing active index", changes)
	}
	dispositions := requireObjectSlice(t, draft, "unknown_path_dispositions")
	if len(dispositions) != 1 || dispositions[0]["path"] != issue173MissingPath {
		t.Fatalf("missing planner-owned disposition row: %#v", dispositions)
	}
	allowed := stringSliceValue(t, dispositions[0]["allowed_dispositions"])
	if !containsAll(allowed, []string{"adoptable"}) {
		t.Fatalf("planner does not allow adoption: %#v", dispositions)
	}
	// Only fill agent-owned decisions/evidence. Do not rewrite the operation
	// or forge graph identity to compensate for a planner/runtime mismatch.
	dispositions[0]["agent_disposition"] = "adoptable"
	draft["verification"] = []any{map[string]any{
		"command": "fixture verification", "result": "passed",
	}}
	payload, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	code, result := applyIssue173Closeout(t, root, "sp-map-update", scope, string(payload))
	if code != 0 || result["allowed_close"] != true {
		t.Fatalf("planner's adoptable draft did not complete: code=%d result=%#v", code, result)
	}
	assertIssue173ProvisionalPath(t, paths)
	if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 {
		t.Fatalf("successful adoption left intents: %#v err=%v", intents, err)
	}
	if count := countCloseoutApplyUpdates(t, paths); count != 1 {
		t.Fatalf("updates = %d; want exactly one committed update", count)
	}
}

func TestIssue173ContradictoryPathRejectedBeforeIntent(t *testing.T) {
	for _, deltaMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("delta=%t", deltaMode), func(t *testing.T) {
			root, paths, scope := seedIssue173Closeout(t)
			statusBefore, err := os.ReadFile(paths.StatusPath)
			if err != nil {
				t.Fatal(err)
			}
			// An explicit adoptable delete has no coverage to remove.
			// Unlike a missing-index modify, it must not become an adoption.
			var code int
			var result map[string]any
			if deltaMode {
				session, err := delta.Begin(delta.BeginInput{Root: root, RuntimeDir: paths.RuntimeDir, OriginCommand: "sp-map-update"})
				if err != nil {
					t.Fatal(err)
				}
				disposition := changemodel.DispositionAdoptable
				if _, err := delta.Append(delta.AppendInput{
					RuntimeDir:   paths.RuntimeDir,
					SessionID:    session.SessionID,
					EventType:    "workflow_closeout",
					ChangedPaths: []string{issue173MissingPath},
					PathChanges: []changemodel.PathChange{{
						Path: issue173MissingPath, Operation: changemodel.OperationDelete, Disposition: &disposition,
					}},
					Verification: []string{`{"command":"fixture verification","result":"passed"}`},
				}); err != nil {
					t.Fatal(err)
				}
				code, result = runIssue173Closeout(t, "cognition", "closeout", "apply",
					"--project-root", root, "--workflow", "sp-map-update", "--scope-dir", scope,
					"--delta-session", session.SessionID, "--format", "json")
			} else {
				code, result = applyIssue173Closeout(t, root, "sp-map-update", scope,
					issue173Payload(t, "sp-map-update", issue173MissingPath, "delete", "adoptable"))
			}
			if code != 10 || result["closeout_status"] != "input_rejected" || result["mutation_performed"] != false {
				t.Errorf("invalid input poisoned the update route: code=%d result=%#v", code, result)
			}
			if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 {
				t.Errorf("rejected input created an intent: %#v err=%v", intents, err)
			}
			if count := countCloseoutApplyUpdates(t, paths); count != 0 {
				t.Fatalf("invalid input committed %d graph updates", count)
			}
			if statusAfter, err := os.ReadFile(paths.StatusPath); err != nil || !bytes.Equal(statusAfter, statusBefore) {
				t.Errorf("invalid input changed project status: err=%v", err)
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(scope), mutationCognitionReceiptFileName)); !os.IsNotExist(err) {
				t.Errorf("invalid input published a scope receipt: %v", err)
			}
			otherScope := ".specify/features/002-closeout"
			code, result = applyIssue173Closeout(t, root, "sp-implement", otherScope,
				issue173Payload(t, "sp-implement", "src/app.go", "modify", "adoptable"))
			if code != 0 || result["allowed_close"] != true || countCloseoutApplyUpdates(t, paths) != 1 {
				t.Fatalf("invalid input blocked independent later closeout: code=%d result=%#v", code, result)
			}
		})
	}
}

func TestIssue173LegacyQueueReplaysAdoptionInOrder(t *testing.T) {
	for _, replayHeadFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit-replay=%t", replayHeadFirst), func(t *testing.T) {
			root, paths, _ := seedIssue173Closeout(t)
			quickScope := ".planning/quick/003-cargo"
			otherScope := ".planning/quick/004-app"
			staleScope := ".planning/quick/005-stale-add"
			const maintenanceScope = ".specify/project-cognition"
			for _, scope := range []string{quickScope, otherScope, staleScope} {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(scope)), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// Model the v0.8.16 persisted queue. Fixtures use the same
			// runtime intent identity/digest builder; never edit a real project.
			seed := func(path, scope, operation, disposition string, position int) closeoutIntent {
				t.Helper()
				payload := issue173Payload(t, "sp-quick", path, operation, disposition)
				intent, _, _, err := ensureCloseoutIntent(paths, "sp-quick", scope, "workflow-finalize", payload, "", "", []string{path})
				if err != nil {
					t.Fatal(err)
				}
				// A fixed fixture timestamp makes queue order independent of
				// clock resolution. This field is not part of the input digest.
				intent.RecordedAt = fmt.Sprintf("2026-01-01T00:00:%02dZ", position)
				if err := updateCloseoutIntent(paths, intent); err != nil {
					t.Fatal(err)
				}
				return intent
			}
			head := seed(issue173MissingPath, quickScope, "modify", "adoptable", 1)
			retry := seed(issue173MissingPath, quickScope, "modify", "ignored", 2)
			next := seed("src/app.go", otherScope, "modify", "adoptable", 3)
			// This add was planned before the preceding adoption. It must
			// refresh the same active path rather than duplicate it or block.
			stale := seed(issue173MissingPath, staleScope, "add", "adoptable", 4)
			if count := countCloseoutApplyUpdates(t, paths); count != 0 {
				t.Fatalf("fixture already committed %d updates", count)
			}
			if replayHeadFirst {
				code, result := runIssue173Closeout(t, "cognition", "closeout", "replay",
					"--project-root", root, "--intent-id", head.ID, "--expected-digest", head.InputDigest, "--format", "json")
				if code != 0 || result["intent_id"] != head.ID || result["allowed_close"] != false {
					t.Fatalf("exact old head replay failed or masked later same-scope work: code=%d result=%#v", code, result)
				}
				if count := countCloseoutApplyUpdates(t, paths); count != 1 {
					t.Fatalf("explicit head replay committed %d updates; want 1", count)
				}
				receipt, err := loadMutationCognitionReceipt(filepath.Join(root, filepath.FromSlash(quickScope)))
				if err != nil || receipt == nil || receipt.IntentID != head.ID || receipt.IntentDigest != head.InputDigest {
					t.Fatalf("head receipt lost original digest: %#v, err=%v", receipt, err)
				}
			}
			code, result := applyIssue173Closeout(t, root, "sp-map-update", maintenanceScope,
				issue173Payload(t, "sp-map-update", issue173MissingPath, "modify", "adoptable"))
			if code != 0 || result["allowed_close"] != true {
				t.Fatalf("map-update could not drain the legacy queue: code=%d result=%#v", code, result)
			}
			currentID, _ := result["intent_id"].(string)
			if currentID == "" {
				currentReceipt, err := loadMutationCognitionReceipt(filepath.Join(root, filepath.FromSlash(maintenanceScope)))
				if err != nil || currentReceipt == nil {
					t.Fatalf("missing maintenance receipt: %#v err=%v", currentReceipt, err)
				}
				currentID = currentReceipt.IntentID
			}
			if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 {
				t.Fatalf("queue still pending after map update: %#v err=%v", intents, err)
			}
			assertIssue173ProvisionalPath(t, paths)
			st, err := store.OpenExisting(paths)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			rows, err := st.DB().QueryContext(context.Background(),
				`SELECT json_extract(attrs_json, '$.closeout_intent_id') FROM updates WHERE generation_id = 'GEN-closeout' ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var committed []string
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				committed = append(committed, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			want := []string{head.ID, retry.ID, next.ID, stale.ID, currentID}
			if !reflect.DeepEqual(committed, want) {
				t.Fatalf("commit order or exact-once binding changed: got %v want %v", committed, want)
			}
			for _, intent := range []closeoutIntent{retry, next, stale} {
				receipt, err := loadMutationCognitionReceipt(filepath.Join(root, filepath.FromSlash(intent.Scope)))
				if err != nil || receipt == nil || receipt.IntentID != intent.ID || receipt.IntentDigest != intent.InputDigest || receipt.UpdateID == "" {
					t.Fatalf("queued intent lost its bound scope receipt: intent=%s receipt=%#v err=%v", intent.ID, receipt, err)
				}
			}
		})
	}
}
