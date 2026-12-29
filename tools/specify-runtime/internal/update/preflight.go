package update

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	changemodel "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/changes/model"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/delta"
	rt "github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtime"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/runtimegate"
	"github.com/chenziyang110/spec-kit-plus/tools/specify-runtime/internal/store"
)

// CloseoutBaselineError describes a prerequisite the incremental update
// cannot consume. This is distinct from invalid caller input: the same
// bounded input may be applicable once the baseline has been repaired.
type CloseoutBaselineError struct {
	CauseCode string
	Action    string
	Readiness string
	Detail    string
}

func (err *CloseoutBaselineError) Error() string {
	return fmt.Sprintf("project cognition closeout baseline blocked: %s: %s", err.Action, err.Detail)
}

// PreflightCloseoutBaseline is read-only admission for durable incremental
// closeout. Unlike the low-level update command, a closeout must not enqueue
// a new intent which can only produce a non-terminal rebuild audit. The
// caller holds the update lock. Keep ordinary predecessor recovery and
// status-latest repair in RunUpdate for baselines that can consume the input.
func PreflightCloseoutBaseline(paths rt.Paths, input UpdateInput) error {
	agreement, exists := runtimegate.CheckExisting(paths)
	if !exists {
		return &CloseoutBaselineError{CauseCode: "missing_baseline", Action: "run_map_scan_build", Readiness: rt.BlockedReadiness, Detail: "status.json and project-cognition.db are missing"}
	}
	if agreement.Status != "ok" {
		autoRecoverable := agreement.CauseCode == runtimegate.CauseStatusLatestUpdateMismatch || agreement.CauseCode == runtimegate.CauseUpdateFinalizationPending
		if autoRecoverable && agreement.DBLatestUpdateOutcome != ResultNeedsRebuild {
			if agreement.DBBaselineKind != rt.BaselineKindGreenfieldEmpty {
				return nil
			}
			effective, err := CloseoutEffectiveChangeScope(paths, input)
			if err != nil {
				return err
			}
			if len(effective) == 0 {
				return nil
			}
		}
		action := agreementAction(agreement)
		if agreement.CauseCode == runtimegate.CauseGraphStoreIncompatible {
			action = "inspect_incompatible_store"
		}
		return &CloseoutBaselineError{CauseCode: string(agreement.CauseCode), Action: action, Readiness: agreement.Readiness, Detail: strings.Join(agreement.Errors, "; ")}
	}

	// A valid empty greenfield graph is not an incremental baseline for first
	// product code. Ignore-only and truly empty closeouts are still valid.
	if agreement.DBBaselineKind == rt.BaselineKindGreenfieldEmpty {
		effective, err := CloseoutEffectiveChangeScope(paths, input)
		if err != nil {
			return err
		}
		if len(effective) > 0 {
			return &CloseoutBaselineError{CauseCode: GreenfieldBaselineHasProjectCodeReason, Action: "run_map_scan_build", Readiness: rt.NeedsRebuildReadiness, Detail: "first project code requires the full cognition baseline; an incremental update would only record needs_rebuild"}
		}
	}
	if _, err := requireUpdateBaseline(paths); err != nil {
		return &CloseoutBaselineError{CauseCode: "baseline_unavailable", Action: "run_map_scan_build", Readiness: agreement.Readiness, Detail: err.Error()}
	}
	return nil
}

// ValidateCloseoutPathChanges performs read-only admission against the current
// graph, using the same boundary, ignore filters, coverage reconciliation and
// storage constraints as RunUpdate. Hold the update lock when admitting a new
// intent. An unavailable baseline is a separate recovery concern, not proof
// that the input is invalid; let the existing runtime recovery own that gate.
func ValidateCloseoutPathChanges(paths rt.Paths, input UpdateInput) error {
	_, err := PreflightCloseoutPathChanges(paths, input)
	return err
}

