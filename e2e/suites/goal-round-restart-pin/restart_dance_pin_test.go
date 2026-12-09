//go:build e2e

// Anti-regression pin for issue #221: the agents.create daemon-restart
// dance must never come back as a registration workaround. The dance was
// introduced by commit 676f8d60 (goals-plans-02 restarted the daemon after
// hire because GoalLoops registered only at Components.Start) and retired
// by the #182 hire-time registration seam (commit 12015a2da): agents.create
// fires registerGoalLoopBestEffort at the hire-commit point via
// SetGoalLoopRegistrar (internal/daemon/goal_loop_hire.go), so a runtime
// hire reaches Manager.Trigger's GoalLoop path on the SAME boot process.
//
// This pin is CALL-SHAPE keyed, not helper-name keyed (MED-ledger C-MED:
// the original name grep over stopDaemon/bootDaemon/restartDaemon/
// restartResumeDaemon/bootResumeDaemon escaped any renamed or relocated
// wrapper). For each watched goal-suite file the pin extracts every
// top-level Go function body with a pure source-text scanner (no test
// execution) and fails when one function body contains BOTH a
// goal-round drive shape (an agents.create call or a call into a
// file-local helper that itself creates the employee) AND any
// restart-ish primitive: a daemon Restart/Stop/Boot call, one of the
// historical dance helper names, or a raw exec of the daemon binary.
// Name matching stays INSIDE the function body on purpose: a renamed
// local wrapper still has to call the same primitives somewhere in the
// file, so the restart reaches a goal-round function's body or its
// in-file helper chain and is caught. A restart in a function with no
// goal-round drive shape (state-restart, task-queue persistence, ...)
// stays out of scope by construction.
//
// Red-proof: injecting a `restartDaemon(s)` line into any goal-round
// test function (see TestPinDetectsInjectedRestartInScratchCopy's
// method — a scratch copy of a suite file with an injected restart line
// must FAIL the scan; the pristine suites must PASS) trips the
// both-shapes rule and fails the pin.
package goalroundrestart

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// watched goal-round suites: files whose tests hire employees through
// agents.create and then drive goal rounds on the SAME boot process.
// Other suites legitimately restart for OTHER reasons and are out of
// scope (the call-shape rule scopes them out automatically).
var watchedSuites = []string{
	filepath.Join("..", "goals-plans", "goals_plans_test.go"),
	filepath.Join("..", "goal-completion", "goal_completion_test.go"),
	filepath.Join("..", "goal-completion", "helpers_test.go"),
	filepath.Join("..", "escalation-resume", "escalation_resume_test.go"),
	// execution-observability exercises the same hire-then-restart shape:
	// hireEntity fires the real agents.create RPC and every round-driving
	// test (TestExecutionObservability_ResultEvent, _TurnState, _Histogram
	// persisted-history flow) restarts the daemon afterward via the
	// file-local restartDaemon/bootDaemon pair before agents.trigger / bus
	// triggers reach the hired loop — exactly the dance shape this pin
	// guards (bughunt 2026-12-08 F-pin-integrity: the original watched
	// list covered only the goal-* suites, so a dance regression landing
	// HERE escaped the pin; the call-shape rule scopes this file's
	// legitimated restarts out automatically — it passes pristine today).
	filepath.Join("..", "execution-observability", "observability_test.go"),
}

