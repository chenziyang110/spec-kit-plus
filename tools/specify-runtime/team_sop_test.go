package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const teamSOPTestMethod = `{
  "operation": "package", "target": "desktop", "owner": "team", "variant": "test",
  "title": "Package the desktop test build", "goal": "Run the local package script and check its result",
  "aliases": [], "applicability": {}, "source_files": ["build/package.ps1"], "learning_refs": [],
  "steps": [
    {
      "id": "package", "purpose": "Build the test package", "cwd": ".",
      "argv": ["powershell", "-NoProfile", "-File", "build/package.ps1"],
      "depends_on": [], "required": true, "expected_result": "Build completes", "side_effect": "local_write"
    }
  ],
  "checks": [
    {
      "id": "output", "purpose": "Find the package", "cwd": ".", "argv": [],
      "depends_on": ["package"], "required": true, "expected_result": "Package output exists",
      "kind": "file", "result_path": "out/sample.zip"
    }
  ]
}`

func runTeamSOPTest(t *testing.T, args ...string) (Envelope, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, "test")
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("SOP response: %v: %s %s", err, stdout.String(), stderr.String())
	}
	return env, stdout.String(), code
}

func TestTeamSOPExplicitSelectionAndLocalCandidates(t *testing.T) {
	source, target := initCoordinationCLIRepository(t), initCoordinationCLIRepository(t)
	mustMkdirLearningTest(t, filepath.Join(source, ".specify"))
	mustWriteLearningTest(t, filepath.Join(target, ".specify", "config.json"), `{"project_learning":{"detectors":{"sensitive_terms":["FixtureRestrictedTerm"]}}}`)
	mustWriteLearningTest(t, filepath.Join(target, "build", "package.ps1"), "Set-Content -LiteralPath no-execution.txt -Value unexpected\n")
	manifest := `{"schema_version":1,"records":{
	  "qa-note":{"learning":{"type":"project_constraint","summary":"Attach a four section QA note for FixtureRestrictedTerm","action":"Include rollout ordering and verify the report header","operation":"package"}},
	  "package-method":{"playbook":` + teamSOPTestMethod + `},
	  "ignore-note":{"learning":{"type":"user_preference","summary":"Other project note hidden in preview","action":"Do not select this record"}}
	}}`
	mustWriteLearningTest(t, filepath.Join(source, "reference", "sops.json"), manifest)
	selection := func(command, id string, extras ...string) (Envelope, string, int) {
		return selectTeamSOPTest(t, command, source, "reference/sops.json", id, target, extras...)
	}
	sourceBefore, targetBefore := doFastTree(t, source), doFastTree(t, target)
	if _, raw, rc := runTeamSOPTest(t, "learning", "list", "--command", "sp-do", "--project-root", target, "--format", "json"); rc != 0 || strings.Contains(raw, "four section") {
		t.Fatalf("ordinary learning lookup read another repo: %s", raw)
	}
	if _, raw, rc := runTeamSOPTest(t, "playbook", "find", "--project-root", target, "--format", "json"); rc != 0 || strings.Contains(raw, "desktop test") {
		t.Fatalf("ordinary playbook lookup read another repo: %s", raw)
	}
	preview, text, rc := selection("preview", "qa-note")
	if rc != 0 || preview.Data["kind"] != "learning" || preview.Data["redacted"] != true ||
		preview.Data["read_only"] != true || preview.Data["authorizes_execution"] != false ||
		!strings.Contains(text, "four section") || strings.Contains(text, "hidden in preview") || strings.Contains(text, "FixtureRestrictedTerm") {
		t.Fatalf("incorrect preview: rc=%d %s", rc, text)
	}
	if !reflect.DeepEqual(sourceBefore, doFastTree(t, source)) || !reflect.DeepEqual(targetBefore, doFastTree(t, target)) {
		t.Fatal("read-only selection wrote project state")
	}
	digest := stringFromAny(preview.Data["bundle_sha256"])
	if digest != fileContentSHA256([]byte(manifest)) {
		t.Fatalf("preview did not bind reviewed bundle bytes: %s", digest)
	}
	token := stringFromAny(preview.Data["selection_sha256"])
	if !playbookDigestPattern.MatchString(token) || token == digest {
		t.Fatalf("preview did not pin the exact selection: %s", token)
	}
	if _, text, rc := selection("import", "qa-note"); rc == 0 || !strings.Contains(text, "sop_import_requires_preview_selection_sha256") {
		t.Fatalf("import did not require a preview digest: %s", text)
	}
	if _, text, rc := selection("preview", "qa"); rc == 0 || !strings.Contains(text, "sop_selected_record_not_found") || strings.Contains(text, "four section") {
		t.Fatalf("partial ID could select a record: %s", text)
	}
	if _, text, rc := selection("import", "qa-note", "--selection-sha256", strings.Repeat("0", 64)); rc == 0 || !strings.Contains(text, "sop_selection_changed_review_again") {
		t.Fatalf("import accepted unreviewed bytes: %s", text)
	}
	if _, text, rc := selection("import", "package-method", "--selection-sha256", token); rc == 0 || !strings.Contains(text, "sop_selection_changed_review_again") {
		t.Fatalf("approval replay selected a different record: %s", text)
	}
	if _, text, rc := selectTeamSOPTest(t, "import", source, "reference/sops.json", "qa-note", source, "--selection-sha256", token); rc == 0 || !strings.Contains(text, "sop_selection_changed_review_again") {
		t.Fatalf("approval replay selected a different repository: %s", text)
	}
	mustWriteLearningTest(t, filepath.Join(source, "reference", "sops.json"), manifest+"\n")
	if _, text, rc := selection("import", "qa-note", "--selection-sha256", token); rc == 0 || !strings.Contains(text, "sop_selection_changed_review_again") {
		t.Fatalf("changed bytes accepted after preview: %s", text)
	}
	mustWriteLearningTest(t, filepath.Join(source, "reference", "sops.json"), manifest)
	if !reflect.DeepEqual(sourceBefore, doFastTree(t, source)) || !reflect.DeepEqual(targetBefore, doFastTree(t, target)) {
		t.Fatal("refused selection replay changed project state")
	}
	result, text, rc := selection("import", "qa-note", "--selection-sha256", token)
	if rc != 0 || result.Data["status"] != "candidate" {
		t.Fatalf("candidate import: %s", text)
	}
	ref := stringFromAny(result.Data["local_ref"])
	for i := 0; i < 2; i++ {
		got, text, rc := runTeamSOPTest(t, "learning", "show", "--ref", ref, "--project-root", target, "--format", "json")
		if rc != 0 || !strings.Contains(text, "four section") || !strings.Contains(text, "candidate") ||
			strings.Contains(text, "hidden in preview") || strings.Contains(text, "FixtureRestrictedTerm") {
			t.Fatalf("Learning owner did not show the selected candidate: %s", text)
		}
		if i == 0 {
			replay, text, rc := selection("import", "qa-note", "--selection-sha256", token)
			if rc != 0 || replay.Data["status"] != "already_recorded" {
				t.Fatalf("identical import would inflate observations: %s, %v", text, got.Data)
			}
		}
	}
	method, text, rc := selection("preview", "package-method")
	if rc != 0 || method.Data["kind"] != "playbook" {
		t.Fatalf("method preview: %s", text)
	}
	imported, text, rc := selection("import", "package-method", "--selection-sha256", stringFromAny(method.Data["selection_sha256"]))
	if rc != 0 || imported.Data["status"] != "proposed" || imported.Data["authorizes_execution"] != false ||
		imported.Data["requires_local_verification"] != true || len(imported.ShowArgv) == 0 {
		t.Fatalf("proposal import: %s", text)
	}
	methodID := stringFromAny(imported.Data["local_ref"])
	if _, text, rc := runTeamSOPTest(t, "playbook", "show", "--id", methodID, "--project-root", target, "--format", "json"); rc != 0 || !strings.Contains(text, "proposed") || strings.Contains(text, "\"status\":\"verified\"") {
		t.Fatalf("ordinary Playbook owner did not return an unverified proposal: %s", text)
	}
	if _, err := loadPlaybookDocument(target, methodID); !os.IsNotExist(err) {
		t.Fatalf("unexpected verified Playbook: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "no-execution.txt")); !os.IsNotExist(err) {
		t.Fatal("shared script executed without a DoSession")
	}
	if _, err := os.Stat(filepath.Join(target, ".specify", "do")); !os.IsNotExist(err) {
		t.Fatal("import created an execution session")
	}
	if _, text, rc := runTeamSOPTest(t, "learning", "show", "--ref", ref, "--project-root", source, "--format", "json"); rc == 0 || strings.Contains(text, "four section") {
		t.Fatalf("destination candidate appeared in the other project's owner store: %s", text)
	}
	if !reflect.DeepEqual(sourceBefore, doFastTree(t, source)) {
		t.Fatal("import mutated the shared source repository")
	}
}

func selectTeamSOPTest(t *testing.T, command, source, bundle, id, target string, extras ...string) (Envelope, string, int) {
	t.Helper()
	return runTeamSOPTest(t, append([]string{"sop", command, "--source-root", source, "--bundle", bundle,
		"--id", id, "--project-root", target, "--format", "json"}, extras...)...)
}

func TestTeamSOPRejectsRuntimeStateAndUnsafePaths(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	mustMkdirLearningTest(t, filepath.Join(source, ".specify"))
	mustMkdirLearningTest(t, filepath.Join(target, ".specify"))
	const basic = `{"schema_version":1,"records":{"qa-note":{"learning":{"type":"user_preference","summary":"Keep QA report concise","action":"Use the four required report sections"}}}}`
	mustWriteLearningTest(t, filepath.Join(source, ".specify", "shared.json"), basic)
	mustWriteLearningTest(t, filepath.Join(source, "shared.json"), basic)
	before := doFastTree(t, target)
	for _, path := range []string{"../shared.json", ".specify/shared.json", ".specify./shared.json", filepath.ToSlash(filepath.Join(source, "shared.json"))} {
		_, raw, rc := runTeamSOPTest(t, "sop", "preview", "--source-root", source, "--bundle", path, "--id", "qa-note", "--project-root", target, "--format", "json")
		if rc == 0 || strings.Contains(raw, "Keep QA") {
			t.Fatalf("unsafe path %q resolved: %s", path, raw)
		}
	}
	if os.Symlink(filepath.Join(source, "shared.json"), filepath.Join(source, "link.json")) == nil {
		_, raw, rc := runTeamSOPTest(t, "sop", "preview", "--source-root", source, "--bundle", "link.json", "--id", "qa-note", "--project-root", target, "--format", "json")
		if rc == 0 || strings.Contains(raw, "Keep QA") {
			t.Fatalf("linked bundle was accepted: %s", raw)
		}
	}
	t.Run("linked directory", func(t *testing.T) {
		outside := t.TempDir()
		mustWriteLearningTest(t, filepath.Join(outside, "shared.json"), basic)
		link := filepath.Join(source, "other")
		var err error
		if runtime.GOOS == "windows" {
			err = exec.Command("cmd.exe", "/c", "mklink", "/J", link, outside).Run()
		} else {
			err = os.Symlink(outside, link)
		}
		if err != nil {
			t.Skipf("cannot create linked directory fixture: %v", err)
		}
		for _, pair := range [][2]string{{source, "other/shared.json"}, {link, "shared.json"}} {
			_, raw, rc := selectTeamSOPTest(t, "preview", pair[0], pair[1], "qa-note", target)
			if rc == 0 || strings.Contains(raw, "Keep QA") {
				t.Fatalf("preview read via linked directory: %s", raw)
			}
		}
	})
	if !reflect.DeepEqual(before, doFastTree(t, target)) {
		t.Fatal("refused preview wrote destination state")
	}
}

func TestTeamSOPValidatesMethodOnlyInDestination(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	mustWriteLearningTest(t, filepath.Join(source, "build", "package.ps1"), "# fixture only\n")
	validate := func(method string) (Envelope, string, int) {
		t.Helper()
		mustWriteLearningTest(t, filepath.Join(source, "shared.json"), `{"schema_version":1,"records":{"pkg":{"playbook":`+method+`}}}`)
		return selectTeamSOPTest(t, "preview", source, "shared.json", "pkg", target)
	}
	before := doFastTree(t, target)
	if _, raw, rc := validate(teamSOPTestMethod); rc == 0 || !strings.Contains(raw, "sop_playbook_source_missing_or_nonregular_in_destination") {
		t.Fatalf("method resolved a source from the other repository: %s", raw)
	}
	for _, tt := range []struct{ name, method, cause string }{
		{"protected inputs", strings.Replace(teamSOPTestMethod, `"operation":`, `"external_inputs":{"official":{"environment":"FIXTURE_ENV_ONLY"}},"operation":`, 1), "sop_playbook_cannot_carry_protected_inputs"},
		{"verification receipt", strings.Replace(teamSOPTestMethod, `"operation":`, `"verification":{"status":"passed","private":"unused-private-value"},"operation":`, 1), "sop_playbook_requires_portable_definition_only"},
		{"source learning refs", strings.Replace(teamSOPTestMethod, `"learning_refs": []`, `"learning_refs": ["analysis.1"]`, 1), "sop_playbook_cannot_carry_protected_inputs"},
		{"machine path", strings.Replace(teamSOPTestMethod, `"-File", "build/package.ps1"`, `"-File", "build/package.ps1", "D:\\unused-private-value\\settings.h"`, 1), "sop_playbook_cannot_carry_machine_runtime_or_environment_paths"},
		{"drive-relative path", strings.Replace(teamSOPTestMethod, `"-File", "build/package.ps1"`, `"-File", "build/package.ps1", "D:unused-private-value.h"`, 1), "sop_playbook_cannot_carry_machine_runtime_or_environment_paths"},
		{"environment expansion", strings.Replace(teamSOPTestMethod, `"-File", "build/package.ps1"`, `"-File", "build/package.ps1", "$env:FIXTURE_ENV_ONLY"`, 1), "sop_playbook_cannot_carry_machine_runtime_or_environment_paths"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, raw, rc := validate(tt.method); rc == 0 || !strings.Contains(raw, tt.cause) ||
				strings.Contains(raw, "unused-private-value") || strings.Contains(raw, "FIXTURE_ENV_ONLY") {
				t.Fatalf("unsafe definition was accepted or exposed: %s", raw)
			}
		})
	}
	if !reflect.DeepEqual(before, doFastTree(t, target)) {
		t.Fatal("invalid preview created local state")
	}
	mustWriteLearningTest(t, filepath.Join(target, "build", "package.ps1"), "# fixture only\n")
	portable := strings.Replace(teamSOPTestMethod, `"operation":`, `"parameters":{"revision":{"kind":"string","required":true,"example":"r123","pattern":"^r(\\d+)$"}},"operation":`, 1)
	portable = strings.Replace(portable, `"-File", "build/package.ps1"`, `"-File", "build/package.ps1", "-Revision", "{{param:revision}}"`, 1)
	if env, raw, rc := validate(portable); rc != 0 || env.Data["requires_local_verification"] != true {
		t.Fatalf("existing PowerShell script with a portable typed arg was rejected: %s", raw)
	}
}