// PreflightCloseoutPathChanges also identifies exact endpoints whose
// preconditions can be invalidated by an earlier queued intent: a deletion,
// rename, or explicit node ownership constraint. Admission must settle older
// overlapping intents before publishing a new owner for those endpoints.
func PreflightCloseoutPathChanges(paths rt.Paths, input UpdateInput) ([]string, error) {
	resolved, err := resolveUpdateInput(paths, input)
	if err != nil {
		return nil, err
	}
	changes, ignored := splitIgnoredPathChanges(resolved.input.PathChanges)
	changed := subtractStrings(resolved.changed, ignored)
	if err := validateChangedPaths(changed); err != nil {
		return nil, err
	}
	stablePaths := []string{}
	for _, change := range changes {
		if change.MutatesGraph() && (change.NodeID != "" || change.Operation == changemodel.OperationDelete || change.Operation == changemodel.OperationRename) {
			stablePaths = append(stablePaths, change.Path, change.OldPath)
		}
	}
	stablePaths = normalizePaths(stablePaths)
	agreement, exists := runtimegate.CheckExisting(paths)
	if !exists || (agreement.Status != "ok" &&
		agreement.CauseCode != runtimegate.CauseUpdateFinalizationPending &&
		agreement.CauseCode != runtimegate.CauseStatusLatestUpdateMismatch) {
		return stablePaths, nil
	}
	if agreement.DBBaselineKind == rt.BaselineKindGreenfieldEmpty && len(changed) > 0 {
		// Greenfield mutation deliberately routes to the first full baseline
		// rather than publishing typed path coverage.
		return stablePaths, nil
	}
	st, err := store.OpenExisting(paths)
	if err != nil {
		return stablePaths, err
	}
	defer st.Close()
	pathNodeIDs, err := st.NodeIDsForExactPaths(context.Background(), pathChangeLookupPaths(changed, changes))
	if err != nil {
		return stablePaths, err
	}
	changes = completePathChanges(changed, changes, pathNodeIDs)
	reconcileAdoptablePathOperations(changes, pathNodeIDs)
	if err := validatePathChangesAgainstRuntime(changes, pathNodeIDs); err != nil {
		return stablePaths, err
	}
	changes = append(changes, pathChangesWithDisposition(resolved.input.PathChanges, changemodel.DispositionIgnored)...)
	return stablePaths, st.ValidateTypedPathChanges(context.Background(), changes)
}

// CloseoutEffectiveChangeScope returns the same source paths that would require
// a greenfield first baseline in RunUpdate. Ignored dispositions and ignore
// rules are accounting only; a retained rename includes both endpoints.
func CloseoutEffectiveChangeScope(paths rt.Paths, input UpdateInput) ([]string, error) {
	resolved, err := resolveUpdateInput(paths, input)
	if err != nil {
		return nil, err
	}
	changes, ignored := splitIgnoredPathChanges(resolved.input.PathChanges)
	changed := subtractStrings(resolved.changed, ignored)
	if len(changed) == 0 {
		return nil, nil
	}
	return pathChangeLookupPaths(changed, changes), validateChangedPaths(changed)
}

// ParseUpdatePayload shares the actual update parser with mutation admission.
// A repair may replace verification only; all other fields keep their semantics.
func ParseUpdatePayload(data []byte, verificationOverride []VerificationEvidence) (PayloadFileInput, error) {
	if verificationOverride != nil {
		if err := validateVerificationEvidence(verificationOverride); err != nil {
			return PayloadFileInput{}, err
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
			return PayloadFileInput{}, fmt.Errorf("update payload must be a JSON object")
		}
		verification, err := json.Marshal(verificationOverride)
		if err != nil {
			return PayloadFileInput{}, err
		}
		delete(raw, "verification_evidence")
		raw["verification"] = verification
		data, err = json.Marshal(raw)
		if err != nil {
			return PayloadFileInput{}, err
		}
	}
	payload, err := parsePayloadInput(data, "update payload")
	if err != nil {
		return PayloadFileInput{}, err
	}
	paths := append([]string{}, payload.ChangedPaths...)
	paths = append(paths, payload.ScopePaths...)
	paths = append(paths, payload.Boundary.WorkflowOwnedPaths...)
	if err := validateChangedPaths(normalizePaths(paths)); err != nil {
		return PayloadFileInput{}, err
	}
	if err := validateVerificationEvidence(payload.Verification); err != nil {
		return PayloadFileInput{}, err
	}
	return payload, nil
}

// ValidateVerificationEvidence checks each input row before normalization can
// discard empty rows or collapse duplicates.
func ValidateVerificationEvidence(values []VerificationEvidence) error {
	return validateVerificationEvidence(values)
}

// ValidateCommitRange uses the same read-only Git resolution as update itself.
func ValidateCommitRange(paths rt.Paths, commitRange string) error {
	_, err := gitDiffPathsFromCommitRange(paths.Root, commitRange)
	return err
}

// ValidateDeltaInput is pure: callers can bind exactly the bundle they checked.
func ValidateDeltaInput(bundle delta.Bundle, verificationOverride []VerificationEvidence) error {
	input := applyDeltaBundleInput(UpdateInput{}, bundle)
	if _, err := normalizePathChanges(input.PathChanges); err != nil {
		return err
	}
	paths := []string{}
	for _, event := range bundle.Events {
		paths = append(paths, event.ChangedPaths...)
		if verificationOverride == nil {
			for _, raw := range event.Verification {
				if strings.HasPrefix(strings.TrimSpace(raw), "{") {
					var evidence VerificationEvidence
					if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
						return fmt.Errorf("invalid delta verification JSON: %w", err)
					}
				}
			}
		}
	}
	if err := validateChangedPaths(normalizePaths(paths)); err != nil {
		return err
	}
	if verificationOverride != nil {
		input.Verification = verificationOverride
	}
	return validateVerificationEvidence(input.Verification)
}
