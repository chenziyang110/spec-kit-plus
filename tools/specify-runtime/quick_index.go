package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/filelock"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runcontrol"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
)

const (
	quickIndexLockRef  = ".specify/runtime/locks/quick-index.lock"
	quickIndexProofRef = ".specify/runtime/receipts/quick-index.json"
)

type quickIndexError struct {
	reason string
	digest string // If present, rebuild can CAS against this exact file or its absence.
	stale  bool
	git    []string
}

func (err *quickIndexError) Error() string { return quickDerivedIndexRef + ": " + err.reason }

func quickStateError(projectRoot string, err error) Envelope {
	var indexErr *quickIndexError
	if errors.As(err, &indexErr) {
		return quickIndexBlock(projectRoot, err)
	}
	return scriptDomainError("quick", err)
}

func quickIndexBlock(projectRoot string, err error) Envelope {
	var issue *quickIndexError
	env := NewEnvelope("blocked", "cannot verify the shared Quick index")
	blocker := map[string]any{
		"code": "quick_index_unverified", "owner": "specify-runtime quick",
		"path": quickDerivedIndexRef, "reason": err.Error(),
	}
	switch {
	case !errors.As(err, &issue):
		blocker["recovery"] = "Check the index and runtime lock paths; retry after restoring access. Keep all existing Work claims."
	case issue.digest != "":
		blocker["observed_sha256"] = issue.digest
		blocker["recovery"] = "Compare the index with the task STATUS.md files and save any unexpected bytes before rebuilding. Rebuild replaces only the derived index from STATUS.md; it does not release Work claims."
		env.ShowArgv = []string{"specify-runtime", "artifact", "show", "--path", quickDerivedIndexRef, "--view", "full", "--project-root", projectRoot, "--format", "json"}
		if issue.digest == "missing" {
			env.ShowArgv = []string{"specify-runtime", "artifact", "list", "--path-prefix", ".planning/quick/", "--project-root", projectRoot, "--format", "json"}
		}
		if issue.stale {
			bindReadOnlyRefresh(&env, "digest-conflict", env.ShowArgv)
			env.Data["actual_digest"] = issue.digest
		} else {
			env.NextArgv = []string{"specify-runtime", "quick", "rebuild-index", "--expected-index-sha256", issue.digest, "--project-root", projectRoot, "--format", "json"}
		}
	case len(issue.git) != 0:
		blocker["recovery"] = "Review the Git diff, then unstage or correct only the index change before retrying. Rebuilding the working file does not change Git's staged or committed bytes."
		env.ShowArgv = append([]string{"git", "-C", projectRoot}, issue.git...)
	default:
		blocker["recovery"] = "Restore a regular index file in the Quick workspace (no symlinks or junctions), then retry. Keep all existing Work claims."
	}
	env.Blockers = append(env.Blockers, blocker)
	return env
}