func TestTeamSOPMethodProposalKeepsCurrentBase(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	mustWriteLearningTest(t, filepath.Join(target, "build", "package.ps1"), "# fixture only\n")
	var original PlaybookDefinition
	if err := decodePlaybookJSON([]byte(teamSOPTestMethod), &original); err != nil {
		t.Fatal(err)
	}
	current := writePlaybookMetricsDocument(t, target, original, nil)
	changed := strings.Replace(teamSOPTestMethod, "Run the local package script and check its result", "Build the test package and review required outputs", 1)
	mustWriteLearningTest(t, filepath.Join(source, "shared.json"), `{"schema_version":1,"records":{"pkg":{"playbook":`+changed+`}}}`)
	preview, raw, rc := selectTeamSOPTest(t, "preview", source, "shared.json", "pkg", target)
	base, _ := preview.Data["current_method"].(map[string]any)
	if rc != 0 || base["base_digest"] != current.ContentDigest {
		t.Fatalf("preview did not identify the current local base: %s", raw)
	}
	token := stringFromAny(preview.Data["selection_sha256"])
	before := doFastTree(t, target)
	for _, flags := range [][]string{nil, {"--base-digest", strings.Repeat("0", 64)}} {
		_, raw, rc = selectTeamSOPTest(t, "import", source, "shared.json", "pkg", target,
			append([]string{"--selection-sha256", token}, flags...)...)
		if rc == 0 || !strings.Contains(raw, "method_conflict") {
			t.Fatalf("existing method was not CAS protected: %s", raw)
		}
	}
	if !reflect.DeepEqual(before, doFastTree(t, target)) {
		t.Fatal("a rejected CAS import wrote files")
	}
	imported, raw, rc := selectTeamSOPTest(t, "import", source, "shared.json", "pkg", target,
		"--selection-sha256", token, "--base-digest", current.ContentDigest)
	if rc != 0 || imported.Data["status"] != "proposed" {
		t.Fatalf("guarded change was not written as a proposal: %s", raw)
	}
	reloaded, err := loadPlaybookDocument(target, current.ID)
	if err != nil || !reflect.DeepEqual(current, reloaded) {
		t.Fatal("team SOP import altered the locally verified method")
	}
}

