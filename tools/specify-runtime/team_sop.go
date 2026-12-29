package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"
)

const (
	teamSOPPreviewUsage = "specify-runtime sop preview --source-root <reviewed-directory> --bundle <relative-json> --id <record-id> --project-root <destination> --format json"
	teamSOPImportUsage  = "specify-runtime sop import --source-root <reviewed-directory> --bundle <relative-json> --id <record-id> --project-root <destination> --selection-sha256 <preview-digest> [--base-digest <local-playbook-digest>] --format json"
	teamSOPMaxRecords   = 64
)

var (
	teamSOPIdentifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
	// Match path-looking values across platforms, regardless of the OS
	// running this import. Absolute paths must not travel with shared SOPs.
	teamSOPMachinePath      = regexp.MustCompile(`(?i)(^|[[:space:]"'=:,;(<^])(?:[a-z]:(?:[^[:space:]"']|$)|[~][\\/]|[\\]{1,2}[^[:space:]"']|/[^[:space:]"'])`)
	teamSOPRuntimePath      = regexp.MustCompile(`(?i)(^|[[:space:]"'=:,;(<\\/])\.(?:git|specify|planning)[. ]*(?:[\\/]|$)`)
	teamSOPParentPath       = regexp.MustCompile(`(^|[[:space:]"'=:,;(<\\/])\.\.(?:[\\/]|$)`)
	teamSOPVariable         = regexp.MustCompile(`(?i)\{\{external:|\$[a-z_{(]|%[a-z_][a-z0-9_]*%`)
	teamSOPRegexEscape      = regexp.MustCompile(`\\[dDwWsSbB(){}\[\].|?*+$^-]`)
	errTeamSOPPolicyChanged = errors.New("sop_destination_policy_changed_review_again")
)

type teamSOPLearning struct {
	Type      string `json:"type"`
	Summary   string `json:"summary"`
	Action    string `json:"action"`
	Operation string `json:"operation,omitempty"`
}

func runTeamSOP(args []string, stdout io.Writer) int {
	if len(args) == 0 || containsHelpFlag(args) {
		env := NewEnvelope("ok", "explicit team SOP commands")
		env.Data["preview_usage"], env.Data["import_usage"] = teamSOPPreviewUsage, teamSOPImportUsage
		env.Data["bundle_schema_argv"] = []string{"specify-runtime", "api", "schema", "team-sop-bundle.v1", "--format", "json"}
		return writeEnvelope(stdout, env)
	}
	data, err := teamSOPSelect(args)
	if err != nil {
		env := NewEnvelope("blocked", "team SOP selection did not advance")
		env.Blockers = append(env.Blockers, map[string]any{"code": "team-sop-blocked", "cause": err.Error(),
			"resume_point": "select one record from a reviewed portable bundle; for changed bytes preview again before importing"})
		var conflict *playbookRevisionConflict
		if errors.As(err, &conflict) {
			conflict.bind(&env)
			return writeProjectOwnedEnvelope(stdout, env, optionValue(args, "--project-root", "."), "playbook")
		}
		return writeEnvelope(stdout, env)
	}
	env := NewEnvelope("ok", "selected team SOP is unverified locally")
	env.Data = data
	if argv, ok := data["show_argv"].([]string); ok {
		env.ShowArgv = argv
	}
	return writeEnvelope(stdout, env)
}

