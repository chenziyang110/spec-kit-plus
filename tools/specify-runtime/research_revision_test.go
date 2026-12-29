package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProactiveLaneRevisionRecovery(t *testing.T) {
	check := func(t *testing.T, root, statePath string, args ...string) {
		t.Helper()
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		before := optionalFileSHA256(statePath)
		env, code := runTestDesignWorkflowCommand(t, append(args, "--project-root", root, "--expected-revision", "999", "--format", "json"))
		if code != 10 || env.Status != "blocked" || env.Data["error_code"] != "revision-conflict" || env.Data["recovery_owner"] != "agent" ||
			env.Data["expected_revision"] != float64(999) || env.Data["actual_revision"] != float64(1) {
			t.Fatalf("stale %s: code=%d status=%s error=%v expected=%v actual=%v next=%v", args[0], code, env.Status, env.Data["error_code"], env.Data["expected_revision"], env.Data["actual_revision"], env.NextArgv)
		}
		for _, argv := range [][]string{env.ShowArgv, env.NextArgv} {
			if len(argv) < 3 || argv[1] != args[0] || argv[2] != "status" || hasFlag(argv, "--expected-revision") ||
				!sameFilesystemPath(optionValue(argv, "--project-root", ""), root) ||
				optionValue(argv, "--feature-dir", "") != optionValue(args, "--feature-dir", "") ||
				optionValue(argv, "--run-id", "") != optionValue(args, "--run-id", "") {
				t.Fatalf("expected read-only status for original target; got %v", argv)
			}
		}
		current, code := runTestDesignWorkflowCommand(t, env.NextArgv[1:])
		if code != 0 || current.Data["revision"] != float64(1) || before == "" || optionalFileSHA256(statePath) != before {
			t.Fatalf("recovery must inspect the unchanged state: %d %s revision=%v", code, current.Summary, current.Data["revision"])
		}
	}
	checkRequired := func(t *testing.T, statePath string, args ...string) {
		t.Helper()
		before := optionalFileSHA256(statePath)
		for _, extra := range [][]string{nil, {"--expected-revision", " "}} {
			env, code := runTestDesignWorkflowCommand(t, append(args, extra...))
			if code != 10 || env.Data["error_code"] != "invalid-expected-revision" || env.Data["recovery_owner"] != "agent" ||
				len(env.NextArgv) < 3 || env.NextArgv[1] != args[0] || env.NextArgv[2] != "status" || optionalFileSHA256(statePath) != before {
				t.Errorf("%s init must not overwrite existing state on missing or blank revision: code=%d error=%v next=%v", args[0], code, env.Data["error_code"], env.NextArgv)
			}
		}
	}
	t.Run("deep-research", func(t *testing.T) {
		f := newDeepResearchFixture(t, "required")
		requireDeepResearchOK(t, f.projectRoot, []string{"deep-research", "init", "--feature-dir", f.featureRel, "--mode", "repo-only", "--leader-id", "leader"})
		check(t, f.projectRoot, filepath.Join(f.featureDir, "research", "state.json"), "deep-research", "track-lease", "--feature-dir", f.featureRel, "--worker-id", "worker")
		checkRequired(t, filepath.Join(f.featureDir, "research", "state.json"), "deep-research", "init", "--project-root", f.projectRoot, "--feature-dir", f.featureRel, "--mode", "repo-only", "--leader-id", "leader")
	})
	t.Run("test-design", func(t *testing.T) {
		root := t.TempDir()
		if err := seedTestDesignScaffoldTemplates(root); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Project\n"), 0644); err != nil {
			t.Fatal(err)
		}
		input := `{"query":"Build a project test baseline","source_refs":["README.md"],"included_paths":["."],"excluded_paths":["vendor"],"risk_dimensions":["functional","security","operations"]}`
		requireTestDesignOK(t, []string{"test-design", "init", "--project-root", root, "--scope", "project", "--mode", "project-baseline", "--leader-id", "leader", "--input-json", input, "--format", "json"})
		check(t, root, filepath.Join(root, ".specify", "test-design", "test-state.json"), "test-design", "universe-build")
		checkRequired(t, filepath.Join(root, ".specify", "test-design", "test-state.json"), "test-design", "init", "--project-root", root, "--scope", "project", "--mode", "incremental-update", "--leader-id", "leader", "--input-json", input)
	})
	t.Run("e2e", func(t *testing.T) {
		root := e2eTestInit(t, "execution")
		check(t, root, filepath.Join(root, ".planning", "e2e", "run-1", "state.json"), "e2e", "task-start", "--run-id", "run-1", "--task-id", "S1", "--worker-id", "worker", "--view", "compact")
	})
}
