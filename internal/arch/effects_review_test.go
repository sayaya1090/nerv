package arch_test

import "fmt"

// Each exception covers exactly one expression in one function. LookPath
// (sandbox/keychain availability) and *exec.Cmd configuration do not launch
// anything and are not exceptions.
func reviewedCalls(beforeSessionPort bool) map[effect]string {
	allowed := map[effect]string{}
	allow := func(file, fn, reason string, calls ...string) {
		for _, call := range calls {
			allowed[effect{"internal/app/" + file + ".go", fn, call}] = reason
		}
	}
	allow("doctor", "probeLinuxBwrap", "Linux sandbox capability probe, remove when the sandbox adapter reports version and flags",
		`exec.CommandContext(ctx, bwrapBin, "--version")`,
		`exec.CommandContext(ctx, bwrapBin, "--version").CombinedOutput()`,
		`exec.CommandContext(helpCtx, bwrapBin, "--help")`,
		`exec.CommandContext(helpCtx, bwrapBin, "--help").CombinedOutput()`)
	allow("release_scripts", "runReleaseScriptMilestone", "Pinned milestone script execution, remove when a script runner owns direct, shell and detached receipt cleanup",
		`exec.CommandContext(cmdCtx, absScript, m.ScriptArgs...)`,
		`exec.Command(absScript, m.ScriptArgs...)`,
		`exec.CommandContext(cmdCtx, "/bin/sh", args...)`,
		`exec.Command("/bin/sh", args...)`,
		`exec.Command("/bin/sh", append(args, child.Args...)...)`,
		"cmd.Start()", "cmd.Run()")

	// #1216 and #1217 are in the base. #1218 can land on either side of
	// this change. Its port disables all legacy exceptions, even for a
	// partial migration. Delete this transition block after both PRs land.
	if beforeSessionPort {
		const reason = "Native session lookup, backup and import until #1218 provides the session port"
		allow("harness_sessions", "querySQLiteJSON", reason,
			`exec.CommandContext(qCtx, sqliteBin, "-readonly", "-json", dbPath, query)`, "cmd.Output()")
		allow("harness_sessions_stage", "backupSQLiteConvDB", reason,
			`exec.CommandContext(cctx, sqliteBin, "-cmd", ".timeout 3000", srcDB, ".backup '"+escDst+"'")`, "cmd.Run()")
		allow("harness_sessions_stage", "syncAgySummarySingleRow", reason,
			`exec.CommandContext(cctx, sqliteBin, "-cmd", ".timeout 3000", dstSummariesDB, sql.String())`,
			`exec.CommandContext(cctx, sqliteBin, "-cmd", ".timeout 3000", dstSummariesDB, sql.String()).Run()`)
	}
	return allowed
}

func checkEffects(found []finding, allowed map[effect]string) []string {
	var errors []string
	for _, f := range found {
		if allowed[f.effect] == "" {
			errors = append(errors, f.String())
		}
		delete(allowed, f.effect)
	}
	for e, reason := range allowed {
		errors = append(errors, fmt.Sprintf("%s: remove unused exception for %s in %s (%s)", e.file, e.expression, e.function, reason))
	}
	return errors
}
