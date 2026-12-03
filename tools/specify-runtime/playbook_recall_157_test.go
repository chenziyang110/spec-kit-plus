package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPlaybookRecall157MissingContextIsDiscoveryOnly(t *testing.T) {
	root, input := playbookFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	input.Definition.Applicability["shell"] = []string{"powershell"}
	input.Definition.Applicability["toolchain.powershell"] = []string{"5.1"}
	result, err := updatePlaybook(root, PlaybookUpdateRequest{Definition: input.Definition, ChangeSummary: "Keep a Windows packaging method"})
	if err != nil {
		t.Fatal(err)
	}
	id := result["id"].(string)
	before := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks"))
	for _, tc := range []struct {
		name     string
		context  string
		status   string
		missing  []string
		excluded int
	}{
		{name: "omitted", status: "needs_context", missing: []string{"shell", "toolchain.powershell"}},
		{name: "shell supplied", context: `{"shell":"powershell"}`, status: "needs_context", missing: []string{"toolchain.powershell"}},
		{name: "matches", context: `{"shell":"PowerShell","toolchain.powershell":"5.1"}`, status: "matched"},
		{name: "different shell", context: `{"shell":"bash"}`, excluded: 1},
		{name: "different toolchain", context: `{"toolchain.powershell":"7"}`, excluded: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--query", "打包"}
			if tc.context != "" {
				args = append(args, "--context-json", tc.context)
			}
			found, err := findPlaybooks(root, args)
			if err != nil || found["excluded_by_applicability"] != tc.excluded {
				t.Fatalf("discover = %#v, %v", found, err)
			}
			items := found["items"].([]map[string]any)
			if tc.excluded != 0 {
				if len(items) != 0 {
					t.Fatalf("known mismatch was returned: %#v", items)
				}
				return
			}
			if len(items) != 1 || items[0]["id"] != id || items[0]["applicability_status"] != tc.status {
				t.Fatalf("expected %s card for %s, got %#v", tc.status, id, items)
			}
			if tc.missing != nil && (!reflect.DeepEqual(items[0]["missing_context"], tc.missing) || items[0]["requires_revalidation"] != true) {
				t.Fatalf("missing context not identified: %#v", items[0])
			}
		})
	}
	if _, err := doPrepare(root, input); err == nil || !strings.Contains(err.Error(), "context_missing:shell") {
		t.Fatalf("prepare must still require the shell: %v", err)
	}
	if _, err := doStart(root, input); err == nil || !strings.Contains(err.Error(), "context_missing:toolchain.powershell") {
		t.Fatalf("start must still require the toolchain: %v", err)
	}
	input.Context = map[string]string{"shell": "powershell", "toolchain.powershell": "5.1"}
	if _, err := doPrepare(root, input); err != nil {
		t.Fatalf("real context did not allow prepare: %v", err)
	}
	if after := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks")); !reflect.DeepEqual(before, after) {
		t.Fatal("lookup or prepare changed recorded methods")
	}
}

func TestPlaybookRecall157StandaloneProposalFallbackAndDiagnostics(t *testing.T) {
	root, input := playbookFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := updatePlaybook(root, PlaybookUpdateRequest{Definition: input.Definition, ChangeSummary: "Keep an unverified improvement"})
	if err != nil {
		t.Fatal(err)
	}
	id, digest := result["id"].(string), result["proposal_digest"].(string)
	invalidDigest := writeLegacyProposal157(t, root, input.Definition, "")
	before := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks"))
	t.Run("by id", func(t *testing.T) {
		shown, err := showPlaybook(root, id, "summary", "", "")
		if err != nil || shown["status"] != "proposed" || shown["proposal_digest"] != digest || shown["revision"] != 0 || shown["claim_ready"] != false {
			t.Fatalf("standalone proposal show = %#v, %v", shown, err)
		}
		wantArgv := playbookShowArgv(id, "steps", 0, digest)
		if !reflect.DeepEqual(shown["expand_argv"].(map[string][]string)["steps"], wantArgv) {
			t.Fatalf("fallback did not pin its expansion command: %#v", shown)
		}
		assertProposalDiagnostic157(t, shown, id, invalidDigest)
	})
	t.Run("find diagnoses invalid record", func(t *testing.T) {
		found, err := findPlaybooks(root, []string{"--query", "打包"})
		if err != nil || len(found["items"].([]map[string]any)) != 1 {
			t.Fatalf("proposal find = %#v, %v", found, err)
		}
		assertProposalDiagnostic157(t, found, id, invalidDigest)
	})
	if _, err := loadPlaybookDocument(root, id); !os.IsNotExist(err) {
		t.Fatalf("proposal published as a current document: %v", err)
	}
	if after := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks")); !reflect.DeepEqual(before, after) {
		t.Fatal("proposal lookup changed stored records")
	}
}

