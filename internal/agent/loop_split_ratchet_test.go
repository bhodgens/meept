package agent

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ratchet for the loop.go split (plan 20261220-godfiles, leaf 02-loop,
// issue #251). internal/agent/loop.go is a god-file at ~13.7k lines; the
// split must land it at or below 1200 lines and keep every extracted
// loop_*.go shard below 2200 lines. The shard ceiling is 2200, not 2100,
// because reasoningCycle is ONE 2,098-line function that cannot be split
// without changing behavior; its shard is load-bearing at 2,109 lines.
// These limits only ever go DOWN.
//
// This test is RED by design until the split lands. When a limit is hit,
// extract more code into a shard rather than raising the limit.

const (
	loopGoLineLimit = 1200
	loopShardLimit  = 2200
)

// TestLoopSplitRatchet pins the loop.go split budget.
func TestLoopSplitRatchet(t *testing.T) {
	t.Run("loop.go under line budget", func(t *testing.T) {
		data, err := os.ReadFile("loop.go")
		if err != nil {
			t.Fatalf("read loop.go: %v", err)
		}
		lines := bytes.Count(data, []byte("\n"))
		if lines > loopGoLineLimit {
			t.Fatalf("internal/agent/loop.go has %d lines, limit %d (issue #251, plan 20261220-godfiles): "+
				"extract code into loop_*.go shards instead of raising the limit",
				lines, loopGoLineLimit)
		}
		t.Logf("loop.go: %d lines (limit %d)", lines, loopGoLineLimit)
	})

	t.Run("loop shards under line budget", func(t *testing.T) {
		shards, err := filepath.Glob("loop_*.go")
		if err != nil {
			t.Fatalf("glob loop_*.go: %v", err)
		}
		for _, name := range shards {
			// Test files are not production shards: skip them so a growing
			// _test.go never trips the production-size ratchet.
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			lines := bytes.Count(data, []byte("\n"))
			if lines > loopShardLimit {
				t.Errorf("internal/agent/%s has %d lines, limit %d (issue #251, plan 20261220-godfiles): "+
					"split the shard further", name, lines, loopShardLimit)
			} else {
				t.Logf("%s: %d lines (limit %d)", name, lines, loopShardLimit)
			}
		}
	})

	// Guards against an over-eager cut that empties the loop OOC surface: the
	// package must still declare the loop type and its constructor somewhere
	// among the loop*.go files. The pin is package-scoped (not loop.go-scoped)
	// because the constructor legitimately moves into loop_constructor.go —
	// pinning it to loop.go made a correct split fail.
	t.Run("loop package still declares AgentLoop and NewAgentLoop", func(t *testing.T) {
		files, err := filepath.Glob("loop*.go")
		if err != nil {
			t.Fatalf("glob loop*.go: %v", err)
		}
		var hasTypeAgentLoop, hasFuncNewAgentLoop bool
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch decl := n.(type) {
				case *ast.TypeSpec:
					if decl.Name != nil && decl.Name.Name == "AgentLoop" {
						hasTypeAgentLoop = true
					}
				case *ast.FuncDecl:
					if decl.Name != nil && decl.Name.Name == "NewAgentLoop" {
						hasFuncNewAgentLoop = true
					}
				}
				return true
			})
		}

		if !hasTypeAgentLoop {
			t.Errorf("the agent package no longer declares type AgentLoop (issue #251, plan 20261220-godfiles): " +
				"the split must not drop the loop type")
		}
		if !hasFuncNewAgentLoop {
			t.Errorf("the agent package no longer declares func NewAgentLoop (issue #251, plan 20261220-godfiles): " +
				"the split must not drop the constructor")
		}
	})
}