func teamSOPSelect(args []string) (map[string]any, error) {
	write := args[0] == "import"
	if !write && args[0] != "preview" {
		return nil, fmt.Errorf("sop_subcommand_must_be_preview_or_import")
	}
	allowed := []string{"--source-root", "--bundle", "--id"}
	if write {
		allowed = append(allowed, "--selection-sha256", "--base-digest")
	}
	if err := validatePlaybookOptions(args[1:], allowed...); err != nil {
		return nil, fmt.Errorf("sop_invalid_options")
	}
	options := make(map[string]string, len(allowed)+2)
	for i := 1; i < len(args); i += 2 {
		options[args[i]] = args[i+1]
	}
	id := options["--id"]
	if !teamSOPIdentifier.MatchString(id) {
		return nil, fmt.Errorf("sop_exact_record_id_required")
	}
	expected := options["--selection-sha256"]
	if write && !playbookDigestPattern.MatchString(expected) {
		return nil, fmt.Errorf("sop_import_requires_preview_selection_sha256")
	}
	source, err := teamSOPRoot(options["--source-root"])
	if err != nil {
		return nil, fmt.Errorf("sop_explicit_unlinked_source_root_required")
	}
	destination, err := teamSOPRoot(options["--project-root"])
	if err != nil {
		return nil, fmt.Errorf("sop_explicit_unlinked_destination_required")
	}
	bundle := options["--bundle"]
	raw, err := readTeamSOPBundle(source, bundle)
	if err != nil {
		return nil, err
	}
	digest := fileContentSHA256(raw)
	service := learningService{projectRoot: destination}
	policy, err := loadTeamSOPPolicy(service)
	if err != nil {
		return nil, fmt.Errorf("sop_destination_learning_policy_invalid")
	}
	if redactLearningReferenceTextWithPolicy(id, policy).text != id {
		return nil, fmt.Errorf("sop_record_id_sensitive")
	}
	record, err := decodeTeamSOPRecord(raw, id)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"record_id": id, "bundle_sha256": digest, "status": "preview", "read_only": !write,
		"authorizes_execution": false, "requires_local_verification": true}
	// A bundle digest alone would authorize every record in that bundle.
	// Bind a review to this selection, its readable projection, and where
	// it will land. The digest is a change guard, not a trust signature.
	bindSelection := func(review any) error {
		pinned, err := json.Marshal([]any{"team-sop-selection-v1", source, bundle, id, destination, digest, policy.digest(), review})
		if err != nil {
			return fmt.Errorf("sop_selection_projection_invalid")
		}
		selection := fileContentSHA256(pinned)
		if write && expected != selection {
			return fmt.Errorf("sop_selection_changed_review_again")
		}
		data["selection_sha256"] = selection
		return nil
	}
	if payload, ok := record["learning"]; ok {
		if _, present := options["--base-digest"]; present {
			return nil, fmt.Errorf("sop_base_digest_only_applies_to_playbooks")
		}
		note, redacted, err := decodeTeamSOPLearning(payload, policy)
		if err != nil {
			return nil, err
		}
		data["kind"], data["learning"], data["redacted"] = "learning", note, redacted
		if err := bindSelection(note); err != nil {
			return nil, err
		}
		if write {
			status, ref, err := importTeamSOPLearning(service, id, note, policy)
			if err != nil {
				return nil, err
			}
			data["status"], data["local_ref"] = status, ref
			data["show_argv"] = []string{"specify-runtime", "learning", "show", "--ref", ref, "--format", "json"}
		}
		return data, nil
	}

	definition, err := decodeTeamSOPPlaybook(destination, record["playbook"])
	if err != nil {
		return nil, err
	}
	methodID := playbookID(definition)
	data["kind"], data["definition"], data["local_ref"] = "playbook", definition, methodID
	current, err := loadPlaybookDocumentWithPolicy(destination, methodID, true)
	hasCurrent := err == nil
	if err == nil {
		data["current_method"] = map[string]any{"id": methodID, "revision": current.Revision, "base_digest": current.ContentDigest}
	} else if errors.Is(err, errPlaybookProtectedLookup) {
		return nil, fmt.Errorf("sop_destination_method_requires_protected_inputs")
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("sop_destination_playbook_unavailable")
	}
	if err := bindSelection([]any{definition, current.Revision, current.ContentDigest}); err != nil {
		return nil, err
	}
	if write {
		base, supplied := options["--base-digest"]
		if supplied && !playbookDigestPattern.MatchString(base) {
			return nil, fmt.Errorf("sop_base_digest_invalid")
		}
		if hasCurrent && base != current.ContentDigest {
			return nil, newPlaybookRevisionConflict(current)
		}
		if !hasCurrent && supplied {
			return nil, fmt.Errorf("sop_expected_local_playbook_base_missing")
		}
		result, err := updatePlaybook(destination, PlaybookUpdateRequest{Definition: definition, BaseDigest: base,
			ChangeSummary: "Import the selected team SOP as an unverified destination proposal.", ProposalOnly: true, unprotectedProposalOnly: true})
		if err != nil {
			if errors.Is(err, errPlaybookProtectedLookup) {
				return nil, fmt.Errorf("sop_destination_method_requires_protected_inputs")
			}
			var conflict *playbookRevisionConflict
			if errors.As(err, &conflict) {
				return nil, conflict
			}
			return nil, fmt.Errorf("sop_destination_proposal_rejected")
		}
		data["status"] = result["status"]
		if proposal, ok := result["proposal_digest"]; ok {
			data["proposal_digest"], data["show_argv"] = proposal, result["show_argv"]
		}
	}
	return data, nil
}

