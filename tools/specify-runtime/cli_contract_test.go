package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

var unifiedEnvelopeKeys = []string{
	"blockers",
	"data",
	"items",
	"next_argv",
	"show_argv",
	"status",
	"summary",
}

func TestVersionJSONUsesUnifiedEnvelope(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"version", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 0 {
		t.Fatalf("version exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q, want empty", stderr.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	requireUnifiedEnvelope(t, payload)
	if payload["status"] != "ok" {
		t.Fatalf("version status = %#v, want ok", payload["status"])
	}
	data := requireObject(t, payload, "data")
	if data["cli_version"] != "v9.9.9" {
		t.Fatalf("version data.cli_version = %#v, want v9.9.9", data["cli_version"])
	}
	if protocol, ok := data["protocol_version"].(string); !ok || protocol == "" {
		t.Fatalf("version data.protocol_version = %#v, want non-empty string", data["protocol_version"])
	}
}

func TestCognitionSemanticAuditPersistsCanonicalPairAtomically(t *testing.T) {
	sourcePath := filepath.Join("..", "..", "templates", "examples", "semantic-audit-resume", "semantic-audit-input.json")
	inputRaw, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	var stdout, stderr bytes.Buffer
	persistDir := ".planning/debug/semantic-audit-case"
	code := Run([]string{
		"cognition", "semantic-audit", "--input-json", string(inputRaw),
		"--persist-dir", persistDir, "--format", "json",
	}, &stdout, &stderr, "test")
	if code != 0 {
		t.Fatalf("semantic-audit persistence exit code = %d; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	envelope := decodeJSONObject(t, stdout.Bytes())
	data := envelope["data"].(map[string]any)
	persistence := data["persistence"].(map[string]any)
	if persistence["input_ref"] != persistDir+"/semantic-audit-input.json" || persistence["output_ref"] != persistDir+"/semantic-audit-output.json" {
		t.Fatalf("semantic audit persistence = %#v", persistence)
	}
	input := decodeJSONObject(t, mustReadFile(t, filepath.Join(root, filepath.FromSlash(persistence["input_ref"].(string)))))
	wantInput := decodeJSONObject(t, inputRaw)
	if !reflect.DeepEqual(input, wantInput) {
		t.Fatal("persisted semantic audit input differs from submitted JSON")
	}
	output := decodeJSONObject(t, mustReadFile(t, filepath.Join(root, filepath.FromSlash(persistence["output_ref"].(string)))))
	if output["artifact_type"] != "semantic_routing_audit" {
		t.Fatalf("persisted semantic audit output = %#v", output)
	}
	if _, leaked := output["persistence"]; leaked {
		t.Fatal("semantic audit output contains runtime receipt metadata")
	}
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(persistDir)))
	if err != nil || len(entries) != 2 {
		t.Fatalf("semantic audit persistence directory entries = %d, err=%v", len(entries), err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"artifact", "prepare", "--project-root", root,
		"--path", persistence["input_ref"].(string), "--format", "json",
	}, &stdout, &stderr, "test")
	if code != 2 || !bytes.Contains(stdout.Bytes(), []byte("may be changed only through specify-runtime cognition semantic-audit")) {
		t.Fatalf("generic semantic audit prepare should block: code=%d stdout=%s", code, stdout.String())
	}
}

func TestAPIHandshakePublishesProtocolVersionAndCapabilities(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "handshake", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 0 {
		t.Fatalf("api handshake exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	requireUnifiedEnvelope(t, payload)
	data := requireObject(t, payload, "data")
	if data["cli_version"] != "v9.9.9" {
		t.Fatalf("handshake data.cli_version = %#v, want v9.9.9", data["cli_version"])
	}
	if protocol, ok := data["protocol_version"].(string); !ok || protocol == "" {
		t.Fatalf("handshake data.protocol_version = %#v, want non-empty string", data["protocol_version"])
	}
	if revision, ok := data["source_revision"].(string); !ok || revision == "" {
		t.Fatalf("handshake data.source_revision = %#v, want non-empty string", data["source_revision"])
	}
	if _, ok := data["dirty"].(bool); !ok {
		t.Fatalf("handshake data.dirty = %#v, want boolean", data["dirty"])
	}
	if digest, ok := data["capability_set_sha256"].(string); !ok || len(digest) != 64 {
		t.Fatalf("handshake data.capability_set_sha256 = %#v, want sha256 hex", data["capability_set_sha256"])
	}
	capabilities := requireStringArray(t, data, "capability_ids")
	seenCapabilities := map[string]bool{}
	for _, capability := range capabilities {
		if seenCapabilities[capability] {
			t.Fatalf("handshake capability_ids contains duplicate %q: %#v", capability, capabilities)
		}
		seenCapabilities[capability] = true
	}
	for _, capability := range []string{
		"api.handshake", "api.list", "artifact.catalog", "artifact.checklist", "artifact.delete", "artifact.patch-batch", "artifact.restore", "artifact.scaffold", "artifact.show-many", "cognition.archive-incompatible-store", "cognition.run", "cognition.scan-packet", "validate.spec",
		"workflow.show", "workflow.enter", "workflow.next", "workflow.complete-stage", "workflow.transition",
		"workflow.reopen", "workflow.block", "workflow.resolve", "workflow.closeout",
	} {
		if !containsString(capabilities, capability) {
			t.Fatalf("handshake capability_ids = %#v, want %q", capabilities, capability)
		}
	}
	for _, retired := range []string{"workflow.start", "workflow.status"} {
		if containsString(capabilities, retired) {
			t.Fatalf("handshake capability_ids retained retired capability %q: %#v", retired, capabilities)
		}
	}
}

func TestAPIListReturnsCompactCapabilityCards(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "list", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 0 {
		t.Fatalf("api list exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	requireUnifiedEnvelope(t, payload)
	data := requireObject(t, payload, "data")
	if digest, ok := data["capability_set_sha256"].(string); !ok || len(digest) != 64 {
		t.Fatalf("api list capability_set_sha256 = %#v, want sha256 hex", data["capability_set_sha256"])
	}
	items, ok := payload["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("api list items = %#v, want non-empty array", payload["items"])
	}
	seen := map[string]bool{}
	for index, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("api list items[%d] = %#v, want object", index, raw)
		}
		id, idOK := item["id"].(string)
		summary, summaryOK := item["summary"].(string)
		if !idOK || id == "" || !summaryOK || summary == "" {
			t.Fatalf("api list items[%d] = %#v, want non-empty id and summary", index, item)
		}
		if seen[id] {
			t.Fatalf("api list contains duplicate capability %q", id)
		}
		seen[id] = true
	}
	if len(seen) != len(items) {
		t.Fatalf("api list contains duplicate capability cards: %d unique of %d", len(seen), len(items))
	}
	for _, capability := range []string{
		"api.handshake", "api.list", "artifact.catalog", "artifact.checklist", "artifact.delete", "artifact.patch-batch", "artifact.restore", "artifact.scaffold", "artifact.show-many", "validate.spec",
		"workflow.show", "workflow.enter", "workflow.next", "workflow.complete-stage", "workflow.transition",
		"workflow.reopen", "workflow.block", "workflow.resolve", "workflow.closeout",
	} {
		if !seen[capability] {
			t.Fatalf("api list ids = %#v, want %q", seen, capability)
		}
	}
}

func TestAPIListEnumeratesConcreteGeneratedRuntimeVerbs(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "list", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 0 {
		t.Fatalf("api list exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	items, ok := payload["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("api list items = %#v, want non-empty array", payload["items"])
	}
	seen := map[string]bool{}
	for _, raw := range items {
		item := requireObjectValue(t, raw)
		id, ok := item["id"].(string)
		if !ok || id == "" {
			t.Fatalf("api list item = %#v, want non-empty id", item)
		}
		seen[id] = true
	}

	for _, capability := range generatedRuntimeVerbCapabilities() {
		if !seen[capability] {
			t.Fatalf("api list ids missing concrete generated runtime capability %q; ids=%#v", capability, sortedCapabilityIDs(seen))
		}
	}
}

func TestAPIEnsureReportsPresentAndMissingCapabilities(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "ensure", "--capabilities", "api.show,workflow.show,missing.capability", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 10 {
		t.Fatalf("api ensure exit code = %d, want 10; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	if payload["status"] != "blocked" {
		t.Fatalf("api ensure status = %#v, want blocked", payload["status"])
	}
	data := requireObject(t, payload, "data")
	present := requireStringArray(t, data, "present")
	missing := requireStringArray(t, data, "missing")
	if !containsString(present, "api.show") || !containsString(present, "workflow.show") {
		t.Fatalf("api ensure present = %#v", present)
	}
	if len(missing) != 1 || missing[0] != "missing.capability" {
		t.Fatalf("api ensure missing = %#v", missing)
	}
	if digest, ok := data["capability_set_sha256"].(string); !ok || len(digest) != 64 {
		t.Fatalf("api ensure capability_set_sha256 = %#v", data["capability_set_sha256"])
	}
	runtimeIdentity := requireObject(t, data, "runtime")
	if runtimeIdentity["protocol_version"] != protocolVersion {
		t.Fatalf("api ensure runtime = %#v", runtimeIdentity)
	}
}

func TestAPIEnsureAcceptsRequiresJSONAtPath(t *testing.T) {
	root := t.TempDir()
	payloadPath := filepath.Join(root, "requires.json")
	if err := os.WriteFile(payloadPath, []byte(`{"capabilities":["api.show","api.schema"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "ensure", "--project-root", root, "--requires-json", "@requires.json", "--format", "json"}, &stdout, &stderr, "v9.9.9")

	if code != 0 {
		t.Fatalf("api ensure @path exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	data := requireObject(t, decodeJSONObject(t, stdout.Bytes()), "data")
	if missing := requireStringArray(t, data, "missing"); len(missing) != 0 {
		t.Fatalf("api ensure missing = %#v, want empty", missing)
	}
}

func TestAPIEnsureRejectsDuplicateAndEmptyInput(t *testing.T) {
	for _, args := range [][]string{
		{"api", "ensure", "--capabilities", "api.show,api.show", "--format", "json"},
		{"api", "ensure", "--capabilities", "", "--format", "json"},
		{"api", "ensure", "--format", "json"},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(args, &stdout, &stderr, "v9.9.9")
		if code != 2 {
			t.Fatalf("%v exit code = %d, want 2; stderr=%q stdout=%q", args, code, stderr.String(), stdout.String())
		}
	}
}

func TestAPIDesignChangeCapabilitiesPublishMutationContracts(t *testing.T) {
	for _, capabilityID := range []string{
		"design.adopt",
		"design.adoption",
		"design.change",
		"design.direction-confirm",
		"design.diff",
		"design.impact",
		"design.import",
		"design.iterate",
		"design.prompt",
		"design.register",
		"design.resolve",
	} {
		var stdout, stderr bytes.Buffer
		code := Run([]string{"api", "show", capabilityID, "--format", "json"}, &stdout, &stderr, "v9.9.9")
		if code != 0 {
			t.Fatalf("api show %s exit code = %d, want 0; stderr=%q stdout=%q", capabilityID, code, stderr.String(), stdout.String())
		}
		payload := decodeJSONObject(t, stdout.Bytes())
		capability := requireObject(t, requireObject(t, payload, "data"), "capability")
		for _, field := range []string{"summary", "usage", "side_effect", "input_contract"} {
			value, ok := capability[field].(string)
			if !ok || strings.TrimSpace(value) == "" || value == "Runtime capability." {
				t.Fatalf("api show %s capability.%s = %#v, want a specific non-empty contract", capabilityID, field, capability[field])
			}
		}
		command := requireStringArray(t, capability, "command")
		parts := strings.Split(capabilityID, ".")
		if len(command) != 3 || strings.TrimSpace(command[0]) == "" || command[1] != parts[0] || command[2] != parts[1] {
			t.Fatalf("api show %s command = %#v, want a bound executable followed by %#v", capabilityID, command, parts)
		}
	}
}

func TestAPIShowValidateSpecMentionsPendingDesignGateRoute(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run([]string{"api", "show", "validate.spec", "--format", "json"}, &stdout, &stderr, "v9.9.9")
	if code != 0 {
		t.Fatalf("api show validate.spec exit code = %d, want 0; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	payload := decodeJSONObject(t, stdout.Bytes())
	capability := requireObject(t, requireObject(t, payload, "data"), "capability")
	inputContract, ok := capability["input_contract"].(string)
	if !ok {
		t.Fatalf("validate.spec input_contract = %#v, want string", capability["input_contract"])
	}
	if !strings.Contains(inputContract, "/sp.design") || !strings.Contains(inputContract, "design_gate") {
		t.Fatalf("validate.spec input_contract = %q, want pending design gate route", inputContract)
	}
}

func TestEnvelopeBindsTopLevelAndNestedRuntimeArgvToCurrentExecutable(t *testing.T) {
	root := t.TempDir()
	// Isolate this fallback test from a real project above the system temp
	// directory (e.g. a user with .specify in their home directory).
	if err := os.MkdirAll(filepath.Join(root, ".specify"), 0o755); err != nil {
		t.Fatal(err)
	}
	withCwd(t, root)
	env := NewEnvelope("blocked", "binding contract")
	env.ShowArgv = []string{"specify-runtime", "workflow", "show"}
	env.NextArgv = []string{"specify-runtime", "workflow", "next"}
	env.Data["resolution_action"] = map[string]any{
		"base_argv": []any{"specify-runtime", "workflow", "resolve"},
	}
	env.Blockers = append(env.Blockers, map[string]any{
		"resume": map[string]any{"argv": []string{"specify-runtime", "workflow", "show"}},
	})
	var stdout bytes.Buffer
	writeEnvelope(&stdout, env)
	payload := decodeJSONObject(t, stdout.Bytes())
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		t.Fatal(err)
	}
	for label, argv := range map[string][]string{
		"show":       requireStringArray(t, payload, "show_argv"),
		"next":       requireStringArray(t, payload, "next_argv"),
		"resolution": requireStringArray(t, requireObject(t, requireObject(t, payload, "data"), "resolution_action"), "base_argv"),
		"blocker":    requireStringArray(t, requireObject(t, requireObjectValue(t, payload["blockers"].([]any)[0]), "resume"), "argv"),
	} {
		if argv[0] != executable {
			t.Fatalf("%s argv[0] = %q, want %q", label, argv[0], executable)
		}
	}
}

func TestProjectLocalRuntimeInvocationUsesShortProjectEntrypoint(t *testing.T) {
	projectRoot := t.TempDir()
	executableName := "specify-runtime"
	if runtime.GOOS == "windows" {
		executableName += ".exe"
	}
	entrypoint := filepath.Join(projectRoot, ".specify", "bin", executableName)
	if err := os.MkdirAll(filepath.Dir(entrypoint), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entrypoint, []byte("runtime"), 0o755); err != nil {
		t.Fatal(err)
	}

	want := "." + string(filepath.Separator) + filepath.Join(".specify", "bin", executableName)
	if got := projectLocalRuntimeInvocation(projectRoot, "fallback"); got != want {
		t.Fatalf("project runtime invocation = %q, want %q", got, want)
	}
}

func decodeJSONObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode JSON object: %v; output=%q", err, string(raw))
	}
	return payload
}

func decodeJSONValue(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode result as JSON: %v", err)
	}
	return decodeJSONObject(t, raw)
}

func requireUnifiedEnvelope(t *testing.T, payload map[string]any) {
	t.Helper()
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, unifiedEnvelopeKeys) {
		t.Fatalf("envelope keys = %#v, want %#v", keys, unifiedEnvelopeKeys)
	}
	if summary, ok := payload["summary"].(string); !ok || summary == "" {
		t.Fatalf("envelope summary = %#v, want non-empty string", payload["summary"])
	}
	for _, key := range []string{"items", "blockers", "show_argv", "next_argv"} {
		if _, ok := payload[key].([]any); !ok {
			t.Fatalf("envelope %s = %#v, want array", key, payload[key])
		}
	}
}

func requireObject(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := payload[key].(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v, want object", key, payload[key])
	}
	return value
}

func requireObjectValue(t *testing.T, value any) map[string]any {
	t.Helper()
	result, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("value = %#v, want object", value)
	}
	return result
}

func requireStringArray(t *testing.T, payload map[string]any, key string) []string {
	t.Helper()
	raw, ok := payload[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v, want array", key, payload[key])
	}
	values := make([]string, 0, len(raw))
	for index, item := range raw {
		value, ok := item.(string)
		if !ok || value == "" {
			t.Fatalf("%s[%d] = %#v, want non-empty string", key, index, item)
		}
		values = append(values, value)
	}
	return values
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func generatedRuntimeVerbCapabilities() []string {
	return []string{
		"accept.closeout",
		"accept.prepare",
		"accept.route-repair",
		"accept.validate",
		"api.handshake",
		"api.list",
		"api.schema",
		"api.show",
		"artifact.catalog",
		"artifact.checklist",
		"artifact.delete",
		"artifact.list",
		"artifact.patch",
		"artifact.prepare",
		"artifact.prune",
		"artifact.registry",
		"artifact.restore",
		"artifact.scaffold",
		"artifact.show",
		"artifact.submit",
		"cognition.build-from-scan",
		"cognition.archive-incompatible-store",
		"cognition.changes",
		"cognition.claim-reconcile.apply",
		"cognition.claim-reconcile.prepare",
		"cognition.clear-dirty",
		"cognition.closeout.apply",
		"cognition.closeout.inspect",
		"cognition.closeout.repair",
		"cognition.closeout.replay",
		"cognition.closeout-plan",
		"cognition.mutation-receipt",
		"cognition.compass",
		"cognition.complete-refresh",
		"cognition.confirm-ignore",
		"cognition.delta.append",
		"cognition.delta.begin",
		"cognition.delta.status",
		"cognition.discover",
		"cognition.expand",
		"cognition.generate-ignore",
		"cognition.init-empty",
		"cognition.identity-repair.apply",
		"cognition.identity-repair.plan",
		"cognition.lexicon",
		"cognition.mark-dirty",
		"cognition.query",
		"cognition.read",
		"cognition.record-refresh",
		"cognition.run",
		"cognition.scan-accept",
		"cognition.scan-checkpoint",
		"cognition.scan-formats",
		"cognition.scan-lease",
		"cognition.scan-packet",
		"cognition.scan-policy-confirm",
		"cognition.scan-policy-stage",
		"cognition.scan-prepare",
		"cognition.scan-requeue",
		"cognition.scan-set",
		"cognition.scan-status",
		"cognition.scan-yield",
		"cognition.semantic-audit",
		"cognition.semantic-audit-resume",
		"cognition.semantic-intake",
		"cognition.status",
		"cognition.update",
		"cognition.validate-build",
		"cognition.validate-scan",
		"design.approve",
		"design.adopt",
		"design.adoption",
		"design.change",
		"design.direction-confirm",
		"design.diff",
		"design.impact",
		"design.export",
		"design.import",
		"design.iterate",
		"design.lint",
		"design.preview",
		"design.preview-manifest",
		"design.preview-lint",
		"design.prompt",
		"design.profiles",
		"design.register",
		"design.resolve",
		"design.ui-target",
		"design.ui-target-lint",
		"discussion.archive",
		"discussion.checkpoint",
		"discussion.close",
		"discussion.confirm-handoff",
		"discussion.init",
		"discussion.list",
		"discussion.mark-consumed",
		"discussion.mark-ready",
		"discussion.resolve",
		"discussion.resume",
		"discussion.status",
		"discussion.validate-handoff",
		"discussion.write-handoff",
		"doctor.check",
		"evidence.allocate",
		"evidence.import",
		"evidence.register",
		"evidence.show",
		"evidence.smoothness-manifest",
		"evidence.smoothness-validate",
		"evidence.verify",
		"hook.validate-artifacts",
		"hook.validate-commit",
		"hook.validate-state",
		"implement.closeout",
		"implement.deferral-confirm",
		"implement.deferral-propose",
		"implement.packet-compile",
		"implement.result-merge",
		"implement.resume-audit",
		"implement.task-accept",
		"implement.task-next",
		"implement.task-reopen",
		"implement.task-start",
		"implement.validation-finish",
		"implement.validation-start",
		"implement.validation-status",
		"learning.capture",
		"learning.capture-auto",
		"learning.list",
		"learning.metrics",
		"learning.promote",
		"learning.review",
		"learning.show",
		"learning.start",
		"learning.status",
		"prd-build.status",
		"prd-build.scaffold",
		"prd-scan.finalize",
		"prd-scan.init",
		"prd-scan.record-list",
		"prd-scan.record-remove",
		"prd-scan.record-show",
		"prd-scan.record-upsert",
		"prd-scan.status",
		"quick.archive",
		"quick.checkpoint-confirm",
		"quick.checkpoint-show",
		"quick.checkpoint-stage",
		"quick.allow-inline",
		"quick.close",
		"quick.cognition-closeout",
		"quick.item-accept",
		"quick.item-start",
		"quick.item-status",
		"quick.list",
		"quick.packet-compile",
		"quick.preflight",
		"quick.resume",
		"quick.status",
		"result.path",
		"result.submit",
		"review.closeout",
		"review.exception-confirm",
		"review.exception-propose",
		"review.prepare",
		"review.resume-audit",
		"review.validate",
		"sp-teams.auto-dispatch",
		"sp-teams.complete-batch",
		"sp-teams.doctor",
		"sp-teams.live-probe",
		"sp-teams.result-template",
		"sp-teams.status",
		"sp-teams.submit-result",
		"sp-teams.sync-back",
		"tasks.build",
		"tasks.finalize",
		"tasks.remove",
		"tasks.set-root",
		"tasks.upsert",
		"validate.spec",
		"workflow.block",
		"workflow.closeout",
		"workflow.complete-stage",
		"workflow.enter",
		"workflow.next",
		"workflow.reopen",
		"workflow.resolve",
		"workflow.show",
		"workflow.transition",
	}
}

func sortedCapabilityIDs(seen map[string]bool) []string {
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
