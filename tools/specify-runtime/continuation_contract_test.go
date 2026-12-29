package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProactiveDiscussionRefreshKeepsSelectedProject(t *testing.T) {
	base := proactiveTempDir(t)
	caller, target := filepath.Join(base, "caller"), filepath.Join(base, "other project")
	for _, root := range []string{caller, target} {
		name := "specify-runtime"
		if filepath.Separator == '\\' {
			name += ".exe"
		}
		writeTextFile(t, filepath.Join(root, ".specify", "bin", name), "launcher fixture")
		env := runScriptDomainEnvelope(t, runDiscussion, []string{"init", "primary", filepath.Base(root), "--project-root", root})
		if env.Status != "ok" {
			t.Fatal(env)
		}
	}
	proactiveChdir(t, caller)
	state := filepath.Join(target, ".specify", "discussions", "primary", "discussion-state.json")
	before := optionalFileSHA256(state)
	for _, command := range []string{"checkpoint", "write-handoff", "read-material"} {
		args := []string{command, "primary", "--project-root", filepath.Join("..", filepath.Base(target)), "--expected-state-sha256", strings.Repeat("0", 64)}
		if command == "read-material" {
			args = append(args, "--material-id", "MAT-001", "--unit-id", "UNIT-001")
		} else {
			args = append(args, "--input-json", `{"summary":"pending"}`)
		}
		env := runScriptDomainEnvelope(t, runDiscussion, args)
		argv := env.NextArgv
		if env.Status != "blocked" || env.Data["recovery_owner"] != "agent" || len(argv) < 3 ||
			argv[0] != fixedProjectRuntime(target) || argv[2] != "resolve" || optionValue(argv, "--project-root", "") != target {
			t.Errorf("%s did not bind recovery to the requested project: %#v", command, env)
			continue
		}
		fresh := runScriptDomainEnvelope(t, runDiscussion, argv[2:])
		if fresh.Status != "ok" || mapValue(fresh.Data["binding"])["topic"] != filepath.Base(target) || before == "" || before != optionalFileSHA256(state) {
			t.Fatalf("wrong discussion or recovery changed state: %#v", fresh)
		}
	}
	for _, closeArgs := range [][]string{{"close", "primary", "--status", "completed"}, {"archive", "primary"}} {
		if env := runScriptDomainEnvelope(t, runDiscussion, append(closeArgs, "--project-root", target)); env.Status != "ok" {
			t.Fatal(env)
		}
		env := runScriptDomainEnvelope(t, runDiscussion, []string{"read-material", "primary", "--project-root", target, "--expected-state-sha256", before, "--material-id", "MAT-001", "--unit-id", "UNIT-001"})
		if env.Status != "blocked" || len(env.NextArgv) < 3 || env.NextArgv[2] != "status" {
			t.Fatalf("closed discussion advertised continuation: %#v", env)
		}
		fresh := runScriptDomainEnvelope(t, runDiscussion, env.NextArgv[2:])
		if fresh.Status != "ok" || mapValue(fresh.Data["binding"])["state_sha256"] != env.Data["actual_digest"] {
			t.Fatalf("could not inspect closed discussion: %#v", fresh)
		}
	}
}

func TestProactiveWorkflowMissingArtifactsSurviveStageGate(t *testing.T) {
	root := proactiveTempDir(t)
	ref := ".specify/features/023-list-missing"
	mustMkdir(t, filepath.Join(root, filepath.FromSlash(ref)))
	if code, result := proactiveRun(t, []string{"workflow", "enter", "--feature-dir", ref, "--project-root", root}); code != 0 {
		t.Fatal(result)
	}
	code, reply := proactiveRun(t, []string{"workflow", "complete-stage", "--feature-dir", ref, "--expected-revision", "1", "--project-root", root})
	data := requireObject(t, reply, "data")
	want := []string{ref + "/spec-contract.json", ref + "/spec.md", ref + "/workflow-state.md"}
	recheck := anyStringSlice(data["recheck_argv"])
	if code != 10 || !slices.Equal(anyStringSlice(data["missing"]), want) || data["validated_path"] != want[0] ||
		data["recovery_owner"] != "agent" || len(recheck) < 3 || recheck[2] != "validate-artifacts" {
		t.Fatalf("gate hid missing files: %#v", reply)
	}
	writeHookArtifactFixture(t, root, ref, "spec.md", "# Feature Specification\n\n## Requirements\n\n- FR-001: Runtime gate.\n")
	writeHookArtifactFixture(t, root, ref, "spec-contract.json", validLightSpecContract+"\n")
	writeHookArtifactFixture(t, root, ref, "workflow-state.md", "# Workflow State\n")
	if code, fresh := proactiveRun(t, recheck[1:]); code != 0 {
		t.Fatal(fresh)
	}
	assertWorkflowRevision(t, NewWorkflowService(root), ref, 1, "active")
}

func TestProactiveProjectionConflictCanInspectExistingArtifact(t *testing.T) {
	root := proactiveTempDir(t)
	ref := ".specify/test-design/projections/check.json"
	path := filepath.Join(root, filepath.FromSlash(ref))
	writeTextFile(t, path, `{"consumer":"quick"}`)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.Repeat("0", 64)
	env, exit := runTestDesignWorkflowCommand(t, []string{"test-design", "projection-verify", "--project-root", root, "--projection-ref", ref, "--expected-sha256", expected, "--format", "json"})
	if exit != 10 || env.Data["expected_digest"] != expected || env.Data["actual_digest"] != fileContentSHA256(before) || env.Data["projection_ref"] != ref ||
		env.Data["error_code"] != "digest-conflict" || len(env.NextArgv) < 3 || env.NextArgv[2] != "show" {
		t.Fatalf("projection digest failure did not offer a safe check: %#v", env)
	}
	code, fresh := proactiveRun(t, env.NextArgv[1:])
	if code != 0 || requireObject(t, fresh, "data")["sha256"] != fileContentSHA256(before) || optionalFileSHA256(path) != fileContentSHA256(before) {
		t.Fatalf("wrong projection or unexpected mutation: %#v", fresh)
	}
}
