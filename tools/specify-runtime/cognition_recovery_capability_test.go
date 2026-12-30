package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestCognitionRecoveryCapabilityNegotiatesExistingOwner(t *testing.T) {
	const capability = "cognition.closeout.recovery.v1"
	for _, args := range [][]string{
		{"api", "ensure", "--capabilities", capability, "--format", "json"},
		{"api", "show", capability, "--format", "json"},
		{"api", "pack", "--capabilities", capability, "--format", "json"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(args, &stdout, &stderr, "test"); code != 0 {
			t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, code, &stdout, &stderr)
		}
		payload := decodeJSONObject(t, stdout.Bytes())
		if payload["status"] != "ok" {
			t.Fatalf("%v returned %#v", args, payload)
		}
		if args[1] == "show" {
			item := requireObject(t, requireObject(t, payload, "data"), "capability")
			command, ok := item["command"].([]any)
			if !ok || len(command) != 3 || fmt.Sprint(command[0]) == "" || fmt.Sprint(command[1:]) != "[cognition closeout]" {
				t.Fatalf("semantic capability invented a command: %#v", item)
			}
			for _, phrase := range []string{"update lock", "same workflow owner and scope", "pending intent", "old ready receipt"} {
				if !strings.Contains(fmt.Sprint(item["input_contract"]), phrase) {
					t.Fatalf("recovery contract omits %q: %#v", phrase, item)
				}
			}
		}
	}
}

func TestCognitionPathRecoveryCapabilityNegotiatesExistingSurface(t *testing.T) {
	const capability = "cognition.closeout.path-recovery.v1"
	for _, args := range [][]string{
		{"api", "ensure", "--capabilities", capability, "--format", "json"},
		{"api", "show", capability, "--format", "json"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(args, &stdout, &stderr, "test"); code != 0 {
			t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, code, &stdout, &stderr)
		}
		if args[1] == "show" {
			payload := decodeJSONObject(t, stdout.Bytes())
			item := requireObject(t, requireObject(t, payload, "data"), "capability")
			if !strings.Contains(fmt.Sprint(item["command"]), "cognition closeout]") ||
				!strings.Contains(fmt.Sprint(item["input_contract"]), "provisional adoption") ||
				!strings.Contains(fmt.Sprint(item["output_contract"]), "closeout_queue") {
				t.Fatalf("path recovery points to an unsupported surface or omits its contract: %#v", item)
			}
		}
	}
}

func TestIssue178QuarantineCapabilityNegotiatesRealCommand(t *testing.T) {
	const capability = "cognition.closeout.quarantine"
	for _, args := range [][]string{
		{"api", "ensure", "--capabilities", capability, "--format", "json"},
		{"api", "show", capability, "--format", "json"},
		{"cognition", "closeout", "quarantine", "--help"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(args, &stdout, &stderr, "test"); code != 0 {
			t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, code, &stdout, &stderr)
		}
		payload := decodeJSONObject(t, stdout.Bytes())
		if payload["status"] != "ok" {
			t.Fatalf("unexpected %v result: %#v", args, payload)
		}
		if args[1] == "show" {
			item := requireObject(t, requireObject(t, payload, "data"), "capability")
			if !strings.Contains(fmt.Sprint(item["command"]), "cognition closeout quarantine]") || !strings.Contains(fmt.Sprint(item["usage"]), "--expected-digest") {
				t.Fatalf("quarantine capability omitted exact command: %#v", item)
			}
		}
	}
}
