package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoJSONArtifactBOMPreservesRawEvidence(t *testing.T) {
	root, input := doFixture(t)
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	session, err := doStart(root, input)
	if err != nil {
		t.Fatal(err)
	}
	session = doRecordFixture(t, root, session, "run-start", doRecordEvent{AttemptID: "run-1", TargetID: "run", Kind: "step", Event: "started"})
	started := doNow()
	step := exec.Command("git", "--version")
	step.Dir = root
	if output, err := step.CombinedOutput(); err != nil {
		t.Fatalf("git --version: %v: %s", err, output)
	}
	zero := 0
	session = doRecordFixture(t, root, session, "run-end", doRecordEvent{
		AttemptID: "run-1", TargetID: "run", Kind: "step", Event: "completed",
		Status: "passed", EvidenceOrigin: "agent_tool_observation", ToolCallID: "git-version", Argv: []string{"git", "--version"}, Cwd: ".",
		StartedAt: started, FinishedAt: doNow(), ExitCode: &zero,
	})
	session = doRecordFixture(t, root, session, "report-start", doRecordEvent{AttemptID: "report-1", TargetID: "report", Kind: "check", Event: "started"})
	started = doNow()
	report := filepath.Join(root, "out", "report.json")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	powershell, powershellErr := exec.LookPath("powershell.exe")
	if runtime.GOOS == "windows" && powershellErr == nil {
		writer := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-Command",
			`$ErrorActionPreference = 'Stop'; Set-Content -LiteralPath 'out/report.json' -Encoding UTF8 -Value '{"ok":true}'; $PSVersionTable.PSVersion.ToString()`)
		writer.Dir = root
		version, err := writer.CombinedOutput()
		if err != nil {
			t.Fatalf("PowerShell report writer: %v: %s", err, version)
		}
		t.Logf("PowerShell report writer: %s", strings.TrimSpace(string(version)))
	} else if err := os.WriteFile(report, []byte("\uFEFF{\"ok\":true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(report)
	if err != nil || !bytes.HasPrefix(original, []byte("\uFEFF")) {
		t.Fatalf("fixture report did not have a UTF-8 BOM: %x %v", original, err)
	}
	session = doRecordFixture(t, root, session, "report-end", doRecordEvent{
		AttemptID: "report-1", TargetID: "report", Kind: "check", Event: "completed",
		Status: "passed", EvidenceOrigin: "agent_tool_observation", ToolCallID: "report-read", Cwd: ".",
		StartedAt: started, FinishedAt: doNow(), ResultRefs: []DoResultRef{{Path: "out/report.json", Kind: "json"}},
	})
	attempt := doLatestAttempts(session)["report"]
	if len(attempt.Results) != 1 {
		t.Fatalf("recorded %d typed results, want 1", len(attempt.Results))
	}
	ref := attempt.Results[0]
	digest := doBytesDigest(original)
	if ref.SHA256 != digest || ref.SnapshotSHA256 != digest || ref.Size != int64(len(original)) {
		t.Fatalf("evidence identity was not bound to the original bytes: %+v", ref)
	}
	snapshot, err := secureProjectReadFile(root, ref.SnapshotRef)
	if err != nil || !bytes.Equal(snapshot, original) {
		t.Fatalf("snapshot does not preserve original bytes: %x %v", snapshot, err)
	}
	if validation := doValidate(root, session, true); validation.Status != "passed" {
		t.Fatalf("recorded BOM evidence did not validate: %+v", validation)
	}
	// The encoding tolerance is semantic only: changing either file's
	// bytes, even by just removing its BOM, still invalidates the receipt.
	withoutBOM := bytes.TrimPrefix(original, []byte("\uFEFF"))
	if err := os.WriteFile(report, withoutBOM, 0o600); err != nil {
		t.Fatal(err)
	}
	if validation := doValidate(root, session, true); validation.Status != "blocked" || !strings.Contains(strings.Join(validation.Blockers, "; "), "current result file is missing or changed") {
		t.Fatalf("changing the original bytes did not invalidate evidence: %+v", validation)
	}
	if err := os.WriteFile(report, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(ref.SnapshotRef)), withoutBOM, 0o600); err != nil {
		t.Fatal(err)
	}
	if validation := doValidate(root, session, true); validation.Status != "blocked" || !strings.Contains(strings.Join(validation.Blockers, "; "), "recorded report size or digest mismatch") {
		t.Fatalf("changing the snapshotted bytes did not invalidate evidence: %+v", validation)
	}
}

func TestDoJSONArtifactBOMKeepsStrictAssertions(t *testing.T) {
	const bom = "\uFEFF"
	check := PlaybookCheck{ID: "report", Kind: "json", JSONPointer: "/ok", ExpectedJSON: json.RawMessage(`true`)}
	for _, tc := range []struct{ name, raw, want string }{
		{"plain", `{"ok":true}`, ""},
		{"single_bom", bom + `{"ok":true}`, ""},
		{"double_bom", bom + bom + `{"ok":true}`, "playbook_json_invalid"},
		{"misplaced_bom", " " + bom + `{"ok":true}`, "playbook_json_invalid"},
		{"duplicate_after_bom", bom + `{"ok":true,"ok":true}`, "playbook_json_duplicate_key"},
		{"trailing_after_bom", bom + `{"ok":true}[]`, "playbook_json_trailing_value"},
		{"wrong_assertion", bom + `{"ok":false}`, "JSON assertion failed"},
		{"invalid_utf8", "{\"ok\":true,\"note\":\"\xff\"}", "UTF-8"},
		{"invalid_utf8_after_bom", bom + "{\"ok\":true,\"note\":\"\xff\"}", "UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := doCheckAssertion(check, []byte(tc.raw))
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q; got %v", tc.want, err)
			}
		})
	}
}
