package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/build"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/buildgate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/buildinfo"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes"
	changemodel "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes/model"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/closeout"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/delta"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/ignore"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/query"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/reconcile"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/reference"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtimegate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/scanreceipt"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/scanset"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/scanworkbench"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/scopedregistration"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/update"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/validation"
)

const (
	deltaGitProbeTimeout = 5 * time.Second
	// exitCodeBlocked distinguishes an actionable workflow stop from a runtime failure.
	exitCodeBlocked                  = 10
	scanWorkbenchForceRebuildAction  = "project_cognition.scan_workbench_force_rebuild"
	scanWorkbenchBackupRebuildAction = "project_cognition.scan_workbench_backup_and_rebuild"
)

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func Run(args []string, stdout io.Writer, stderr io.Writer, version string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		printHelp(stdout, version)
		return 0
	}
	if args[0] == "--version" {
		fmt.Fprintf(stdout, "specify-runtime cognition %s\n", version)
		return 0
	}
	if args[0] == "version" {
		return versionCommand(args[1:], stdout, stderr, version)
	}

	paths, err := rt.ResolvePaths(".")
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}

	switch args[0] {
	case "status", "check", "doctor":
		return statusCommand(args[1:], stdout, stderr, paths)
	case "repair-status":
		return repairStatusCommand(args[1:], stdout, stderr, paths)
	case "init-empty":
		return initEmptyCommand(args[1:], stdout, stderr, paths)
	case "archive-incompatible-store":
		return archiveIncompatibleStoreCommand(args[1:], stdout, stderr, paths)
	case "generate-ignore":
		return generateIgnoreCommand(args[1:], stdout, stderr, paths)
	case "confirm-ignore":
		return confirmIgnoreCommand(args[1:], stdout, stderr, paths)
	case "scan-set":
		return scanSetCommand(args[1:], stdout, stderr, paths)
	case "scan-formats":
		return scanFormatsCommand(args[1:], stdout, stderr, paths)
	case "scan-policy-stage":
		return scanPolicyStageCommand(args[1:], stdout, stderr, paths)
	case "scan-policy-confirm":
		return scanPolicyConfirmCommand(args[1:], stdout, stderr, paths)
	case "scan-prepare":
		return scanPrepareCommand(args[1:], stdout, stderr, paths)
	case "scan-lease":
		return scanLeaseCommand(args[1:], stdout, stderr, paths)
	case "scan-packet":
		return scanPacketCommand(args[1:], stdout, stderr, paths)
	case "scan-checkpoint":
		return scanCheckpointCommand(args[1:], stdout, stderr, paths)
	case "scan-yield":
		return scanYieldCommand(args[1:], stdout, stderr, paths, false)
	case "scan-requeue":
		return scanYieldCommand(args[1:], stdout, stderr, paths, true)
	case "scan-status":
		return scanStatusCommand(args[1:], stdout, stderr, paths)
	case "scan-accept":
		return scanAcceptCommand(args[1:], stdout, stderr, paths)
	case "mark-dirty":
		return markDirtyCommand(args[1:], stdout, stderr, paths)
	case "clear-dirty":
		return statusTransitionCommand(args[1:], stdout, stderr, paths, update.ClearDirty)
	case "record-refresh":
		return recordRefreshCommand(args[1:], stdout, stderr, paths)
	case "complete-refresh":
		return completeRefreshCommand(args[1:], stdout, stderr, paths)
	case "refresh-topics":
		return refreshTopicsCommand(args[1:], stdout, stderr, paths)
	case "validate-scan":
		return validateScanCommand(args[1:], stdout, stderr, paths)
	case "validate-build":
		return validateBuildCommand(args[1:], stdout, stderr, paths)
	case "build-from-scan", "import-scan", "rebuild-from-scan":
		return buildFromScanCommand(args[1:], stdout, stderr, paths)
	case "publish-runtime-metadata":
		return publishMetadataCommand(args[1:], stdout, stderr, paths)
	case "changes":
		return changesCommand(args[1:], stdout, stderr, paths)
	case "closeout-plan":
		return closeoutPlanCommand(args[1:], stdout, stderr, paths)
	case "update":
		return updateCommand(args[1:], stdout, stderr, paths)
	case "scoped-register":
		return scopedRegisterCommand(args[1:], stdout, stderr, paths)
	case "claim-reconcile":
		return claimReconcileCommand(args[1:], stdout, stderr, paths)
	case "lexicon":
		return lexiconCommand(args[1:], stdout, stderr, paths)
	case "query":
		return queryCommand(args[1:], stdout, stderr, paths)
	case "semantic-intake":
		return semanticIntakeCommand(args[1:], stdout, stderr, paths)
	case "semantic-audit":
		return semanticAuditCommand(args[1:], stdout, stderr, paths)
	case "semantic-audit-resume":
		return semanticAuditResumeCommand(args[1:], stdout, stderr, paths)
	case "compass":
		return compassCommand(args[1:], stdout, stderr, paths)
	case "expand":
		return expandCommand(args[1:], stdout, stderr, paths)
	case "discover":
		return discoverCommand(args[1:], stdout, stderr)
	case "read":
		return readCommand(args[1:], stdout, stderr)
	case "rebuild":
		return rebuildCommand(args[1:], stdout, stderr, paths)
	case "delta":
		return deltaCommand(args[1:], stdout, stderr, paths)
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		return 2
	}
}

func versionCommand(args []string, stdout io.Writer, stderr io.Writer, version string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "Output format: text or json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *format {
	case "text":
		fmt.Fprintf(stdout, "specify-runtime cognition %s\n", version)
		return 0
	case "json":
		return writeCompactJSON(stdout, buildinfo.Current(version))
	default:
		return writeCompactErrorJSON(stdout, fmt.Errorf("version supports only --format text or json"))
	}
}

func printHelp(w io.Writer, version string) {
	fmt.Fprintf(w, "specify-runtime cognition %s\n\n", version)
	fmt.Fprintln(w, "Usage: specify-runtime cognition <command> [options]")
	fmt.Fprintln(w, "Commands: status, check, repair-status, init-empty, archive-incompatible-store, generate-ignore, confirm-ignore, scan-set, scan-formats, scan-policy-stage, scan-policy-confirm, scan-prepare, scan-lease, scan-packet, scan-checkpoint, scan-yield, scan-requeue, scan-status, scan-accept, mark-dirty, clear-dirty, record-refresh, complete-refresh, refresh-topics, validate-scan, validate-build, build-from-scan, import-scan, rebuild-from-scan, publish-runtime-metadata, changes, closeout-plan, closeout binding begin|seal|check, closeout apply|inspect|repair|replay, identity-repair plan|apply, mutation-receipt, update, claim-reconcile prepare|apply, scoped-register, lexicon, query, semantic-intake, semantic-audit, semantic-audit-resume, compass, expand, discover, read, doctor, rebuild, delta")
}

func claimReconcileCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: specify-runtime cognition claim-reconcile prepare|apply [options]")
		return 2
	}
	switch args[0] {
	case "prepare":
		return claimReconcilePrepareCommand(args[1:], stdout, stderr, paths)
	case "apply":
		return claimReconcileApplyCommand(args[1:], stdout, stderr, paths)
	default:
		fmt.Fprintf(stderr, "unknown claim-reconcile operation: %s\n", args[0])
		return 2
	}
}

func claimReconcilePrepareCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("claim-reconcile prepare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputJSON := fs.String("input-json", "", "Inline claim reconciliation semantic intent JSON")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeErrorJSON(stdout, reconcile.PrepareBlockedPayload(fmt.Errorf("claim-reconcile prepare supports only --format json")))
	}
	data, err := readInlineJSONOrStdin(*inputJSON, flagWasSet(fs, "input-json"))
	if err != nil {
		return writeErrorJSON(stdout, reconcile.PrepareBlockedPayload(fmt.Errorf("read claim reconciliation prepare input: %w", err)))
	}
	request, err := reconcile.ParsePrepareRequest(data)
	if err != nil {
		return writeErrorJSON(stdout, reconcile.PrepareBlockedPayload(err))
	}
	payload, err := reconcile.Prepare(paths, request)
	if err != nil {
		return writeErrorJSON(stdout, reconcile.PrepareBlockedPayload(err))
	}
	return writeCompactJSON(stdout, payload)
}

func claimReconcileApplyCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("claim-reconcile apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputFile := fs.String("input", "", "Runtime-prepared claim reconciliation packet path")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeErrorJSON(stdout, reconcile.BlockedPayload(fmt.Errorf("claim-reconcile apply supports only --format json")))
	}
	data, err := readRuntimePreparedReconciliationPacket(paths, *inputFile)
	if err != nil {
		return writeErrorJSON(stdout, reconcile.BlockedPayload(fmt.Errorf("read claim reconciliation input: %w", err)))
	}
	packet, err := reconcile.ParsePacket(data)
	if err != nil {
		return writeErrorJSON(stdout, reconcile.BlockedPayload(err))
	}
	payload, err := reconcile.Run(paths, packet)
	if err != nil {
		return writeErrorJSON(stdout, reconcile.BlockedPayload(err))
	}
	return writeCompactJSON(stdout, payload)
}

func readRuntimePreparedReconciliationPacket(paths rt.Paths, inputFile string) ([]byte, error) {
	inputFile = strings.TrimSpace(inputFile)
	if inputFile == "" {
		return nil, fmt.Errorf("--input is required and must name a runtime-prepared claim reconciliation packet")
	}
	candidate := inputFile
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(paths.Root, filepath.FromSlash(candidate))
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return nil, fmt.Errorf("resolve runtime-prepared claim reconciliation packet: %w", err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return nil, fmt.Errorf("resolve runtime-prepared claim reconciliation packet: %w", err)
	}
	preparedDir, err := filepath.Abs(filepath.Join(paths.RuntimeDir, "claim-reconciliations", "prepared"))
	if err != nil {
		return nil, fmt.Errorf("resolve runtime-prepared claim reconciliation directory: %w", err)
	}
	relative, err := filepath.Rel(preparedDir, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return nil, fmt.Errorf("--input must name a runtime-prepared packet under %s", rt.RelativeRuntimePath(paths, preparedDir))
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("read runtime-prepared claim reconciliation packet: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("runtime-prepared claim reconciliation packet is not a regular file")
	}
	return os.ReadFile(resolved)
}

func readInlineJSONOrStdin(inputJSON string, inlineProvided bool) ([]byte, error) {
	const maxInputBytes = int64(16 * 1024 * 1024)
	if inlineProvided {
		if inputJSON == "" {
			return nil, fmt.Errorf("--input-json must not be empty")
		}
		if int64(len(inputJSON)) > maxInputBytes {
			return nil, fmt.Errorf("--input-json exceeds the 16 MiB limit")
		}
		return []byte(inputJSON), nil
	}
	reader := io.LimitReader(os.Stdin, maxInputBytes+1)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxInputBytes {
		return nil, fmt.Errorf("stdin input exceeds the 16 MiB limit")
	}
	return data, nil
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(item *flag.Flag) {
		if item.Name == name {
			found = true
		}
	})
	return found
}

func statusCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "json", "Output format: json or text")
	taskPacket := fs.String("task-packet", "", "Exact project-relative current native or Python worker packet for scoped availability")
	availabilityJSON := fs.String("availability-json", "", "Previous scope availability binding JSON; rejects stale or old capsule bindings")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *taskPacket != "" {
		var previous *query.ScopeBinding
		if *availabilityJSON != "" {
			binding, err := query.ParseScopeBinding([]byte(*availabilityJSON))
			if err != nil {
				return writeBlockedJSON(stdout, map[string]any{"status": "blocked", "scope_ready": false, "errors": []string{err.Error()}, "recommended_next_action": "rerun_cognition_check_with_current_task_packet"})
			}
			previous = &binding
		}
		payload, err := query.CheckScopeAvailability(paths, *taskPacket, previous)
		if err != nil {
			return writeBlockedJSON(stdout, map[string]any{"status": "blocked", "scope_ready": false, "errors": []string{err.Error()}, "recommended_next_action": "repair_current_task_scope_and_retry"})
		}
		if *format != "json" {
			fmt.Fprintf(stdout, "%s scope_ready=%t global=%s\n", payload.Availability, payload.ScopeReady, payload.GlobalStatus.Freshness)
			if !payload.ScopeReady {
				return exitCodeBlocked
			}
			return 0
		}
		if !payload.ScopeReady {
			return writeBlockedJSON(stdout, payload)
		}
		return writeJSON(stdout, payload)
	}
	if *availabilityJSON != "" {
		return writeBlockedJSON(stdout, map[string]any{"status": "blocked", "scope_ready": false, "errors": []string{"--availability-json requires --task-packet"}})
	}
	status, err := rt.ReadStatus(paths)
	if errors.Is(err, rt.ErrUnsupportedLegacy) {
		return writeJSON(stdout, rt.UnsupportedLegacyPayload(paths))
	}
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	if agreement, exists := runtimegate.CheckExisting(paths); exists && agreement.Status != "ok" {
		payload := runtimegate.BlockedPayload(paths, agreement)
		if agreement.CauseCode == runtimegate.CauseGraphStoreIncompatible {
			payload["recovery_action"] = "inspect_incompatible_store"
			payload["recommended_next_action"] = "inspect_incompatible_store"
			payload["next_argv"] = []string{"specify-runtime", "cognition", "archive-incompatible-store", "--inspect", "--format", "json"}
		}
		if *format != "json" {
			fmt.Fprintf(stdout, "blocked %s: %s\n", agreement.Readiness, strings.Join(agreement.Errors, "; "))
			fmt.Fprintf(stdout, "recovery: %v\n", payload["recommended_next_action"])
			if argv, ok := payload["next_argv"].([]string); ok {
				fmt.Fprintln(stdout, strings.Join(argv, " "))
			}
			return exitCodeBlocked
		}
		return writeBlockedJSON(stdout, payload)
	}
	if *format != "json" {
		fmt.Fprintf(stdout, "%s %s\n", status.Freshness, status.Readiness)
		return 0
	}
	return writeJSON(stdout, status)
}

func repairStatusCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("repair-status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeErrorJSON(stdout, map[string]any{
			"status":    "blocked",
			"readiness": rt.BlockedReadiness,
			"errors":    []string{"repair-status supports only --format json"},
			"warnings":  []string{},
		})
	}
	status, err := runtimegate.RepairStatusFromDB(paths)
	if err != nil {
		var typed *runtimegate.RepairError
		if !errors.As(err, &typed) {
			typed = &runtimegate.RepairError{
				CauseCode:  runtimegate.CauseRuntimeStateUnreadable,
				CauseOwner: runtimegate.CauseOwnerRuntimeState,
				Err:        err,
			}
		}
		payload := map[string]any{
			"status":      "blocked",
			"readiness":   rt.BlockedReadiness,
			"cause_code":  typed.CauseCode,
			"cause_owner": typed.CauseOwner,
			"errors":      []string{err.Error()},
			"warnings":    []string{},
		}
		if typed.CauseOwner == runtimegate.CauseOwnerStatus {
			addStatusAccessRecovery(payload, paths, typed.CauseCode, err)
		} else if typed.CauseOwner == runtimegate.CauseOwnerGraphStore || typed.CauseOwner == runtimegate.CauseOwnerRuntimeState {
			agreement := runtimegate.Agreement{
				Status:     "blocked",
				Readiness:  rt.NeedsRebuildReadiness,
				CauseCode:  typed.CauseCode,
				CauseOwner: typed.CauseOwner,
				Errors:     []string{err.Error()},
			}
			payload["readiness"] = rt.NeedsRebuildReadiness
			payload["recovery_action"] = "project_cognition.rebuild"
			payload["recommended_next_action"] = query.RebuildAction()
			payload["rebuild_reasons"] = query.AgreementRebuildReasons(paths, agreement)
		}
		return writeBlockedJSON(stdout, payload)
	}
	return writeCompactJSON(stdout, map[string]any{
		"status":                  "ok",
		"readiness":               status.Readiness,
		"status_path":             rt.RelativeRuntimePath(paths, paths.StatusPath),
		"active_generation_id":    status.ActiveGenerationID,
		"baseline_kind":           status.BaselineKind,
		"recommended_next_action": status.RecommendedNextAction,
		"errors":                  []string{},
		"warnings":                []string{},
	})
}

func addStatusAccessRecovery(payload map[string]any, paths rt.Paths, causeCode runtimegate.CauseCode, repairErr error) {
	statusPath := rt.RelativeRuntimePath(paths, paths.StatusPath)
	graphStorePath := rt.RelativeRuntimePath(paths, paths.DatabasePath)
	resumeArgv := []string{"specify-runtime", "cognition", "repair-status", "--format", "json"}
	verifyArgv := []string{"specify-runtime", "cognition", "status", "--format", "json"}
	attemptedRecovery := []string{
		"validated graph-store schema, metadata, active generation, and baseline agreement",
	}
	switch causeCode {
	case runtimegate.CauseStatusAccessFailed:
		attemptedRecovery = append(attemptedRecovery,
			"inspected the status path before reconstruction, but the operating system denied or failed that inspection",
			"preserved the status path and graph store without attempting a write after inspection failed",
		)
	case runtimegate.CauseStatusWriteFailed:
		attemptedRecovery = append(attemptedRecovery,
			"attempted deterministic status reconstruction through an atomic status-file write",
			"preserved the graph store and the conflicting or inaccessible status path after the write failed",
		)
	default:
		attemptedRecovery = append(attemptedRecovery,
			"attempted deterministic status reconstruction and then verified runtime agreement",
			"stopped after the repaired status could not be read or verified safely",
		)
	}

	payload["recovery_action"] = runtimegate.ResolveStatusAccessAction
	payload["recommended_next_action"] = map[string]any{
		"action_id":   runtimegate.ResolveStatusAccessAction,
		"owner":       "human",
		"status_path": statusPath,
	}
	payload["status_path"] = statusPath
	payload["graph_store_path"] = graphStorePath
	payload["os_error"] = repairErr.Error()
	payload["human_action_required"] = true
	payload["affected_scope"] = []string{statusPath, graphStorePath}
	payload["attempted_recovery"] = attemptedRecovery
	payload["unblock_criteria"] = []string{
		"the status parent directory is writable by the operator running the project-pinned binary",
		"the exact status path is absent or a regular writable file, not a directory, symlink, or special file",
		"the exact resume command exits zero and returns status=ok",
	}
	payload["human_action"] = map[string]any{
		"owner":       "human",
		"category":    "filesystem_access",
		"title":       "Restore safe write access to project cognition status",
		"why_human":   "The graph store validated, but the operating system refused inspection or replacement of the status path. Filesystem ownership, permissions, and path conflicts require operator authority.",
		"status_path": statusPath,
		"os_error":    repairErr.Error(),
		"prerequisites": []string{
			"Run these steps from the repository root with the same user account that runs the project-pinned specify-runtime binary.",
			"Stop other specify-runtime processes or editors that may be holding the status file open.",
			"Have permission to inspect the status path and its parent directory; request the repository owner or administrator if you do not.",
		},
		"safety_warnings": []string{
			"Do not delete, edit, replace, or change permissions on project-cognition.db; status repair treats it as validated source data.",
			"Do not delete a directory, symlink, or special file found at the status path. Back it up and identify why it occupies that path before moving it.",
			"Do not use elevated administrator privileges until the repository owner confirms the intended owner and permission boundary.",
		},
		"steps": []map[string]any{
			{
				"step":            1,
				"instruction":     "Inspect the exact status path and its parent directory without changing them. Record whether the target is absent, a regular file, a directory, a symlink, or another special file, plus the current owner and write permissions.",
				"expected_result": "The parent directory exists and the target is either absent or a regular JSON file.",
				"failure_branch":  "If the target is a directory, symlink, or special file, do not overwrite it; record its type and continue only after completing the backup step. If inspection itself is denied, stop and ask the repository owner or administrator to inspect it.",
			},
			{
				"step":            2,
				"instruction":     "Create a readable backup outside .specify/project-cognition of the existing regular status file or conflicting path, and separately back up the validated graph-store file without editing either source.",
				"expected_result": "The backup location contains readable copies or a documented safe move plan for the conflicting path, while the original graph store remains unchanged.",
				"failure_branch":  "If a complete backup cannot be made, stop before changing permissions or moving anything and return the OS error to the repository owner.",
			},
			{
				"step":            3,
				"instruction":     "Restore owner-level write access on the status parent directory. If a backed-up directory, symlink, or special file occupies the exact status path, move that conflict to the approved backup location so the status path becomes absent; do not touch the graph store.",
				"expected_result": "The parent directory is writable by the normal operator account and the exact status path is absent or a regular writable file.",
				"failure_branch":  "If ownership policy, an active file lock, endpoint protection, or administrator policy still blocks access, stop and ask the responsible owner to resolve that specific OS error; do not repeatedly run repair-status.",
			},
			{
				"step":            4,
				"instruction":     "Run the exact resume argv through the project-pinned specify-runtime launcher, then retain its complete JSON result.",
				"expected_result": "The command exits zero, returns status=ok, and reports the repaired status path and active generation.",
				"failure_branch":  "If it returns a graph-owned rebuild action, follow that typed route. If it returns resolve_status_access again, stop and return the new cause_code, status_path, os_error, file type, owner, permissions, and sanitized JSON result.",
			},
		},
		"independent_verification": map[string]any{
			"argv":            verifyArgv,
			"expected_result": "The command exits zero and returns parseable JSON whose status_path names the repaired regular status file.",
			"failure_branch":  "If verification cannot read the status file, do not claim recovery; return its sanitized stderr together with the repair result.",
		},
		"evidence_to_return": []string{
			"the status-path file type, owner, and permissions after repair",
			"the exact cause_code, status_path, and os_error from any failed resume",
			"the sanitized JSON from the exact resume and independent verification commands",
			"never include tokens, credentials, unrelated environment variables, or graph-store contents",
		},
		"exact_resume": map[string]any{
			"argv":            resumeArgv,
			"expected_result": "Exit code 0 with status=ok; only then run independent verification and resume the caller after repair-status.",
			"failure_branch":  "Do not loop. Follow a returned graph-owned rebuild route or return the filesystem evidence requested above for a repeated status-access failure.",
		},
	}
}

func initEmptyCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("init-empty", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	paths = initEmptyPaths(paths)
	agreement, exists := runtimegate.CheckExisting(paths)
	if exists {
		if agreement.Status == "ok" {
			return writeJSON(stdout, map[string]any{
				"status":                  "ok",
				"readiness":               agreement.Readiness,
				"baseline_kind":           "",
				"active_generation_id":    agreement.StatusGenerationID,
				"status_path":             agreement.StatusPath,
				"graph_store_path":        agreement.GraphStorePath,
				"already_initialized":     true,
				"errors":                  []string{},
				"warnings":                []string{},
				"recommended_next_action": agreement.RecommendedNextAction,
			})
		}
		payload := runtimegate.BlockedPayload(paths, agreement)
		payload["already_initialized"] = false
		return writeErrorJSON(stdout, payload)
	}
	if !store.GreenfieldEmptyEligible(paths.Root) {
		return writeJSON(stdout, map[string]any{
			"status":              "declined",
			"readiness":           rt.NeedsRebuildReadiness,
			"baseline_kind":       "",
			"already_initialized": false,
			"status_path":         rt.RelativeRuntimePath(paths, paths.StatusPath),
			"graph_store_path":    ".specify/project-cognition/project-cognition.db",
			"errors":              []string{},
			"warnings":            []string{"project has non-scaffold files; greenfield empty baseline was not created"},
		})
	}
	st, err := store.Open(paths)
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "blocked", "readiness": rt.BlockedReadiness, "errors": []string{err.Error()}, "warnings": []string{}})
	}
	defer st.Close()
	generationID, err := st.InitializeGreenfieldEmpty(context.Background())
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "blocked", "readiness": rt.BlockedReadiness, "errors": []string{err.Error()}, "warnings": []string{}})
	}
	status := rt.DefaultStatus(paths)
	status.Status = "ok"
	status.Freshness = rt.ReadyFreshness
	status.Readiness = rt.ReadyReadiness
	status.RecommendedNextAction = "use_project_cognition"
	status.GraphReady = true
	status.ActiveGenerationID = generationID
	status.QueryContractVersion = 1
	status.UpdateContractVersion = 1
	status.BaselineKind = rt.BaselineKindGreenfieldEmpty
	if err := rt.WriteStatus(paths, status); err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "blocked", "readiness": rt.BlockedReadiness, "errors": []string{err.Error()}, "warnings": []string{}, "recovery_action": runtimegate.RepairStatusAction})
	}
	return writeJSON(stdout, map[string]any{
		"status":               "ok",
		"readiness":            rt.ReadyReadiness,
		"baseline_kind":        rt.BaselineKindGreenfieldEmpty,
		"active_generation_id": generationID,
		"status_path":          rt.RelativeRuntimePath(paths, paths.StatusPath),
		"graph_store_path":     ".specify/project-cognition/project-cognition.db",
		"already_initialized":  false,
		"errors":               []string{},
		"warnings":             []string{},
	})
}

func initEmptyPaths(paths rt.Paths) rt.Paths {
	cwd, err := os.Getwd()
	if err != nil {
		return paths
	}
	cwd, err = filepath.Abs(cwd)
	if err != nil {
		return paths
	}
	homeCaptured := false
	home, err := os.UserHomeDir()
	if err == nil {
		if home, err = filepath.Abs(home); err == nil {
			homeCaptured = samePath(paths.Root, home)
		}
	}
	rootCaptured := isFilesystemRoot(paths.Root)
	if samePath(cwd, paths.Root) || (!homeCaptured && !rootCaptured) {
		return paths
	}
	runtimeDir := filepath.Join(cwd, rt.SpecifyDir, rt.CognitionDir)
	return rt.Paths{
		Root:         cwd,
		RuntimeDir:   runtimeDir,
		StatusPath:   filepath.Join(runtimeDir, rt.StatusFileName),
		DatabasePath: filepath.Join(runtimeDir, rt.DBFileName),
	}
}

func generateIgnoreCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("generate-ignore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	paths = initEmptyPaths(paths)
	path, created, err := ignore.WriteStarterIgnoreFile(paths.Root)
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{
			"status":   "error",
			"errors":   []string{err.Error()},
			"warnings": []string{},
		})
	}
	status := "exists"
	if created {
		status = "created"
	}
	suggestions := ignore.PendingStarterIgnoreSuggestions(paths.Root)
	reviewRequired := len(suggestions) > 0
	payload := map[string]any{
		"status":          status,
		"path":            rt.RelativeRuntimePath(paths, path),
		"review_required": reviewRequired,
		"errors":          []string{},
		"warnings":        []string{},
	}
	if reviewRequired {
		payload["suggested_patterns"] = suggestions
	}
	return writeJSON(stdout, payload)
}

func confirmIgnoreCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("confirm-ignore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var patterns stringList
	fs.Var(&patterns, "pattern", "Exact reviewed starter pattern to activate; repeat for a subset")
	allSuggested := fs.Bool("all-suggested", false, "Activate every pattern returned by generate-ignore")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("confirm-ignore supports only --format json"))
	}
	if *allSuggested && len(patterns) > 0 {
		return writeCompactErrorJSON(stdout, fmt.Errorf("confirm-ignore cannot combine --all-suggested with --pattern"))
	}
	paths = initEmptyPaths(paths)
	if *allSuggested {
		patterns = ignore.StarterIgnoreSuggestions(paths.Root)
	}
	confirmed, err := ignore.ActivateStarterIgnoreSuggestions(paths.Root, patterns)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, map[string]any{
		"status":             "confirmed",
		"path":               rt.RelativeRuntimePath(paths, ignore.StarterIgnorePath(paths.Root)),
		"review_required":    false,
		"confirmed_patterns": confirmed,
		"next_action":        "run_scan_set",
	})
}

func scanSetCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var scopes stringList
	fs.Var(&scopes, "scope", "Repository-relative file or directory scope")
	fs.Var(&scopes, "path", "Repository-relative file or directory scope")
	out := fs.String("out", scanset.DefaultOutputPath, "Repository-relative output file")
	maxBytes := fs.Int64("max-bytes", 0, "Skip files larger than this many bytes when greater than zero")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := scanset.Resolve(paths, scanset.Input{
		Scopes:   scopes,
		Out:      *out,
		MaxBytes: *maxBytes,
	})
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	return writeCompactJSON(stdout, payload)
}

func scanFormatsCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-formats", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scanSetPath := fs.String("scan-set", scanset.DefaultOutputPath, "Repository-relative canonical scan-set file")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-formats supports only --format json"))
	}
	payload, err := scanworkbench.InventoryFormats(paths, scanworkbench.FormatInventoryInput{ScanSetPath: *scanSetPath})
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func scanPolicyStageCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-policy-stage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	proposalJSON := fs.String("proposal-json", "", "Agent-authored grouped scan policy proposal JSON (inline JSON, @path, or - for stdin)")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-policy-stage supports only --format json"))
	}
	data, err := resolveScanPolicyProposalJSON(*proposalJSON, paths.Root)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	var input scanworkbench.StageFormatPolicyInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return writeCompactErrorJSON(stdout, fmt.Errorf("decode scan policy proposal: %w", err))
	}
	if err := requireJSONEOF(decoder); err != nil {
		return writeCompactErrorJSON(stdout, fmt.Errorf("decode scan policy proposal: %w", err))
	}
	payload, err := scanworkbench.StageFormatPolicy(paths, input)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func scanPolicyConfirmCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-policy-confirm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	proposalDigest := fs.String("proposal-digest", "", "Exact staged proposal digest approved by the user")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-policy-confirm supports only --format json"))
	}
	payload, err := scanworkbench.ConfirmFormatPolicy(paths, scanworkbench.ConfirmFormatPolicyInput{ProposalDigest: *proposalDigest})
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func resolveScanPolicyProposalJSON(raw, projectRoot string) ([]byte, error) {
	const maxScanPolicyProposalBytes = 1024 * 1024
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("scan-policy-stage --proposal-json must not be empty")
	}
	if trimmed == "-" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, maxScanPolicyProposalBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read scan policy proposal from stdin: %w", err)
		}
		if len(data) > maxScanPolicyProposalBytes {
			return nil, fmt.Errorf("scan policy proposal exceeds %d bytes", maxScanPolicyProposalBytes)
		}
		return data, nil
	}
	if strings.HasPrefix(trimmed, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
		if path == "" {
			return nil, fmt.Errorf("scan-policy-stage --proposal-json @path requires a non-empty path")
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(projectRoot, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read scan policy proposal %s: %w", path, err)
		}
		if len(data) > maxScanPolicyProposalBytes {
			return nil, fmt.Errorf("scan policy proposal exceeds %d bytes", maxScanPolicyProposalBytes)
		}
		return data, nil
	}
	data := []byte(raw)
	if len(data) > maxScanPolicyProposalBytes {
		return nil, fmt.Errorf("scan policy proposal exceeds %d bytes", maxScanPolicyProposalBytes)
	}
	return data, nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	return fmt.Errorf("multiple JSON values are not allowed")
}

func scanPrepareCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-prepare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scanSetPath := fs.String("scan-set", scanset.DefaultOutputPath, "Repository-relative canonical scan-set file")
	packetSize := fs.Int("packet-size", 0, "Maximum concrete paths per packet; default 25")
	maxPaths := fs.Int("max-paths", 0, "Maximum concrete paths per packet; supersedes --packet-size")
	maxBytes := fs.Int64("max-bytes", 0, "Maximum estimated source bytes per packet")
	workerBudgetTokens := fs.Int64("worker-budget-tokens", 0, "Effective task-token budget per worker")
	contextWindowTokens := fs.Int64("context-window-tokens", 0, "Worker model context window")
	inheritedContextTokens := fs.Int64("inherited-context-tokens", 0, "Context already consumed before the task")
	systemSkillTokens := fs.Int64("system-skill-tokens", 0, "System, skill, and taskbook overhead")
	reservedOutputTokens := fs.Int64("reserved-output-tokens", 0, "Reserved result-output budget")
	reservedToolTokens := fs.Int64("reserved-tool-tokens", 0, "Reserved tool-output budget")
	reservedReasoningTokens := fs.Int64("reserved-reasoning-tokens", 0, "Reserved reasoning budget")
	safetyPercent := fs.Int("safety-percent", 75, "Percent of remaining context usable for scan input")
	includeGitIgnored := fs.Bool("include-gitignored", false, "Allow gitignored untracked source paths to use normal value classification")
	force := fs.Bool("force", false, "Replace an incompatible or in-progress scan workbench; validated scan cache remains reusable")
	fullRebuild := fs.Bool("full-rebuild", false, "Replace the workbench and bypass validated scan cache reuse")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-prepare supports only --format json"))
	}
	if *packetSize > 0 && *maxPaths > 0 {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-prepare cannot combine --packet-size with --max-paths"))
	}
	effectiveBudget, err := effectiveScanWorkerBudget(*workerBudgetTokens, *contextWindowTokens, []int64{
		*inheritedContextTokens, *systemSkillTokens, *reservedOutputTokens, *reservedToolTokens, *reservedReasoningTokens,
	}, *safetyPercent)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	payload, err := scanworkbench.Prepare(paths, scanworkbench.PrepareInput{
		ScanSetPath:            *scanSetPath,
		PacketSize:             *packetSize,
		MaxPaths:               *maxPaths,
		MaxBytes:               *maxBytes,
		WorkerBudgetTokens:     effectiveBudget,
		IncludeGitIgnored:      *includeGitIgnored,
		RequireConfirmedPolicy: true,
		Force:                  *force,
		FullRebuild:            *fullRebuild,
	})
	if err != nil {
		if handled := writeScanWorkbenchRecoveryJSON(stdout, err); handled {
			return 1
		}
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func effectiveScanWorkerBudget(direct int64, contextWindow int64, reserves []int64, safetyPercent int) (int64, error) {
	if direct < 0 || contextWindow < 0 {
		return 0, fmt.Errorf("scan worker token budgets must not be negative")
	}
	hasReserve := false
	for _, reserve := range reserves {
		if reserve < 0 {
			return 0, fmt.Errorf("scan worker context reserves must not be negative")
		}
		hasReserve = hasReserve || reserve > 0
	}
	if direct > 0 && contextWindow > 0 {
		return 0, fmt.Errorf("scan-prepare cannot combine --worker-budget-tokens with --context-window-tokens")
	}
	if direct > 0 && hasReserve {
		return 0, fmt.Errorf("scan-prepare cannot combine --worker-budget-tokens with context reserve flags")
	}
	if safetyPercent < 1 || safetyPercent > 100 {
		return 0, fmt.Errorf("scan worker safety percent must be between 1 and 100")
	}
	if direct > 0 {
		return direct, nil
	}
	if contextWindow == 0 {
		if hasReserve {
			return 0, fmt.Errorf("scan worker context reserve flags require --context-window-tokens")
		}
		return 0, nil
	}
	available := contextWindow
	for _, reserve := range reserves {
		if reserve >= available {
			return 0, fmt.Errorf("scan worker reserves exhaust the model context window")
		}
		available -= reserve
	}
	percent := int64(safetyPercent)
	budget := (available/100)*percent + ((available%100)*percent)/100
	if budget < 1 {
		return 0, fmt.Errorf("scan worker effective context budget is too small after reserves and safety margin")
	}
	return budget, nil
}

func scanLeaseCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-lease", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetID := fs.String("packet-id", "", "Pending packet identifier; defaults to the first pending packet")
	workerID := fs.String("worker-id", "", "Worker identifier")
	workerCapacityTokens := fs.Int64("worker-capacity-tokens", 0, "Effective context capacity of the selected worker")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-lease supports only --format json"))
	}
	payload, err := scanworkbench.Lease(paths, scanworkbench.LeaseInput{
		PacketID: *packetID, WorkerID: *workerID, WorkerCapacityTokens: *workerCapacityTokens,
	})
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func scanPacketCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-packet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetID := fs.String("packet-id", "", "Prepared or leased scan packet identifier")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-packet supports only --format json"))
	}
	payload, err := scanworkbench.Packet(paths, *packetID)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func scanCheckpointCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-checkpoint", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetID := fs.String("packet-id", "", "Leased packet identifier")
	attemptID := fs.String("attempt-id", "", "Active lease attempt identifier")
	resultPath := fs.String("result", "", "Cumulative checkpoint result JSON")
	resultJSON := fs.String("result-json", "", "Inline cumulative checkpoint result JSON")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-checkpoint supports only --format json"))
	}
	hasResultPath := strings.TrimSpace(*resultPath) != ""
	hasResultJSON := strings.TrimSpace(*resultJSON) != ""
	if hasResultPath == hasResultJSON {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-checkpoint requires exactly one of --result or --result-json (inline JSON, @path, or - for stdin)"))
	}
	canonicalResult := ""
	var err error
	var resultBytes []byte
	if hasResultPath {
		canonicalResult, err = canonicalPendingScanResult(paths, *packetID, *resultPath, true)
		if err != nil {
			return writeCompactErrorJSON(stdout, err)
		}
	} else {
		resultBytes, err = resolveScanCheckpointResultJSON(*resultJSON, paths.Root)
		if err != nil {
			return writeCompactErrorJSON(stdout, err)
		}
	}
	payload, err := scanworkbench.Checkpoint(paths, scanworkbench.CheckpointInput{
		PacketID: *packetID, AttemptID: *attemptID, ResultPath: canonicalResult, ResultJSON: resultBytes,
	})
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

// resolveScanCheckpointResultJSON loads --result-json from inline text, @path,
// or stdin (-). Prefer @path on Windows when the packet JSON is large.
func resolveScanCheckpointResultJSON(raw, projectRoot string) ([]byte, error) {
	const maxScanCheckpointJSONBytes = 16 * 1024 * 1024
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("scan-checkpoint --result-json must not be empty")
	}
	if trimmed == "-" {
		limited := io.LimitReader(os.Stdin, int64(maxScanCheckpointJSONBytes)+1)
		data, err := io.ReadAll(limited)
		if err != nil {
			return nil, fmt.Errorf("scan-checkpoint --result-json - failed to read stdin: %w", err)
		}
		if len(data) > maxScanCheckpointJSONBytes {
			return nil, fmt.Errorf("scan-checkpoint --result-json exceeds %d bytes", maxScanCheckpointJSONBytes)
		}
		return data, nil
	}
	if strings.HasPrefix(trimmed, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
		if path == "" {
			return nil, fmt.Errorf("scan-checkpoint --result-json @path requires a non-empty path")
		}
		if !filepath.IsAbs(path) {
			root := strings.TrimSpace(projectRoot)
			if root == "" {
				root = "."
			}
			path = filepath.Join(root, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("scan-checkpoint --result-json @path could not read %s: %w", path, err)
		}
		if len(data) > maxScanCheckpointJSONBytes {
			return nil, fmt.Errorf("scan-checkpoint --result-json exceeds %d bytes", maxScanCheckpointJSONBytes)
		}
		return data, nil
	}
	data := []byte(raw)
	if len(data) > maxScanCheckpointJSONBytes {
		return nil, fmt.Errorf("scan-checkpoint --result-json exceeds %d bytes", maxScanCheckpointJSONBytes)
	}
	return data, nil
}

func scanYieldCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths, requeue bool) int {
	name := "scan-yield"
	if requeue {
		name = "scan-requeue"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetID := fs.String("packet-id", "", "Leased packet identifier")
	attemptID := fs.String("attempt-id", "", "Active lease attempt identifier")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("%s supports only --format json", name))
	}
	input := scanworkbench.YieldInput{PacketID: *packetID, AttemptID: *attemptID}
	var payload scanworkbench.YieldPayload
	var err error
	if requeue {
		payload, err = scanworkbench.Requeue(paths, input)
	} else {
		payload, err = scanworkbench.Yield(paths, input)
	}
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func scanStatusCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-status supports only --format json"))
	}
	payload, err := scanworkbench.Status(paths)
	if err != nil {
		if handled := writeScanWorkbenchRecoveryJSON(stdout, err); handled {
			return 1
		}
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func writeScanWorkbenchRecoveryJSON(w io.Writer, err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	payload := map[string]any{
		"status":               "blocked",
		"readiness":            rt.BlockedReadiness,
		"completion_allowed":   false,
		"bypass_allowed":       false,
		"error_classification": "scan_workbench_contract",
		"errors":               []string{message},
		"warnings":             []string{},
	}
	switch {
	case strings.Contains(message, "rerun scan-prepare with --force"):
		payload["recovery_action"] = scanWorkbenchForceRebuildAction
		payload["recovery_detail"] = "backup any needed scan workbench artifacts, then rerun scan-prepare with --force to rebuild the workbench"
		payload["recovery_argv"] = []string{"specify-runtime", "cognition", "scan-prepare", "--force", "--format", "json"}
	case strings.Contains(message, "v2 workbench identity is missing"), strings.Contains(message, "requires a v2 workbench queue"):
		payload["recovery_action"] = scanWorkbenchBackupRebuildAction
		payload["recovery_detail"] = "backup the existing scan workbench directory, then rebuild it with scan-prepare --force instead of editing queue JSON by hand"
		payload["recovery_argv"] = []string{"specify-runtime", "cognition", "scan-prepare", "--force", "--format", "json"}
	case strings.Contains(message, "unsupported legacy status must be removed or repaired before scan-prepare"):
		payload["recovery_action"] = runtimegate.RepairStatusAction
		payload["recovery_detail"] = "repair or replace the incompatible status.json before rebuilding scan workbench state"
	default:
		return false
	}
	return writeCompactJSON(w, payload) == 0
}

func scanAcceptCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scan-accept", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetID := fs.String("packet-id", "", "Prepared scan packet identifier")
	attemptID := fs.String("attempt-id", "", "Active lease attempt identifier")
	resultPath := fs.String("result", "", "Worker result JSON; defaults to the packet pending-results path")
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-accept supports only --format json"))
	}
	if strings.TrimSpace(*packetID) == "" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("scan-accept requires --packet-id"))
	}
	canonicalResult, err := canonicalPendingScanResult(paths, *packetID, *resultPath, false)
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	payload, err := scanworkbench.Accept(paths, scanworkbench.AcceptInput{
		PacketID:   *packetID,
		AttemptID:  *attemptID,
		ResultPath: canonicalResult,
	})
	if err != nil {
		return writeCompactErrorJSON(stdout, err)
	}
	return writeCompactJSON(stdout, payload)
}

