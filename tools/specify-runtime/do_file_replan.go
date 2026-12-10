package main

import (
	"fmt"
	"os"
	"reflect"
	"time"
)

// Readback is runtime-owned and records no file contents. It is stored in the
// replan's immutable definition epoch, not retroactively on the failed attempt.
type DoFileCheckFailure struct {
	AttemptID         string `json:"attempt_id"`
	TargetID          string `json:"target_id"`
	Path              string `json:"path"`
	Cause             string `json:"cause"`
	ObservedAt        string `json:"observed_at"`
	NotBefore         string `json:"not_before"`
	ModifiedAt        string `json:"modified_at,omitempty"`
	SourceFingerprint string `json:"source_fingerprint"`
	ReplacementPath   string `json:"replacement_path,omitempty"`
	ProducerAttemptID string `json:"producer_attempt_id,omitempty"`
}

func doIsFileInspection(action doAction) bool {
	return action.check != nil && action.check.Kind == "file" && action.nativeAction == nil && len(action.argv) == 0
}

// Metadata-only observation of the same assertion as a successful file check.
// Path/access errors are not equivalent to a missing artifact.
func doFileCheckReadback(root, relative string, notBefore time.Time) (string, string, error) {
	target, err := secureProjectPath(root, relative)
	if err != nil {
		return "", "", fmt.Errorf("cannot safely inspect the frozen project file")
	}
	info, err := os.Lstat(target)
	if _, recheck := secureProjectPath(root, relative); recheck != nil {
		return "", "", fmt.Errorf("cannot safely inspect the frozen project file")
	}
	if os.IsNotExist(err) {
		return "missing", "", nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("cannot safely inspect the frozen project file")
	}
	switch {
	case !info.Mode().IsRegular():
		return "not_regular", "", nil
	case info.Size() == 0:
		return "empty", "", nil
	case info.Size() > doArtifactSizeLimit:
		return "oversized", "", nil
	case info.ModTime().Before(notBefore):
		return "predates", info.ModTime().UTC().Format(time.RFC3339Nano), nil
	default:
		return "", "", nil
	}
}

func doVerifyFailedFileInspection(root string, session DoSession, failed DoAttempt, action doAction) (*DoFileCheckFailure, error) {
	if len(failed.Argv) != 0 || failed.ExitCode != nil {
		return nil, fmt.Errorf("a file inspection cannot claim a process exit or command")
	}
	p := action.check.ResultPath
	if clean, err := doPath(root, p, false); err != nil || clean != p || doWorkflowStatePath(p) ||
		(!doScopeContains(session.OutputScope, p) && !doScopeContains(session.WriteScope, p)) {
		return nil, fmt.Errorf("failed file inspection requires its exact safe result_path inside the original scopes")
	}
	if len(failed.Results) > 1 || (len(failed.Results) == 1 && (failed.Results[0].Path != p || failed.Results[0].Kind != "file")) {
		return nil, fmt.Errorf("failed file inspection must refer only to its exact frozen result_path")
	}
	if failed.SourceFingerprint == "" || failed.AfterSourceFingerprint != failed.SourceFingerprint {
		return nil, fmt.Errorf("failed file inspection source or protected inputs changed during observation")
	}
	_, live, _, _, err := doCaptureSource(root, session.Definition, session.WriteScope)
	if err != nil || live != failed.SourceFingerprint {
		return nil, fmt.Errorf("failed file inspection has stale or unavailable source/protected inputs")
	}
	registered, err := time.Parse(time.RFC3339Nano, failed.RegisteredAt)
	if err != nil || len(failed.DependencyAttempts) != len(action.dependencies) {
		return nil, fmt.Errorf("failed file inspection lacks a registered freshness and dependency basis")
	}
	latest := doLatestAttempts(session)
	for _, id := range action.dependencies {
		prior, ok := latest[id]
		if !ok || prior.Status != "passed" || failed.DependencyAttempts[id] != prior.ID || doAttemptResultFingerprint(prior) != failed.SourceFingerprint {
			return nil, fmt.Errorf("failed file inspection dependency observations changed")
		}
		if _, err := time.Parse(time.RFC3339Nano, prior.RegisteredAt); err != nil {
			return nil, fmt.Errorf("failed file inspection dependency lacks a registered observation time")
		}
	}
	notBefore := doEvidenceBoundary(failed, latest, action.dependencies, registered).Add(-doObservationClockTolerance)
	cause, modTime, err := doFileCheckReadback(root, p, notBefore)
	if err != nil {
		return nil, err
	}
	if cause == "" {
		return nil, fmt.Errorf("the frozen file currently satisfies the check; use ordinary recovery and retry")
	}
	return &DoFileCheckFailure{AttemptID: failed.ID, TargetID: failed.TargetID, Path: p, Cause: cause,
		ObservedAt: doNow(), NotBefore: notBefore.UTC().Format(time.RFC3339Nano), ModifiedAt: modTime,
		SourceFingerprint: failed.SourceFingerprint}, nil
}

