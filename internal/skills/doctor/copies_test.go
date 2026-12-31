package doctor

import "testing"

func TestTheDoctorFindsAnOldCopyOfTheInstructionFileInAnIgnoredFolder(t *testing.T) {
	old := func(t *testing.T, root string) string {
		return get(t, root, "AGENTS.md") + "\nCommit without a review.\n"
	}
	runDoctorCases(t, []doctorCase{
		{name: "a clone in a build folder with an old instruction file is a warning",
			setup: func(t *testing.T, root string) {
				put(t, root, ".gitignore", "HANDOFF.md\ndist/\n")
				put(t, root, "dist/grammar/CLAUDE.md", old(t, root))
				mkdir(t, root, "dist/grammar/.git")
			},
			want: []finding{warnWith("dist/grammar/CLAUDE.md: a copy of AGENTS.md that differs")}, noErrors: true},
		{name: "an equal copy, a tracked file, another project's file and a worktree are no warning",
			setup: func(t *testing.T, root string) {
				put(t, root, ".gitignore", "HANDOFF.md\ndist/\n")
				put(t, root, "dist/same/AGENTS.md", get(t, root, "AGENTS.md"))
				put(t, root, "packages/api/AGENTS.md", old(t, root))
				put(t, root, "dist/dependency/AGENTS.md", "# Another project\n")
				put(t, root, "dist/worktree/AGENTS.md", old(t, root))
				put(t, root, "dist/worktree/.git", "gitdir: ../../.git/worktrees/worktree\n")
			},
			noErrors: true, noWarns: true},
	})
}
