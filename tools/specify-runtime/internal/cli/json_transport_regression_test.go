package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Runtime-owned semantic input commands must share the same Windows JSON
// transport as mutation commands; PowerShell input often includes a BOM.
func TestProactiveSemanticIntakeJSONTransport(t *testing.T) {
	setupReadyMinimalCLIRuntime(t)
	payload := `{"version":1,"raw_request":"Find application entrypoint","agent_facets":{"goal":{"required":["find application entrypoint"]},"surface":{"required":["application entrypoint"]},"behavior":{"required":[]},"context":{"required":[]},"constraint":{"required":[]}},"options":{"max_candidates":4,"include_contrast":true,"include_rejected":true}}`
	for _, mode := range []string{"inline-bom", "implicit-stdin-bom", "explicit-stdin-bom"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"semantic-intake", "--format", "json"}
			if mode == "inline-bom" {
				args = append(args, "--input-json", "\ufeff"+payload)
			} else {
				if mode == "explicit-stdin-bom" {
					args = append(args, "--input-json", "-")
				}
				path := filepath.Join(t.TempDir(), "stdin.json")
				if err := os.WriteFile(path, []byte("\ufeff"+payload), 0o600); err != nil {
					t.Fatal(err)
				}
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				previous := os.Stdin
				os.Stdin = f
				defer func() { os.Stdin = previous; f.Close() }()
			}
			var out, stderr bytes.Buffer
			if code := Run(args, &out, &stderr, "test"); code != 0 || !strings.Contains(out.String(), "candidate_universe") {
				t.Fatalf("%s semantic intake code=%d stdout=%s stderr=%s", mode, code, out.String(), stderr.String())
			}
		})
	}
}

func TestProactiveProjectJSONInputBoundsAndBOM(t *testing.T) {
	root := t.TempDir()
	payload := "{\"value\":\"embedded \ufeff remains\"}"
	path := filepath.Join(root, "payload.json")
	if err := os.WriteFile(path, []byte("\ufeff"+payload), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("regular BOM JSON", func(t *testing.T) {
		got, err := readProjectJSONInput("@payload.json", root, true)
		if err != nil || string(got) != payload {
			t.Fatalf("file JSON = %q err=%v", got, err)
		}
	})
	t.Run("oversized file rejected", func(t *testing.T) {
		big := filepath.Join(root, "oversized.json")
		f, err := os.Create(big)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(16*1024*1024 + 1); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		if _, err := readProjectJSONInput("@oversized.json", root, true); err == nil || !strings.Contains(err.Error(), "limit") && !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("oversized file admitted: %v", err)
		}
	})
	t.Run("linked path rejected", func(t *testing.T) {
		outside := t.TempDir()
		outsidePath := filepath.Join(outside, "outside.json")
		if err := os.WriteFile(outsidePath, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "linked")
		if runtime.GOOS == "windows" {
			if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
				t.Fatalf("create isolated directory junction: %v %s", err, output)
			}
		} else if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(link) })
		if _, err := readProjectJSONInput("@linked/outside.json", root, true); err == nil {
			t.Fatal("linked path outside project admitted")
		}
	})
	t.Run("selected project alias", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "project-alias")
		if runtime.GOOS == "windows" {
			if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", alias, root).CombinedOutput(); err != nil {
				t.Fatalf("create isolated project junction: %v %s", err, output)
			}
		} else if err := os.Symlink(root, alias); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(alias) })
		for _, name := range []string{"payload.json", filepath.Join(alias, "payload.json"), path} {
			got, err := readProjectJSONInput("@"+name, alias, true)
			if err != nil || string(got) != payload {
				t.Fatalf("input %q of selected project alias: %q err=%v", name, got, err)
			}
		}
	})
	t.Run("explicit empty never reads stdin", func(t *testing.T) {
		inputPath := filepath.Join(t.TempDir(), "stdin.json")
		if err := os.WriteFile(inputPath, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(inputPath)
		if err != nil {
			t.Fatal(err)
		}
		prev := os.Stdin
		os.Stdin = f
		defer func() { os.Stdin = prev; f.Close() }()
		if _, err := readProjectJSONInput("", root, true); err == nil {
			t.Fatal("explicit empty incorrectly read stdin")
		}
	})
}