func loadTeamSOPPolicy(service learningService) (learningPolicy, error) {
	if _, err := secureProjectPath(service.projectRoot, ".specify/config.json"); err != nil {
		return learningPolicy{}, err
	}
	policy, _, err := service.loadLearningPolicy(true)
	return policy, err
}

func teamSOPRoot(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "\x00\r\n") {
		return "", fmt.Errorf("sop_root_unavailable")
	}
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	same := absolute == resolved || (runtime.GOOS == "windows" && strings.EqualFold(absolute, resolved))
	info, err := os.Stat(resolved)
	if !same || err != nil || !info.IsDir() {
		return "", fmt.Errorf("sop_root_unavailable")
	}
	return resolved, nil
}

func readTeamSOPBundle(root, relative string) ([]byte, error) {
	if len(relative) > 512 || !strings.EqualFold(filepath.Ext(relative), ".json") ||
		teamSOPRuntimePath.MatchString(relative) || strings.ContainsAny(relative, "*?[]") {
		return nil, fmt.Errorf("sop_bundle_requires_portable_project_relative_json")
	}
	for _, component := range strings.Split(relative, "/") {
		if strings.TrimRight(component, " .") != component {
			return nil, fmt.Errorf("sop_bundle_requires_portable_project_relative_json")
		}
	}
	target, err := playbookSafePath(root, relative, false)
	if err != nil {
		return nil, fmt.Errorf("sop_bundle_requires_unlinked_project_relative_json")
	}
	before, err := os.Lstat(target)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > playbookMaxJSONBytes {
		return nil, fmt.Errorf("sop_bundle_requires_small_regular_file")
	}
	file, err := os.Open(target)
	if err != nil {
		return nil, fmt.Errorf("sop_bundle_read_failed")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, fmt.Errorf("sop_bundle_changed_review_again")
	}
	raw, err := io.ReadAll(io.LimitReader(file, playbookMaxJSONBytes+1))
	if err != nil || len(raw) > playbookMaxJSONBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("sop_bundle_requires_bounded_utf8_json")
	}
	return raw, nil
}

func decodeTeamSOPRecord(raw []byte, id string) (map[string]json.RawMessage, error) {
	var bundle map[string]json.RawMessage
	clean := bytes.TrimPrefix(raw, []byte("\uFEFF"))
	if err := decodePlaybookJSON(clean, &bundle); err != nil || len(bundle) != 2 {
		return nil, fmt.Errorf("sop_bundle_invalid")
	}
	var version int
	var records map[string]json.RawMessage
	if json.Unmarshal(bundle["schema_version"], &version) != nil || version != 1 ||
		json.Unmarshal(bundle["records"], &records) != nil || len(records) == 0 || len(records) > teamSOPMaxRecords {
		return nil, fmt.Errorf("sop_bundle_requires_version_and_bounded_records")
	}
	for key := range records {
		if !teamSOPIdentifier.MatchString(key) {
			return nil, fmt.Errorf("sop_bundle_has_invalid_record_id")
		}
	}
	selected, exists := records[id]
	if !exists {
		return nil, fmt.Errorf("sop_selected_record_not_found")
	}
	var record map[string]json.RawMessage
	if err := decodePlaybookJSON(selected, &record); err != nil || len(record) != 1 ||
		(record["learning"] == nil && record["playbook"] == nil) {
		return nil, fmt.Errorf("sop_selected_record_requires_one_learning_or_playbook")
	}
	return record, nil
}

