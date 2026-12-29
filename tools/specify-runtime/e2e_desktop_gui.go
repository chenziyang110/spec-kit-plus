package main

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"path/filepath"
	"strings"
)

const e2eDesktopGUICapability = "e2e.desktop-gui-evidence.v1"

// Observations are reported by the worker and reviewed independently. These
// fields and archived bytes establish completeness, not OS/tool attestation.
type e2eDesktopGUI struct {
	Driver              string                `json:"driver"`
	Executable          string                `json:"executable"`
	ProcessID           int                   `json:"process_id"`
	WindowID            string                `json:"window_id"`
	BeforeScreenshotRef string                `json:"before_screenshot_ref"`
	AfterScreenshotRef  string                `json:"after_screenshot_ref,omitempty"`
	Actions             []e2eDesktopGUIAction `json:"actions,omitempty"`
	ReadbackRefs        []string              `json:"readback_refs,omitempty"`
}

type e2eDesktopGUIAction struct {
	Action   string `json:"action"`
	Target   string `json:"target"`
	Observed string `json:"observed"`
}

var e2eDesktopGUIDrivers = []string{"uia", "accessibility", "desktop_visual", "native_driver", "human"}

func e2eIsDesktopGUIScope(scope e2eScope) bool {
	if scope.Surface == "desktop_gui" {
		return true
	}
	// Exact canonical legacy targets stay protected. Do not guess the
	// surface from free-form app names or allow "other" to downgrade them.
	target := strings.NewReplacer("_", "-", " ", "-", ":", "-").Replace(strings.ToLower(strings.TrimSpace(scope.Target)))
	switch target {
	case "desktop", "desktop-gui", "windows-desktop", "desktop-windows", "native-desktop",
		"linux-desktop", "desktop-linux", "macos-desktop", "desktop-macos", "darwin-desktop", "desktop-darwin":
		return true
	}
	return false
}

func e2eDesktopGUIRequired(stage int, scopes []e2eScope, scopeID string) bool {
	if stage != 3 && stage != 4 {
		return false
	}
	for _, scope := range scopes {
		if scope.ID == scopeID {
			return e2eIsDesktopGUIScope(scope)
		}
	}
	return false
}

func e2eDesktopGUITemplate(stage int) map[string]any {
	// Unavailable GUI evidence must be omitted and reported as nonpassing.
	result := map[string]any{
		"driver":     "<uia|accessibility|desktop_visual|native_driver|human>",
		"executable": "", "process_id": 0, "window_id": "", "before_screenshot_ref": "",
	}
	if stage == 4 {
		result["after_screenshot_ref"] = ""
		result["actions"] = []any{map[string]any{"action": "", "target": "", "observed": ""}}
		result["readback_refs"] = []string{}
	}
	return result
}

// Check decoded image validity, not filename or an arbitrary "screenshot" label.
// Bound the decoded image size before expansion. Cache each validated digest
// within a task so compatible acceptance rows can reuse one actual capture.
func e2eValidateDesktopPNG(raw []byte) error {
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 16384 || config.Height > 16384 || int64(config.Width)*int64(config.Height) > 64_000_000 {
		return fmt.Errorf("desktop GUI screenshot must contain a valid bounded PNG")
	}
	if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		return fmt.Errorf("desktop GUI screenshot PNG is incomplete or invalid: %w", err)
	}
	return nil
}

// Files are validated against the exact bytes collected by the existing E2E
// binding/archive owner. Do not reopen paths independently of those bindings.
func (service *e2eService) validateDesktopGUIChecks(task e2eTaskSpec, scopes []e2eScope, checks []e2eCheck, evidence []e2eBinding, review bool) error {
	if review {
		for _, check := range checks {
			if check.DesktopGUI != nil {
				return fmt.Errorf("desktop_gui observations belong to worker checks, not review rows")
			}
		}
		return nil
	}
	byPath := map[string]e2eBinding{}
	for _, binding := range evidence {
		byPath[binding.Path] = binding
	}
	validPNG := map[string]bool{}
	for _, check := range checks {
		required := check.Status == "passed" && e2eDesktopGUIRequired(task.Stage, scopes, check.ScopeID)
		obs := check.DesktopGUI
		fail := func(reason string) error {
			return &e2eBindingError{
				Kind: "desktop_gui_evidence_required", RootTaskID: task.ID,
				Reason: fmt.Sprintf("desktop_gui evidence for stage %d scope %s acceptance %s: %s; capture actual native window interaction/readback or report blocked/failed", task.Stage, check.ScopeID, check.AcceptanceID, reason),
			}
		}
		if obs == nil {
			if required {
				return fail("passing GUI checks require a desktop_gui observation, not unit tests or static inspection")
			}
			continue
		}
		if !e2eContains(e2eDesktopGUIDrivers, obs.Driver) || strings.TrimSpace(obs.Executable) == "" || obs.ProcessID < 1 || strings.TrimSpace(obs.WindowID) == "" {
			return fail("driver, actual executable, positive process_id and window_id are required")
		}
		readEvidence := func(ref string) (e2eBinding, []byte, error) {
			binding, ok := byPath[ref]
			if ref == "" || !ok || !e2eContains(check.EvidenceRefs, ref) {
				return binding, nil, fail("exact artifact ref must appear in this row's evidence_refs: " + ref)
			}
			raw, ok := service.pendingBlobs[binding.ArchiveRef]
			if !ok {
				return binding, nil, fail("bound raw evidence is unavailable: " + ref)
			}
			return binding, raw, nil
		}
		screenshot := func(ref string) error {
			binding, raw, err := readEvidence(ref)
			if err != nil {
				return err
			}
			if !validPNG[binding.SHA256] {
				if err := e2eValidateDesktopPNG(raw); err != nil {
					return fail(ref + ": " + err.Error())
				}
				validPNG[binding.SHA256] = true
			}
			return nil
		}
		if err := screenshot(obs.BeforeScreenshotRef); err != nil {
			return err
		}
		execution := required && task.Stage == 4
		if execution || obs.AfterScreenshotRef != "" {
			if obs.AfterScreenshotRef == "" || e2eFilePathKey(obs.AfterScreenshotRef) == e2eFilePathKey(obs.BeforeScreenshotRef) {
				return fail("execution requires distinct before_screenshot_ref and after_screenshot_ref paths")
			}
			if err := screenshot(obs.AfterScreenshotRef); err != nil {
				return err
			}
		}
		if execution && (len(obs.Actions) == 0 || len(obs.ReadbackRefs) == 0) {
			return fail("execution requires actual action/target/observed rows and independent state readback_refs")
		}
		for _, action := range obs.Actions {
			if strings.TrimSpace(action.Action) == "" || strings.TrimSpace(action.Target) == "" || strings.TrimSpace(action.Observed) == "" {
				return fail("each action requires nonempty action, target and observed fields")
			}
		}
		seenReadback := map[string]bool{}
		for _, ref := range obs.ReadbackRefs {
			key := e2eFilePathKey(ref)
			if seenReadback[key] || key == e2eFilePathKey(obs.BeforeScreenshotRef) || key == e2eFilePathKey(obs.AfterScreenshotRef) {
				return fail("readback_refs must be distinct from each other and the screenshot paths")
			}
			_, raw, err := readEvidence(ref)
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(raw)) == 0 || strings.HasPrefix(http.DetectContentType(raw), "image/") || strings.EqualFold(filepath.Ext(ref), ".png") || filepath.Base(ref) == "workflow-ledger.md" {
				return fail("readback requires a separate nonempty state observation, not an image or mutable workflow ledger: " + ref)
			}
			seenReadback[key] = true
		}
	}
	return nil
}
