package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func captureLearning157(t *testing.T, root, ref, typ, summary, operation string, extra ...string) {
	t.Helper()
	args := []string{"capture", "--command", "sp-do", "--type", typ, "--summary", summary, "--evidence", "A project maintainer recorded this procedure.", "--recurrence-key", ref, "--signal", "high", "--project-root", root, "--format", "json"}
	if operation != "" {
		args = append(args, "--context", "entrypoint="+operation)
	}
	result := runLearningEnvelopeTest(t, append(args, extra...))
	if result.Status != "ok" || result.Data["entry"] == nil {
		t.Fatalf("capture %s: %#v", ref, result)
	}
}

func TestLearningIssue157StartFiltersProjectsOperationsAndQueries(t *testing.T) {
	root := t.TempDir()
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	captureLearning157(t, root, "do.package-report", "project_constraint", "Include release evidence with the installer", "package")
	captureLearning157(t, root, "do.build-report", "project_constraint", "Include release evidence with compiler output", "build")
	captureLearning157(t, root, "do.package-checksum", "user_preference", "Record the checksum in the delivery note", "package")
	captureLearning157(t, root, "do.global-toolchain", "project_constraint", "Use the repository toolchain", "")
	captureLearning157(t, root, "do.legacy-finding", "tooling_trap", "Repair the packaging loop", "")
	before := learningApplicabilityTree(t, root)
	for _, read := range []string{"start", "list"} {
		env := runLearningEnvelopeTest(t, []string{read, "--project-root", root, "--command", "spx-do", "--operation", "PACKAGE", "--query", "RELEASE EVIDENCE", "--format", "json"})
		items := anyMapSlice(env.Data["items"])
		if env.Status != "ok" || len(items) != 1 || items[0]["ref"] != "do.package-report" {
			t.Fatalf("%s did not narrow by both filters: %#v", read, env)
		}
		assertLearningApplicability(t, mapStringAny(items[0]["applicability"]), "applicable", "project_scope_procedure")
		if read == "start" {
			notes := anyMapSlice(env.Data["needs_confirmation"])
			if len(notes) != 1 || notes[0]["ref"] != "do.package-report" {
				t.Fatalf("confirmation notes ignored filters: %#v", notes)
			}
		}
	}
	page := runLearningEnvelopeTest(t, []string{"list", "--project-root", root, "--command", "sp-do", "--operation", "package", "--limit", "1", "--format", "json"})
	nextArgv := anyStringSlice(mapStringAny(page.Data["pagination"])["next_argv"])
	if len(nextArgv) < 3 {
		t.Fatalf("filtered list lost its continuation: %#v", page)
	}
	next := runLearningEnvelopeTest(t, append(append([]string{}, nextArgv[2:]...), "--project-root", root))
	if intFromAny(mapStringAny(next.Data["pagination"])["total"]) != 2 || len(anyMapSlice(next.Data["items"])) != 1 {
		t.Fatalf("pagination lost operation scope: %#v", next)
	}
	for _, sample := range []struct {
		ref, state, reason string
		extra              []string
	}{
		{"do.global-toolchain", "applicable", "project_scope_procedure", nil},
		{"do.legacy-finding", "degraded", "binding_missing", nil},
		{"do.package-report", "rejected", "operation_mismatch", []string{"--context", "entrypoint=build"}},
		{"do.global-toolchain", "degraded", "binding_missing", []string{"--context", "constraint_file=src/constraints.json"}},
	} {
		args := []string{"show", "--project-root", root, "--ref", sample.ref, "--format", "json"}
		env := runLearningEnvelopeTest(t, append(args, sample.extra...))
		assertLearningApplicability(t, mapStringAny(env.Data["applicability"]), sample.state, sample.reason)
	}
	if !reflect.DeepEqual(before, learningApplicabilityTree(t, root)) {
		t.Fatal("filtered read changed project Learning files")
	}
}

