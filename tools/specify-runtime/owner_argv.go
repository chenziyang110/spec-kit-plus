package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Persisted workflow controls use portable, project-relative argv. Bind only
// response commands (including nested blocker resumes) to the project the CLI
// actually addressed, then let the normal runtime launcher binding run.
func writeProjectOwnedEnvelope(stdout io.Writer, env Envelope, projectRoot string, domains ...string) int {
	root, rootErr := filepath.Abs(projectRoot)
	cwd, cwdErr := os.Getwd()
	if rootErr != nil || cwdErr != nil {
		return writeEnvelope(stdout, env)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	if sameFilesystemPath(root, cwd) {
		return writeEnvelope(stdout, env)
	}
	bind := func(argv []string) []string {
		// Only domains whose complete command surface accepts --project-root
		// are supplied by the caller. Do not append flags to arbitrary argv.
		if len(argv) < 3 || argv[0] != "specify-runtime" || !slices.Contains(domains, argv[1]) {
			return argv
		}
		for _, arg := range argv[3:] {
			if arg == "--project-root" || strings.HasPrefix(arg, "--project-root=") {
				return argv
			}
		}
		return append(slices.Clone(argv), "--project-root", root)
	}
	env.NextArgv = bind(env.NextArgv)
	env.ShowArgv = bind(env.ShowArgv)
	env.Data = bindOwnedArgvValue(env.Data, bind).(map[string]any)
	env.Items = bindOwnedArgvValue(env.Items, bind).([]any)
	env.Blockers = bindOwnedArgvValue(env.Blockers, bind).([]any)
	return writeEnvelope(stdout, env)
}

func bindOwnedArgvValue(value any, bind func([]string) []string) any {
	switch typed := value.(type) {
	case map[string]any:
		if typed == nil {
			return typed
		}
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[key] = bindOwnedArgvValue(item, bind)
		}
		return result
	case []any:
		if len(typed) > 0 && typed[0] == "specify-runtime" {
			argv, ok := anyStringValues(typed)
			if ok {
				bound := bind(argv)
				result := make([]any, len(bound))
				for i, item := range bound {
					result[i] = item
				}
				return result
			}
		}
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = bindOwnedArgvValue(item, bind)
		}
		return result
	case []string:
		return bind(typed)
	default:
		return value
	}
}
