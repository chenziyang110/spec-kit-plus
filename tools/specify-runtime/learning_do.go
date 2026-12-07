package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	doDeliveryGuidanceLimit     = 5
	doDeliveryGuidanceMaxBytes  = 8 * 1024 * 1024
	doDeliveryGuidanceMaxOffset = doDeliveryGuidanceMaxBytes
)

type doDeliveryGuidanceSelection struct {
	status   string
	cards    []map[string]any
	warnings []string
}

// These are suggestions from the same project, not evidence, executable
// actions, or new completion requirements. Do's frozen checks remain the
// only execution gates. Do not take a Learning lock or write a review entry.
func doAddDeliveryGuidance(root string, definition PlaybookDefinition, data map[string]any) {
	doAddDeliveryGuidancePage(root, definition, data, 0)
}

func doAddDeliveryGuidancePage(root string, definition PlaybookDefinition, data map[string]any, offset int) {
	delete(data, "delivery_guidance")
	page := map[string]any{
		"status": "unavailable", "offset": offset, "limit": doDeliveryGuidanceLimit,
		"total": nil, "returned": 0, "truncated": false, "warnings": []string{},
	}
	data["delivery_guidance_page"] = page
	if offset < 0 || offset > doDeliveryGuidanceMaxOffset {
		page["warnings"] = []string{"invalid_guidance_offset"}
		return
	}
	selection := doSelectDeliveryGuidance(root, definition)
	page["status"], page["warnings"] = selection.status, selection.warnings
	if selection.status == "unavailable" {
		return
	}
	total := len(selection.cards)
	page["total"] = total
	if offset >= total {
		return
	}
	end := min(offset+doDeliveryGuidanceLimit, total)
	page["returned"] = end - offset
	if end < total {
		page["truncated"] = true
		page["next_offset"] = end
	}
	guidance := make([]any, 0, end-offset)
	for _, card := range selection.cards[offset:end] {
		guidance = append(guidance, doDeliveryGuidanceCard(card))
	}
	data["delivery_guidance"] = guidance
}

// Dispositions can only refer to the same live, permitted set a caller
// could read, including rows beyond the first page.
func doDeliveryGuidanceRefs(root string, definition PlaybookDefinition) (map[string]bool, error) {
	selection := doSelectDeliveryGuidance(root, definition)
	if selection.status == "unavailable" {
		return nil, fmt.Errorf("delivery guidance is unavailable; inspect guidance warnings before recording dispositions")
	}
	refs := make(map[string]bool, len(selection.cards))
	for _, card := range selection.cards {
		refs[stringFromAny(card["ref"])] = true
	}
	return refs, nil
}

