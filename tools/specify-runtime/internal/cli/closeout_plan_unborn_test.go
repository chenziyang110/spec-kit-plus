package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/closeout"
)

func readExplicitCloseoutPlan(t *testing.T, args ...string) closeout.Payload {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Run(append([]string{"closeout-plan", "--workflow", "implement", "--scope-dir", ".specify/features/001-unborn"}, args...), &stdout, &stderr, "test"); code != 0 {
		t.Fatalf("closeout-plan code=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var plan closeout.Payload
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
		t.Fatalf("decode closeout plan: %v: %s", err, stdout.String())
	}
	return plan
}

func writeUnbornTestFiles(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		file := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func assertUnbornTestHEAD(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "HEAD")
	cmd.Dir = root
	if data, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected unborn HEAD, git resolved %s", data)
	}
}

func TestIssue174ExplicitCloseoutPlanUnbornHEAD(t *testing.T) {
	root := initEmptyCLIRuntime(t)
	runGit(t, root, "init", "-q")
	writeUnbornTestFiles(t, root, "src/staged.go", "src/untracked.go", "src/unrelated.go")
	runGit(t, root, "add", "src/staged.go")
	assertUnbornTestHEAD(t, root)

	plan := readExplicitCloseoutPlan(t, "--scope-mode", "explicit", "--changed-path", "src/staged.go", "--changed-path", "src/untracked.go")
	wantPaths := []string{"src/staged.go", "src/untracked.go"}
	if plan.Status != "ok" || plan.PayloadDraft == nil || !reflect.DeepEqual(plan.PayloadDraft.ChangedPaths, wantPaths) {
		t.Fatalf("expected explicit plan for only %v, got %#v", wantPaths, plan)
	}
	if len(plan.Changes) != 2 || !plan.Changes[0].Tracked || plan.Changes[1].Tracked {
		t.Fatalf("expected staged and untracked changes only, got %#v", plan.Changes)
	}
	assertUnbornTestHEAD(t, root)

	broad := readExplicitCloseoutPlan(t, "--scope-mode", "repository_diff")
	if broad.Status != "blocked" || len(broad.ApplyArgv) != 0 {
		t.Fatalf("repository diff on unborn HEAD must remain blocked, got %#v", broad)
	}
}

func TestIssue174ExplicitCloseoutPlanMissingOrCorruptGit(t *testing.T) {
	for _, broken := range []string{"missing git", "malformed branch ref", "missing commit object"} {
		t.Run(broken, func(t *testing.T) {
			root := initEmptyCLIRuntime(t)
			writeUnbornTestFiles(t, root, "src/app.go")
			if broken != "missing git" {
				runGit(t, root, "init", "-q")
				// Force a known, valid branch ref name so this test is independent of init.defaultBranch.
				runGit(t, root, "symbolic-ref", "HEAD", "refs/heads/broken")
				branch := filepath.Join(root, ".git", "refs", "heads", "broken")
				value := "malformed\n"
				if broken == "missing commit object" {
					value = strings.Repeat("1", 40) + "\n"
				}
				if err := os.WriteFile(branch, []byte(value), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			plan := readExplicitCloseoutPlan(t, "--changed-path", "src/app.go")
			if plan.Status != "blocked" || len(plan.ApplyArgv) != 0 || !strings.Contains(strings.Join(plan.Errors, "\n"), "git repository unavailable") {
				t.Fatalf("broken git must not be treated as unborn: %#v", plan)
			}
		})
	}
}

func TestIssue174CloseoutPlanProjectRoot(t *testing.T) {
	root := setupReadyMinimalCLIRuntime(t)
	initCLIGit(t, root)
	other := t.TempDir()
	if err := os.Chdir(other); err != nil {
		t.Fatal(err)
	}

	plan := readExplicitCloseoutPlan(t, "--project-root", root, "--changed-path", "src/app.go")
	if plan.Status != "ok" || !reflect.DeepEqual(plan.KnownPaths, []string{"src/app.go"}) {
		t.Fatalf("expected plan from specified project (not CWD), got %#v", plan)
	}
	if n := len(plan.ApplyArgv); n < 2 || !reflect.DeepEqual(plan.ApplyArgv[n-2:], []string{"--project-root", root}) {
		t.Fatalf("apply_argv must retain named project root, got %v", plan.ApplyArgv)
	}

	delta := readExplicitCloseoutPlan(t, "--project-root", root, "--changed-path", "src/app.go", "--delta-session", "D-issue174")
	for _, argv := range [][]string{delta.ApplyArgv, delta.RegistrationApplyArgv} {
		if n := len(argv); n < 2 || !reflect.DeepEqual(argv[n-2:], []string{"--project-root", root}) {
			t.Fatalf("delta apply argv must retain named project root, got %v", argv)
		}
	}
}
