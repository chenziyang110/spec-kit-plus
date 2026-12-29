package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIssue174CloseoutPlanUsesResolvedProjectRootForBinding(t *testing.T) {
	root, scope, _ := r3BindingFixture(t, "fast")
	other := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(other); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	var stdout, stderr bytes.Buffer
	// Go's flag parser accepts equals syntax and the last occurrence wins.
	// Binding selection must use the same root as the successful plan.
	code := Run([]string{
		"cognition", "closeout-plan", "--workflow", "sp-fast",
		"--scope-dir", scope, "--changed-path", "src/app.go",
		"--project-root", other, "--project-root=" + root, "--format", "json",
	}, &stdout, &stderr, "test")
	if code != 0 {
		t.Fatalf("closeout-plan failed: code=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var envelope Envelope
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("decode closeout-plan: %v: %s", err, stdout.String())
	}
	if envelope.Data["binding_status"] != "ready_to_begin_before_verification" {
		t.Fatalf("binding did not select exact plan project: %s", stdout.String())
	}
	for _, field := range []string{"apply_argv", "binding_begin_argv"} {
		argv := stringSliceValue(t, envelope.Data[field])
		if got := optionValue(argv, "--project-root", ""); got != root {
			t.Fatalf("%s selected root %q, expected %q: %#v", field, got, root, argv)
		}
	}
}

func TestIssue174RuntimeArgvSelectsCrossProjectRuntime(t *testing.T) {
	current, target, unavailable := t.TempDir(), t.TempDir(), t.TempDir()
	missing := t.TempDir()
	name := "specify-runtime"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	fixedRuntime := func(root string) string {
		t.Helper()
		path := filepath.Join(root, ".specify", "bin", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture runtime"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	_ = fixedRuntime(current)
	targetRuntime := fixedRuntime(target)
	if err := os.MkdirAll(filepath.Join(unavailable, ".specify", "bin", name), 0o755); err != nil {
		t.Fatal(err)
	}
	withCwd(t, current)

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		t.Fatal(err)
	}
	sameProjectRuntime := projectLocalRuntimeInvocation(current, executable)
	env := NewEnvelope("ok", "cross-project plan")
	env.NextArgv = []string{"specify-runtime", "cognition", "closeout-plan", "--project-root", target}
	env.ShowArgv = []string{"specify-runtime", "cognition", "closeout-plan", "--project-root", unavailable}
	env.Data["apply_argv"] = []any{"specify-runtime", "cognition", "closeout", "apply", "--project-root", target}
	env.Data["current_argv"] = []string{"specify-runtime", "cognition", "closeout-plan", "--project-root", current}
	env.Data["unscoped_argv"] = []string{"specify-runtime", "cognition", "update"}
	env.Data["missing_argv"] = []string{"specify-runtime", "cognition", "closeout-plan", "--project-root", missing}

	symlinkRoot := t.TempDir()
	symlinkPath := filepath.Join(symlinkRoot, ".specify", "bin", name)
	if err := os.MkdirAll(filepath.Dir(symlinkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetRuntime, symlinkPath); err == nil {
		env.Data["symlink_argv"] = []string{"specify-runtime", "cognition", "closeout-plan", "--project-root", symlinkRoot}
	} else {
		t.Logf("symlink fixture unavailable: %v", err)
	}
	bindEnvelopeRuntimeArgv(&env)
	for label, check := range map[string]struct{ got, want string }{
		"next":     {env.NextArgv[0], targetRuntime},
		"show":     {env.ShowArgv[0], executable},
		"nested":   {env.Data["apply_argv"].([]any)[0].(string), targetRuntime},
		"same":     {env.Data["current_argv"].([]string)[0], sameProjectRuntime},
		"unscoped": {env.Data["unscoped_argv"].([]string)[0], sameProjectRuntime},
		"missing":  {env.Data["missing_argv"].([]string)[0], executable},
	} {
		if check.got != check.want {
			t.Errorf("%s argv runtime = %q, want %q", label, check.got, check.want)
		}
	}
	if argv, ok := env.Data["symlink_argv"].([]string); ok && argv[0] != executable {
		t.Errorf("symlink argv runtime = %q, want process executable %q", argv[0], executable)
	}
}