func doSelectDeliveryGuidance(root string, definition PlaybookDefinition) doDeliveryGuidanceSelection {
	unavailable := func(reason string) doDeliveryGuidanceSelection {
		return doDeliveryGuidanceSelection{status: "unavailable", warnings: []string{reason}}
	}
	service := learningService{projectRoot: root}
	paths, err := service.paths()
	if err != nil {
		return unavailable("learning_paths_unavailable")
	}
	// Ordinary Do work must not wait on an unexpectedly large or redirected
	// Learning store merely to read optional guidance.
	config, err := secureProjectPath(root, ".specify/config.json")
	if err != nil {
		return unavailable("learning_policy_unavailable")
	}
	var totalBytes, storeBytes int64
	for _, path := range []string{paths.candidates, paths.confirmedLearnings, paths.projectRules, paths.learningIndex, config} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return unavailable("learning_files_unavailable")
		}
		if info.Size() > doDeliveryGuidanceMaxBytes-totalBytes {
			return unavailable("learning_files_exceed_guidance_budget")
		}
		totalBytes += info.Size()
		if path != config {
			storeBytes += info.Size()
		}
	}
	policy, warnings, _ := service.loadLearningPolicy(false)
	if len(warnings) > 0 {
		// Built-in fallback is useful for a direct diagnostic read, but
		// implicit Do replies must not leak project-specific protected terms.
		return unavailable("learning_policy_invalid")
	}
	if storeBytes == 0 {
		return doDeliveryGuidanceSelection{status: "ok", warnings: []string{}}
	}
	catalog, catalogWarnings, err := service.catalogWithPolicy(policy)
	if err != nil {
		return unavailable("learning_catalog_unavailable")
	}
	selection := doDeliveryGuidanceSelection{
		status: "ok", warnings: doDeliveryCatalogWarningCodes(catalogWarnings),
	}
	context := sanitizeLearningContextsWithPolicy(map[string][]string{
		"entrypoints": {definition.Operation}, "operation_owners": {definition.Owner}, "components": {definition.Target},
	}, policy)
	proofContext := map[string][]string{"entrypoints": context["entrypoints"], "operation_owners": context["operation_owners"]}
	if component, err := learningApplicabilityRelative(definition.Target, policy); err == nil {
		if componentPath, err := secureProjectPath(root, component); err == nil {
			if info, err := os.Stat(componentPath); err == nil && info.IsDir() {
				proofContext["components"] = []string{component}
			}
		}
	}
	seen := map[string]bool{}
	for _, item := range catalog {
		entry := item.entry
		if entry == nil {
			if typ := stringFromAny(item.indexEntry["learning_type"]); (typ == "project_constraint" || typ == "user_preference") && learningEntryRelevantToCommand(item.indexEntry, "sp-do") {
				selection.warnings = append(selection.warnings, "learning_record_missing")
			}
			continue
		}
		typ := stringFromAny(entry["learning_type"])
		if (typ != "project_constraint" && typ != "user_preference") || !learningEntryRelevantToCommand(entry, "sp-do") {
			continue
		}
		if !learningHighestSignal(entry) && item.sourceLayer == "candidate" {
			continue
		}
		facets := anyFacets(entry["facets"])
		match := learningContextMatch(entry, context)
		matched := mapStringAny(match["matched_facets"])
		if (len(facets["entrypoints"]) > 0 && len(anyStringSlice(matched["entrypoints"])) == 0) ||
			(len(facets["operation_owners"]) > 0 && len(anyStringSlice(matched["operation_owners"])) == 0) ||
			(len(facets["components"]) > 0 && len(anyStringSlice(matched["components"])) == 0) {
			continue
		}
		ref := stringFromAny(entry["recurrence_key"])
		if intFromAny(match["matched_dimensions"]) == 0 && !doProjectWideDeliveryGuidance(entry) && !learningContainsString(definition.LearningRefs, ref) {
			continue
		}
		if !doGuidanceRefPattern.MatchString(ref) || redactLearningText(ref).text != ref {
			selection.warnings = append(selection.warnings, "learning_reference_invalid")
			continue
		}
		// Metadata recall must not hash a potentially large source closure
		// before running the task. An explicit show performs those checks.
		applicability := service.catalogLearningApplicability(item, entry, proofContext, policy, learningAdvisoryRead)
		if applicability["state"] == "rejected" {
			continue
		}
		if seen[ref] {
			selection.warnings = append(selection.warnings, "learning_reference_duplicate")
			continue
		}
		seen[ref] = true
		card := learningSummaryCard(item.indexEntry, entry, item.sourceLayer, "sp-do", match, false, true)
		card["type"] = typ
		card["applicability"] = compactLearningApplicability(applicability)
		card["show_argv"] = append([]any{"specify-runtime", "learning", "show", "--ref", ref}, append(learningContextArgv(proofContext), "--format", "json")...)
		card["priority"] = doDeliveryGuidancePriority(typ, item.sourceLayer, learningHighestSignal(entry))
		selection.cards = append(selection.cards, card)
	}
	sortLearningCards(selection.cards)
	// Preserve Learning's usual rank within a delivery priority. A mature
	// preference cannot bury a matching high-signal delivery requirement.
	sort.SliceStable(selection.cards, func(i, j int) bool {
		return intFromAny(selection.cards[i]["priority"]) < intFromAny(selection.cards[j]["priority"])
	})
	if len(selection.warnings) > 0 {
		selection.status = "partial"
		selection.warnings = uniqueSortedTrimmed(selection.warnings)
	}
	return selection
}

