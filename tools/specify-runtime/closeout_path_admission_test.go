package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	changemodel "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes/model"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/delta"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
)

func TestIssue173AdmissionSettlesEarlierCoverageBeforeStrictChanges(t *testing.T) {
	for _, alreadyMapped := range []bool{false, true} {
		name := "queued_adoption_enables_delete"
		if alreadyMapped {
			name = "queued_delete_invalidates_new_delete"
		}
		t.Run(name, func(t *testing.T) {
			root, paths, scope := seedIssue173Closeout(t)
			other := ".specify/features/002-closeout"
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(other)), 0o755); err != nil {
				t.Fatal(err)
			}
			adopt := issue173Payload(t, "sp-map-update", issue173MissingPath, "modify", "adoptable")
			remove := issue173Payload(t, "sp-map-update", issue173MissingPath, "delete", "adoptable")
			priorPayload := adopt
			countBefore := 0
			if alreadyMapped {
				if code, result := applyIssue173Closeout(t, root, "sp-map-update", scope, adopt); code != 0 {
					t.Fatalf("seed adoption failed: %d %v", code, result)
				}
				priorPayload = remove
				countBefore++
			}
			prior, _, _, err := ensureCloseoutIntent(paths, "sp-map-update", scope, "prior", priorPayload, "", "", []string{issue173MissingPath})
			if err != nil {
				t.Fatal(err)
			}
			code, result := applyIssue173Closeout(t, root, "sp-map-update", other, remove)
			if alreadyMapped {
				if code != 10 || result["closeout_status"] != "input_rejected" || result["mutation_performed"] != false || len(anyStringSlice(result["prior_intents_replayed"])) != 1 {
					t.Fatalf("new delete was not refused after recovering the prior delete: %d %v", code, result)
				}
				if got := countCloseoutApplyUpdates(t, paths); got != countBefore+1 {
					t.Fatalf("invalid second delete committed: count=%d", got)
				}
			} else if code != 0 || result["allowed_close"] != true || countCloseoutApplyUpdates(t, paths) != 2 {
				t.Fatalf("new delete did not consume the recovered source coverage: %d %v", code, result)
			}
			if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 {
				t.Fatalf("strict admission left a poisoned queue: %#v %v", intents, err)
			}
			if updateID, err := closeoutCommittedUpdate(paths, prior.ID); err != nil || updateID == "" {
				t.Fatalf("prior intent was not replayed: %s %v", updateID, err)
			}
			// Re-adoption after a deletion must not collide with the old
			// provisional node, which remains part of the graph's history.
			if code, result := applyIssue173Closeout(t, root, "sp-map-update", other, adopt); code != 0 || result["allowed_close"] != true {
				t.Fatalf("re-adoption failed: %d %v", code, result)
			}
			assertIssue173ProvisionalPath(t, paths)
		})
	}
}

func TestIssue173AdoptionDoesNotDropExplicitNodeConstraint(t *testing.T) {
	root, paths, scope := seedIssue173Closeout(t)
	var payload map[string]any
	if err := json.Unmarshal([]byte(issue173Payload(t, "sp-map-update", issue173MissingPath, "modify", "adoptable")), &payload); err != nil {
		t.Fatal(err)
	}
	payload["path_changes"].([]any)[0].(map[string]any)["node_id"] = "N-app"
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	code, result := applyIssue173Closeout(t, root, "sp-map-update", scope, string(raw))
	if code != 10 || result["closeout_status"] != "input_rejected" || result["mutation_performed"] != false {
		t.Fatalf("missing path with an explicit modify owner was silently adopted: %d %v", code, result)
	}
	if intents, err := listCloseoutIntents(paths); err != nil || len(intents) != 0 || countCloseoutApplyUpdates(t, paths) != 0 {
		t.Fatalf("invalid owner created a pending intent or update: %v %v", intents, err)
	}
}

func TestIssue173IgnoredRenameAccountsForBothEndpoints(t *testing.T) {
	root, paths, scope := seedIssue173Closeout(t)
	old, newPath := "src/app.go", "src/app-renamed.go"
	raw, err := json.Marshal(map[string]any{
		"workflow": "sp-map-update", "changed_paths": []string{old, newPath},
		"scope_paths":  []string{old, newPath},
		"path_changes": []map[string]string{{"path": newPath, "old_path": old, "operation": "rename", "disposition": "ignored"}},
		"boundary":     map[string]any{"scope_mode": "explicit", "workflow_owned_paths": []string{old, newPath}},
		"verification": []map[string]string{{"command": "fixture", "result": "passed"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	code, result := applyIssue173Closeout(t, root, "sp-map-update", scope, string(raw))
	if code != 0 || result["closeout_state"] != "no_op" {
		t.Fatalf("ignored rename was not an auditable no-op: %d %v", code, result)
	}
	st, err := store.OpenExisting(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	nodes, err := st.NodeIDsForExactPaths(context.Background(), []string{old, newPath})
	if err != nil || nodes[old] != "N-app" || nodes[newPath] != "" {
		t.Fatalf("ignored rename mutated graph: %v %v", nodes, err)
	}
}

func TestIssue173DeltaAdoptsTrackedMissingPath(t *testing.T) {
	root, paths, scope := seedIssue173Closeout(t)
	session, err := delta.Begin(delta.BeginInput{Root: root, RuntimeDir: paths.RuntimeDir, OriginCommand: "sp-map-update"})
	if err != nil {
		t.Fatal(err)
	}
	disposition := changemodel.DispositionAdoptable
	_, err = delta.Append(delta.AppendInput{
		RuntimeDir: paths.RuntimeDir, SessionID: session.SessionID, EventType: "workflow_closeout",
		ChangedPaths: []string{issue173MissingPath},
		PathChanges:  []changemodel.PathChange{{Path: issue173MissingPath, Operation: changemodel.OperationModify, Disposition: &disposition}},
		Verification: []string{`{"command":"fixture verification","result":"passed"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	code, result := runIssue173Closeout(t, "cognition", "closeout", "apply", "--project-root", root,
		"--workflow", "sp-map-update", "--scope-dir", scope, "--delta-session", session.SessionID, "--format", "json")
	if code != 0 || result["allowed_close"] != true {
		t.Fatalf("delta adoption failed: %d %v", code, result)
	}
	assertIssue173ProvisionalPath(t, paths)
}
