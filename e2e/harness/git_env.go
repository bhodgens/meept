package harness

import "os"

// gitEnvVars are repository-discovery overrides a caller may export into the
// test process. A git hook (the pre-push e2e gate) exports GIT_DIR and
// friends; inherited by the harness's own `git init` in a sandbox or by the
// scratch daemon's git probes, they point every command at the OUTER repo
// instead of the sandbox (observed: delegate-seam session-fork gate project
// mode "local" under a linked-worktree pre-push hook).
var gitEnvVars = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_PREFIX",
	"GIT_NAMESPACE",
}

// init scrubs inherited git repository-discovery overrides so every harness
// command and scratch daemon discovers repositories from its own cwd.
func init() {
	for _, key := range gitEnvVars {
		if err := os.Unsetenv(key); err != nil {
			panic("harness: unset " + key + ": " + err.Error())
		}
	}
}
