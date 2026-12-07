package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const do159Constraint = "qa-report"

func do159TreeUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if after := doFastTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("read or refused transition changed project files: %v", doFastTreeChanges(before, after))
	}
}

func do159Session(t *testing.T) (string, DoSession) {
	t.Helper()
	root, input := doFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	input.Definition.Operation = "package"
	captureLearning157(t, root, "qa report \u4ea4\u4ed8", "project_constraint", "Include the QA handoff report", "",
		"--action", "Include the QA checklist when reporting the package")
	session, err := doStart(root, input)
	if err != nil {
		t.Fatal(err)
	}
	return root, doRunFixture(t, root, session)
}

func TestDo159BlockedCloseoutPreservesDeliveryGuidance(t *testing.T) {
	root, session := do159Session(t)
	if err := os.WriteFile(filepath.Join(root, "other-package.txt"), []byte("concurrent unrelated work"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := doFastTree(t, root)
	next, err := doNext(root, session)
	if err != nil || next["complete_ready"] != false || len(next["blocked"].([]map[string]any)) == 0 {
		t.Fatalf("unclaimed workspace change did not keep the closeout blocked: %v %+v", err, next)
	}
	if _, shown := next["delivery_guidance"]; !shown {
		t.Fatal("do next dropped delivery guidance at blocked closeout")
	}
	review := mapStringAny(next["external_changes_review"])
	if !reflect.DeepEqual(review["paths"], []string{"other-package.txt"}) || review["requires_inspection"] != true {
		t.Fatalf("missing exact, explicitly gated recovery: %#v", review)
	}

	var stdout bytes.Buffer
	if code := runDo([]string{"validate", session.ID, "--project-root", root, "--format", "json"}, &stdout); code == 0 {
		t.Fatalf("do validate bypassed the ownership boundary: %s", stdout.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || env.Status != "blocked" {
		t.Fatalf("validate did not report the blocked closeout: %s %v", stdout.String(), err)
	}
	guidance, _ := env.Data["delivery_guidance"].([]any)
	if len(guidance) == 0 || mapStringAny(guidance[0])["ref"] != do159Constraint {
		t.Fatalf("blocked validation did not return the matched delivery constraint: %+v", env.Data)
	}
	if mapStringAny(env.Data["external_changes_review"])["requires_inspection"] != true {
		t.Fatal("validate did not expose the safe recovery route")
	}
	_, digest, err := loadDoSession(root, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	dispositions := map[string]string{do159Constraint: "applied"}
	if _, err := doFinish(root, session, digest, doFinishInput{ExpectedRevision: session.Revision, GuidanceDispositions: dispositions}); err == nil {
		t.Fatal("advisory acknowledgement substituted for blocked validation")
	}
	do159TreeUnchanged(t, root, before)

	// Rebind only the real inspected, unrelated change using the existing
	// recovery command, then retain the original attempt evidence.
	external, err := os.ReadFile(filepath.Join(root, "other-package.txt"))
	if err != nil || string(external) != "concurrent unrelated work" {
		t.Fatalf("external fixture was not observed: %q, %v", external, err)
	}
	recovered, err := doResume(root, session, digest, doResumeInput{
		ExpectedRevision: session.Revision,
		ExternalChanges:  &DoExternalChangesInput{Paths: []string{"other-package.txt"}},
		Recovery: DoRecovery{
			Reason:           "The independently written fixture file is outside the run inputs and outputs",
			EvidenceText:     "Inspected the exact unrelated file and checked it against the fixture method and scopes.",
			ProcessesStopped: true, SideEffectsInspected: true,
		},
	})
	if err != nil || len(recovered.Attempts) != len(session.Attempts) {
		t.Fatalf("external recovery failed to preserve existing observations: %v", err)
	}
	next, err = doNext(root, recovered)
	if err != nil || next["complete_ready"] != true {
		t.Fatalf("closeout not ready after explicit recovery: %v %+v", err, next)
	}
	before = doFastTree(t, root)
	bad := doCompleteInput{ExpectedRevision: recovered.Revision, ChangeSummary: "Verified packaging fixture", GuidanceDispositions: map[string]string{"missing-ref": "applied"}}
	if _, err := doComplete(root, session.ID, bad); err == nil || !strings.Contains(err.Error(), "not in current delivery guidance") {
		t.Fatalf("accepted unknown disposition: %v", err)
	}
	do159TreeUnchanged(t, root, before)
	bad.GuidanceDispositions = dispositions
	raw, _ := json.Marshal(bad)
	stdout.Reset()
	if rc := runDo([]string{"complete", session.ID, "--project-root", root, "--input-json", string(raw), "--format", "json"}, &stdout); rc != 0 {
		t.Fatalf("complete rejected a valid acknowledgement: %s", stdout.String())
	}
	finished, _, err := loadDoSession(root, session.ID)
	if err != nil || finished.KnowledgeStatus != "saved" || finished.ExecutionOutcome != "passed" ||
		!reflect.DeepEqual(finished.GuidanceDispositions, dispositions) || len(finished.Attempts) != len(session.Attempts) {
		t.Fatalf("closeout did not persist the note independently of verification: %+v (%v)", finished, err)
	}
	before = doFastTree(t, root)
	replay, err := doComplete(root, session.ID, bad)
	if err != nil || replay.Revision != finished.Revision {
		t.Fatalf("retry altered the terminal receipt: %+v (%v)", replay, err)
	}
	do159TreeUnchanged(t, root, before)

	// Stale terminal receipts still fail and cannot emit a ready packet.
	// Advisory handoff context should survive this exit path too.
	if err := os.WriteFile(filepath.Join(root, "out", "report.json"), []byte(`{"ok":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	rc := runDo([]string{"next", session.ID, "--project-root", root, "--format", "json"}, &stdout)
	env = Envelope{}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || rc == 0 || env.Status != "blocked" ||
		env.Data["delivery_guidance"] == nil || env.Data["complete_argv"] != nil || env.Data["ready"] != nil {
		t.Fatalf("stale receipt did not stay blocked with advisory-only guidance (rc=%d): %s (%v)", rc, stdout.String(), err)
	}

	// A partially decoded session can contain a syntactically correct ID.
	// Do not offer a guidance command against invalid checkpoint bytes.
	ref := filepath.Join(root, doSessionRef(session.ID))
	checkpoint, err := os.ReadFile(ref)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(checkpoint, []byte(finished.DefinitionDigest), []byte(strings.Repeat("f", 64)), 1)
	if bytes.Equal(corrupt, checkpoint) {
		t.Fatal("could not corrupt the fixture's frozen definition digest")
	}
	if err := os.WriteFile(ref, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	rc = runDo([]string{"complete", session.ID, "--project-root", root, "--input-json", string(raw), "--format", "json"}, &stdout)
	env = Envelope{}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || rc == 0 || env.Data["guidance_argv"] != nil {
		t.Fatalf("complete suggested reviewing a corrupt session (rc=%d): %s (%v)", rc, stdout.String(), err)
	}
}

func TestDo159ExplicitBlockedWorkAllowsReadOnlyGuidance(t *testing.T) {
	root, session := do159Session(t)
	current, digest, err := loadDoSession(root, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := doFinish(root, current, digest, doFinishInput{
		ExpectedRevision: current.Revision,
		Blocker: &DoBlocker{
			Category: "external", Owner: "human", Cause: "Awaiting a release decision",
			NextAction: "Wait for the owner", UnblockCriteria: "Owner confirms the delivery scope", ResumePoint: "Review the release decision",
			AttemptedRecovery: []string{"Verified the local report"}, EvidenceRefs: []string{"out/report.json"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := doFastTree(t, root)
	data, err := doNext(root, blocked)
	ready, _ := data["ready"].([]map[string]any)
	blockers, _ := data["blocked"].([]map[string]any)
	if err != nil || data["complete_ready"] != false || len(ready) != 0 ||
		len(blockers) != 1 || len(anyMapSlice(data["delivery_guidance"])) == 0 {
		t.Fatalf("blocked Work must expose advice without ready actions: %v %+v", err, data)
	}
	do159TreeUnchanged(t, root, before)
}

func TestDo159DeliveryGuidanceCLIContinuationIsReadOnly(t *testing.T) {
	root, input := doFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	input.Definition = playbookNormalizeDefinition(input.Definition)
	for i := 0; i < 6; i++ {
		captureLearning157(t, root, fmt.Sprintf("handoff.%d", i), "project_constraint", fmt.Sprintf("Include worksheet section %d", i), "")
	}
	raw, _ := json.Marshal(input)
	before := doFastTree(t, root)
	want := func(args []string) Envelope {
		t.Helper()
		var stdout bytes.Buffer
		if code := runDo(append(args, "--project-root", root, "--input-json", string(raw)), &stdout); code != 0 {
			t.Fatalf("prepare page rejected: %s", stdout.String())
		}
		var env Envelope
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return env
	}
	first := want([]string{"prepare", "--format", "json"})
	meta := mapStringAny(first.Data["delivery_guidance_page"])
	if len(anyMapSlice(first.Data["delivery_guidance"])) != 5 || meta["truncated"] != true || meta["total"] != float64(6) ||
		!strings.Contains(strings.Join(anyStringSlice(meta["next_argv"]), " "), "--guidance-offset 5") {
		t.Fatalf("missing usable cursor: %+v", first.Data)
	}
	second := want([]string{"prepare", "--guidance-offset", "5", "--format", "json"})
	meta = mapStringAny(second.Data["delivery_guidance_page"])
	if cards := anyMapSlice(second.Data["delivery_guidance"]); len(cards) != 1 || meta["next_argv"] != nil {
		t.Fatalf("invalid last guidance page: %+v", second.Data)
	}
	doPrepareValidationUnchanged(t, root, before)
}
