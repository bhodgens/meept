//go:build e2e

// project_scratch_helpers_test.go — local fake-LLM tool-result helper for
// the scratch-override row. The project-binding suite's other tests are
// in-process (no FakeLLM), so the helper lives here instead of a shared
// file; mirroring toolsfilesystem.toolResultsJoined.
package projectbinding

import (
	"strings"

	"github.com/bhodgens/meept/e2e/harness"
)

// toolResultsJoinedPB collects the content of every role=tool message the
// daemon has ever sent back to the fake LLM, joined for substring
// assertions. PB suffix avoids a name collision if the suite grows more
// daemon-driven rows.
func toolResultsJoinedPB(f *harness.FakeLLM) string {
	var out []string
	for _, body := range f.Requests() {
		msgs, _ := body["messages"].([]any)
		for _, m := range msgs {
			msg, ok := m.(map[string]any)
			if !ok {
				continue
			}
			if role, _ := msg["role"].(string); role == "tool" {
				if c, _ := msg["content"].(string); c != "" {
					out = append(out, c)
				}
			}
		}
	}
	return strings.Join(out, "\n")
}