func decodeTeamSOPLearning(raw []byte, policy learningPolicy) (teamSOPLearning, bool, error) {
	var note teamSOPLearning
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || playbookRequireJSONFields(raw, "type", "summary", "action") != nil {
		return note, false, fmt.Errorf("sop_learning_payload_invalid")
	}
	for field := range fields {
		switch field {
		case "type", "summary", "action", "operation":
		default:
			return note, false, fmt.Errorf("sop_learning_payload_invalid")
		}
	}
	if err := decodePlaybookJSON(raw, &note); err != nil {
		return note, false, fmt.Errorf("sop_learning_payload_invalid")
	}
	if note.Type != "project_constraint" && note.Type != "user_preference" {
		return note, false, fmt.Errorf("sop_learning_requires_constraint_or_preference")
	}
	if _, present := fields["operation"]; present && (!teamSOPIdentifier.MatchString(note.Operation) ||
		redactLearningReferenceTextWithPolicy(note.Operation, policy).text != note.Operation) {
		return note, false, fmt.Errorf("sop_learning_operation_invalid")
	}
	redacted := false
	for field, value := range map[string]*string{"summary": &note.Summary, "action": &note.Action} {
		original := strings.TrimSpace(*value)
		if len(original) == 0 || len(original) > 2048 || strings.ContainsRune(original, 0) || !isPortableTeamSOPValue(original) {
			return note, false, fmt.Errorf("sop_learning_requires_portable_summary_and_action")
		}
		if strings.Contains(original, learningMachineBegin) || strings.Contains(original, learningMachineEnd) {
			return note, false, fmt.Errorf("sop_learning_cannot_carry_runtime_document_markers")
		}
		*value = redactLearningTextWithPolicyAndEntropyFilter(original, policy, learningProseEntropyFilter(field)).text
		redacted = redacted || *value != original
		if learningSemanticWordCount(*value, 6) == 0 {
			return note, false, fmt.Errorf("sop_learning_requires_reusable_prose_after_sanitization")
		}
	}
	return note, redacted, nil
}

func importTeamSOPLearning(service learningService, id string, note teamSOPLearning, policy learningPolicy) (string, string, error) {
	noteBytes, _ := json.Marshal(note)
	key := "team-sop." + id + "." + fileContentSHA256(noteBytes)[:16]
	if redactLearningReferenceTextWithPolicy(key, policy).text != key {
		return "", "", fmt.Errorf("sop_learning_reference_rejected")
	}
	facets := map[string][]string{}
	if note.Operation != "" {
		facets["entrypoints"] = []string{note.Operation}
	}
	entry, err := buildLearningEntry(learningCaptureRequest{
		source: "team-sop", commandName: "sp-do", learningType: note.Type, summary: note.Summary, recommendedAction: note.Action,
		evidence:      "Selected from a reviewed team SOP. This is a candidate and supplies no local observations.",
		recurrenceKey: key, signalStrength: "medium", defaultScope: "execution-heavy", appliesTo: []string{"sp-do"}, facets: facets,
	}, policy)
	if err != nil {
		return "", "", fmt.Errorf("sop_learning_candidate_invalid")
	}
	paths, err := service.paths()
	if err != nil {
		return "", "", fmt.Errorf("sop_destination_learning_store_unavailable")
	}
	// The destination owns these mutable files. Refuse file-level
	// redirects before the existing Learning lock can seed them.
	for _, file := range []string{paths.candidates, paths.confirmedLearnings, paths.projectRules, paths.learningIndex, paths.review,
		filepath.Join(filepath.Dir(paths.review), ".learning.lock")} {
		relative, err := filepath.Rel(service.projectRoot, file)
		if err != nil {
			return "", "", fmt.Errorf("sop_destination_learning_store_unavailable")
		}
		if _, err := secureProjectPath(service.projectRoot, filepath.ToSlash(relative)); err != nil {
			return "", "", fmt.Errorf("sop_destination_learning_store_unavailable")
		}
	}
	result, err := service.withLock(func(owner learningService, paths learningPaths) (map[string]any, error) {
		currentPolicy, err := loadTeamSOPPolicy(owner)
		if err != nil || currentPolicy.digest() != policy.digest() {
			return nil, errTeamSOPPolicyChanged
		}
		// Re-importing reviewed text is not a second observation. Do not
		// merge or weaken a matching candidate, confirmed note, or rule.
		for _, file := range []string{paths.candidates, paths.confirmedLearnings, paths.projectRules} {
			_, entries, err := readLearningEntries(file)
			if err != nil {
				return nil, err
			}
			for _, existing := range entries {
				if existing["recurrence_key"] == key {
					return map[string]any{"status": "already_recorded"}, nil
				}
			}
		}
		return owner.storeLearningEntry(paths, entry, false, policy)
	})
	if errors.Is(err, errTeamSOPPolicyChanged) {
		return "", "", err
	}
	if err != nil {
		return "", "", fmt.Errorf("sop_destination_learning_candidate_write_failed")
	}
	return stringFromAny(result["status"]), key, nil
}