func canonicalPendingScanResult(paths rt.Paths, packetID string, raw string, required bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if required {
			return "", fmt.Errorf("scan-checkpoint requires --result at the CLI-designated pending result path")
		}
		return "", nil
	}
	expectedDir := filepath.Join(paths.RuntimeDir, "workbench", "pending-results")
	expectedName := strings.TrimSpace(packetID) + ".json"
	candidate := filepath.FromSlash(raw)
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(paths.Root, candidate)
	}
	candidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(expectedDir, candidate)
	if err != nil || filepath.Clean(rel) != expectedName {
		return "", fmt.Errorf("scan result must use the CLI-designated pending result path for packet %s", packetID)
	}
	info, err := os.Lstat(candidate)
	if err != nil {
		return "", fmt.Errorf("inspect pending scan result: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("pending scan result must be a regular non-symlink file")
	}
	const maxWorkerResultBytes = int64(16 * 1024 * 1024)
	if info.Size() > maxWorkerResultBytes {
		return "", fmt.Errorf("pending scan result exceeds the 16 MiB limit")
	}
	return candidate, nil
}

func isFilesystemRoot(path string) bool {
	cleaned := filepath.Clean(path)
	volume := filepath.VolumeName(cleaned)
	if volume != "" {
		return samePath(cleaned, volume+string(os.PathSeparator))
	}
	return cleaned == string(os.PathSeparator)
}

func samePath(left string, right string) bool {
	left = filepath.Clean(left)
	right = filepath.Clean(right)
	if os.PathSeparator == '\\' {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func markDirtyCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("mark-dirty", flag.ContinueOnError)
	fs.SetOutput(stderr)
	reason := fs.String("reason", "", "Dirty reason")
	originCommand := fs.String("origin-command", "", "Origin command")
	originFeatureDir := fs.String("origin-feature-dir", "", "Origin feature directory")
	originLaneID := fs.String("origin-lane-id", "", "Origin lane id")
	packetFile := fs.String("packet-file", "", "Worker packet JSON")
	var scope stringList
	fs.Var(&scope, "scope", "Dirty scope path")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *reason == "" && fs.NArg() > 0 {
		*reason = strings.Join(fs.Args(), " ")
	}
	status, err := update.MarkDirty(paths, update.DirtyInput{
		Reason:           *reason,
		OriginCommand:    *originCommand,
		OriginFeatureDir: *originFeatureDir,
		OriginLaneID:     *originLaneID,
		ScopePaths:       scope,
		PacketFile:       *packetFile,
	})
	return writeCommandResult(stdout, stderr, paths, status, err)
}

func statusTransitionCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths, fn func(rt.Paths) (rt.Status, error)) int {
	fs := flag.NewFlagSet("transition", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	status, err := fn(paths)
	return writeCommandResult(stdout, stderr, paths, status, err)
}

func recordRefreshCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("record-refresh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	reason := fs.String("reason", "manual", "Refresh reason")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	status, err := update.RecordRefresh(paths, *reason)
	return writeCommandResult(stdout, stderr, paths, status, err)
}

func completeRefreshCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("complete-refresh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	basis := fs.String("basis", "validated-update", "Validated refresh basis")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	status, err := update.CompleteRefresh(paths, *basis)
	return writeCommandResult(stdout, stderr, paths, status, err)
}

func refreshTopicsCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("refresh-topics", flag.ContinueOnError)
	fs.SetOutput(stderr)
	reason := fs.String("reason", "topic-refresh", "Refresh reason")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	status, err := update.RefreshTopics(paths, fs.Args(), *reason)
	return writeCommandResult(stdout, stderr, paths, status, err)
}

func jsonOnlyCommand(args []string, stdout io.Writer, stderr io.Writer, payload any) int {
	fs := flag.NewFlagSet("json", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	code := writeJSON(stdout, payload)
	if code != 0 {
		return code
	}
	if payloadBlocked(payload) {
		return 1
	}
	return 0
}

func validateScanCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	return validateScanCommandWithValidator(args, stdout, stderr, paths, validation.ValidateScan)
}

func validateScanCommandWithValidator(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths, validate func(rt.Paths) validation.GatePayload) int {
	fs := flag.NewFlagSet("validate-scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "json", "Output format: json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "json" {
		return writeCompactErrorJSON(stdout, fmt.Errorf("validate-scan supports only --format json"))
	}
	fingerprint, _, fingerprintErr := scanreceipt.ComputeFingerprint(paths)
	payload := validate(paths)
	if payload.Status == "ok" && payload.Readiness == "scan_ready" {
		var receiptErr error
		cacheRequired := false
		if fingerprintErr != nil {
			receiptErr = fingerprintErr
		} else {
			_, cacheRequired, receiptErr = scanreceipt.CreateExpected(paths, payload.Readiness, &fingerprint)
		}
		if receiptErr != nil {
			payload.Status = "blocked"
			payload.Readiness = rt.BlockedReadiness
			payload.CompletionAllowed = false
			payload.ErrorClassification = "scan_receipt_integrity"
			payload.Errors = append(payload.Errors, fmt.Sprintf("write scan-receipt.json: %v", receiptErr))
		} else if cacheRequired {
			cachePayload, cacheErr := scanworkbench.SnapshotValidatedScanCache(paths)
			if cacheErr != nil {
				payload.Warnings = append(payload.Warnings, fmt.Sprintf("validated scan cache was not refreshed: %v", cacheErr))
			} else {
				if payload.Details == nil {
					payload.Details = map[string]any{}
				}
				payload.Details["scan_cache"] = cachePayload
			}
		}
	}
	if code := writeJSON(stdout, payload); code != 0 {
		return code
	}
	if payloadBlocked(payload) {
		return 1
	}
	return 0
}

func validateBuildCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("validate-build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload := validation.ValidateBuild(paths)
	receiptErr := update.RecordValidateBuildReceipt(paths, payload.Status, payload.Gate, payload.Readiness)
	if code := writeJSON(stdout, payload); code != 0 {
		return code
	}
	if receiptErr != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: record validate-build receipt: %v\n", receiptErr)
		return 1
	}
	if payloadBlocked(payload) {
		return 1
	}
	return 0
}

func buildFromScanCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("build-from-scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := build.Run(paths)
	if err != nil && payload.Status == "" {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	code := writeJSON(stdout, payload)
	if code != 0 {
		return code
	}
	if err != nil {
		return 1
	}
	if payloadBlocked(payload) {
		return 1
	}
	return 0
}

func payloadBlocked(payload any) bool {
	data, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return false
	}
	return stringField(obj, "status") == "blocked" || stringField(obj, "readiness") == "blocked"
}

func stringField(obj map[string]any, key string) string {
	value, _ := obj[key].(string)
	return strings.TrimSpace(strings.ToLower(value))
}

func publishMetadataCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("publish-runtime-metadata", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st, err := store.OpenExisting(paths)
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "error", "errors": []string{err.Error()}, "warnings": []string{}})
	}
	defer st.Close()
	activeGenerationID, err := st.ActiveGenerationID(context.Background())
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "error", "errors": []string{err.Error()}, "warnings": []string{}})
	}
	if activeGenerationID == "" {
		return writeErrorJSON(stdout, map[string]any{"status": "error", "errors": []string{"project-cognition.db has no active generation"}, "warnings": []string{}})
	}
	activeGenerationKind, err := st.ActiveGenerationKind(context.Background())
	if err != nil {
		return writeErrorJSON(stdout, map[string]any{"status": "error", "errors": []string{err.Error()}, "warnings": []string{}})
	}
	baselineKind := normalizeBaselineKind(activeGenerationKind)
	status, err := rt.ReadStatus(paths)
	if errors.Is(err, rt.ErrUnsupportedLegacy) {
		return writeErrorJSON(stdout, rt.UnsupportedLegacyPayload(paths))
	}
	if err != nil {
		status = rt.DefaultStatus(paths)
	}
	sparse := buildgate.ValidateSparsePathIndex(paths, st.DB(), activeGenerationID)
	if len(sparse.Errors) > 0 {
		status.Status = "blocked"
		status.Readiness = rt.BlockedReadiness
		status.ActiveGenerationID = activeGenerationID
		status.BaselineKind = baselineKind
		if err := st.MarkRuntimeMetadataBlocked(context.Background(), activeGenerationID, func() error {
			if err := rt.WriteStatus(paths, status); err != nil {
				return fmt.Errorf("write blocked status: %w", err)
			}
			return nil
		}); err != nil {
			payload := map[string]any{
				"status":                    "blocked",
				"readiness":                 rt.BlockedReadiness,
				"active_generation_id":      activeGenerationID,
				"sparse_path_index_details": sparse.Details,
				"warnings":                  sparse.Warnings,
			}
			if strings.HasPrefix(err.Error(), "write blocked status:") {
				sparse.Errors = append(sparse.Errors, err.Error())
				payload["recovery_action"] = runtimegate.RepairStatusAction
				payload["errors"] = sparse.Errors
				code := writeJSON(stdout, payload)
				if code != 0 {
					return code
				}
				return 1
			}
			sparse.Errors = append(sparse.Errors, fmt.Sprintf("write blocked DB metadata: %v", err))
			payload["errors"] = sparse.Errors
			code := writeJSON(stdout, payload)
			if code != 0 {
				return code
			}
			return 1
		}
		code := writeJSON(stdout, map[string]any{
			"status":                    "blocked",
			"readiness":                 rt.BlockedReadiness,
			"active_generation_id":      activeGenerationID,
			"sparse_path_index_details": sparse.Details,
			"errors":                    sparse.Errors,
			"warnings":                  sparse.Warnings,
		})
		if code != 0 {
			return code
		}
		return 1
	}
	status.Status = "ok"
	status.Freshness = rt.ReadyFreshness
	status.Readiness = rt.ReadyReadiness
	status.RecommendedNextAction = "use_project_cognition"
	status.GraphReady = true
	status.ActiveGenerationID = activeGenerationID
	status.BaselineKind = baselineKind
	status.QueryContractVersion = 1
	status.UpdateContractVersion = 1
	meta, readyGenerationID, err := st.PublishRuntimeMetadata(context.Background(), activeGenerationID, baselineKind, func() error {
		if err := rt.WriteStatus(paths, status); err != nil {
			return fmt.Errorf("write ready status: %w", err)
		}
		return nil
	})
	if err != nil {
		payload := map[string]any{"status": "error", "errors": []string{err.Error()}, "warnings": []string{}}
		if strings.HasPrefix(err.Error(), "write ready status:") {
			payload["recovery_action"] = runtimegate.RepairStatusAction
			code := writeJSON(stdout, payload)
			if code != 0 {
				return code
			}
			return 1
		}
		return writeErrorJSON(stdout, payload)
	}
	if readyGenerationID != activeGenerationID {
		return writeErrorJSON(stdout, map[string]any{"status": "error", "errors": []string{fmt.Sprintf("ready DB metadata active generation mismatch: got %s, want %s", readyGenerationID, activeGenerationID)}, "warnings": []string{}})
	}
	return writeJSON(stdout, map[string]any{
		"status":               "ok",
		"metadata":             meta,
		"active_generation_id": activeGenerationID,
		"status_path":          status.StatusPath,
		"graph_store_path":     status.GraphStorePath,
		"errors":               []string{},
		"warnings":             []string{},
	})
}

func normalizeBaselineKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case "", "full":
		return rt.BaselineKindBrownfieldFull
	default:
		return strings.TrimSpace(kind)
	}
}

func changesCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("changes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var changed stringList
	fs.Var(&changed, "changed-path", "Explicit changed path")
	fs.Var(&changed, "changed-paths", "Explicit changed path")
	since := fs.String("since", "", "Baseline commit")
	head := fs.String("head", "", "Head commit")
	includeWorkingTree := fs.Bool("include-working-tree", true, "Include working tree changes")
	includeUntracked := fs.Bool("include-untracked", true, "Include untracked paths")
	intent := fs.String("intent", "", "Agent intent")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := changes.Run(paths, changes.Input{
		Since:              *since,
		Head:               *head,
		IncludeWorkingTree: *includeWorkingTree,
		IncludeUntracked:   *includeUntracked,
		ExplicitPaths:      changed,
		Intent:             *intent,
	})
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func closeoutPlanCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("closeout-plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var changed stringList
	fs.Var(&changed, "changed-path", "Explicit changed path")
	fs.Var(&changed, "changed-paths", "Explicit changed path")
	workflow := fs.String("workflow", "", "Workflow name")
	reason := fs.String("reason", "workflow-finalize", "Closeout reason")
	intent := fs.String("intent", "", "Agent intent")
	since := fs.String("since", "", "Baseline commit")
	head := fs.String("head", "", "Head commit")
	deltaSession := fs.String("delta-session", "", "Delta session id")
	scopeDir := fs.String("scope-dir", "", "Mutation receipt scope directory")
	featureDir := fs.String("feature-dir", "", "Mutation feature scope directory")
	projectRoot := fs.String("project-root", "", "Project root (defaults to current project)")
	scopeMode := fs.String("scope-mode", "explicit", "Closeout scope mode: explicit or repository_diff")
	includeWorkingTree := fs.Bool("include-working-tree", true, "Include working tree changes")
	includeUntracked := fs.Bool("include-untracked", true, "Include untracked paths")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	explicitRoot := flagWasSet(fs, "project-root")
	if explicitRoot {
		root := strings.TrimSpace(*projectRoot)
		if root == "" {
			return writeCompactErrorJSON(stdout, errors.New("--project-root must not be empty"))
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			return writeCompactErrorJSON(stdout, fmt.Errorf("--project-root must name an existing directory: %s", root))
		}
		paths, err = rt.ResolvePaths(root)
		if err != nil {
			return writeCompactErrorJSON(stdout, fmt.Errorf("resolve --project-root: %w", err))
		}
		resolvedInfo, err := os.Stat(paths.Root)
		if err != nil || !os.SameFile(info, resolvedInfo) {
			return writeCompactErrorJSON(stdout, fmt.Errorf("--project-root must name the project root, not an ancestor-discovered project: %s", root))
		}
	}
	closeoutScopeDir := strings.TrimSpace(*scopeDir)
	if closeoutScopeDir == "" {
		closeoutScopeDir = strings.TrimSpace(*featureDir)
	}
	payload, err := closeout.Run(paths, closeout.Input{
		Workflow:           *workflow,
		Reason:             *reason,
		Intent:             *intent,
		Since:              *since,
		Head:               *head,
		IncludeWorkingTree: *includeWorkingTree,
		IncludeUntracked:   *includeUntracked,
		ExplicitPaths:      changed,
		DeltaSessionID:     *deltaSession,
		ScopeDir:           closeoutScopeDir,
		ScopeMode:          *scopeMode,
	})
	if explicitRoot && err == nil && payload.Status == "ok" {
		if len(payload.ApplyArgv) > 0 {
			payload.ApplyArgv = append(payload.ApplyArgv, "--project-root", paths.Root)
		}
		if len(payload.RegistrationApplyArgv) > 0 {
			payload.RegistrationApplyArgv = append(payload.RegistrationApplyArgv, "--project-root", paths.Root)
		}
		payload.CommandSafetyNote += ". Execute low-level update_argv and, if present, delta_append_draft.argv_prefix with the project root as the working directory."
	}
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func updateCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var changed stringList
	var scopes stringList
	var behaviorSurfaces stringList
	var generatedSurfaces stringList
	var stateContracts stringList
	var verification stringList
	var knownUnknowns stringList
	var confidenceNotes stringList
	var userDecisions stringList
	fs.Var(&changed, "changed-paths", "Changed path")
	fs.Var(&changed, "changed-path", "Changed path")
	fs.Var(&scopes, "scope", "Scope path")
	fs.Var(&behaviorSurfaces, "behavior-surface", "Behavior surface")
	fs.Var(&generatedSurfaces, "generated-surface", "Generated surface note")
	fs.Var(&stateContracts, "state-contract", "State contract")
	fs.Var(&verification, "verification", "Verification evidence")
	fs.Var(&knownUnknowns, "known-unknown", "Known unknown")
	fs.Var(&confidenceNotes, "confidence-note", "Confidence note")
	fs.Var(&userDecisions, "user-decision", "User decision")
	reason := fs.String("reason", "update", "Update reason")
	workflow := fs.String("workflow", "", "Workflow name")
	deltaSession := fs.String("delta-session", "", "Delta session id")
	commitRange := fs.String("commit-range", "", "Commit range base..head")
	payloadJSON := fs.String("payload-json", "", "Inline structured update payload JSON")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if flagWasSet(fs, "payload-json") && strings.TrimSpace(*payloadJSON) == "" {
		fmt.Fprintln(stderr, "specify-runtime cognition: --payload-json must not be empty")
		return 2
	}
	if len(*payloadJSON) > 16*1024*1024 {
		fmt.Fprintln(stderr, "specify-runtime cognition: --payload-json exceeds the 16 MiB limit")
		return 2
	}
	payload, err := update.RunUpdate(paths, update.UpdateInput{
		ChangedPaths:      changed,
		ScopePaths:        scopes,
		Reason:            *reason,
		DeltaSessionID:    *deltaSession,
		CommitRange:       *commitRange,
		PayloadJSON:       *payloadJSON,
		Workflow:          *workflow,
		BehaviorSurfaces:  behaviorSurfaces,
		GeneratedSurfaces: generatedSurfaces,
		StateContracts:    stateContracts,
		Verification:      verificationEvidenceFromCLI(verification),
		KnownUnknowns:     knownUnknowns,
		ConfidenceNotes:   confidenceNotes,
		UserDecisions:     userDecisions,
	})
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func scopedRegisterCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("scoped-register", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputJSON := fs.String("input-json", "", "Scoped registration JSON (inline, @path, or - for stdin)")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	data, err := readProjectJSONInput(*inputJSON, paths.Root, flagWasSet(fs, "input-json"))
	if err != nil {
		return writeCompactErrorJSON(stdout, fmt.Errorf("read scoped registration input: %w", err))
	}
	request, canonical, err := scopedregistration.Parse(data)
	if err != nil {
		return writeCompactErrorJSON(stdout, fmt.Errorf("decode scoped registration input: %w", err))
	}
	payload, err := scopedregistration.Apply(context.Background(), paths, request, canonical)
	if err != nil {
		payload.Status = "blocked"
		return writeBlockedJSON(stdout, map[string]any{
			"status":   "blocked",
			"summary":  "scoped registration blocked",
			"blockers": []string{err.Error()},
			"data":     payload,
		})
	}
	return writeJSON(stdout, payload)
}

func readProjectJSONInput(raw, projectRoot string, provided bool) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if !provided || raw == "" || raw == "-" {
		return readInlineJSONOrStdin(raw, false)
	}
	if strings.HasPrefix(raw, "@") {
		rel := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if rel == "" {
			return nil, fmt.Errorf("@path must not be empty")
		}
		if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
			return nil, fmt.Errorf("@path must be project-relative")
		}
		path := filepath.Join(projectRoot, filepath.FromSlash(rel))
		resolved, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		base, err := filepath.Abs(projectRoot)
		if err != nil {
			return nil, err
		}
		if relative, err := filepath.Rel(base, resolved); err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
			return nil, fmt.Errorf("@path escapes project root")
		}
		return os.ReadFile(resolved)
	}
	return readInlineJSONOrStdin(raw, true)
}

func verificationEvidenceFromCLI(values []string) []update.VerificationEvidence {
	out := make([]update.VerificationEvidence, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		var structured update.VerificationEvidence
		if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &structured) == nil {
			out = append(out, structured)
			continue
		}
		out = append(out, update.VerificationEvidence{Command: trimmed, Result: update.ResultRecorded})
	}
	return out
}

func lexiconCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("lexicon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intent := fs.String("intent", "", "Intent")
	text := fs.String("query", "", "Query text")
	limit := fs.Int("limit", 10, "Limit")
	offset := fs.Int("offset", 0, "Alias catalog offset")
	catalogRevision := fs.String("catalog-revision", "", "Expected catalog snapshot revision from next_argv")
	mode := fs.String("mode", "", "Lexicon mode")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := query.LexiconWithOptions(paths, query.LexiconInput{
		Intent:          *intent,
		Query:           *text,
		Limit:           *limit,
		Offset:          *offset,
		Mode:            *mode,
		CatalogRevision: *catalogRevision,
	})
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func queryCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intent := fs.String("intent", "", "Intent")
	text := fs.String("query", "", "Query text")
	expanded := fs.String("expanded-query", "", "Expanded query")
	planJSON := fs.String("query-plan", "", "Inline query plan JSON")
	var pathHints stringList
	fs.Var(&pathHints, "paths", "Path hint")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.HasPrefix(strings.TrimSpace(*planJSON), "@") {
		fmt.Fprintln(stderr, "specify-runtime cognition: query plan file input is disabled; pass bounded JSON inline with --query-plan")
		return 2
	}
	if len(*planJSON) > 16*1024*1024 {
		fmt.Fprintln(stderr, "specify-runtime cognition: --query-plan exceeds the 16 MiB limit")
		return 2
	}
	plan, diagnostics, err := query.ParsePlanWithDiagnostics(*planJSON, "")
	if err != nil {
		var planErr *query.PlanParseError
		if errors.As(err, &planErr) {
			return writeQueryPlanDiagnostics(stdout, stderr, planErr)
		}
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	payload, err := query.Run(paths, query.QueryInput{
		Intent:                 *intent,
		Query:                  *text,
		ExpandedQuery:          *expanded,
		Paths:                  pathHints,
		Plan:                   plan,
		PlanDiagnostics:        diagnostics,
		RequireExplicitBinding: true,
	})
	if err != nil {
		var planErr *query.PlanParseError
		if errors.As(err, &planErr) {
			return writeQueryPlanDiagnostics(stdout, stderr, planErr)
		}
		return writeCommandResult(stdout, stderr, paths, payload, err)
	}
	if payload.ResolutionState != query.QueryResolutionResolvedExact && payload.ResolutionState != query.QueryResolutionGreenfield {
		return writeBlockedJSON(stdout, payload)
	}
	return writeJSON(stdout, payload)
}

func writeQueryPlanDiagnostics(stdout io.Writer, stderr io.Writer, planErr *query.PlanParseError) int {
	fmt.Fprintln(stderr, "specify-runtime cognition: query plan diagnostics require repair")
	resolutionState := "invalid_query_plan"
	for _, message := range planErr.Errors {
		if strings.HasPrefix(message, "query_plan_binding_required:") {
			resolutionState = query.QueryResolutionBindingRequired
			break
		}
	}
	payload := map[string]any{
		"epistemic_contract": query.NewEpistemicContract(),
		"status":             "error",
		"readiness":          rt.BlockedReadiness,
		"resolution_state":   resolutionState,
		"errors":             planErr.Errors,
		"warnings":           planErr.Warnings,
		"repair_hints":       planErr.RepairHints,
		"expected_shape":     planErr.ExpectedShape,
	}
	if resolutionState == query.QueryResolutionBindingRequired {
		payload["status"] = "blocked"
		return writeBlockedJSON(stdout, payload)
	}
	return writeErrorJSON(stdout, payload)
}

func semanticIntakeCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("semantic-intake", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputJSON := fs.String("input-json", "", "Inline semantic intake JSON")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	data, err := readInlineJSONOrStdin(*inputJSON, flagWasSet(fs, "input-json"))
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: read semantic-intake input: %v\n", err)
		return 1
	}
	request, err := query.ParseSemanticIntakeRequest(data)
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	payload, err := query.RunSemanticIntake(paths, request)
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func semanticAuditCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("semantic-audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputJSON := fs.String("input-json", "", "Inline semantic audit JSON")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	data, err := readInlineJSONOrStdin(*inputJSON, flagWasSet(fs, "input-json"))
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: read semantic-audit input: %v\n", err)
		return 1
	}
	request, err := query.ParseSemanticAuditRequest(data)
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	payload, err := query.BuildSemanticAudit(request)
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func semanticAuditResumeCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("semantic-audit-resume", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inputJSON := fs.String("input-json", "", "Inline semantic audit resume validation JSON")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	data, err := readInlineJSONOrStdin(*inputJSON, flagWasSet(fs, "input-json"))
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: read semantic-audit-resume input: %v\n", err)
		return 1
	}
	baseDir := paths.Root
	request, missingFileValidation, err := parseSemanticAuditResumeCLIRequest(data, baseDir)
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	if missingFileValidation != nil {
		return writeJSON(stdout, *missingFileValidation)
	}
	payload, err := query.ValidateSemanticAuditResume(request)
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func parseSemanticAuditResumeCLIRequest(data []byte, baseDir string) (query.SemanticAuditResumeRequest, *query.SemanticAuditResumeValidation, error) {
	if request, err := query.ParseSemanticAuditResumeRequest(data); err == nil {
		return request, nil, nil
	}
	var envelope struct {
		Version            int                            `json:"version"`
		WorkflowState      query.SemanticAuditResumeState `json:"workflow_state"`
		SemanticAuditState query.SemanticAuditResumeState `json:"semantic_audit_state"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return query.SemanticAuditResumeRequest{}, nil, fmt.Errorf("parse semantic-audit-resume request: %w", err)
	}
	state := envelope.SemanticAuditState
	if state.SemanticAuditInputPath == "" && envelope.WorkflowState.SemanticAuditInputPath != "" {
		state = envelope.WorkflowState
	}
	inputPath, err := resolveSemanticAuditResumePath(baseDir, state.SemanticAuditInputPath)
	if err != nil {
		validation := query.BuildSemanticAuditResumeMissingFileValidation(state)
		return query.SemanticAuditResumeRequest{}, &validation, nil
	}
	outputPath, err := resolveSemanticAuditResumePath(baseDir, state.SemanticAuditOutputPath)
	if err != nil {
		validation := query.BuildSemanticAuditResumeMissingFileValidation(state)
		return query.SemanticAuditResumeRequest{}, &validation, nil
	}
	inputData, err := os.ReadFile(inputPath)
	if err != nil {
		validation := query.BuildSemanticAuditResumeMissingFileValidation(state)
		return query.SemanticAuditResumeRequest{}, &validation, nil
	}
	outputData, err := os.ReadFile(outputPath)
	if err != nil {
		validation := query.BuildSemanticAuditResumeMissingFileValidation(state)
		return query.SemanticAuditResumeRequest{}, &validation, nil
	}
	auditInput, err := query.ParseSemanticAuditRequest(inputData)
	if err != nil {
		return query.SemanticAuditResumeRequest{}, nil, err
	}
	auditOutput, err := parseSemanticAuditOutputArtifact(outputData)
	if err != nil {
		return query.SemanticAuditResumeRequest{}, nil, err
	}
	version := envelope.Version
	if version == 0 {
		version = 1
	}
	return query.SemanticAuditResumeRequest{
		Version:             version,
		SemanticAuditInput:  auditInput,
		SemanticAuditOutput: auditOutput,
		SemanticAuditState:  state,
	}, nil, nil
}

func resolveSemanticAuditResumePath(baseDir string, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "none") {
		return "", fmt.Errorf("semantic-audit-resume path is required")
	}
	if filepath.IsAbs(value) {
		return value, nil
	}
	if strings.TrimSpace(baseDir) == "" {
		baseDir = "."
	}
	return filepath.Join(baseDir, filepath.FromSlash(value)), nil
}

func parseSemanticAuditOutputArtifact(data []byte) (query.SemanticAuditArtifact, error) {
	var artifact query.SemanticAuditArtifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		return query.SemanticAuditArtifact{}, fmt.Errorf("parse semantic-audit output: %w", err)
	}
	if artifact.ArtifactType != "" {
		return artifact, nil
	}
	var wrapped struct {
		SemanticAuditOutput query.SemanticAuditArtifact `json:"semantic_audit_output"`
	}
	if err := json.Unmarshal(data, &wrapped); err != nil {
		return query.SemanticAuditArtifact{}, fmt.Errorf("parse semantic-audit output: %w", err)
	}
	if wrapped.SemanticAuditOutput.ArtifactType == "" {
		return query.SemanticAuditArtifact{}, fmt.Errorf("parse semantic-audit output: artifact_type is required")
	}
	return wrapped.SemanticAuditOutput, nil
}

func compassCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("compass", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intent := fs.String("intent", "", "Intent")
	text := fs.String("query", "", "Query text")
	semanticIntakeJSON := fs.String("semantic-intake-json", "", "Inline semantic intake JSON")
	planJSON := fs.String("query-plan", "", "Inline query plan JSON")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	inputMode := "query"
	var plan query.Plan
	var diagnostics query.PlanDiagnostics
	if flagWasSet(fs, "semantic-intake-json") && flagWasSet(fs, "query-plan") {
		fmt.Fprintln(stderr, "specify-runtime cognition: provide at most one of --semantic-intake-json or --query-plan")
		return 2
	}
	if strings.HasPrefix(strings.TrimSpace(*planJSON), "@") {
		fmt.Fprintln(stderr, "specify-runtime cognition: query plan file input is disabled; pass bounded JSON inline with --query-plan")
		return 2
	}
	if len(*planJSON) > 16*1024*1024 || len(*semanticIntakeJSON) > 16*1024*1024 {
		fmt.Fprintln(stderr, "specify-runtime cognition: inline semantic input exceeds the 16 MiB limit")
		return 2
	}
	if *planJSON != "" {
		var err error
		plan, diagnostics, err = query.ParsePlanWithDiagnostics(*planJSON, "")
		if err != nil {
			var planErr *query.PlanParseError
			if errors.As(err, &planErr) {
				fmt.Fprintf(stderr, "specify-runtime cognition: query plan diagnostics require repair\n")
				return writeErrorJSON(stdout, map[string]any{
					"epistemic_contract": query.NewEpistemicContract(),
					"status":             "error",
					"readiness":          rt.BlockedReadiness,
					"errors":             planErr.Errors,
					"warnings":           planErr.Warnings,
					"repair_hints":       planErr.RepairHints,
					"expected_shape":     planErr.ExpectedShape,
				})
			}
			fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
			return 1
		}
		inputMode = "query_plan"
	} else if *semanticIntakeJSON != "" {
		intake, err := query.ParseSemanticIntakeJSON([]byte(*semanticIntakeJSON))
		if err != nil {
			fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
			return 1
		}
		plan.SemanticIntake = intake
		inputMode = "semantic_intake"
	}

	payload, err := query.Compass(paths, query.CompassInput{
		Intent:          *intent,
		Query:           *text,
		Plan:            plan,
		PlanDiagnostics: diagnostics,
		InputMode:       inputMode,
	})
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func expandCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("expand", flag.ContinueOnError)
	fs.SetOutput(stderr)
	id := fs.String("id", "", "Expansion id")
	section := fs.String("section", "related_paths", "Expansion section")
	offset := fs.Int("offset", 0, "Claim evidence page offset")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	payload, err := query.Expand(paths, query.ExpandInput{ID: *id, Section: *section, Offset: *offset})
	return writeCommandResult(stdout, stderr, paths, payload, err)
}

func discoverCommand(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "Discovery root")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := reference.Discover(*root)
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	return writeJSON(stdout, payload)
}

func readCommand(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	project := fs.String("project", ".", "Project path")
	slice := fs.String("slice", "overview", "Slice name")
	var graphs stringList
	fs.Var(&graphs, "include-graph", "Graph name")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload, err := reference.Read(*project, *slice, graphs)
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	return writeJSON(stdout, payload)
}

func rebuildCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("rebuild", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	payload := map[string]any{
		"status":                  "blocked",
		"readiness":               rt.NeedsRebuildReadiness,
		"recommended_next_action": "run_map_scan_build",
		"errors":                  []string{},
		"warnings":                []string{"Run sp-map-scan, then sp-map-build to rebuild project cognition."},
		"status_path":             paths.StatusPath,
	}
	if *format == "json" {
		if code := writeJSON(stdout, payload); code != 0 {
			return code
		}
		return exitCodeBlocked
	}
	fmt.Fprintln(stdout, "Run /sp-map-scan, then /sp-map-build to rebuild project cognition.")
	return exitCodeBlocked
}

func deltaCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "specify-runtime cognition: delta subcommand is required")
		return 2
	}
	switch args[0] {
	case "begin":
		return deltaBeginCommand(args[1:], stdout, stderr, paths)
	case "append":
		return deltaAppendCommand(args[1:], stdout, stderr, paths)
	case "status":
		return deltaStatusCommand(args[1:], stdout, stderr, paths)
	default:
		fmt.Fprintf(stderr, "specify-runtime cognition: unknown delta subcommand: %s\n", args[0])
		return 2
	}
}

func deltaBeginCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("delta begin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	originCommand := fs.String("origin-command", "", "Origin command")
	originFeatureDir := fs.String("origin-feature-dir", "", "Origin feature directory")
	originLaneID := fs.String("origin-lane-id", "", "Origin lane id")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	gitMetadata := collectDeltaGitMetadata(paths.Root, deltaGitProbeTimeout, runGitCommand)
	session, err := delta.Begin(delta.BeginInput{
		Root:              paths.Root,
		RuntimeDir:        paths.RuntimeDir,
		OriginCommand:     *originCommand,
		OriginFeatureDir:  *originFeatureDir,
		OriginLaneID:      *originLaneID,
		BaseCommit:        gitMetadata.baseCommit,
		Branch:            gitMetadata.branch,
		InitialDirtyPaths: gitMetadata.initialDirty,
	})
	return writeCommandResult(stdout, stderr, paths, session, err)
}

type deltaGitMetadata struct {
	baseCommit   string
	branch       string
	initialDirty []string
}

type gitCommandRunner func(context.Context, string, ...string) (string, error)

func collectDeltaGitMetadata(root string, timeout time.Duration, run gitCommandRunner) deltaGitMetadata {
	if output, err := runGitProbe(root, timeout, run, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(output) != "true" {
		return deltaGitMetadata{}
	}

	metadata := deltaGitMetadata{}
	if output, err := runGitProbe(root, timeout, run, "rev-parse", "HEAD"); err == nil {
		metadata.baseCommit = strings.TrimSpace(output)
	}
	if output, err := runGitProbe(root, timeout, run, "branch", "--show-current"); err == nil {
		metadata.branch = strings.TrimSpace(output)
	}
	if output, err := runGitProbe(root, timeout, run, "status", "--porcelain=v1", "-z", "--untracked-files=all"); err == nil {
		metadata.initialDirty = parseDeltaGitStatusZ(output)
	}
	return metadata
}

func runGitProbe(root string, timeout time.Duration, run gitCommandRunner, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return run(ctx, root, args...)
}

func runGitCommand(ctx context.Context, root string, args ...string) (string, error) {
	stdout, err := rt.CommandOutputContext(ctx, root, nil, "git", args...)
	return string(stdout), err
}

func parseDeltaGitStatusZ(output string) []string {
	var paths []string
	fields := splitNUL(output)
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if len(field) < 4 {
			continue
		}
		code := strings.TrimSpace(field[:2])
		if code == "" {
			continue
		}
		path := field[3:]
		if (strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C")) && i+1 < len(fields) {
			i++
		}
		path = filepath.ToSlash(strings.TrimSpace(path))
		if path != "" {
			paths = append(paths, path)
		}
	}
	return uniqueDeltaStrings(paths)
}

func splitNUL(output string) []string {
	raw := strings.Split(output, "\x00")
	fields := make([]string, 0, len(raw))
	for _, field := range raw {
		if field != "" {
			fields = append(fields, field)
		}
	}
	return fields
}

func uniqueDeltaStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func deltaAppendCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("delta append", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sessionID := fs.String("session", "", "Delta session id")
	packetFile := fs.String("packet-file", "", "Worker packet JSON")
	eventType := fs.String("event-type", "event", "Delta event type")
	originCommand := fs.String("origin-command", "", "Origin command")
	originLaneID := fs.String("origin-lane-id", "", "Origin lane id")
	phase := fs.String("phase", "", "Workflow phase")
	confidence := fs.String("confidence", "", "Confidence")
	var changedPaths stringList
	var pathChangeJSON stringList
	var pathDispositionJSON stringList
	var readPaths stringList
	var behaviorSurfaces stringList
	var knownUnknowns stringList
	var verification stringList
	var generatedSurfaces stringList
	fs.Var(&changedPaths, "changed-path", "Changed path")
	fs.Var(&pathChangeJSON, "path-change", "Typed path change JSON object")
	fs.Var(&pathDispositionJSON, "path-disposition", "Planner path disposition decision JSON object")
	fs.Var(&readPaths, "read-path", "Read path")
	fs.Var(&behaviorSurfaces, "behavior-surface", "Behavior surface")
	fs.Var(&knownUnknowns, "known-unknown", "Known unknown")
	fs.Var(&verification, "verification", "Verification evidence")
	fs.Var(&generatedSurfaces, "generated-surface", "Generated surface note")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var event delta.Event
	var err error
	if *packetFile != "" {
		if len(pathChangeJSON) > 0 || len(pathDispositionJSON) > 0 {
			return writeCommandResult(stdout, stderr, paths, event, fmt.Errorf("delta append cannot combine --packet-file with --path-change or --path-disposition"))
		}
		event, err = delta.AppendPacketFile(paths.RuntimeDir, *sessionID, *packetFile)
	} else {
		pathChanges, parseErr := parsePathChangeJSON(pathChangeJSON)
		if parseErr != nil {
			return writeCommandResult(stdout, stderr, paths, event, parseErr)
		}
		pathDispositions, parseErr := parsePathDispositionJSON(pathDispositionJSON)
		if parseErr != nil {
			return writeCommandResult(stdout, stderr, paths, event, parseErr)
		}
		pathChanges, parseErr = changemodel.ResolvePathDispositions(pathChanges, pathDispositions)
		if parseErr != nil {
			return writeCommandResult(stdout, stderr, paths, event, parseErr)
		}
		event, err = delta.Append(delta.AppendInput{
			RuntimeDir:        paths.RuntimeDir,
			SessionID:         *sessionID,
			EventType:         *eventType,
			OriginCommand:     *originCommand,
			OriginLaneID:      *originLaneID,
			Phase:             *phase,
			ChangedPaths:      changedPaths,
			PathChanges:       pathChanges,
			ReadPaths:         readPaths,
			BehaviorSurfaces:  behaviorSurfaces,
			GeneratedSurfaces: generatedSurfaces,
			KnownUnknowns:     knownUnknowns,
			Verification:      verification,
			Confidence:        *confidence,
		})
	}
	return writeCommandResult(stdout, stderr, paths, event, err)
}

func parsePathChangeJSON(values []string) ([]changemodel.PathChange, error) {
	out := make([]changemodel.PathChange, 0, len(values))
	for index, value := range values {
		var change changemodel.PathChange
		if err := json.Unmarshal([]byte(value), &change); err != nil {
			return nil, fmt.Errorf("parse --path-change %d: %w", index+1, err)
		}
		out = append(out, change)
	}
	return out, nil
}

func parsePathDispositionJSON(values []string) ([]changemodel.PathDispositionDecision, error) {
	out := make([]changemodel.PathDispositionDecision, 0, len(values))
	for index, value := range values {
		var decision changemodel.PathDispositionDecision
		if err := json.Unmarshal([]byte(value), &decision); err != nil {
			return nil, fmt.Errorf("parse --path-disposition %d: %w", index+1, err)
		}
		out = append(out, decision)
	}
	return out, nil
}

func deltaStatusCommand(args []string, stdout io.Writer, stderr io.Writer, paths rt.Paths) int {
	fs := flag.NewFlagSet("delta status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sessionID := fs.String("session", "", "Delta session id")
	_ = fs.String("format", "json", "Output format")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	bundle, err := delta.Load(paths.RuntimeDir, *sessionID)
	return writeCommandResult(stdout, stderr, paths, bundle, err)
}

func writeCommandResult(stdout io.Writer, stderr io.Writer, paths rt.Paths, payload any, err error) int {
	if errors.Is(err, rt.ErrUnsupportedLegacy) {
		return writeJSON(stdout, rt.UnsupportedLegacyPayload(paths))
	}
	if err != nil {
		fmt.Fprintf(stderr, "specify-runtime cognition: %v\n", err)
		return 1
	}
	return writeJSON(stdout, payload)
}

func writeJSON(w io.Writer, payload any) int {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(payload); err != nil {
		fmt.Fprintf(os.Stderr, "specify-runtime cognition: encode json: %v\n", err)
		return 1
	}
	return 0
}

func writeCompactJSON(w io.Writer, payload any) int {
	encoder := json.NewEncoder(w)
	if err := encoder.Encode(payload); err != nil {
		fmt.Fprintf(os.Stderr, "specify-runtime cognition: encode json: %v\n", err)
		return 1
	}
	return 0
}

func writeCompactErrorJSON(w io.Writer, err error) int {
	if code := writeCompactJSON(w, map[string]any{
		"status":   "blocked",
		"errors":   []string{err.Error()},
		"warnings": []string{},
	}); code != 0 {
		return code
	}
	return 1
}

func writeErrorJSON(w io.Writer, payload any) int {
	if code := writeJSON(w, payload); code != 0 {
		return code
	}
	return 1
}

func writeBlockedJSON(w io.Writer, payload any) int {
	if code := writeJSON(w, payload); code != 0 {
		return code
	}
	return exitCodeBlocked
}