func TestLearningIssue157StartRanksNarrowFreshCandidatesWithoutShrinkingStableQuota(t *testing.T) {
	makeCard := func(ref, layer, lastSeen string, applies []string, occurrences int) map[string]any {
		entry := map[string]any{"status": "candidate", "summary": "Test note", "recurrence_key": ref, "learning_type": "project_constraint", "source_command": "sp-do", "signal_strength": "medium", "applies_to": applies, "occurrence_count": occurrences, "last_seen": lastSeen}
		card := learningSummaryCard(entry, entry, layer, "sp-do", nil, false, false)
		card["applicability"] = map[string]any{"state": "applicable"}
		return card
	}
	var cards []map[string]any
	for i := 0; i < 20; i++ {
		cards = append(cards,
			makeCard(fmt.Sprintf("confirmed-%02d", i), "confirmed-learning", "2025-01-01T12:00:00Z", knownLearningCommands, 20),
			makeCard(fmt.Sprintf("global-%02d", i), "candidate", "2025-01-01T12:00:00Z", knownLearningCommands, 12))
	}
	cards = append(cards, makeCard("z-fresh-narrow", "candidate", "2025-12-01T12:00:00Z", []string{"sp-do"}, 1),
		makeCard("a-older-narrow", "candidate", "2025-11-01T12:00:00Z", []string{"sp-do"}, 1))
	sortLearningCards(cards)
	result := learningStartQuotaCards(cards, 15, 5)
	if len(result) != 20 {
		t.Fatalf("start quota returned %d cards, expected 20", len(result))
	}
	if result[15]["ref"] != "z-fresh-narrow" || result[16]["ref"] != "a-older-narrow" {
		t.Fatalf("old broad memories buried fresh Do-specific notes: %#v", result[15:])
	}
}

func TestDoIssue157ShowsDeliveryGuidanceWithoutChangingChecksOrLiveReadState(t *testing.T) {
	root, input := doFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	captureLearning157(t, root, "do.test-report", "project_constraint", "Include the QA worksheet in the handoff", "test", "--confirm")
	captureLearning157(t, root, "do.test-note", "user_preference", "Use a brief four section handoff", "test")
	captureLearning157(t, root, "do.other-scope", "project_constraint", "Include the installer checksum", "package")
	captureLearning157(t, root, "do.other-owner", "project_constraint", "Only validate the compiler artifacts", "test", "--context", "operation_owner=compiler", "--confirm")
	mustWriteLearningTest(t, filepath.Join(root, "fixture", "input.txt"), "initial")
	mustWriteLearningTest(t, filepath.Join(root, "rules.txt"), "constraint")
	captureLearning157(t, root, "do.bound-rule", "project_constraint", "Record the report format for this component", "test", "--component", "fixture", "--source-file", "fixture/input.txt", "--constraint-file", "rules.txt", "--evidence-kind", "constraint", "--confirm")
	mustWriteLearningTest(t, filepath.Join(root, "fixture", "input.txt"), "changed")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "-c", "user.name=Do Test", "-c", "user.email=do@example.test", "commit", "-m", "learning fixture")
	before := doFastTree(t, root)
	prepared, err := doPrepare(root, input)
	if err != nil {
		t.Fatal(err)
	}
	assertGuide := func(data map[string]any) {
		t.Helper()
		guidance := anyMapSlice(data["delivery_guidance"])
		if len(guidance) != 3 {
			t.Fatalf("guidance must be limited to this operation: %#v", guidance)
		}
		want := map[string]string{"do.test-report": "advisory", "do.test-note": "needs_confirmation", "do.bound-rule": "needs_confirmation"}
		for _, card := range guidance {
			if state := want[stringFromAny(card["ref"])]; state == "" || card["status"] != state {
				t.Fatalf("unexpected guidance or false confirmation: %#v", card)
			}
			if card["ref"] == "do.bound-rule" {
				assertLearningApplicability(t, mapStringAny(card["applicability"]), "degraded", "live_source_check_required")
			}
		}
	}
	assertGuide(prepared)
	show := runLearningEnvelopeTest(t, []string{"show", "--project-root", root, "--ref", "do.bound-rule", "--context", "component=fixture", "--format", "json"})
	assertLearningApplicability(t, mapStringAny(show.Data["applicability"]), "rejected", "source_changed")
	canonical := prepared["start_input"].(doStartInput)
	if len(canonical.Definition.Checks) != len(input.Definition.Checks) {
		t.Fatal("Learning guidance changed the frozen checks")
	}
	doPrepareValidationUnchanged(t, root, before)
	session, err := doStart(root, canonical)
	if err != nil {
		t.Fatal(err)
	}
	next, err := doNext(root, session)
	if err != nil || next["delivery_guidance"] != nil {
		t.Fatalf("normal action next should not repeat guidance: %v %#v", err, next)
	}
	session = doRunFixture(t, root, session)
	before = doFastTree(t, root)
	next, err = doNext(root, session)
	if err != nil || next["complete_ready"] != true {
		t.Fatalf("guidance blocked verified closeout: %v %#v", err, next)
	}
	assertGuide(next)
	if after := doFastTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("closeout guidance wrote project files: %v", doFastTreeChanges(before, after))
	}
}
