package main

import (
	"fmt"
	"regexp"
	"strconv"
)

const doMaxGuidanceDispositions = 128

// Match the safe keys emitted by the Learning recurrence-key sanitizer.
var doGuidanceRefPattern = regexp.MustCompile(`^[a-z0-9._-]{1,512}$`)

func doGuidanceOffset(offsets []int) int {
	if len(offsets) != 0 {
		return offsets[0]
	}
	return 0
}

func doAddGuidancePage(root string, definition PlaybookDefinition, data map[string]any, offset int, command, id string) {
	doAddDeliveryGuidancePage(root, definition, data, offset)
	page := mapStringAny(data["delivery_guidance_page"])
	if next, hasNext := page["next_offset"]; hasNext && intFromAny(next) > offset {
		argv := []string{"specify-runtime", "do", command}
		if id != "" {
			argv = append(argv, id)
		} else {
			// Prepare is read-only and has not saved the submitted definition.
			argv = append(argv, "--input-json", "-")
		}
		page["next_argv"] = append(argv, "--guidance-offset", strconv.Itoa(intFromAny(next)), "--format", "json")
	}
}

func doAddExternalChangesReview(data map[string]any, session DoSession, validation DoValidation) {
	if len(validation.UnclaimedChangedPaths) == 0 {
		return
	}
	data["external_changes_review"] = map[string]any{
		"paths":       validation.UnclaimedChangedPaths,
		"truncated":   validation.UnclaimedChangedPathsTruncated,
		"resume_argv": []string{"specify-runtime", "do", "resume", session.ID, "--input-json", "-", "--format", "json"},
		"resume_input": map[string]any{"expected_revision": session.Revision,
			"external_changes": DoExternalChangesInput{Paths: validation.UnclaimedChangedPaths}},
		"requires_inspection": true,
		"action":              "Inspect the exact current changes. Only acknowledge paths you can establish are unrelated to this operation, and add the actual recovery evidence required by do-resume-input. Do not delete, revert, or claim someone else's changes.",
	}
}

// Recorded passing observations make advisory reminders useful. This does not
// inspect freshness, replace do validate, or give permission to close out.
func doRequiredObservationsRecorded(definition PlaybookDefinition, latest map[string]DoAttempt) bool {
	for _, step := range definition.Steps {
		if step.Required && latest[step.ID].Status != "passed" {
			return false
		}
	}
	for _, check := range definition.Checks {
		if check.Required && latest[check.ID].Status != "passed" {
			return false
		}
	}
	return true
}

func doGuidanceAlreadyRecorded(current, supplied map[string]string) bool {
	for ref, disposition := range supplied {
		if existing, found := current[ref]; !found || existing != disposition {
			return false
		}
	}
	return true
}

func doMergeGuidanceDispositions(root string, session DoSession, supplied map[string]string) (map[string]string, error) {
	if doGuidanceAlreadyRecorded(session.GuidanceDispositions, supplied) {
		return session.GuidanceDispositions, nil
	}
	if len(supplied) > doMaxGuidanceDispositions {
		return nil, fmt.Errorf("too many guidance dispositions")
	}
	for ref, disposition := range supplied {
		if !doGuidanceRefPattern.MatchString(ref) {
			return nil, fmt.Errorf("guidance_dispositions requires exact, bounded Learning refs")
		}
		switch disposition {
		case "applied", "not_applicable", "deferred":
		default:
			return nil, fmt.Errorf("guidance disposition must be applied, not_applicable, or deferred")
		}
	}
	refs, err := doDeliveryGuidanceRefs(root, session.Definition)
	if err != nil {
		return nil, fmt.Errorf("delivery guidance is unavailable; use do validate to inspect the warning before recording dispositions")
	}
	updated := make(map[string]string, len(session.GuidanceDispositions))
	for ref, disposition := range session.GuidanceDispositions {
		updated[ref] = disposition
	}
	for ref, disposition := range supplied {
		if !refs[ref] && updated[ref] != disposition {
			return nil, fmt.Errorf("guidance_dispositions contains a ref not in current delivery guidance; inspect do validate before retrying")
		}
		updated[ref] = disposition
	}
	if len(updated) > doMaxGuidanceDispositions {
		return nil, fmt.Errorf("too many guidance dispositions")
	}
	return updated, nil
}
