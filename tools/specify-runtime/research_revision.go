package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Keep the existing CAS policy of each command. A stale write can only
// suggest a read of the workspace the caller actually addressed.
func checkResearchRevision(args []string, domain string, actual int, required bool) *Envelope {
	raw := strings.TrimSpace(optionValue(args, "--expected-revision", ""))
	if raw == "" && !required {
		return nil
	}
	expected, err := strconv.Atoi(raw)
	if err == nil && expected == actual {
		return nil
	}
	show := []string{"specify-runtime", domain, "status"}
	if feature := optionValue(args, "--feature-dir", ""); feature != "" {
		show = append(show, "--feature-dir", feature)
	}
	show = append(show, "--format", "json")
	if err != nil || expected < 1 {
		env := blockedEnvelope(domain+" requires a valid revision", "--expected-revision must be a positive integer")
		bindReadOnlyRefresh(&env, "invalid-expected-revision", show)
		env.Data["actual_revision"] = actual
		return &env
	}
	env := blockedEnvelope(domain+" revision changed", fmt.Sprintf("expected revision %d but current revision is %d", expected, actual))
	bindRevisionConflict(&env, expected, actual, show)
	return &env
}