func doDeliveryCatalogWarningCodes(warnings []string) []string {
	codes := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		switch {
		case strings.HasPrefix(warning, "Learning index is missing;"):
			codes = append(codes, "learning_index_missing")
		case strings.HasPrefix(warning, "learning_index_parse_error:"):
			codes = append(codes, "learning_index_invalid")
		case strings.HasPrefix(warning, "learning_index_entry_"):
			codes = append(codes, "learning_index_entries_skipped")
		case warning == "learning_catalog_candidate_unreadable" ||
			warning == "learning_catalog_confirmed_learning_unreadable" ||
			warning == "learning_catalog_project_rule_unreadable":
			codes = append(codes, warning)
		default:
			codes = append(codes, "learning_catalog_incomplete")
		}
	}
	return uniqueSortedTrimmed(codes)
}

func doProjectWideDeliveryGuidance(entry map[string]any) bool {
	if entry["applicability_binding"] != nil {
		return false
	}
	if learningProjectProcedure(entry) {
		return true
	}
	// Legacy global constraints may predate the manual capture marker.
	// Discover them but retain their degraded applicability; they are
	// neither an approved rule nor proof of a current result.
	if entry["learning_type"] != "project_constraint" || entry["default_scope"] != "global" || entry["applicability_history"] != nil {
		return false
	}
	for key, values := range anyFacets(entry["facets"]) {
		if key != "entrypoints" && len(values) > 0 {
			return false
		}
	}
	return true
}

func doDeliveryGuidancePriority(typ, layer string, high bool) int {
	switch {
	case typ != "project_constraint":
		return 3
	case layer == "project-rule":
		return 0
	case high:
		return 1
	default:
		return 2
	}
}

func doDeliveryGuidanceCard(card map[string]any) map[string]any {
	status := "advisory"
	if !learningCardStable(card) || mapStringAny(card["applicability"])["applicable"] != true {
		status = "needs_confirmation"
	}
	summary, summaryTruncated := doDeliveryGuidanceExcerpt(stringFromAny(card["summary"]), 512)
	action, actionTruncated := doDeliveryGuidanceExcerpt(stringFromAny(card["action"]), 1024)
	priority := [...]string{"project_rule", "high_constraint", "project_constraint", "preference"}
	result := sanitizeLearningProjection(map[string]any{
		"ref": card["ref"], "type": card["type"], "summary": summary, "action": action,
		"status": status, "applicability": card["applicability"], "show_argv": card["show_argv"],
		"priority": priority[intFromAny(card["priority"])],
	})
	if summaryTruncated || actionTruncated {
		result["text_truncated"] = true
	}
	return result
}

func doDeliveryGuidanceExcerpt(value string, maxRunes int) (string, bool) {
	runes := 0
	for offset := range value {
		if runes == maxRunes {
			return value[:offset] + "…", true
		}
		runes++
	}
	return value, false
}

// Learning registers its exact planned files with the existing Do Work before
// creating a lock, a seed, an index, or a detail. No directory-wide exemption is
// given to arbitrary session callers, and the regular Learning lock still owns
// recurrence merges and candidate assessment.
func (service learningService) registerDoLearningFiles(paths []string) error {
	if service.doSessionID == "" {
		return nil
	}
	root, err := filepath.Abs(service.projectRoot)
	if err != nil {
		return err
	}
	refs := make([]string, 0, len(paths))
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, absolute)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("learning metadata path escapes the Do project")
		}
		refs = append(refs, filepath.ToSlash(rel))
	}
	if service.doWriteLockHeld {
		return doRegisterOwnerMetadataWritesLocked(service.projectRoot, service.doSessionID, "learning", refs)
	}
	return doRegisterLearningWrites(service.projectRoot, service.doSessionID, refs)
}

// Do's typed session is the evidence source. A normal successful operation
// belongs in its playbook usage history, not in a new generic lesson. Only an
// observed failed/interrupted attempt followed by currently valid recovery can
// produce an automatic recovery suggestion. More specific lessons use capture.
func (service learningService) suggestDoAutoCapture(id string) (string, []learningSuggestion, error) {
	session, _, err := loadDoSession(service.projectRoot, id)
	if err != nil {
		return "", nil, err
	}
	source := filepath.Join(service.projectRoot, filepath.FromSlash(doSessionRef(id)))
	validation := doValidate(service.projectRoot, session, true)
	return source, doLearningSuggestions(session, validation), nil
}

