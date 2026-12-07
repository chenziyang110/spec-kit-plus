package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func deliveryGuidanceFixture159(t *testing.T) (string, PlaybookDefinition) {
	t.Helper()
	root := t.TempDir()
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	definition := PlaybookDefinition{Operation: "package", Owner: "release-engineering", Target: "installer", Goal: "Stage production build"}
	for i := 0; i < 6; i++ {
		ref := fmt.Sprintf("do.ordinary-note-%d", i)
		captureLearning157(t, root, ref, "user_preference", "Keep ordinary handoff notes short", "", "--confirm")
	}
	for i := 0; i < 4; i++ {
		captureLearning157(t, root, "project_constraint.xlsx", "project_constraint", "提测单最终输出格式规范", "")
	}
	captureLearning157(t, root, "do.test-only", "project_constraint", "Test reporting is required", "test", "--confirm")
	service := learningService{projectRoot: root}
	paths, err := service.paths()
	if err != nil {
		t.Fatal(err)
	}
	rule, err := buildLearningEntry(learningCaptureRequest{
		commandName: "sp-do", learningType: "project_constraint", summary: "Retain a stable delivery receipt",
		evidence: "Approved local delivery rule.", recurrenceKey: "do.project-rule",
	}, builtinLearningPolicy())
	if err != nil {
		t.Fatal(err)
	}
	rule["status"] = "promoted-rule"
	if err := writeLearningEntries(paths.projectRules, "# Rules", []map[string]any{rule}); err != nil {
		t.Fatal(err)
	}
	return root, definition
}

func TestDoIssue159PrioritizesDeliveryConstraintsAndReportsTruncation(t *testing.T) {
	root, definition := deliveryGuidanceFixture159(t)
	before := learningApplicabilityTree(t, root)
	data := map[string]any{}
	doAddDeliveryGuidance(root, definition, data)
	guidance := anyMapSlice(data["delivery_guidance"])
	if len(guidance) != 5 || guidance[0]["ref"] != "do.project-rule" || guidance[0]["priority"] != "project_rule" ||
		guidance[1]["ref"] != "project_constraint.xlsx" || guidance[1]["status"] != "needs_confirmation" || guidance[1]["priority"] != "high_constraint" {
		t.Fatalf("global constraint was omitted or falsely confirmed: %#v", guidance)
	}
	page := mapStringAny(data["delivery_guidance_page"])
	if page["status"] != "ok" || page["truncated"] != true || intFromAny(page["total"]) != 8 || intFromAny(page["returned"]) != 5 || intFromAny(page["next_offset"]) != 5 {
		t.Fatalf("truncated guidance did not announce its continuation: %#v", page)
	}
	doAddDeliveryGuidancePage(root, definition, data, intFromAny(page["next_offset"]))
	last := mapStringAny(data["delivery_guidance_page"])
	tail := anyMapSlice(data["delivery_guidance"])
	if last["truncated"] != false || last["next_offset"] != nil || intFromAny(last["returned"]) != 3 || len(tail) != 3 {
		t.Fatalf("guidance continuation lost matching rows: %#v", data)
	}
	seen := map[string]bool{}
	for _, card := range append(guidance, tail...) {
		ref := stringFromAny(card["ref"])
		if ref == "" || seen[ref] || ref == "do.test-only" {
			t.Fatalf("continued onto duplicate or unrelated guidance: %#v", card)
		}
		seen[ref] = true
	}
	refs, err := doDeliveryGuidanceRefs(root, definition)
	if err != nil || !reflect.DeepEqual(refs, seen) {
		t.Fatalf("disposition selector drifted from paged read: %#v %v", refs, err)
	}
	doAddDeliveryGuidancePage(root, definition, data, 10)
	if data["delivery_guidance"] != nil || intFromAny(mapStringAny(data["delivery_guidance_page"])["returned"]) != 0 {
		t.Fatalf("past-end page retained stale guidance: %#v", data)
	}
	if after := learningApplicabilityTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("delivery guidance changed the Learning store")
	}
}

func TestDoIssue159ExplainsPolicyUnavailabilityWithoutLeakingContent(t *testing.T) {
	root := t.TempDir()
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	captureLearning157(t, root, "do.receipt", "project_constraint", "Record package receipt", "")
	const private = "raw-policy-value-must-not-appear"
	mustWriteLearningTest(t, filepath.Join(root, ".specify/config.json"), `{"project_learning":`+private+`}`)
	data := map[string]any{}
	doAddDeliveryGuidance(root, PlaybookDefinition{Operation: "package"}, data)
	page := mapStringAny(data["delivery_guidance_page"])
	if page["status"] != "unavailable" || page["total"] != nil || len(anyStringSlice(page["warnings"])) == 0 || data["delivery_guidance"] != nil {
		t.Fatalf("invalid policy did not withhold guidance with an explicit warning: %#v", data)
	}
	raw, err := json.Marshal(data)
	if err != nil || strings.Contains(string(raw), private) {
		t.Fatalf("invalid policy detail leaked: %s %v", raw, err)
	}
}

func TestDoIssue159ReportsPartialAndOversizedLearningCatalog(t *testing.T) {
	root := t.TempDir()
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	mustWriteLearningTest(t, filepath.Join(root, ".specify/config.json"), "{}")
	definition := PlaybookDefinition{Operation: "package"}
	data := map[string]any{}
	doAddDeliveryGuidance(root, definition, data)
	page := mapStringAny(data["delivery_guidance_page"])
	if page["status"] != "ok" || page["total"] != 0 || len(anyStringSlice(page["warnings"])) != 0 {
		t.Fatalf("pristine project was not reported as an empty catalog: %#v", data)
	}
	captureLearning157(t, root, "do.receipt", "project_constraint", "Include the package receipt", "", "--confirm")
	captureLearning157(t, root, "do.candidate", "project_constraint", "Include a QA worksheet", "")
	path := filepath.Join(root, ".planning/learnings/candidates.md")
	const private = "raw-invalid-learning-payload"
	mustWriteLearningTest(t, path, learningMachineBegin+"\n"+private+"\n"+learningMachineEnd+"\n")
	doAddDeliveryGuidance(root, definition, data)
	page = mapStringAny(data["delivery_guidance_page"])
	guidance := anyMapSlice(data["delivery_guidance"])
	if page["status"] != "partial" || intFromAny(page["total"]) != 1 || len(guidance) != 1 || guidance[0]["ref"] != "do.receipt" ||
		!learningContainsString(anyStringSlice(page["warnings"]), "learning_catalog_candidate_unreadable") {
		t.Fatalf("unreadable registry hid the rest of the usable catalog or lacked a warning: %#v", data)
	}
	raw, err := json.Marshal(data)
	if err != nil || strings.Contains(string(raw), private) {
		t.Fatalf("malformed registry body leaked: %s %v", raw, err)
	}
	if err := os.Truncate(path, doDeliveryGuidanceMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	doAddDeliveryGuidance(root, definition, data)
	page = mapStringAny(data["delivery_guidance_page"])
	if page["status"] != "unavailable" || page["total"] != nil || data["delivery_guidance"] != nil ||
		!learningContainsString(anyStringSlice(page["warnings"]), "learning_files_exceed_guidance_budget") {
		t.Fatalf("oversized catalog was read or not diagnosed: %#v", data)
	}
}
