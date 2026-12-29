package main

// A stale write authorizes a read, not a replay with a substituted revision.
// The owner supplies a read-only query for the exact resource it checked.
func bindRevisionConflict[T ~int | ~int64](env *Envelope, expected, actual T, showArgv []string) {
	bindReadOnlyRefresh(env, "revision-conflict", showArgv)
	env.Data["expected_revision"] = expected
	env.Data["actual_revision"] = actual
}

func bindReadOnlyRefresh(env *Envelope, code string, showArgv []string) {
	env.Data["error_code"] = code
	env.Data["recovery_owner"] = "agent"
	env.Data["recovery_action"] = "refresh-and-reconcile"
	env.ShowArgv = showArgv
	env.NextArgv = append([]string{}, showArgv...)
}
