package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
)

const maxAgentJSONInputBytes = rt.MaxAgentJSONInputBytes

var openAgentInputFile = os.Open

func readAgentJSONInput(args []string, projectRoot, label string) ([]byte, error) {
	if hasFlag(args, "--input") {
		return nil, fmt.Errorf("%s does not accept agent-authored input files via --input; pass bounded semantic JSON with --input-json (inline, @path, or - for stdin)", label)
	}
	if !hasFlag(args, "--input-json") {
		return nil, fmt.Errorf("%s requires --input-json", label)
	}
	raw, err := resolveAgentJSONInputBytes(optionValue(args, "--input-json", ""), projectRoot, label)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s --input-json must not be empty", label)
	}
	if len(raw) > maxAgentJSONInputBytes {
		return nil, fmt.Errorf("%s --input-json exceeds %d bytes", label, maxAgentJSONInputBytes)
	}
	return raw, nil
}

// resolveAgentJSONInputBytes loads --input-json content from:
//   - inline JSON text
//   - @path (project-relative or absolute file; shell-safe on Windows)
//   - - (stdin)
//
// Content is consumed at invoke time; agents must not treat the source path as
// durable workflow state. Bare --input remains rejected.
func resolveAgentJSONInputBytes(raw, projectRoot, label string) ([]byte, error) {
	return resolveJSONInputBytesFrom(raw, projectRoot, label, "--input-json", os.Stdin)
}

func resolveJSONInputBytesFrom(raw, projectRoot, label, inputFlag string, stdin io.Reader) ([]byte, error) {
	data, err := resolveFileBackedInputBytesFrom(raw, projectRoot, label, inputFlag, stdin, maxAgentJSONInputBytes)
	if err != nil {
		return nil, err
	}
	// A Windows shell may prepend a UTF-8 encoding signature. Only consume a
	// single leading BOM for JSON, never markers inside content or text input.
	return rt.StripJSONInputBOM(data), nil
}

func resolveTextInputBytes(raw, projectRoot, label, inputFlag string) ([]byte, error) {
	if strings.HasPrefix(raw, "@@") {
		data := []byte(raw[1:])
		if len(data) > maxAgentJSONInputBytes {
			return nil, fmt.Errorf("%s %s exceeds %d bytes", label, inputFlag, maxAgentJSONInputBytes)
		}
		return data, nil
	}
	// File-backed text input is opt-in only when @ is the first byte. This keeps
	// ordinary prose such as "  @operator" literal instead of turning a leading
	// mention (or an accidentally matching filename) into a local file read.
	if strings.HasPrefix(strings.TrimSpace(raw), "@") && !strings.HasPrefix(raw, "@") {
		data := []byte(raw)
		if len(data) > maxAgentJSONInputBytes {
			return nil, fmt.Errorf("%s %s exceeds %d bytes", label, inputFlag, maxAgentJSONInputBytes)
		}
		return data, nil
	}
	return resolveFileBackedInputBytesFrom(raw, projectRoot, label, inputFlag, os.Stdin, maxAgentJSONInputBytes)
}

func resolveFileBackedInputBytesFrom(raw, projectRoot, label, inputFlag string, stdin io.Reader, maxBytes int) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if trimmed == "-" {
		if stdin == nil {
			return nil, fmt.Errorf("%s %s - requires stdin", label, inputFlag)
		}
		limited := io.LimitReader(stdin, int64(maxBytes)+1)
		data, err := io.ReadAll(limited)
		if err != nil {
			return nil, fmt.Errorf("%s %s - failed to read stdin: %w", label, inputFlag, err)
		}
		if len(data) > maxBytes {
			return nil, fmt.Errorf("%s %s exceeds %d bytes", label, inputFlag, maxBytes)
		}
		return data, nil
	}
	if strings.HasPrefix(trimmed, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
		if path == "" {
			return nil, fmt.Errorf("%s %s @path requires a non-empty path", label, inputFlag)
		}
		data, err := rt.ReadBoundedProjectInput(projectRoot, path, maxBytes, openAgentInputFile)
		if err != nil {
			return nil, fmt.Errorf("%s %s %w", label, inputFlag, err)
		}
		return data, nil
	}
	data := []byte(raw)
	if len(data) > maxBytes {
		return nil, fmt.Errorf("%s %s exceeds %d bytes", label, inputFlag, maxBytes)
	}
	return data, nil
}

func readAgentJSONObject(args []string, projectRoot, label string) (map[string]any, error) {
	raw, err := readAgentJSONInput(args, projectRoot, label)
	if err != nil {
		return nil, err
	}
	return decodeAgentJSONObject(raw, label)
}

// decodeAgentJSONObject unmarshals a JSON object and explains common shell
// quoting failures (especially PowerShell eating double quotes).
func decodeAgentJSONObject(raw []byte, label string) (map[string]any, error) {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, formatJSONObjectError(label, err, raw)
	}
	if value == nil {
		return nil, fmt.Errorf("%s input must be a JSON object", label)
	}
	return value, nil
}

func formatJSONObjectError(label string, err error, raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	hint := ""
	// PowerShell often collapses --input-json '{"k":"v"}' so the runtime sees
	// {k:v} or bare tokens; surface a Windows-safe recovery path.
	if strings.Contains(err.Error(), "invalid character") ||
		(strings.HasPrefix(trimmed, "{") && !strings.Contains(trimmed, `"`) && strings.Contains(trimmed, ":")) {
		hint = "; if you are in PowerShell/Windows, prefer --input-json - with stdin, or an existing project file via @path; do not place a here-string directly after --input-json, and remember inline single-quoted JSON often loses double quotes"
	}
	return fmt.Errorf("%s input must be a JSON object: %w%s", label, err, hint)
}
