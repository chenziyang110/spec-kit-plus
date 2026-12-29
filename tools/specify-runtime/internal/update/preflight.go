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