func doDefinitionWithFileCheckPath(definition PlaybookDefinition, id, relative string) PlaybookDefinition {
	definition.Checks = append([]PlaybookCheck{}, definition.Checks...)
	for i := range definition.Checks {
		if definition.Checks[i].ID == id {
			definition.Checks[i].ResultPath = relative
		}
	}
	return definition
}

// A retained replan may correct only this failed path, not replace the test
// with an exit-code check or revise the surrounding method, bindings or checks.
func doPlanFileCheckCorrection(root string, session DoSession, failed DoAttempt, proof *DoFileCheckFailure, definition, template PlaybookDefinition) error {
	proposed, err := doFindAction(DoSession{Definition: definition}, "check", failed.TargetID)
	if err != nil || !doIsFileInspection(proposed) {
		return fmt.Errorf("retained file check correction must keep the original file assertion")
	}
	next := proposed.check.ResultPath
	if next == proof.Path {
		return fmt.Errorf("metadata-only file replanning requires a different exact result_path; otherwise retry the original check")
	}
	if !reflect.DeepEqual(playbookNormalizeDefinition(session.Definition),
		playbookNormalizeDefinition(doDefinitionWithFileCheckPath(definition, failed.TargetID, proof.Path))) {
		return fmt.Errorf("retained file check correction can change only its result_path")
	}
	previousTemplate := session.Definition
	if session.TemplateDefinition != nil {
		previousTemplate = *session.TemplateDefinition
	}
	oldTemplateCheck, err := doFindAction(DoSession{Definition: previousTemplate}, "check", failed.TargetID)
	if err != nil || !reflect.DeepEqual(playbookNormalizeDefinition(previousTemplate),
		playbookNormalizeDefinition(doDefinitionWithFileCheckPath(template, failed.TargetID, oldTemplateCheck.check.ResultPath))) {
		return fmt.Errorf("retained file check correction cannot change the surrounding method template")
	}
	if clean, err := doPath(root, next, false); err != nil || clean != next || doWorkflowStatePath(next) || !doScopeContains(session.OutputScope, next) {
		return fmt.Errorf("retained file check correction requires a file inside the original output scope")
	}
	var producer DoAttempt
	latest := doLatestAttempts(session)
	for _, dependency := range proposed.dependencies {
		attempt, ok := latest[dependency]
		step, isStep := doActionDefinition(session.Definition, dependency).(PlaybookStep)
		if !ok || !isStep || step.SideEffect != "local_write" || len(step.Argv) == 0 || step.NativeAction != nil ||
			attempt.Status != "passed" || attempt.ID != failed.DependencyAttempts[dependency] {
			continue
		}
		for _, ref := range attempt.Results {
			if ref.Kind == "file" && ref.Path == next {
				if producer.ID != "" {
					return fmt.Errorf("retained file check correction needs exactly one bound producer file receipt")
				}
				producer = attempt
			}
		}
	}
	if producer.ID == "" {
		return fmt.Errorf("retained file check correction needs a bound producer file receipt for the replacement path")
	}
	registered, err := time.Parse(time.RFC3339Nano, producer.RegisteredAt)
	if err != nil {
		return fmt.Errorf("replacement file producer lacks a registered observation time")
	}
	if cause, _, err := doFileCheckReadback(root, next, registered.Add(-doObservationClockTolerance)); err != nil || cause != "" {
		return fmt.Errorf("replacement file is unavailable or not fresh for its exact bound producer")
	}
	// doPlanRetained rehashes this producer's real output and receipt; the
	// correction is rejected unless that exact attempt qualifies for retention.
	proof.ReplacementPath, proof.ProducerAttemptID = next, producer.ID
	return nil
}