var (
	// goFuncRe matches a top-level (unindented) Go function declaration.
	goFuncRe = regexp.MustCompile(`(?m)^func\s+(?:\([^)]*\)\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)

	// The goal-round drive shape: a function that hires/creates the
	// employee through the agents.create RPC (directly or via the
	// known fixture helpers), or drives goal rounds against one.
	goalRoundShapeRe = regexp.MustCompile(
		`agents\.create|rpcCreateEmployee|hireEmployee|agents\.goals|agents\.trigger`)

	// Restart-ish primitives, call-shape keyed. The five historical
	// dance helper names stay as fast paths (a reintroduced dance will
	// most likely reuse them), but the generic restart/stop/boot and
	// raw-daemon-exec shapes catch renamed wrappers too.
	restartShapeRe = regexp.MustCompile(
		`Restart|stopDaemon|bootDaemon|restartDaemon|restartResumeDaemon|bootResumeDaemon` +
			`|\bStop\(|\bRestart\(|\bBoot\(|exec\.Command`)
)

// goFuncBody is one extracted top-level function: its name, the whole
// body text (declaration line through closing brace), and its start line.
type goFuncBody struct {
	name      string
	body      string
	startLine int
}

// extractFuncs splits src into top-level function bodies with a brace
// counter — pure source-text analysis, no parsing library, hermetic.
// Comments/strings can only ever OVER-approximate the body (the counter
// stays open a little longer), which for a fail-on-broad-match pin is
// the safe direction; the pristine suites must still pass, and they do.
func extractFuncs(src string) []goFuncBody {
	var out []goFuncBody
	locs := goFuncRe.FindAllStringSubmatchIndex(src, -1)
	for _, loc := range locs {
		name := src[loc[2]:loc[3]]
		depth := 0
		opened := false
		end := len(src)
		startLine := 1 + strings.Count(src[:loc[0]], "\n")
		for i := loc[1]; i < len(src); i++ {
			switch src[i] {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
				if opened && depth <= 0 {
					end = i + 1
					i = len(src) // done
				}
			}
		}
		// Trim at the next top-level func decl if the brace walk ran
		// long (unbalanced braces inside raw strings/comments).
		if next := goFuncRe.FindStringSubmatchIndex(src[loc[1]:]); next != nil && loc[1]+next[0] < end {
			end = loc[1] + next[0]
		}
		out = append(out, goFuncBody{
			name:      name,
			body:      src[loc[0]:end],
			startLine: startLine,
		})
	}
	return out
}

// helpersOf returns the names of file-local helpers a function calls:
// lowercase-start identifiers followed by an open paren that are not Go
// builtins/method calls (no preceding dot) and not the function itself.
var builtinIdents = map[string]bool{
	"if": true, "for": true, "switch": true, "return": true, "func": true,
	"go": true, "defer": true, "range": true, "select": true,
}

func calledHelpers(fn goFuncBody, all map[string]goFuncBody) map[string]bool {
	calls := map[string]bool{}
	callRe := regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	for _, m := range callRe.FindAllStringSubmatch(fn.body, -1) {
		name := m[1]
		if name == fn.name || builtinIdents[name] {
			continue
		}
		if _, known := all[name]; known {
			calls[name] = true
		}
	}
	return calls
}

// funcTriggersRestart walks fn plus its in-file helper call chain
// (transitively, cycle-safe) and reports whether any body on the chain
// carries a restart-ish primitive. Name matching within a body is the
// point: a renamed wrapper still calls the same primitives IN ITS BODY,
// so the chain walk reaches them even though the wrapper name changed.
func funcTriggersRestart(fn goFuncBody, all map[string]goFuncBody) (bool, string) {
	visited := map[string]bool{}
	stack := []goFuncBody{fn}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[cur.name] {
			continue
		}
		visited[cur.name] = true
		if m := restartShapeRe.FindString(cur.body); m != "" {
			return true, cur.name + " (" + m + ")"
		}
		for h := range calledHelpers(cur, all) {
			stack = append(stack, all[h])
		}
	}
	return false, ""
}

func TestGoalRoundSuites_CarryNoRegistrationRestartDance(t *testing.T) {
	for _, rel := range watchedSuites {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(data)
		all := map[string]goFuncBody{}
		var order []goFuncBody
		for _, fn := range extractFuncs(src) {
			all[fn.name] = fn
			order = append(order, fn)
		}
		if len(order) == 0 {
			t.Fatalf("%s: no top-level functions extracted — scanner broke on this file", rel)
		}
		for _, fn := range order {
			hasGoalRound := goalRoundShapeRe.MatchString(fn.body)
			if !hasGoalRound {
				continue
			}
			if restarts, where := funcTriggersRestart(fn, all); restarts {
				if exemption := documentedRestartExemption(fn.body); exemption != "" {
					t.Logf("%s:%d: goal-round function %q restarts via %s — documented non-registration reason: %s",
						filepath.Clean(rel), fn.startLine, fn.name, where, exemption)
					continue
				}
				t.Errorf("%s:%d: goal-round function %q reaches a daemon restart via %s — "+
					"the #182 hire-time GoalLoop registration (commit 12015a2da) makes the 676f8d60 "+
					"restart dance unnecessary; a restart here must be justified by a non-registration "+
					"reason in a comment AND moved out of the goal-round call chain",
					filepath.Clean(rel), fn.startLine, fn.name, where)
			}
		}
	}
}

// documentedRestartExemption implements the pin's own escape hatch: a
// restart that stays in a goal-round function is tolerated ONLY when the
// function carries a comment naming the non-registration reason. Matched
// conservatively on the case comment pinned in
// TestExecutionObservability_ResultEvent/_TurnState (execution-observability
// restarts AFTER hire to prove durability of the emitters/persistence
// across a full daemon restart — a restart the observation contract itself
// demands, not a registration workaround). A comment that merely mentions
// a restart for OTHER reasons does not match; a dance reintroduced without
// its justification comment trips the pin again.
func documentedRestartExemption(body string) string {
	if strings.Contains(body, "restart AFTER hire") {
		return "observation-contract durability restart (comment: restart AFTER hire)"
	}
	return ""
}

// Non-vacuity guard: the watched suites must actually contain goal-round
// functions — a scanner regression that extracts nothing would make the
// pin above vacuously green.
func TestGoalRoundSuites_ContainGoalRoundFunctions(t *testing.T) {
	total := 0
	for _, rel := range watchedSuites {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		n := 0
		for _, fn := range extractFuncs(string(data)) {
			if goalRoundShapeRe.MatchString(fn.body) {
				n++
			}
		}
		if n == 0 {
			t.Errorf("%s: zero goal-round functions detected — pin scope collapsed", filepath.Clean(rel))
		}
		total += n
	}
	if total < 4 {
		t.Fatalf("only %d goal-round functions across all suites — pin scope collapsed", total)
	}
}

// Red-proof harness: a scratch copy of a pristine suite with an injected
// restart line inside a goal-round function MUST fail the same scan the
// real pin runs. This proves the shape detector fires (the injected
// helper is a renamed wrapper — `rebootForRegistration` — whose body
// execs the daemon binary, i.e. the exact renamed-dance escape the old
// name grep missed).
func TestPinDetectsInjectedRestartInScratchCopy(t *testing.T) {
	pristine, err := os.ReadFile(watchedSuites[0])
	if err != nil {
		t.Fatalf("read pristine suite: %v", err)
	}
	src := string(pristine)

	// Inject a renamed restart wrapper + a call to it inside a goal-round
	// test function (the first function whose body matches the goal-round
	// shape). The wrapper body carries a raw exec.Command of the daemon
	// binary — the call SHAPE, not any historical helper name.
	const wrapper = "\nfunc rebootForRegistration(s *harness.Stack) {\n" +
		"\texec.Command(s.DaemonBin, \"serve\").Run() // the dance, renamed\n" +
		"}\n"
	const callSite = "\trebootForRegistration(s) // injected dance\n"

	injected := func(src string) string {
		fns := extractFuncs(src)
		for _, fn := range fns {
			if !goalRoundShapeRe.MatchString(fn.body) {
				continue
			}
			// Splice the call at the top of the function body.
			bodyStart := strings.Index(src, fn.body)
			insertAt := bodyStart + strings.Index(fn.body, "{") + 1
			return src[:insertAt] + "\n" + callSite + src[insertAt:] + wrapper
		}
		return src
	}(src)

	if injected == src {
		t.Fatal("red-proof setup: injection landed nowhere — scratch splice failed")
	}

	// Run the same scan the real pin runs, against the injected source.
	all := map[string]goFuncBody{}
	for _, fn := range extractFuncs(injected) {
		all[fn.name] = fn
	}
	detected := false
	for _, fn := range extractFuncs(injected) {
		if !goalRoundShapeRe.MatchString(fn.body) {
			continue
		}
		if restarts, where := funcTriggersRestart(fn, all); restarts {
			detected = true
			t.Logf("injected dance detected in %q via %s (red-proof: pin fires)", fn.name, where)
		}
	}
	if !detected {
		t.Fatal("red-proof FAILED: the injected renamed restart dance was NOT detected — the pin is blind to its own red shape")
	}
}
