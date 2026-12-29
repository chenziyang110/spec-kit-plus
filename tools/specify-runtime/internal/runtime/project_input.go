package runtime

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func SecureProjectPath(projectRoot, relative string) (string, error) {
	root, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, filepath.FromSlash(relative))
	relativeToRoot, err := filepath.Rel(root, target)
	if err != nil || relativeToRoot == ".." || strings.HasPrefix(relativeToRoot, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path must stay inside the project root")
	}

	current := root
	for _, component := range strings.Split(relativeToRoot, string(filepath.Separator)) {
		if component == "" || component == "." {
			continue
		}
		current = filepath.Join(current, component)
		info, statErr := os.Lstat(current)
		if os.IsNotExist(statErr) {
			continue
		}
		if statErr != nil {
			return "", statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("project path crosses symlink or junction %q", current)
		}
		// Windows directory junctions and other reparse points are not always
		// reported through os.ModeSymlink. Resolve every existing ancestor and
		// reject any indirection, including one that happens to land back inside
		// the project, so callers never write through an alias boundary.
		resolved, resolveErr := filepath.EvalSymlinks(current)
		if resolveErr != nil {
			return "", resolveErr
		}
		resolved, resolveErr = filepath.Abs(resolved)
		if resolveErr != nil {
			return "", resolveErr
		}
		currentAbs, currentErr := filepath.Abs(current)
		if currentErr != nil {
			return "", currentErr
		}
		same := filepath.Clean(resolved) == filepath.Clean(currentAbs)
		if runtime.GOOS == "windows" {
			same = strings.EqualFold(filepath.Clean(resolved), filepath.Clean(currentAbs))
		}
		if !same {
			return "", fmt.Errorf("project path crosses reparse point %q", current)
		}
	}
	return target, nil
}

func ResolveProjectContainedInputPath(projectRoot, rawPath string) (string, error) {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		root = "."
	}
	selectedRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.EvalSymlinks(selectedRoot)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.VolumeName(rawPath) != "" && !filepath.IsAbs(rawPath) {
		return "", fmt.Errorf("path must be absolute or project-relative, not drive-relative")
	}
	if filepath.IsAbs(rawPath) {
		target, err = filepath.Abs(rawPath)
		if err == nil {
			// Accept an absolute path under the explicitly selected project
			// alias, just as for a relative path. Nested alias traversal is
			// still rejected below by SecureProjectPath.
			if rel, relErr := filepath.Rel(selectedRoot, target); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				target = filepath.Join(rootAbs, rel)
			}
		}
	} else {
		target, err = filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(rawPath)))
	}
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path must stay inside the project root")
	}
	secured, err := SecureProjectPath(rootAbs, filepath.ToSlash(rel))
	if err != nil {
		return "", err
	}
	cleanTarget := filepath.Clean(target)
	cleanSecured := filepath.Clean(secured)
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(cleanTarget, cleanSecured) {
			return "", fmt.Errorf("path must stay inside the project root")
		}
		return secured, nil
	}
	if cleanTarget != cleanSecured {
		return "", fmt.Errorf("path must stay inside the project root")
	}
	return secured, nil
}

// Agent-authored JSON inputs use a single size limit and consume only a single
// leading UTF-8 signature from a Windows pipe or file, never embedded text.
const MaxAgentJSONInputBytes = 16 * 1024 * 1024

func StripJSONInputBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
}

// ReadBoundedProjectInput checks the project boundary and file type before
// opening (named pipes/devices must not wait on producers). Then confirm the
// opened handle and stable path identify the same bounded regular file.
// The opener is injectable so native-path race regressions can be tested.
func ReadBoundedProjectInput(root, rawPath string, maxBytes int, openFile func(string) (*os.File, error)) ([]byte, error) {
	target, err := ResolveProjectContainedInputPath(root, rawPath)
	if err != nil {
		return nil, fmt.Errorf("@path is invalid: %w", err)
	}
	before, err := os.Lstat(target)
	if err != nil {
		return nil, fmt.Errorf("@path could not inspect %s: %w", target, err)
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("@path must be a regular file")
	}
	if before.Size() > int64(maxBytes) {
		return nil, fmt.Errorf("@path exceeds %d bytes", maxBytes)
	}
	file, err := openFile(target)
	if err != nil {
		return nil, fmt.Errorf("@path could not open %s: %w", target, err)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("@path could not inspect opened file %s: %w", target, err)
	}
	if !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("@path must be a regular file")
	}
	after, err := os.Lstat(target)
	if err != nil {
		return nil, fmt.Errorf("@path could not inspect %s: %w", target, err)
	}
	if after.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("@path must not be a symlink or reparse point")
	}
	if !after.Mode().IsRegular() || !os.SameFile(before, opened) || !os.SameFile(opened, after) {
		return nil, fmt.Errorf("@path changed during validation")
	}
	if opened.Size() > int64(maxBytes) || after.Size() > int64(maxBytes) {
		return nil, fmt.Errorf("@path exceeds %d bytes", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("@path could not read %s: %w", target, err)
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("@path exceeds %d bytes", maxBytes)
	}
	return data, nil
}
