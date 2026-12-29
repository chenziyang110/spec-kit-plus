package main

import (
	"bytes"
	"slices"
	"testing"
)

func checkDigestRefresh(t *testing.T, env Envelope, domain, action, digest string) map[string]any {
	t.Helper()
	argv := env.NextArgv
	if env.Status != "blocked" || env.Data["error_code"] != "digest-conflict" || env.Data["actual_digest"] != digest ||
		len(argv) < 3 || !slices.Equal(argv, env.ShowArgv) || argv[1] != domain || argv[2] != action {
		t.Fatalf("missing safe digest refresh: %#v", env)
	}
	code, reply := proactiveRun(t, argv[1:])
	if code != 0 {
		t.Fatalf("cannot refresh %s: %#v", domain, reply)
	}
	return requireObject(t, reply, "data")
}

func TestProactiveEntryRevisionDoesNotInventWorkflow(t *testing.T) {
	root, _, ref := newWorkflowFeature(t, "014-entry-revision")
	args := []string{"workflow", "enter", "--feature-dir", ref, "--expected-revision", "2", "--project-root", root, "--format", "json"}
	code, absent := proactiveRun(t, args)
	if code != 10 || len(anyStringSlice(absent["next_argv"])) != 0 || len(anyStringSlice(absent["show_argv"])) != 0 ||
		requireObject(t, absent, "data")["required_expected_revision"] != float64(0) {
		t.Fatalf("entry must explain the zero precondition, not show a missing workflow: %#v", absent)
	}
	if created := runWorkflowCLI(t, root, "ensure", "--feature-dir", ref); requireObject(t, created, "data")["ensure_state"] != "created" {
		t.Fatal(created)
	}
	code, present := proactiveRun(t, args)
	if code != 10 || requireObject(t, present, "data")["actual_revision"] != float64(1) || len(anyStringSlice(present["next_argv"])) == 0 {
		t.Fatalf("entry must report the actual existing revision: %#v", present)
	}
}

func TestProactiveWorkflowRevisionRefresh(t *testing.T) {
	root := proactiveTempDir(t)
	_, ref := proactiveWorkflowTasks(t, root, 5, "active")
	before := readWorkflowBytes(t, root, ref)
	code, reply := proactiveRun(t, []string{"workflow", "complete-stage", "--project-root", root, "--feature-dir", ref, "--expected-revision", "4", "--format", "json"})
	data := requireObject(t, reply, "data")
	argv := anyStringSlice(reply["next_argv"])
	if code != 10 || data["error_code"] != "revision-conflict" || data["expected_revision"] != float64(4) || data["actual_revision"] != float64(5) ||
		len(argv) < 3 || !slices.Equal(argv, anyStringSlice(reply["show_argv"])) || argv[1] != "workflow" || argv[2] != "show" {
		t.Fatalf("stale write must only offer a read of the original workflow: %v", reply)
	}
	code, fresh := proactiveRun(t, argv[1:])
	if code != 0 || requireObject(t, fresh, "data")["revision"] != float64(5) || !bytes.Equal(before, readWorkflowBytes(t, root, ref)) {
		t.Fatal("stale request or refresh changed workflow state")
	}
}

func TestProactiveWorkRevisionRefresh(t *testing.T) {
	root := initCoordinationCLIRepository(t)
	id := "work-revision-refresh"
	code, response := invokeCoordinationCLI(t, "work", "begin", "--work-id", id, "--project-root", root, "--summary", "Refresh", "--agent-id", "leader", "--adapter-id", "codex", "--format", "json")
	if code != 0 {
		t.Fatal(response)
	}
	code, response = invokeCoordinationCLI(t, "work", "checkpoint", id, "--project-root", root, "--expected-revision", "2", "--fence", "1", "--format", "json")
	data := requireObject(t, response, "data")
	argv := anyStringSlice(response["next_argv"])
	if code != 10 || !slices.Equal(argv, anyStringSlice(response["show_argv"])) || len(argv) < 4 ||
		!slices.Equal(argv[1:4], []string{"work", "show", id}) || data["expected_revision"] != float64(2) || data["actual_revision"] != float64(1) {
		t.Fatalf("wrong Work recovery: %#v", response)
	}
	code, fresh := invokeCoordinationCLI(t, argv[1:]...)
	if code != 0 || requireObject(t, requireObject(t, fresh, "data"), "work")["revision"] != float64(1) {
		t.Fatal(fresh)
	}
}

func TestProactiveExecutionRevisionRefresh(t *testing.T) {
	root := initCoordinationCLIRepository(t)
	id := "activity-revision-refresh"
	announced := announceExecutionCLI(t, root, id, "quick", "refresh", "", []string{"src/refresh"}, nil)
	code, response := invokeCoordinationCLI(t, "execution", "checkpoint", id, "--project-root", root, "--expected-revision", "99", "--fence", executionJSONNumberString(announced["fence"]), "--phase", "selected", "--next-action", "claim selected task", "--lease-seconds", "1900", "--format", "json")
	data := requireObject(t, response, "data")
	argv := anyStringSlice(response["next_argv"])
	if code != 10 || !slices.Equal(argv, anyStringSlice(response["show_argv"])) || len(argv) < 4 ||
		!slices.Equal(argv[1:4], []string{"execution", "show", id}) || data["expected_revision"] != float64(99) || data["actual_revision"] != announced["work_revision"] {
		t.Fatalf("wrong execution recovery: %#v", response)
	}
	code, fresh := invokeCoordinationCLI(t, argv[1:]...)
	if code != 0 || requireObject(t, requireObject(t, fresh, "data"), "execution_activity")["work_revision"] != announced["work_revision"] {
		t.Fatal(fresh)
	}
}