func TestTeamSOPRefusesProtectedBaseBeforeValidation(t *testing.T) {
	const envName = "SPECIFY_TEAM_SOP_TEST_PRIVATE"
	source, target := t.TempDir(), t.TempDir()
	mustWriteLearningTest(t, filepath.Join(target, "build", "package.ps1"), "# fixture only\n")
	mustWriteLearningTest(t, filepath.Join(source, "shared.json"), `{"schema_version":1,"records":{"pkg":{"playbook":`+teamSOPTestMethod+`}}}`)
	preview, raw, rc := selectTeamSOPTest(t, "preview", source, "shared.json", "pkg", target)
	if rc != 0 {
		t.Fatalf("ordinary method did not preview: %s", raw)
	}
	var definition PlaybookDefinition
	if err := decodePlaybookJSON([]byte(teamSOPTestMethod), &definition); err != nil {
		t.Fatal(err)
	}
	protected := playbookNormalizeDefinition(definition)
	protected.ExternalInputs = map[string]PlaybookExternalInput{"config": {Environment: envName}}
	protected.Steps[0].Argv = append(protected.Steps[0].Argv, "-Config", "{{external:config}}")
	t.Setenv(envName, "")
	document := writePlaybookMetricsDocument(t, target, protected, nil)
	file := filepath.Join(t.TempDir(), "separate-config-fixture.h")
	mustWriteLearningTest(t, file, "Run the local package script and check its result")
	t.Setenv(envName, file)
	// The private file contains a synthetic document fragment, so generic
	// validation detects it only if it has opened the protected file.
	if _, err := loadPlaybookDocument(target, document.ID); err == nil || !strings.Contains(err.Error(), "protected_input_private_payload_forbidden") {
		t.Fatalf("protected read sentinel did not guard this fixture: %v", err)
	}
	before := doFastTree(t, target)
	for _, command := range []string{"preview", "import"} {
		var extras []string
		if command == "import" {
			extras = []string{"--selection-sha256", stringFromAny(preview.Data["selection_sha256"])}
		}
		_, raw, rc := selectTeamSOPTest(t, command, source, "shared.json", "pkg", target, extras...)
		if rc == 0 || !strings.Contains(raw, "sop_destination_method_requires_protected_inputs") ||
			strings.Contains(raw, envName) || strings.Contains(raw, filepath.Base(file)) {
			t.Fatalf("SOP %s did not refuse the protected method without inspection: %s", command, raw)
		}
	}
	if !reflect.DeepEqual(before, doFastTree(t, target)) {
		t.Fatal("blocked protected-base lookup changed durable state")
	}
	if _, err := updatePlaybook(target, PlaybookUpdateRequest{Definition: definition, ChangeSummary: "Propose local method",
		ProposalOnly: true, unprotectedProposalOnly: true, BaseDigest: document.ContentDigest}); !errors.Is(err, errPlaybookProtectedLookup) {
		t.Fatalf("owner's locked read did not refuse the protected method: %v", err)
	}
}

func TestTeamSOPAdvertisesOperationsAndBundleSchema(t *testing.T) {
	for id, sideEffect := range map[string]string{"sop.preview": "read-only", "sop.import": "writes-destination-candidate-or-proposal"} {
		env, raw, rc := runTeamSOPTest(t, "api", "show", id, "--format", "json")
		capability, _ := env.Data["capability"].(map[string]any)
		if rc != 0 || capability["side_effect"] != sideEffect || capability["input_schema"] != "team-sop-bundle.v1" {
			t.Fatalf("SOP operation is not discoverable: %s", raw)
		}
	}
	env, raw, rc := runTeamSOPTest(t, "api", "schema", "team-sop-bundle.v1", "--format", "json")
	schema, _ := env.Data["schema"].(map[string]any)
	if rc != 0 || schema["title"] != "Reviewed team SOP bundle" || strings.Contains(raw, `"external_inputs":`) {
		t.Fatalf("SOP bundle schema is not discoverable or still advertises protected inputs: %s", raw)
	}
}
