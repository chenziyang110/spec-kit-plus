package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoIssue157CommandIdentitySeparatesBuildContracts(t *testing.T) {
	root, input := doCommandFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	prepare := func(request doStartInput) PlaybookDefinition {
		t.Helper()
		out, err := doPrepare(root, request)
		if err != nil {
			t.Fatal(err)
		}
		return out["start_input"].(doStartInput).Definition
	}
	first := prepare(input)
	reworded := input
	reworded.Goal = "Run the same package request"
	if playbookID(first) != playbookID(prepare(reworded)) {
		t.Fatal("wording changed the compact method's identity")
	}
	variant := *input.Command
	variant.Argv = append([]string{}, variant.Argv...)
	variant.Argv[len(variant.Argv)-1] = "r400"
	input.Command = &variant
	second := prepare(input)
	if playbookID(first) == playbookID(second) {
		t.Fatal("different build argv collided with the first method")
	}
	variant.Checks = []doCommandCheck{{Kind: "file", ResultPath: "out/other.exe"}}
	if playbookID(second) == playbookID(prepare(input)) {
		t.Fatal("different acceptance output collided with the first method")
	}
}

func TestDoIssue157WindowsSourceAliasesHaveOneKey(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows case-insensitive path fixture")
	}
	root, input := doCommandFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	script := "packets/Build-WebInstaller.ps1"
	alias := strings.ToLower(script)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(alias))); err != nil {
		t.Skip("fixture filesystem resolves paths case sensitively")
	}
	input.SourceFiles = []string{alias}
	command := *input.Command
	command.SourceWrites = []string{alias}
	input.Command, input.WriteScope = &command, []string{alias}
	out, err := doPrepare(root, input)
	if err != nil {
		t.Fatal(err)
	}
	session, err := doStart(root, out["start_input"].(doStartInput))
	if err != nil {
		t.Fatal(err)
	}
	if len(session.InitialSources) != 1 || session.InitialSources[script] == "" {
		t.Fatalf("wanted one canonical source map key, got %v", session.InitialSources)
	}
	disk, err := playbookSourceFingerprint(root, session.Definition)
	if err != nil || len(disk) != 1 || !playbookSameSourceFingerprint(disk, map[string]string{alias: disk[script]}) {
		t.Fatalf("verified source should recognize its legacy single spelling: %v %v", disk, err)
	}
}

func TestDoIssue157ReusesExactContractAndReportsExplicitVariantConflict(t *testing.T) {
	root, input := doCommandFixture(t)
	mustMkdirLearningTest(t, filepath.Join(root, ".specify"))
	input.Command.Target, input.Command.Variant = "desktop", "qa"
	data, err := doPrepare(root, input)
	if err != nil {
		t.Fatal(err)
	}
	initial := data["start_input"].(doStartInput)
	if initial.Definition.Target != "desktop" || initial.Definition.Variant != "qa" {
		t.Fatalf("explicit profile was not kept: %+v", initial.Definition)
	}
	method := writePlaybookMetricsDocument(t, root, initial.Definition, nil)
	before := doFastTree(t, root)
	input.Goal = "Build the same local package again"
	data, err = doPrepare(root, input)
	if err != nil {
		t.Fatal(err)
	}
	reused := data["start_input"].(doStartInput)
	if reused.MethodBinding == nil || reused.MethodBinding.ID != method.ID || reused.MethodBinding.Revision != method.Revision ||
		reused.MethodBinding.ContentDigest != method.ContentDigest || reused.Definition.Goal != method.Definition.Goal {
		t.Fatalf("prepare did not pin the existing exact contract: %+v", reused.MethodBinding)
	}
	input.Command.Argv[len(input.Command.Argv)-1] = "r377"
	_, err = doPrepare(root, input)
	if err == nil {
		t.Fatal("a changed command with the same explicit profile ran past prepare")
	}
	env := doErrorEnvelope(err, "")
	conflict, _ := env.Data["method_conflict"].(map[string]any)
	if conflict["id"] != method.ID || conflict["current_revision"] != method.Revision || conflict["base_digest"] != method.ContentDigest ||
		!equalStringSlices(env.ShowArgv, playbookShowArgv(method.ID, "summary", 0, "")) {
		t.Fatalf("missing revision or incorrect session recovery: %+v", env)
	}
	doPrepareValidationUnchanged(t, root, before)
}