func isQuickIndexPath(ref string) bool {
	// Same relative spelling and Windows case rules as Work scope matching.
	if strings.ContainsRune(ref, '\x00') {
		return false
	}
	cleaned := path.Clean(strings.ReplaceAll(strings.TrimSpace(ref), `\`, "/"))
	return sameFilesystemPath(cleaned, quickDerivedIndexRef)
}

func quickCallerWriteScope(paths []string) []string {
	return slices.DeleteFunc(paths, isQuickIndexPath)
}

type quickIndex struct {
	root, file, proof string
}

func lockQuickIndex(projectRoot string) (quickIndex, func(), error) {
	lockPath, err := secureProjectPath(projectRoot, quickIndexLockRef)
	if err != nil {
		return quickIndex{}, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return quickIndex{}, nil, err
	}
	release, err := filelock.Acquire(lockPath)
	if err != nil {
		return quickIndex{}, nil, err
	}
	indexPath, err := secureProjectPath(projectRoot, quickDerivedIndexRef)
	if err != nil {
		release()
		return quickIndex{}, nil, &quickIndexError{reason: err.Error()}
	}
	proofPath, err := secureProjectPath(projectRoot, quickIndexProofRef)
	if err != nil {
		release()
		return quickIndex{}, nil, &quickIndexError{reason: err.Error()}
	}
	return quickIndex{root: projectRoot, file: indexPath, proof: proofPath}, release, nil
}

// Keep both possible generations only during publication. A killed writer
// leaves either exact authorized projection; the next successful write or
// refresh finalizes the one that actually reached the index.
type quickIndexProof struct {
	SHA256         string `json:"sha256"`
	PreviousSHA256 string `json:"previous_sha256,omitempty"`
}

type quickIndexFile struct {
	raw    []byte
	digest string
}

func readQuickIndexFile(name string) (quickIndexFile, error) {
	info, err := os.Lstat(name)
	if os.IsNotExist(err) {
		return quickIndexFile{digest: "missing"}, nil
	}
	if err != nil {
		return quickIndexFile{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 != 0 {
		return quickIndexFile{}, &quickIndexError{reason: "expected a regular non-executable file"}
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return quickIndexFile{}, err
	}
	return quickIndexFile{raw: raw, digest: fileContentSHA256(raw)}, nil
}

func (index quickIndex) writeProof(proof quickIndexProof) error {
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(index.proof), 0o755); err != nil {
		return err
	}
	return atomicWriteFile(index.proof, append(raw, '\n'), 0o600)
}

func quickIndexJSON(tasks []map[string]any, generatedAt string) (map[string]any, []byte, error) {
	payload := map[string]any{"version": 1, "generated_at": generatedAt, "tasks": tasks}
	raw, err := json.MarshalIndent(payload, "", "  ")
	return payload, append(raw, '\n'), err
}

// Upgrade an old Go index only if the exact projection can be reproduced.
// The timestamp was never lifecycle state. All rows still come from STATUS.md.
func quickIndexMatches(raw []byte, tasks []map[string]any) bool {
	var header struct {
		GeneratedAt string `json:"generated_at"`
	}
	if json.Unmarshal(raw, &header) != nil {
		return false
	}
	if _, err := time.Parse(time.RFC3339, header.GeneratedAt); err != nil {
		return false
	}
	_, expected, err := quickIndexJSON(tasks, header.GeneratedAt)
	// Git on Windows may have checked out the old unreceipted JSON as CRLF.
	return err == nil && bytes.Equal(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), expected)
}

// loadVerified runs under the per-worktree lock. The override is only for the
// explicit owner rebuild after review, bound to the exact observed bytes.
func (index quickIndex) loadVerified(tasks []map[string]any, override string) (quickIndexFile, error) {
	current, err := readQuickIndexFile(index.file)
	if err != nil {
		return quickIndexFile{}, err
	}
	conflict := func(reason string) (quickIndexFile, error) {
		return quickIndexFile{}, &quickIndexError{reason: reason, digest: current.digest}
	}
	if override != "" {
		if override != current.digest {
			return quickIndexFile{}, &quickIndexError{reason: "index changed since it was inspected; nothing was rebuilt", digest: current.digest, stale: true}
		}
		return current, nil
	}
	stored, err := readQuickIndexFile(index.proof)
	if err != nil {
		return quickIndexFile{}, err
	}
	if stored.digest == "missing" {
		if current.digest == "missing" {
			// Do not silently recreate a deleted, tracked legacy index at
			// list/status/preflight before the guard can report the deletion.
			if _, err := os.Lstat(filepath.Join(index.root, ".git")); err == nil {
				tracked, err := rt.CommandOutput(index.root, nil, "git", "ls-files", "--", quickIndexGitPathspec())
				if err != nil {
					return quickIndexFile{}, err
				}
				if len(tracked) != 0 {
					return conflict("the tracked index is missing")
				}
			} else if !os.IsNotExist(err) {
				return quickIndexFile{}, err
			}
			return current, nil
		}
		if quickIndexMatches(current.raw, tasks) {
			return current, nil
		}
		return conflict("legacy index has no publication receipt and does not match the current STATUS.md projection")
	}
	var proof quickIndexProof
	if err := json.Unmarshal(stored.raw, &proof); err != nil ||
		(current.digest != proof.SHA256 && current.digest != proof.PreviousSHA256) {
		return conflict("index differs from its last verified runtime publication")
	}
	return current, nil
}

func (index quickIndex) publish(current quickIndexFile, tasks []map[string]any, retainPrevious bool) (map[string]any, error) {
	payload, raw, err := quickIndexJSON(tasks, nowUTCString())
	if err != nil {
		return nil, err
	}
	// Avoid changing a tracked projection on every status poll.
	if quickIndexMatches(current.raw, tasks) {
		if err := json.Unmarshal(current.raw, &payload); err != nil {
			return nil, err
		}
		raw = current.raw
	}
	digest := fileContentSHA256(raw)
	observed, err := readQuickIndexFile(index.file)
	if err != nil {
		return nil, err
	}
	if observed.digest != current.digest {
		return nil, &quickIndexError{reason: "index changed during refresh; nothing was overwritten", digest: observed.digest, stale: true}
	}
	if digest != current.digest {
		if err := os.MkdirAll(filepath.Dir(index.file), 0o755); err != nil {
			return nil, err
		}
		pending := quickIndexProof{SHA256: digest}
		if retainPrevious {
			pending.PreviousSHA256 = current.digest
		}
		if err := index.writeProof(pending); err != nil {
			return nil, err
		}
		if err := atomicWriteFile(index.file, raw, 0o644); err != nil {
			return nil, err
		}
	} else if proof, readErr := os.ReadFile(index.proof); readErr == nil {
		var existing quickIndexProof
		if json.Unmarshal(proof, &existing) == nil && existing == (quickIndexProof{SHA256: digest}) {
			return payload, nil
		}
	}
	return payload, index.writeProof(quickIndexProof{SHA256: digest})
}

func (service quickService) refreshIndex() ([]map[string]any, error) {
	index, release, err := lockQuickIndex(service.projectRoot)
	if err != nil {
		return nil, err
	}
	defer release()
	tasks, err := service.scan(filepath.Dir(index.file))
	if err != nil {
		return nil, err
	}
	current, err := index.loadVerified(tasks, "")
	if err != nil {
		return nil, err
	}
	_, err = index.publish(current, tasks, true)
	return tasks, err
}

// The worktree projection is only one view of Git state. A staged or committed
// change must not borrow the digest of a different, verified working file.
func (index quickIndex) verifyGit(ctx context.Context, current quickIndexFile, baseCommit string) error {
	run := func(args ...string) ([]byte, error) {
		return rt.CommandOutputContext(ctx, index.root, nil, "git", args...)
	}
	check := func(revisions, entry []string) error {
		diff := append(append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames"}, revisions...), "--", quickIndexGitPathspec())
		paths, err := run(append([]string{"diff", "--name-only", "-z"}, diff[1:]...)...)
		if err != nil {
			return fmt.Errorf("inspect Quick index in Git: %w", err)
		}
		if len(paths) == 0 {
			return nil
		}
		changed, rest, _ := bytes.Cut(paths, []byte{0})
		if len(rest) == 0 && isQuickIndexPath(string(changed)) && current.digest != "missing" {
			raw, err := run(append(entry, "--", string(changed))...)
			if err != nil {
				return fmt.Errorf("inspect Quick index Git entry: %w", err)
			}
			line, remaining, _ := bytes.Cut(raw, []byte{0})
			metadata, _, _ := strings.Cut(string(line), "\t")
			fields := strings.Fields(metadata)
			if len(remaining) == 0 && len(fields) == 3 && fields[0] == "100644" && (fields[1] == "blob" || fields[2] == "0") {
				oid := fields[1] // ls-files: mode oid stage
				if fields[1] == "blob" {
					oid = fields[2] // ls-tree: mode blob oid
				}
				blob, err := run("cat-file", "blob", oid)
				if err != nil {
					return fmt.Errorf("read Quick index Git blob: %w", err)
				}
				if bytes.Equal(blob, current.raw) || bytes.Equal(blob, bytes.ReplaceAll(current.raw, []byte("\r\n"), []byte("\n"))) {
					return nil
				}
			}
		}
		return &quickIndexError{reason: "Git contains an index change that does not match the verified working file", git: diff}
	}
	if err := check([]string{"--cached"}, []string{"ls-files", "-z", "--stage"}); err != nil {
		return err
	}
	headRaw, err := run("rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		// An unborn repository has no HEAD. The staged check above still
		// compares against an empty tree.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && baseCommit == runcontrol.EmptyGitTreeOID {
			return nil
		}
		return fmt.Errorf("inspect Quick index HEAD: %w", err)
	}
	if head := strings.TrimSpace(string(headRaw)); baseCommit != head {
		return check([]string{baseCommit, head}, []string{"ls-tree", "-z", head})
	}
	return nil
}

func quickIndexGitPathspec() string {
	if runtime.GOOS == "windows" {
		return ":(icase,literal)" + quickDerivedIndexRef
	}
	return quickDerivedIndexRef
}

func (index quickIndex) verifyExecution(ctx context.Context, baselineJSON string) (quickIndexFile, error) {
	var baseline runcontrol.WorkspaceBaseline
	if err := json.Unmarshal([]byte(baselineJSON), &baseline); err != nil || baseline.HeadCommit == "" {
		return quickIndexFile{}, fmt.Errorf("cannot verify Quick index against a missing or invalid execution baseline")
	}
	proof, err := readQuickIndexFile(index.proof)
	if err != nil {
		return quickIndexFile{}, err
	}
	var tasks []map[string]any
	if proof.digest == "missing" {
		tasks, err = (quickService{projectRoot: index.root}).scan(filepath.Dir(index.file))
		if err != nil {
			return quickIndexFile{}, err
		}
	}
	current, err := index.loadVerified(tasks, "")
	if err != nil {
		return quickIndexFile{}, err
	}
	if err := index.verifyGit(ctx, current, baseline.HeadCommit); err != nil {
		return quickIndexFile{}, err
	}
	if proof.digest == "missing" && current.digest != "missing" {
		// Bind an already verified legacy index before the task can change
		// STATUS.md; later refreshes need not mistake it for stale input.
		if err := index.writeProof(quickIndexProof{SHA256: current.digest}); err != nil {
			return quickIndexFile{}, err
		}
	}
	return current, nil
}