func decodeTeamSOPPlaybook(root string, raw []byte) (PlaybookDefinition, error) {
	var definition PlaybookDefinition
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return definition, fmt.Errorf("sop_playbook_requires_portable_definition_only")
	}
	for field := range fields {
		if strings.EqualFold(field, "external_inputs") {
			return definition, fmt.Errorf("sop_playbook_cannot_carry_protected_inputs_or_source_learning_refs")
		}
	}
	if err := decodePlaybookJSON(raw, &definition); err != nil {
		return definition, fmt.Errorf("sop_playbook_requires_portable_definition_only")
	}
	if definition.ExternalInputs != nil || len(definition.LearningRefs) != 0 {
		return definition, fmt.Errorf("sop_playbook_cannot_carry_protected_inputs_or_source_learning_refs")
	}
	if err := validateTeamSOPPortablePlaybook(definition); err != nil {
		return definition, err
	}
	if err := validatePlaybookDefinition(root, definition); err != nil {
		return definition, fmt.Errorf("sop_playbook_invalid_for_destination; review project-local definition and script paths")
	}
	examples := make(map[string]string, len(definition.Parameters))
	for key, parameter := range definition.Parameters {
		examples[key] = parameter.Example
	}
	resolved, _, err := resolvePlaybookDefinition(root, definition, examples)
	if err != nil {
		return definition, fmt.Errorf("sop_playbook_examples_invalid_for_destination")
	}
	if err := validateTeamSOPPortablePlaybook(resolved); err != nil {
		return definition, err
	}
	sources := append([]string{}, resolved.SourceFiles...)
	appendScripts := func(cwd, script string, argv []string) error {
		actual, err := playbookActionScriptSources(root, cwd, argv)
		if err != nil {
			return fmt.Errorf("sop_playbook_script_invalid_for_destination")
		}
		sources = append(sources, actual...)
		if script != "" {
			sources = append(sources, script)
		}
		return nil
	}
	for _, step := range resolved.Steps {
		if err := appendScripts(step.Cwd, step.ScriptRef, step.Argv); err != nil {
			return definition, err
		}
	}
	for _, check := range resolved.Checks {
		if err := appendScripts(check.Cwd, check.ScriptRef, check.Argv); err != nil {
			return definition, err
		}
	}
	for _, source := range uniqueSortedTrimmed(sources) {
		target, err := playbookSafePath(root, source, false)
		if err != nil {
			return definition, fmt.Errorf("sop_playbook_source_path_invalid_for_destination")
		}
		info, err := os.Stat(target)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 32*1024*1024 {
			return definition, fmt.Errorf("sop_playbook_source_missing_or_nonregular_in_destination")
		}
	}
	return playbookNormalizeDefinition(definition), nil
}

func validateTeamSOPPortablePlaybook(definition PlaybookDefinition) error {
	// Scan a copy; slash-style MSBuild options and typed JSON pointers
	// are not local file paths. Never rewrite the imported definition.
	copy := playbookNormalizeDefinition(definition)
	for name, parameter := range copy.Parameters {
		// Regex classes and escaped punctuation are not machine paths.
		parameter.Pattern = teamSOPRegexEscape.ReplaceAllString(parameter.Pattern, "")
		copy.Parameters[name] = parameter
	}
	for i, step := range copy.Steps {
		if step.NativeAction != nil || (step.SideEffect != "read" && step.SideEffect != "local_write") {
			return fmt.Errorf("sop_playbook_requires_local_process_steps")
		}
		copy.Steps[i].Argv = teamSOPScanArgv(step.Argv)
	}
	for i, check := range copy.Checks {
		if check.NativeAction != nil || check.Kind == "observation" {
			return fmt.Errorf("sop_playbook_requires_local_checks")
		}
		copy.Checks[i].Argv = teamSOPScanArgv(check.Argv)
		if !isPortableTeamSOPValue(strings.TrimPrefix(check.JSONPointer, "/")) {
			return fmt.Errorf("sop_playbook_check_pointer_not_portable")
		}
		copy.Checks[i].JSONPointer = ""
	}
	value, err := json.Marshal(copy)
	if err != nil {
		return fmt.Errorf("sop_playbook_payload_invalid")
	}
	var body any
	if json.Unmarshal(value, &body) != nil || !isPortableTeamSOPValue(body) {
		return fmt.Errorf("sop_playbook_cannot_carry_machine_runtime_or_environment_paths")
	}
	return nil
}