func doLearningSuggestions(session DoSession, validation DoValidation) []learningSuggestion {
	suggestions := []learningSuggestion{}
	if validation.Status != "passed" {
		return suggestions
	}
	hints := map[string]map[string]any{}
	for _, hint := range doVerifiedRecoveryHints(session, validation) {
		hints[fmt.Sprint(hint["failed_attempt"])+":"+fmt.Sprint(hint["verified_attempt"])] = hint
	}
	failed := map[string]DoAttempt{}
	latest := map[string]DoAttempt{}
	order := []string{}
	for _, attempt := range session.Attempts {
		key := attempt.Kind + ":" + attempt.TargetID
		if _, exists := latest[key]; !exists {
			order = append(order, key)
		}
		latest[key] = attempt
		if attempt.Status == "failed" || attempt.Status == "interrupted" || attempt.Status == "unknown" || attempt.TimedOut || attempt.Cancelled || attempt.Recovery != nil {
			failed[key] = attempt
		}
	}
	for _, key := range order {
		before, exists := failed[key]
		after := latest[key]
		if !exists || after.Status != "passed" || before.ID == after.ID || after.EvidenceOrigin != "agent_tool_observation" || after.ToolCallID == "" || !doAttemptInCurrentDefinition(session, after) {
			continue
		}
		definition := session.Definition
		identity := strings.Join([]string{definition.Operation, definition.Target, definition.Owner, definition.Variant, key}, "|")
		hint := hints[before.ID+":"+after.ID]
		if hint != nil {
			identity += "|" + fmt.Sprint(hint["failure_signature"])
		}
		pairs := [][2]string{
			{"session", doSessionRef(session.ID)}, {"operation", definition.Operation}, {"target", definition.Target},
			{"failed_attempt", before.ID}, {"verified_attempt", after.ID},
			{"verified_definition_epoch", fmt.Sprint(doCurrentDefinitionEpoch(session))},
			{"failed_summary", before.Summary}, {"recovery_summary", after.Summary},
			{"validation", validation.EvidenceDigest}, {"evidence_origin", "agent_tool_observation"},
		}
		if session.MethodBinding != nil {
			pairs = append(pairs, [2]string{"method", session.MethodBinding.ID})
		}
		if before.Recovery != nil {
			pairs = append(pairs, [2]string{"recovery_evidence", before.Recovery.EvidenceRef})
		}
		if hint != nil {
			for _, field := range []string{"failure_signature", "failure_discriminator", "observed_delta", "preflight_candidates", "prevention_status"} {
				value, _ := json.Marshal(hint[field])
				pairs = append(pairs, [2]string{field, string(value)})
			}
		}
		suggestions = append(suggestions, learningSuggestion{
			learningType: "recovery_path", signalStrength: "medium",
			summary:           "Verify recovery for " + definition.Operation + " on " + definition.Target + " before reusing the method",
			evidence:          formatLearningEvidence("Observed failed and recovered native operation attempts", pairs),
			recurrenceKey:     "do.recovered-operation." + safeSemanticLearningDigest(identity),
			appliesTo:         []string{"sp-do", "sp-quick", "sp-implement", "sp-debug", "sp-e2e"},
			problem:           "This operation needed recovery after an observed failed or interrupted attempt; its first result was insufficient.",
			recommendedAction: "Match the observed failure discriminator and current environment before reusing the recovery difference. Inspect the bound failed/verified actions and candidate preflights; their observed success does not prove prevention or a root cause. Freeze and execute any selected preflight in the current Do definition, rerun required checks, and publish it only through verified playbook update.",
			triggerSignals:    []string{"same observed failure discriminator", "native attempt interrupted", definition.Operation, definition.Target},
			successCriteria:   []string{"all frozen required steps and checks validate against the current sources", "recovery evidence remains linked to the same operation"},
			avoid:             []string{"reusing the earlier failed result", "retrying an unknown process without inspecting its effects", "promoting an untested recovery into the current playbook"},
			facets:            map[string][]string{"operation_owners": {definition.Owner}, "components": {definition.Target}, "entrypoints": {definition.Operation}, "outcomes": {"verified-recovery"}},
		})
		if len(suggestions) == 6 {
			break
		}
	}
	return suggestions
}