func TestPlaybookRecall157HighlightsPendingOnVerifiedCard(t *testing.T) {
	root, input := playbookFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	session := playbookExecuteFixture(t, root, input)
	result := playbookPublishFixture(t, root, session, "")
	playbookFinishFixture(t, root, session.ID, result)
	id, base := result["id"].(string), result["content_digest"].(string)
	pendingDefinition := input.Definition
	pendingDefinition.Title = "Include a package QA handoff"
	pendingDefinition.Applicability = map[string][]string{"shell": {"powershell"}}
	pending, err := updatePlaybook(root, PlaybookUpdateRequest{Definition: pendingDefinition, BaseDigest: base, ChangeSummary: "Check for the QA handoff"})
	if err != nil {
		t.Fatal(err)
	}
	invalidDigest := writeLegacyProposal157(t, root, pendingDefinition, base)
	before := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks"))
	found, err := findPlaybooks(root, []string{"--query", "打包"})
	if err != nil || len(found["items"].([]map[string]any)) != 1 {
		t.Fatalf("verified find = %#v, %v", found, err)
	}
	card := found["items"].([]map[string]any)[0]
	attached, ok := card["pending_proposal"].(map[string]any)
	if !ok || card["status"] != "verified" || card["content_digest"] != base || attached["proposal_digest"] != pending["proposal_digest"] ||
		attached["base_digest"] != base || attached["verification_required"] != true || attached["applicability_status"] != "needs_context" {
		t.Fatalf("pending proposal did not remain separate from verified evidence: %#v", card)
	}
	assertProposalDiagnostic157(t, found, id, invalidDigest)
	incompatible, err := findPlaybooks(root, []string{"--query", "打包", "--context-json", `{"shell":"bash"}`})
	if err != nil {
		t.Fatal(err)
	}
	if items := incompatible["items"].([]map[string]any); len(items) != 1 || items[0]["pending_proposal"] != nil {
		t.Fatalf("known incompatible pending proposal was offered: %#v", items)
	}
	if after := playbookSnapshotFiles(t, filepath.Join(root, ".specify", "playbooks")); !reflect.DeepEqual(before, after) {
		t.Fatal("find modified the verified method, history, or proposals")
	}
}

func TestPlaybookRecall157DoesNotReplaceCorruptCurrentOrHideInvalidOnlyProposal(t *testing.T) {
	root, input := playbookFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := updatePlaybook(root, PlaybookUpdateRequest{Definition: input.Definition, ChangeSummary: "Inspect a proposed change"})
	if err != nil {
		t.Fatal(err)
	}
	id, digest := result["id"].(string), result["proposal_digest"].(string)
	t.Run("corrupt current", func(t *testing.T) {
		canonical, err := playbookCanonicalPath(root, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(canonical, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Remove(canonical); err != nil {
				t.Error(err)
			}
		}()
		if data, err := showPlaybook(root, id, "summary", "", ""); err == nil || data != nil {
			t.Fatalf("show silently fell back from damaged current: %#v, %v", data, err)
		}
	})
	t.Run("invalid only", func(t *testing.T) {
		invalid := writeLegacyProposal157(t, root, input.Definition, "")
		valid, err := playbookStorePath(root, id, "proposals/"+digest+".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(valid); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		code := runPlaybook([]string{"show", "--id", id, "--project-root", root, "--format", "json"}, &out)
		var env Envelope
		if err := json.Unmarshal(out.Bytes(), &env); err != nil || code != 10 || env.Status != "blocked" {
			t.Fatalf("invalid-only catalog was not blocked: %d, %s, %v", code, out.String(), err)
		}
		assertProposalDiagnostic157(t, env.Data, id, invalid)
	})
}

const legacyProposalPrivatePath157 = "Z:/private-value-not-for-discovery"

func writeLegacyProposal157(t *testing.T, root string, definition PlaybookDefinition, base string) string {
	t.Helper()
	definition.Steps = append([]PlaybookStep{}, definition.Steps...)
	definition.Steps[0].Cwd = legacyProposalPrivatePath157
	id := playbookID(definition)
	digest, err := playbookDefinitionDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	proposal := PlaybookProposal{SchemaVersion: playbookSchemaVersion, ID: id, BaseDigest: base, DefinitionDigest: digest, Definition: definition, CreatedAt: "2026-12-03T01:02:03Z"}
	path, err := playbookStorePath(root, id, "proposals/"+digest+".json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := playbookMarshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return digest
}

func assertProposalDiagnostic157(t *testing.T, data map[string]any, id, digest string) {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Warnings    []string `json:"warnings"`
		Diagnostics []struct {
			ID           string `json:"id"`
			Digest       string `json:"proposal_digest"`
			Reason       string `json:"reason"`
			InstancePath string `json:"instance_path"`
		} `json:"proposal_diagnostics"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), legacyProposalPrivatePath157) || !containsString(envelope.Warnings, "playbook_proposal_invalid_excluded") ||
		len(envelope.Diagnostics) != 1 || envelope.Diagnostics[0].ID != id || envelope.Diagnostics[0].Digest != digest ||
		envelope.Diagnostics[0].Reason != "playbook_path_must_be_canonical_project_relative" || envelope.Diagnostics[0].InstancePath != "/definition/steps/0/cwd" {
		t.Fatalf("proposal diagnostics = %s", raw)
	}
}
