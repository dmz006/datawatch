// Shared helper contract for generated verification scripts. The text is
// static and size-bounded so the planning prompt and its tests share one
// copy. It never names a project, home folder or tracker id, and carries
// no fixed release number.
package autonomous

// verificationScriptHelperMaxBytes bounds the helper text so the planning
// prompt stays small whatever the repo holds.
const verificationScriptHelperMaxBytes = 3200

// verificationScriptHelperText is the helper every generated script must
// follow. It is written as numbered rules continuing after rule 5 of the
// verification-scripts block (numbering starts at 6).
const verificationScriptHelperText = "6. One shared, cumulative allowed-file list. Build it once, from the" +
	" start: the task's own files, the project's change log and documents," +
	" tests, and every file any story of the Automaton may touch. It is" +
	" cumulative across stories. Never build it from one task's own file" +
	" list.\n" +
	"7. Merge-base comparison. Every comparison is against the merge base" +
	" with the project's default branch: `MAIN_BRANCH` when set, else the" +
	" branch of refs/remotes/origin/HEAD, else main. These two lines find it:\n" +
	"b=${MAIN_BRANCH:-$(h=$(git symbolic-ref -q refs/remotes/origin/HEAD) && echo \"${h#refs/remotes/origin/}\" || echo main)}\n" +
	"base=$(git merge-base HEAD \"$b\")\n" +
	"List the changes with `git diff --name-only \"$base\"` plus the untracked" +
	" files — never compare against the working tree, the current default" +
	" branch, or one task's own file list.\n" +
	"8. Never run gofmt over a whole package or directory; run it only on the" +
	" listed changed Go files.\n" +
	"9. Shell. Start every script with `#!/usr/bin/env bash`; it is run with" +
	" bash, so write bash, not POSIX sh.\n" +
	"10. Tracker-id patterns never match CSS hex colours (#fff, #1a2b3c):" +
	" a letter-plus-digits pattern also matches a hex colour, so require the" +
	" match not to be preceded by `#` (or drop hex colours first).\n" +
	"11. Never pipe into `grep -q`: it exits at the first match and the" +
	" writer dies with SIGPIPE, which fails a pipefail script. Capture the" +
	" output in a variable or file first, then run `grep -q` on the file or" +
	" a here-string.\n" +
	"12. A story's gate script runs only that story's own scripts, never" +
	" another story's; only the single final_gate runs the checks of the" +
	" whole Automaton.\n"

// VerificationScriptHelperText returns the shared helper rules text.
func VerificationScriptHelperText() string {
	return verificationScriptHelperText
}
