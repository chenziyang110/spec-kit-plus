package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProactiveDoRevisionConflictPreservesProtectedAttempt(t *testing.T) {
	root, private, input := doProtectedFixture(t)
	prepared, err := doPrepare(root, input)
	if err != nil {
		t.Fatal(err)
	}
	session, err := doStart(root, prepared["start_input"].(doStartInput))
	if err != nil {
		t.Fatal(err)
	}
	stale := session.Revision
	session = doRecordFixture(t, root, session, "first", doRecordEvent{
		AttemptID: "busy", Kind: "step", TargetID: session.Definition.Steps[0].ID, Event: "started",
	})
	_, before, err := loadDoSession(root, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		input   any
	}{
		{"record", doRecordInput{ExpectedRevision: stale, RequestID: "stale"}},
		{"resume", doResumeInput{ExpectedRevision: stale, AttemptID: "busy", Recovery: DoRecovery{EvidenceText: "inspect this attempt"}}},
		{"resume", doResumeInput{ExpectedRevision: stale, Replan: &doReplanInput{Mode: "unstarted", RequestID: "stale", Definition: session.Definition}}},
		{"finish", doFinishInput{ExpectedRevision: stale}},
		{"finish", doFinishInput{ExpectedRevision: stale, Blocker: &DoBlocker{Owner: "external"}}},
		{"complete", doCompleteInput{ExpectedRevision: stale, ChangeSummary: "old closeout"}},
	} {
		env := doIssue163Call(t, root, private, tc.command, session.ID, tc.input, "session revision conflict")
		if env.Status != "blocked" || env.Data["error_code"] != "revision-conflict" || env.Data["session_id"] != session.ID ||
			env.Data["expected_revision"] != float64(stale) || env.Data["actual_revision"] != float64(session.Revision) ||
			len(env.NextArgv) < 4 || !slices.Equal(env.NextArgv, env.ShowArgv) || !slices.Equal(env.NextArgv[1:4], []string{"do", "show", session.ID}) {
			t.Fatalf("%s did not return a read-only session conflict: %+v", tc.command, env)
		}
		var out bytes.Buffer
		var shown Envelope
		code := runDo(env.NextArgv[2:], &out)
		doProtectedNoLeak(t, private, out.String())
		if code != 0 || json.Unmarshal(out.Bytes(), &shown) != nil || shown.Data["revision"] != float64(session.Revision) {
			t.Fatalf("%s recovery did not inspect the original project: %s", tc.command, out.String())
		}
	}
	if _, after, err := loadDoSession(root, session.ID); err != nil || after != before {
		t.Fatal("stale operation or recovery query changed the protected session")
	}
}

func TestProactiveMethodConflictInspectsCurrentDestination(t *testing.T) {
	source, root := t.TempDir(), t.TempDir()
	mustWriteLearningTest(t, filepath.Join(root, "build", "package.ps1"), "# not executed\n")
	mustWriteLearningTest(t, filepath.Join(source, "shared.json"), `{"schema_version":1,"records":{"pkg":{"playbook":`+teamSOPTestMethod+`}}}`)
	var definition PlaybookDefinition
	if err := decodePlaybookJSON([]byte(teamSOPTestMethod), &definition); err != nil {
		t.Fatal(err)
	}
	current := writePlaybookMetricsDocument(t, root, definition, nil)
	preview, raw, code := selectTeamSOPTest(t, "preview", source, "shared.json", "pkg", root)
	if code != 0 {
		t.Fatal(raw)
	}
	stale := strings.Repeat("0", 64)
	update, _ := json.Marshal(PlaybookUpdateRequest{Definition: definition, BaseDigest: stale, ChangeSummary: "Stale proposal"})
	request, _ := json.Marshal(doStartInput{SessionID: "not-started", AgentID: "test", AdapterID: "fixture", Definition: definition,
		MethodBinding: &DoMethodBinding{ID: current.ID, Revision: current.Revision, ContentDigest: stale}})
	for _, args := range [][]string{
		{"playbook", "update", "--input-json", string(update)},
		{"sop", "import", "--source-root", source, "--bundle", "shared.json", "--id", "pkg", "--selection-sha256", preview.Data["selection_sha256"].(string), "--base-digest", stale},
		{"do", "prepare", "--input-json", string(request)},
		{"do", "start", "--input-json", string(request)},
	} {
		env, raw, code := runTeamSOPTest(t, append(args, "--project-root", root, "--format", "json")...)
		conflict, _ := env.Data["method_conflict"].(map[string]any)
		if code != 10 || env.Data["recovery_owner"] != "agent" || len(env.NextArgv) < 3 || !slices.Equal(env.NextArgv[1:3], []string{"playbook", "show"}) ||
			!slices.Equal(env.NextArgv, env.ShowArgv) || !slices.Equal(env.NextArgv, anyStringSlice(conflict["show_argv"])) {
			t.Fatalf("%v did not offer a read-only method refresh: %s", args[:2], raw)
		}
		shown, raw, code := runTeamSOPTest(t, env.NextArgv[1:]...)
		if code != 0 || shown.Data["id"] != current.ID || shown.Data["content_digest"] != current.ContentDigest || shown.Data["read_only"] != true {
			t.Fatalf("%v did not return the current destination method: %s", args[:2], raw)
		}
	}
}
