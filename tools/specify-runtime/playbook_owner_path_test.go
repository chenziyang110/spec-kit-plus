package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func playbookOwnerScriptFixture(t *testing.T, owner string) (string, doStartInput) {
	t.Helper()
	root, input := doFixture(t)
	input.Definition.Owner = owner
	filename := filepath.Join(root, filepath.FromSlash(owner))
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte("Write-Output 'fixture'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, input
}

func TestDoPrepareRecognizesLiveScriptOwnerPath(t *testing.T) {
	const owner = "packets/Build-WebInstaller.ps1"
	root, input := playbookOwnerScriptFixture(t, owner)
	if redactLearningText(owner).text == owner {
		t.Fatal("fixture no longer exercises the unchanged generic entropy detector")
	}
	before := doFastTree(t, root)
	if _, err := doPrepare(root, input); err != nil {
		t.Fatalf("public live script owner rejected: %v", err)
	}
	doPrepareValidationUnchanged(t, root, before)
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(owner))); err != nil {
		t.Fatal(err)
	}
	if _, err := doPrepare(root, input); err == nil {
		t.Fatal("missing owner script retained a live-path entropy exception")
	}
}

func TestDoPrepareScriptOwnerPreservesCredentialAndPolicyRules(t *testing.T) {
	for _, test := range []struct {
		name   string
		owner  string
		policy string
	}{
		{"credential", "packets/ghp_AbcDef1234567890InjectedCredential.ps1", ""},
		{"sensitive_term", "packets/Build-WebInstaller.ps1", `{"project_learning":{"detectors":{"sensitive_terms":["Build-WebInstaller"]}}}`},
		{"secret_prefix", "packets/Build-WebInstaller.ps1", `{"project_learning":{"detectors":{"secret_prefixes":["Build-Web"]}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, input := playbookOwnerScriptFixture(t, test.owner)
			if test.policy != "" {
				mustWriteLearningTest(t, filepath.Join(root, ".specify", "config.json"), test.policy)
			}
			_, err := doPrepare(root, input)
			if err == nil || !strings.Contains(err.Error(), "pointer=/owner") {
				t.Fatalf("owner path bypassed credential/policy validation: %v", err)
			}
			if strings.Contains(err.Error(), test.owner) {
				t.Fatal("owner rejection exposed the input value")
			}
		})
	}
}

func TestPlaybookActionErrorsKeepExactFieldPointers(t *testing.T) {
	for _, test := range []struct {
		name       string
		mutate     func(*PlaybookDefinition)
		directPath string
		publicPath string
		keyword    string
		private    string
	}{
		{"step_cwd", func(def *PlaybookDefinition) { def.Steps[0].Cwd = "../outside" }, "/definition/steps/0/cwd", "/definition/steps/0/cwd", "format", "../outside"},
		{"check_cwd", func(def *PlaybookDefinition) { def.Checks[0].Cwd = "../outside" }, "/definition/checks/0/cwd", "/definition/checks/0/cwd", "format", "../outside"},
		{"credential_argv", func(def *PlaybookDefinition) { def.Steps[0].Argv = []string{"tool", "--token", "literal-value"} }, "/steps/0/argv/1", "/definition/steps/0/argv/1", "semantic", "literal-value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, input := doFixture(t)
			// The direct Go fixture omits empty required arrays. Normalize
			// those before testing the public request, then introduce only
			// the invalid action field under test.
			input.Definition = playbookNormalizeDefinition(input.Definition)
			test.mutate(&input.Definition)
			before := doFastTree(t, root)
			_, err := doPrepare(root, input)
			if err == nil || !strings.Contains(err.Error(), "pointer="+test.directPath) {
				t.Fatalf("missing exact action-field pointer %s: %v", test.directPath, err)
			}
			if strings.Count(err.Error(), "pointer=") != 1 || strings.Contains(err.Error(), test.private) {
				t.Fatalf("ambiguous or unsafe action error: %v", err)
			}
			// The structural diagnostics name the public definition already.
			// Preserve lower-level semantic paths and verify the CLI adds
			// exactly one definition prefix to its machine-readable issue.
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			code, env, output := doPrepareValidationStdin(t, root, raw)
			issues, ok := env.Data["validation_errors"].([]any)
			if code != 10 || env.Status != "blocked" || !ok || len(issues) != 1 {
				t.Fatalf("expected one blocked public field diagnostic: %d %s", code, output)
			}
			issue, _ := issues[0].(map[string]any)
			if issue["instance_path"] != test.publicPath || issue["keyword"] != test.keyword {
				t.Fatalf("wrong public field diagnostic: %+v", issue)
			}
			if bytes.Contains(output, []byte(test.private)) || len(env.ShowArgv) != 0 || env.Data["start_input"] != nil {
				t.Fatal("prepare disclosed input or invented a session")
			}
			doPrepareValidationUnchanged(t, root, before)
		})
	}
}
