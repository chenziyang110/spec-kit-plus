package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProactiveScopedRegistrationPowerShellBOM(t *testing.T) {
	fixture := r4ScopedRegistrationFixture(t)
	request := r4ScopedRegistrationRequest(t, fixture)
	raw := r4ScopedRegistrationJSON(t, request)
	code, env := r4RunScopedRegisterWithStdin(t, fixture.root, append([]byte("\ufeff"), raw...))
	if code != 0 || env.Status != "ok" {
		t.Fatalf("BOM blocked otherwise valid registered scope: %d %+v", code, env)
	}
}

func TestProactiveScopedRegistrationBoundedProjectJSON(t *testing.T) {
	root := t.TempDir()
	payload := "{\"value\":\"embedded \ufeff remains\"}"
	if err := os.WriteFile(filepath.Join(root, "payload.json"), []byte("\ufeff"+payload), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("file and inline normalize BOM", func(t *testing.T) {
		for _, input := range []string{"@payload.json", "\ufeff" + payload} {
			raw, err := readScopedRegistrationInput(root, input)
			if err != nil || string(raw) != payload {
				t.Fatalf("JSON %q err=%v", raw, err)
			}
		}
	})
	t.Run("file bound", func(t *testing.T) {
		f, err := os.Create(filepath.Join(root, "oversized.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(maxAgentJSONInputBytes + 1); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		if _, err := readScopedRegistrationInput(root, "@oversized.json"); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("oversized scoped JSON admitted: %v", err)
		}
	})
}