func teamSOPScanArgv(argv []string) []string {
	result := append([]string{}, argv...)
	if len(argv) == 0 {
		return result
	}
	exe := playbookExecutableName(argv[0])
	for i := 1; i < len(result); i++ {
		arg := strings.ToLower(result[i])
		switch exe {
		case "msbuild", "dotnet":
			if strings.HasPrefix(arg, "/p:") || strings.HasPrefix(arg, "/property:") ||
				strings.HasPrefix(arg, "/t:") || strings.HasPrefix(arg, "/target:") {
				_, result[i], _ = strings.Cut(result[i], ":")
			} else if arg == "/restore" || arg == "/nologo" || arg == "/m" {
				result[i] = strings.TrimPrefix(result[i], "/")
			}
		case "cmd":
			switch arg {
			case "/c", "/d", "/s":
				result[i] = strings.TrimPrefix(result[i], "/")
			}
		}
	}
	return result
}

func isPortableTeamSOPValue(value any) bool {
	switch actual := value.(type) {
	case string:
		return !teamSOPMachinePath.MatchString(actual) && !teamSOPRuntimePath.MatchString(actual) &&
			!teamSOPParentPath.MatchString(actual) && !teamSOPVariable.MatchString(actual)
	case map[string]any:
		for key, child := range actual {
			if !isPortableTeamSOPValue(key) || !isPortableTeamSOPValue(child) {
				return false
			}
		}
	case []any:
		for _, child := range actual {
			if !isPortableTeamSOPValue(child) {
				return false
			}
		}
	}
	return true
}

func teamSOPBundleInputSchema() map[string]any {
	learning := doSchemaObject(map[string]any{
		"type": doSchemaEnum("project_constraint", "user_preference"), "summary": playbookSchemaString(2048),
		"action": playbookSchemaString(2048), "operation": map[string]any{"type": "string", "pattern": teamSOPIdentifier.String()},
	}, "type", "summary", "action")
	method := playbookDefinitionInputSchema()
	delete(method, "$schema")
	delete(method, "allOf")
	method["description"] = "Portable project-relative definition only. No runtime state, local config bindings, source learning references, native actions or external mutations. Destination validation and local verification are still required."
	properties := method["properties"].(map[string]any)
	delete(properties, "external_inputs")
	properties["learning_refs"].(map[string]any)["maxItems"] = 0
	for _, field := range []string{"steps", "checks"} {
		action := properties[field].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
		delete(action, "native_action")
		if field == "steps" {
			action["side_effect"] = doSchemaEnum("read", "local_write")
		} else {
			action["kind"] = doSchemaEnum("exit_code", "file", "json", "junit")
		}
	}
	record := map[string]any{"oneOf": []any{
		doSchemaObject(map[string]any{"learning": learning}, "learning"),
		doSchemaObject(map[string]any{"playbook": method}, "playbook"),
	}}
	schema := doSchemaObject(map[string]any{
		"schema_version": map[string]any{"type": "integer", "const": 1},
		"records": map[string]any{"type": "object", "minProperties": 1, "maxProperties": teamSOPMaxRecords,
			"propertyNames": map[string]any{"pattern": teamSOPIdentifier.String()}, "additionalProperties": record},
	}, "schema_version", "records")
	schema["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema["title"] = "Reviewed team SOP bundle"
	schema["description"] = "Select exactly one record. Preview is read-only and never grants execution authority. Import requires that selection's preview digest and only records a local candidate or proposal."
	return schema
}
