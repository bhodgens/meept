package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// PIDAlive reports whether pid runs as a LIVE (non-zombie) process, and
// ProcessAlive is its *os.Process twin. Both pair the classic
// Signal(syscall.Signal(0)) probe with a process-table zombie check:
// Signal(0) also SUCCEEDS on a zombie — a child this test process spawned
// but nobody has Wait()ed yet — so a bare Signal(0) loop reads a
// dead-but-unreaped daemon (refuse-boot death, SIGKILL, SIGTERM-during-
// teardown) as alive for the whole poll deadline (issue #267). A zombie
// is dead: the parent reaps it asynchronously. The ps state probe is the
// portable zombie signal (procfs-free, works on macOS and Linux).
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false // ps found nothing: the pid is gone
	}
	stat := strings.TrimSpace(string(out))
	if stat == "" {
		return false
	}
	// Z (zombie) prefix = dead, awaiting reaping by its parent.
	// A leading +/+/- (foreground/session) still prefixes live states.
	return !strings.HasPrefix(stat, "Z")
}

// ProcessAlive is PIDAlive for a cmd.Process handle (see PIDAlive).
func ProcessAlive(p *os.Process) bool {
	if p == nil {
		return false
	}
	return PIDAlive(p.Pid)
}

// maxConcurrentDaemons bounds concurrently-live scratch daemons. macOS
// exhausts its ephemeral port range when many localhost listeners/RPC
// sockets come up at once (AGENTS.md -p 2 rule); the harness enforces the
// same discipline in-process.
var daemonSlots = make(chan struct{}, 2)

// FreePort probes a free loopback port. The probe is TOCTOU by nature
// (same as the bash rig); callers use it immediately before spawn.
func FreePort(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("harness: probe free port: %v", err)
	}
	defer l.Close()
	addr := l.Addr().(*net.TCPAddr)
	if addr.Port == 18099 || addr.Port == 8081 {
		// Never collide with the user's live daemon defaults.
		return FreePort(t)
	}
	return addr.Port
}

// Stack wires one hermetic test world: fake LLM + scratch daemon + sandbox
// home. Create with NewStack (per-suite) or Start (per-test).
type Stack struct {
	Fake   *FakeLLM
	Daemon *Daemon

	// Work is the temp root: home/, state/, project/, bin/, daemon.log.
	Work       string
	Home       string // sandboxed $HOME
	MeeptHome  string // $MEEPT_HOME (Home/.meept)
	StateDir   string // daemon data dir
	ProjectDir string // registered project directory
	SocketPath string

	// extraEnv carries WithExtraEnv entries, injected into the daemon
	// process and every CLI invocation's environment.
	extraEnv map[string]string

	t testing.TB
}

// StartOption customizes one Start() sandbox world. Options run in order
// BEFORE the daemon boots: config overlays land in meept.json5, overlay
// hooks run just before the write.
type StartOption func(*startConfig)

// startConfig collects Start() options.
type startConfig struct {
	configOverlay func(cfg map[string]any) error
	beforeWrite   func(s *Stack) error
	// modelsHook post-processes the models.json5 template text right
	// before it is written (WithModelsHook). nil = byte-identical.
	modelsHook func(modelsJSON string) string
	// extraEnv accumulates WithExtraEnv entries (later options win).
	extraEnv func() map[string]string
}

func newStartConfig() *startConfig { return &startConfig{} }

// applyLocked merges one dotted key path into cfg, creating intermediate
// maps. A nil value deletes the key.
func applyLocked(cfg map[string]any, key string, value any) {
	parts := strings.Split(key, ".")
	m := cfg
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	last := parts[len(parts)-1]
	if value == nil {
		delete(m, last)
		return
	}
	m[last] = value
}

// WithConfigOverlay merges dotted config keys into the sandbox
// meept.json5 before the daemon boots ("multiuser.enabled" ->
// {"multiuser":{"enabled":...}}). A nil value deletes a key. Applied in
// option order; later keys win. Values must marshal to JSON (maps, slices,
// scalars — no json5-specific syntax).
func WithConfigOverlay(keys map[string]any) StartOption {
	return func(sc *startConfig) {
		prev := sc.configOverlay
		sc.configOverlay = func(cfg map[string]any) error {
			if prev != nil {
				if err := prev(cfg); err != nil {
					return err
				}
				if cfg == nil {
					return nil
				}
			}
			for k, v := range keys {
				applyLocked(cfg, k, v)
			}
			return nil
		}
	}
}

// WithConfigHook registers a raw callback over the parsed meept.json5
// tree just before it is written (full structural control when dotted
// keys are not enough).
func WithConfigHook(fn func(cfg map[string]any)) StartOption {
	return func(sc *startConfig) {
		prev := sc.configOverlay
		sc.configOverlay = func(cfg map[string]any) error {
			if prev != nil {
				if err := prev(cfg); err != nil {
					return err
				}
				if cfg == nil {
					return nil
				}
			}
			fn(cfg)
			return nil
		}
	}
}

// WithPreBootHook runs a callback with the half-built Stack right before
// the config write + boot (seed extra files into MeeptHome, stage
// acp_agents.json5, etc). Fails the test on error.
func WithPreBootHook(fn func(s *Stack) error) StartOption {
	return func(sc *startConfig) { sc.beforeWrite = fn }
}

// WithModelsHook post-processes the harness models.json5 template text
// right before it is written to MeeptHome (issue #229: suites that need a
// models-level slot the meept.json5 overlay cannot reach — e.g. a wired
// refusal_model for the refusal-fallback lane — transform the template
// here). A nil hook keeps the template byte-identical to Start's default
// shape; hooks run once, after the overlay/hook chain, before the write.
func WithModelsHook(fn func(modelsJSON string) string) StartOption {
	return func(sc *startConfig) { sc.modelsHook = fn }
}

// WithExtraEnv injects additional environment variables into BOTH the
// daemon process and the CLI invocations (RunCLI/ChatTurn). Applied in
// option order at Start() time; each entry is exported verbatim
// (NAME=VALUE). Used by suites that need to flip environment-gated daemon
// behavior (e.g. MEEPT_DISABLE_DIGEST_CONTEXT=1 for deterministic
// continuity answers instead of digest-injected prompts).
func WithExtraEnv(env map[string]string) StartOption {
	return func(sc *startConfig) {
		prev := sc.extraEnv
		sc.extraEnv = func() map[string]string {
			merged := map[string]string{}
			if prev != nil {
				maps.Copy(merged, prev())
			}
			maps.Copy(merged, env)
			return merged
		}
	}
}

// harnessFenceEnabled is the fence posture the sandbox daemon boots with
// (bughunt 2026-11-27 F2; RG-7/R3-5): the product default flipped to true
// in DefaultConfig (e3a8a3e8, the #138 session jail) but no e2e suite
// exercised any tool under the jail — the harness hardcoded false, so the
// fence-on path (including the H2/H3/M3/M4 shell arm fixes) had zero e2e
// coverage. The knob renders security.fence_enabled — the key the daemon
// actually arms from (five sites in components.go); the original
// projects.fence_enabled key has ZERO production readers (RG-7) and was
// a placebo. Override per suite with WithConfigOverlay{"security.fence_enabled":
// true}; suites whose scripts assume the fence-off posture override to
// false explicitly. Default here stays FALSE (config-knob only — flipping
// the harness default is a product decision, not a fix-wave change).
var harnessFenceEnabled = false

// newSandboxDir creates the per-Stack scratch directory under the OS temp
// dir with a FIXED-WIDTH random suffix. os.MkdirTemp appends an unpadded
// decimal random number, so its path length varies run to run (9 vs 10
// digits); the TUI status bar clips the sandbox project path through
// shortProjectDir (last 22 cells), and a length-varying path moves the
// clip boundary — two structurally identical runs then render different
// truncated chips ("...e2e-<digits>/project" vs "...-e2e-<digits>/project")
// that normalizeView's digit freeze cannot align (issue #569). Ten
// zero-padded digits keep the path length constant across runs; retry on
// collision preserves MkdirTemp's uniqueness (0700 like MkdirTemp).
func newSandboxDir(t testing.TB) string {
	t.Helper()
	for i := 0; i < 100; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10_000_000_000))
		if err != nil {
			t.Fatalf("harness: temp dir entropy: %v", err)
		}
		dir := filepath.Join(os.TempDir(), fmt.Sprintf("meept-e2e-%010d", n.Int64()))
		err = os.Mkdir(dir, 0o700)
		if err == nil {
			return dir
		}
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("harness: temp dir: %v", err)
		}
	}
	t.Fatalf("harness: temp dir: could not allocate a unique name after 100 attempts")
	return ""
}

// Start builds the binaries once per process (sync.OnceValues), creates a
// sandbox world under a fresh temp dir (NOT t.TempDir(): the daemon's Unix
// socket path must stay under the macOS 104-char sun_path limit, and a
// per-test TempDir prefix like TestChatTurnCreatesArtifact123/001 blows
// past it), writes minimal meept.json5 + models.json5 pointing every
// provider at a fresh FakeLLM, boots the daemon, and registers t.Cleanup
// teardown. Each call gets its own fake LLM and its own free HTTP port.
// Options (WithConfigOverlay, WithConfigHook, WithPreBootHook) customize
// the sandbox before boot.
func Start(t testing.TB, opts ...StartOption) *Stack {
	t.Helper()
	sc := newStartConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(sc)
		}
	}
	// sc.beforeWrite (when set) is deferred to just after the dirs exist (below).

	// A fixed-width suffix (newSandboxDir) keeps the work path a constant
	// length: /var/folders/.../T/meept-e2e-NNNNNNNNNN (~77 chars), socket
	// at <root>/state/meept.sock still under the 104-char sun_path cap.
	work := newSandboxDir(t)
	if os.Getenv("MEEPT_E2E_KEEP") == "" {
		t.Cleanup(func() { os.RemoveAll(work) })
	} else {
		t.Logf("harness: MEEPT_E2E_KEEP=1 — keeping workdir %s", work)
	}
	// macOS TMPDIR resolves through /private/var; permission globs and
	// path checks must cover the resolved spelling (bash rig lesson).
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		work = resolved
	}

	s := &Stack{
		Work:       work,
		Home:       filepath.Join(work, "home"),
		StateDir:   filepath.Join(work, "state"),
		ProjectDir: filepath.Join(work, "project"),
		t:          t,
	}
	s.MeeptHome = filepath.Join(s.Home, ".meept")
	s.SocketPath = filepath.Join(s.StateDir, "meept.sock")
	if sc.extraEnv != nil {
		s.extraEnv = sc.extraEnv()
	}

	for _, d := range []string{s.Home, s.MeeptHome, s.StateDir, s.ProjectDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("harness: mkdir %s: %v", d, err)
		}
	}

	s.seedRoster()

	if sc.beforeWrite != nil {
		if err := sc.beforeWrite(s); err != nil {
			t.Fatalf("harness: pre-boot hook: %v", err)
		}
	}

	s.Fake = NewFakeLLM()
	if os.Getenv("MEEPT_E2E_KEEP") != "" {
		s.Fake.SetDebugPath(filepath.Join(work, "fake-llm-requests.jsonl"))
	}
	t.Cleanup(s.Fake.Close)

	s.Daemon = newDaemon(t, s)
	s.writeConfigs(sc)
	s.Daemon.boot(sc)

	// Defensive teardown even though Daemon.boot registers its own.
	t.Cleanup(func() { s.Daemon.stop() })
	return s
}

// writeConfigs pins the minimal meept.json5 + models.json5 into the
// sandboxed MEEPT_HOME. Every path lives inside Work; HTTP listens on a
// probed free port; models.json5 points ONE openai-compatible provider at
// the fake LLM and routes every alias through it (no lifecycle blocks —
// nothing spawns, so the classifier boot gate never trips).
// Start options (WithConfigOverlay / WithConfigHook) are applied to the
// parsed template right before it is re-serialized.
func (s *Stack) writeConfigs(sc *startConfig) {
	t := s.t
	httpPort := FreePort(t)
	s.Daemon.httpPort = httpPort
	s.Daemon.httpAddr = fmt.Sprintf("127.0.0.1:%d", httpPort)

	workGlob := filepath.ToSlash(filepath.Join(s.Work, "**"))
	cfgSrc := fmt.Sprintf(`{
  // e2e scratch daemon (go test harness): everything stays in the temp dir.
  "daemon": {
    "socket_path": %q,
    "pid_file": %q,
    "data_dir": %q,
    "log_level": "INFO",
  },
  "transport": {
    "rpc": {
      "enabled": true,
      "socket_path": %q,
    },
    "http": {
      "enabled": true,
      "addr": %q,
      "require_auth": false,
      "tls_cert_file": %q,
      "tls_key_file": %q,
      "rest": true,
      "websocket": false,
      "mcp": false,
    },
  },
  "memory": {
    "data_dir": %q,
  },
  "projects": {
    "enabled": true,
    "base_dir": %q,
    "auto_detect": false,
  },
  "security": {
    "audit_db_path": %q,
    "allowed_paths": [%q],
    "fence_enabled": %t,
  },
  "multiagent": {
    "enabled": true,
  },
}`,
		s.SocketPath,
		filepath.Join(s.StateDir, "meept.pid"),
		s.StateDir,
		s.SocketPath,
		s.Daemon.httpAddr,
		filepath.Join(s.StateDir, "tls", "cert.pem"),
		filepath.Join(s.StateDir, "tls", "key.pem"),
		filepath.Join(s.StateDir, "memory"),
		filepath.Join(s.StateDir, "projects"),
		filepath.Join(s.StateDir, "audit.db"),
		workGlob,
		harnessFenceEnabled,
	)

	// The harness always parses, injects its default posture, and
	// re-serializes. Strip // comments (invalid JSON) and trailing
	// commas before parsing; the daemon parses JSON5, so plain JSON
	// output is accepted.
	stripped := json5Comment.ReplaceAllString(cfgSrc, "")
	stripped = json5TrailingCommas.ReplaceAllString(stripped, "$1")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stripped), &parsed); err != nil {
		t.Fatalf("harness: parse config template: %v", err)
	}
	// Harness default posture: run the PRE-USABILITY-WAVE defaults.
	// The usability wave (20261121-interactive-usability) flipped
	// three product defaults via DefaultConfig: the review
	// file-evidence gate (review.enabled), the plan approval gate
	// (plans.approval.require_approval, now true unless the loader
	// saw an explicit key), and orchestrator.task_approval_step_threshold
	// (default 5 parks any plan with >= 5 steps regardless of
	// require_approval). Pre-wave scripted suites never accounted
	// for any of the three. Suites that GRADE the new posture set
	// these keys explicitly through WithConfigOverlay (approval-wait,
	// plan-critic, task-approval all do); the user overlay runs AFTER
	// this default, so explicit values always win.
	// agent.review is NESTED under AgentConfig (schema.go:2454,2464):
	// the daemon reads cfg.Agent.Review (components.go:4739). A
	// top-level "review" key parses nowhere.
	// NOTE: no orchestrator.task_approval_step_threshold default here.
	// plan-critic TestApprovalGateThresholdZeroDisables pins the shipped
	// default of 5 via `config get`; a harness override would grade the
	// wrong number. Suites that need the gate off set it themselves.
	applyLocked(parsed, "agent.review.enabled", false)
	applyLocked(parsed, "plans.approval.require_approval", false)
	// HI-1 strict completion (plan 20261218-review-hardening leaf 02,
	// agent.completion_strict, default true per owner ruling 2026-12-18)
	// is the fourth post-wave posture default scripted suites never
	// accounted for. With review locked off above, every step stamps
	// Unreviewed and carries no evidence rows, so strict completion
	// parks each task at the approval gate; the Ralph loop then reads
	// "evidence insufficient", retries three times and fails the task
	// ("could not verify the work after 3 attempts"), which surfaced as
	// empty/stalled chat turns in agent-groups, context-engineering,
	// delegate-seam, execution-observability, github-pr-ci,
	// memory-knowledge-assets, naive-user-chat and sovereign-parity.
	// Suites that GRADE strict semantics set the key explicitly through
	// WithConfigOverlay (harden-completion checks the shipped default
	// in-process, so this pin never touches it).
	//
	// Issue #293(b) shipped the PRODUCT fix this pin was standing in for:
	// a strict-blocked completion now PARKS the task at awaiting_approval
	// and the Ralph loop stands down for parked tasks (no 3-attempt
	// failure), so a review-disabled operator gets an approval queue
	// instead of a failed answer. The pin STAYS: it keeps every scripted
	// suite on pre-HI-1 completion semantics so their transcripts do not
	// change under this test-bed. harden-completion's
	// TestStrictPark_ReviewDisabledTurnParksAtApproval grades the fixed
	// product posture (review off + strict ON).
	applyLocked(parsed, "agent.completion_strict", false)
	if sc.configOverlay != nil {
		if err := sc.configOverlay(parsed); err != nil {
			t.Fatalf("harness: config overlay: %v", err)
		}
	}
	{
		out, err := json.MarshalIndent(parsed, "", "  ")
		if err != nil {
			t.Fatalf("harness: serialize overlaid config: %v", err)
		}
		cfg := out
		if err := os.WriteFile(filepath.Join(s.MeeptHome, "meept.json5"), cfg, 0o600); err != nil {
			t.Fatalf("harness: write meept.json5: %v", err)
		}
	}

	fakeV1 := s.Fake.URL() + "/v1"
	models := fmt.Sprintf(`{
  "model": "fake/fake-model",
  "small_model": "fake/fake-model",
  "classifier_model": "classifier",
  "summarizer_model": "summarizer",
  "extract_model": "",
  "refusal_model": "",
  "default_timeout": 300,
  "disabled_providers": [],
  "model_aliases": {
    "classifier":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "summarizer":  { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "small":       { "models": ["fake/fake-model"], "timeout": 10, "max_fails": 2 },
    "coder":       { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "planner":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 },
    "analyst":     { "models": ["fake/fake-model"], "timeout": 60, "max_fails": 3 }
  },
  "providers": {
    "fake": {
      "api": "openai",
      "options": {
        "baseURL": %q,
        "noAuth": true
      },
      "models": {
        "fake-model": {
          "name": "fake-model",
          "capabilities": ["completion", "code", "reasoning", "tool_use"],
          "input_cost": 0.0,
          "output_cost": 0.0,
          "context_limit": 65536,
          "max_output": 4096,
          "temperature": 0.7
        }
      }
    }
  }
}`, fakeV1)
	if sc.modelsHook != nil {
		models = sc.modelsHook(models)
	}
	if err := os.WriteFile(filepath.Join(s.MeeptHome, "models.json5"), []byte(models), 0o600); err != nil {
		t.Fatalf("harness: write models.json5: %v", err)
	}
}

// json5TrailingCommas removes trailing commas before "}" or "]" so the
// template (written for the daemon's JSON5 parser) is valid JSON for the
// overlay round-trip.
var json5TrailingCommas = regexp.MustCompile(`(?s),(\s*[}\]])`)

// json5Comment strips // comments anywhere outside strings is overkill
// here: the template only ever comments on whole lines, so a conservative
// line-scoped pattern suffices for the overlay round-trip.
var json5Comment = regexp.MustCompile(`(?m)^\s*//[^\n]*(\n|$)`)

// Daemon manages one scratch meept-daemon process.
type Daemon struct {
	t        testing.TB
	stack    *Stack
	httpPort int
	httpAddr string

	cmd      *exec.Cmd
	logPath  string
	stopOnce sync.Once
}

func newDaemon(t testing.TB, s *Stack) *Daemon {
	return &Daemon{t: t, stack: s, logPath: filepath.Join(s.Work, "daemon.log")}
}

// binDirManager owns the per-process scratch dir holding the freshly
// built meept-daemon + meept binaries. Before this, every `go test`
// process leaked one ~136 MiB meept-e2e-bin* dir under $TMPDIR (1,600+
// dirs / 219 GiB observed on one machine): MkdirTemp had no owner and
// nothing deleted it.
//
// Cleanup model (bin reaper): at dir creation the harness spawns a
// DETACHED /bin/sh watchdog that polls the owning test process's PID,
// kills any meept-daemon (and meept CLI) processes running from that dir
// once the owner exits, and removes the dir shortly after. This covers
// every exit path — normal return, panic, os.Exit, and kill -9 — because
// the watchdog is reparented to init and outlives the test process.
// (t.Cleanup handles the ordered in-process teardown for graceful tests;
// the detached layer exists for exactly the exits t.Cleanup cannot see.)
// In-process t.Cleanup or time.AfterFunc CANNOT do this job: the Go test
// binary for a package exits as soon as its tests finish, so any
// in-process timer dies with the dir still on disk (proven by a live
// suite run). Warm relink costs ~10s per pair, so immediate per-test
// removal is also wrong; one dir per process lifetime is the correct
// granularity. Orphaned dirs that outlive the watchdog itself
// (process-group kill) fall back to the binSweepAge sweep and
// make e2e-clean-tmp.
//
// Daemon-process layer (why the watchdog kills, not just rm -rf): suites
// spawn scratch daemons with raw exec.Command from their own sandboxes
// (state-restart, daemon-lifecycle, session-affinity, session-teardown,
// goal-completion, task-queue, runtime-hang, continuity-regressions,
// auth-multiuser, security-tls) and protect them with t.Cleanup only.
// On panic-abort, os.Exit, or a killed test binary, t.Cleanup never runs
// and the daemon is reparented to launchd — 78 such processes were found
// alive 1-2 days after their runs (all `T/meept-e2e-binNNN/meept-daemon
// -c .../T/me2e-NNN/...`). pkill would also match the user's live
// `~/git/meept/bin/meept-daemon -f`, so the watchdog instead signals only
// daemons whose executable path starts with its OWN scratch bin dir.
type binDirManager struct {
	mu   sync.Mutex
	dir  string
	err  error
	done chan struct{} // non-nil while/after the first build; closed at completion
}

// binReaperPollInterval is how often the detached watchdog checks for the
// owner's exit. A var so the hygiene self-test can shrink it.
var binReaperPollInterval = 2 * time.Second

// binReaperGrace is how long the watchdog waits after owner exit before
// removing the dir. A var so the hygiene self-test can shrink it.
var binReaperGrace = 3 * time.Second

// daemonKillGrace bounds the SIGTERM wait before the watchdog escalates to
// SIGKILL for daemons orphaned by an abnormal test-process exit.
const daemonKillGrace = 10

// binSweepAge is the age beyond which a /tmp/meept* scratch dir is
// considered orphaned (no live test process can still be using it). The
// fallback layer for dirs whose watchdog died with its process group.
// 24h held 26G of scratch (49 dirs) on a 95%-full disk (issue #235): a
// day's churn became the next day's headwind for every suite boot. 4h is
// still an order of magnitude above any live suite's lifetime (longest
// observed suite wall ~600s), and the floor remains the sole safety gate —
// a live run's dir has a fresh mtime and is never touched.
const binSweepAge = 4 * time.Hour

// scratchSweepPrefixes is the set of scratch-dir name prefixes swept by the
// age-floored stale-dir reaper. It covers every known /tmp/meept* scratch
// writer: e2e binary builds, build/branch/bench scratch dirs, and the
// scratch rig. The age floor (binSweepAge) is the sole safety gate — a
// concurrently live run's dir has a fresh mtime and is never touched.
var scratchSweepPrefixes = []string{
	"meept-e2e-",
	"meept-build-",
	"meept-branch-",
	"meept-bench-",
	"meept-scratch-rig.",
}

var (
	// repoRoot is resolved once, at the first harness use, from this
	// file's own location (e2e/harness/), so the build works regardless
	// of the test process's working directory.
	repoRoot = func() string {
		_, thisFile, _, _ := runtime.Caller(0) //nolint:dogsled // identity probe
		return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	}()

	binDir = &binDirManager{}
)

// sweepOnce runs the stale-dir sweep at most once per process.
var sweepOnce sync.Once

// sweepStaleBinDirs removes /tmp/meept* scratch dirs in tmpDir whose name
// starts with one of prefixes and which are older than olderThan. If no
// prefixes are given, scratchSweepPrefixes is used. Best-effort: per-entry
// errors are ignored; the return is the removed count (informational). Never
// touches dirs inside the age floor, so a concurrently live test run is safe.
func sweepStaleBinDirs(tmpDir string, olderThan time.Duration, prefixes ...string) int {
	if len(prefixes) == 0 {
		prefixes = scratchSweepPrefixes
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	for _, e := range entries {
		matched := false
		for _, prefix := range prefixes {
			if strings.HasPrefix(e.Name(), prefix) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if os.RemoveAll(filepath.Join(tmpDir, e.Name())) == nil {
			removed++
		}
	}
	return removed
}

// spawnBinReaper starts the detached watchdog for dir on behalf of owner
// PID. It uses /bin/sh -c with a polling loop — no extra helper binary,
// no SIGCHLD coupling — and must be called AFTER the binaries exist.
//
//	sh -c 'while kill -0 PID 2>/dev/null; do sleep POLL; done; sleep GRACE;
//	       <kill daemons spawned from "$0">; rm -rf "$0"'
//
// kill -0 probes liveness without signaling. On macOS, launchd reaps the
// zombie promptly once the owner exits, so kill -0 turns false within a
// poll interval or two.
//
// After the owner exits, the ps scan below kills every meept-daemon and
// meept process whose EXECUTABLE lives under this watchdog's scratch dir
// (ps -o command= prints the exec path as argv[0] on macOS and Linux —
// the harness spawns with `bin`, an absolute path into dir, so the
// pattern always matches). Matching on that path shape — never a bare
// `pkill meept-daemon` — keeps the user's live `~/git/meept/bin/
// meept-daemon -f` and any OTHER concurrently running e2e process's
// daemons untouched (the two-stage grep is required: BSD grep rejects
// `(a|)`-style empty alternation branches with "empty (sub)expression",
// so the optional suffix is written `(/meept-daemon|/meept)?`). Graced
// SIGKILL escalation guarantees the leak cannot survive the watchdog
// even when TERM is mishandled.
func spawnBinReaper(dir string, ownerPid int) {
	script := fmt.Sprintf(
		`while kill -0 %d 2>/dev/null; do sleep %g; done; sleep %g; `+
			`pids=$(ps -axo pid=,command= | grep -F '%s/' | grep -E '%s(/meept-daemon|/meept)? ' | grep -v grep | awk '{print $1}'); `+
			`if [ -n "$pids" ]; then kill $pids 2>/dev/null; `+
			`i=0; while [ $i -lt %[6]d ]; do `+
			`left=$(ps -axo pid=,command= | grep -F '%s/' | grep -E '%s(/meept-daemon|/meept)? ' | grep -v grep | wc -l); `+
			`[ "$left" -eq 0 ] && break; sleep 1; i=$((i+1)); done; `+
			`ps -axo pid=,command= | grep -F '%s/' | grep -E '%s(/meept-daemon|/meept)? ' | grep -v grep | awk '{print $1}' | xargs kill -9 2>/dev/null; fi; `+
			`rm -rf "$0"`,
		ownerPid, binReaperPollInterval.Seconds(), binReaperGrace.Seconds(),
		dir, dir, daemonKillGrace, dir, dir, dir, dir)
	cmd := exec.Command("/bin/sh", "-c", script, dir)
	// Deliberately NOT attached to the test process: Setpgid detaches the
	// watchdog from the test binary's process group so a group-wide
	// Ctrl-C does not kill it mid-flight. stdout/stderr stay nil (discard).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Best-effort: if the spawn fails, the binSweepAge sweep and
	// `make e2e-clean-tmp` remain the cleanup layers.
	_ = cmd.Start()
	if cmd.Process != nil {
		// Do not wait on it; the watchdog is independent. Release the
		// PID so it does not become a zombie child of this process.
		go func() { _ = cmd.Wait() }()
	}
}

// acquire returns the per-process scratch bin dir, building it on first
// use. The dir is owned by the whole test process; no per-test refcount
// is needed (the detached reaper removes it when the process exits).
// A build failure is cached for the life of the process, matching the
// old sync.OnceValues semantics. The build runs WITHOUT the lock held
// (mutexio): concurrent acquirers wait on the done channel.
func (b *binDirManager) acquire(t testing.TB) (string, error) {
	sweepOnce.Do(func() { sweepStaleBinDirs(os.TempDir(), binSweepAge, scratchSweepPrefixes...) }) // best-effort orphan cleanup

	b.mu.Lock()
	if b.dir != "" || b.err != nil {
		dir, err := b.dir, b.err
		b.mu.Unlock()
		return dir, err
	}
	if b.done != nil {
		// Another goroutine is building right now: wait, then read
		// the published result.
		done := b.done
		b.mu.Unlock()
		<-done
		b.mu.Lock()
		dir, err := b.dir, b.err
		b.mu.Unlock()
		return dir, err
	}
	b.done = make(chan struct{})
	b.mu.Unlock()

	// Build path — no lock held (mutexio).
	dir, buildErr := buildScratchBinaries()
	if buildErr == nil {
		// Arm the detached reaper BEFORE publishing the dir.
		// ownerPid is the test process itself; when it exits for any
		// reason, the binaries go with it.
		spawnBinReaper(dir, os.Getpid())
	}

	b.mu.Lock()
	if buildErr != nil {
		b.err = buildErr
	} else {
		b.dir = dir
	}
	close(b.done)
	b.mu.Unlock()
	return dir, buildErr
}

// buildScratchBinaries creates the scratch dir and links both binaries
// into it. No locking: callers serialize.
func buildScratchBinaries() (string, error) {
	dir, err := os.MkdirTemp("", "meept-e2e-bin")
	if err != nil {
		return "", err
	}
	for _, target := range []struct{ pkg, out string }{
		{"./cmd/meept-daemon", "meept-daemon"},
		{"./cmd/meept", "meept"},
	} {
		bin := filepath.Join(dir, target.out)
		cmd := exec.Command("go", "build", "-o", bin, target.pkg)
		cmd.Dir = repoRoot
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			// Remove the half-built dir synchronously; no lock is
			// held on this path (mutexio-clean), and nothing was
			// published yet.
			os.RemoveAll(dir)
			return "", fmt.Errorf("go build %s: %w: %s", target.pkg, err, strings.TrimSpace(stderr.String()))
		}
	}
	return dir, nil
}

// CLIPath returns the path of a freshly built meept binary (built once per
// test-process into a shared temp dir; never the repo's bin/). The scratch
// dir is removed by a detached watchdog shortly after this process exits.
func CLIPath(t testing.TB) string {
	t.Helper()
	dir, err := binDir.acquire(t)
	if err != nil {
		t.Fatalf("harness: build binaries: %v", err)
	}
	return filepath.Join(dir, "meept")
}

// DaemonPath returns the freshly built meept-daemon binary path. The
// scratch dir is removed by a detached watchdog shortly after this process
// exits.
func DaemonPath(t testing.TB) string {
	t.Helper()
	dir, err := binDir.acquire(t)
	if err != nil {
		t.Fatalf("harness: build binaries: %v", err)
	}
	return filepath.Join(dir, "meept-daemon")
}

// e2eBootTimeout returns the daemon boot health-wait budget.
// MEEPT_E2E_BOOT_TIMEOUT overrides the 120s default (duration string);
// an unset or unparseable value falls back to the default. The default was
// raised from 60s after four load-dependent boot-timeout flakes
// (2026-10-25..27, e2e-boot-hardening tree): healthy boots take 2-20s, the
// failures clustered at the 60s wall under concurrent machine load.
func e2eBootTimeout() time.Duration {
	const def = 120 * time.Second
	v := strings.TrimSpace(os.Getenv("MEEPT_E2E_BOOT_TIMEOUT"))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// e2eEnvDuration resolves an env-tunable duration wall against def, the
// default used when the variable is unset, empty, or unparseable. Same
// contract as e2eBootTimeout (MEEPT_E2E_BOOT_TIMEOUT): the knob exists so a
// gate operator can raise a wall under load without an edit — defaults stay
// byte-identical to the pre-knob behavior.
func e2eEnvDuration(envKey string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(envKey))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// e2eCLITimeout returns the per-call wall for Stack.RunCLI (and the
// RegisterProject/CreateSession helpers). MEEPT_E2E_RUNCLI_TIMEOUT overrides
// the 30s default (duration string); unset/unparseable falls back to the
// default. Issue #235: CLI subprocess victims died at exactly this wall
// under sweep load, with no retry and no way to raise it.
func e2eCLITimeout() time.Duration {
	return e2eEnvDuration("MEEPT_E2E_RUNCLI_TIMEOUT", 30*time.Second)
}

// e2eWebhookTimeout returns the harness-side webhook/WS client wall:
// DialWS's dial+welcome budget and the Subscribe ack / write budgets.
// MEEPT_E2E_WEBHOOK_TIMEOUT overrides the historical 15s dial / 10s frame
// values — the knob sets BOTH families to one duration (default 15s, the
// larger of the two, so the default loosens nothing); suites that pass
// explicit per-call timeouts (RecvEvent/WaitEvent) are unchanged.
// fakeTelnyx's insecure webhook poster lives in the per-suite helpers
// (e2e/suites/*/fake_telnyx_test.go, 10s hardcoded) — harness cannot reach
// those from here without editing do-not-edit suite files; they adopt the
// same env name when their owner allows.
func e2eWebhookTimeout() time.Duration {
	return e2eEnvDuration("MEEPT_E2E_WEBHOOK_TIMEOUT", 15*time.Second)
}

// boot starts the daemon with cwd deliberately different from any project
// dir (the bash rig's A4 rule) and waits for /health.
//
// Port-conflict retry (2026-11-24 CI class): FreePort probes by
// listen+close, then the daemon binds LATER - a parallel test binary (or
// any process) can claim the probed port in that window ("bind: address
// already in use"). The daemon logs the failure and idles un-healthy, so
// the boot poll burns its whole budget and the suite dies on a flake.
// When the poll sees a bind conflict in the daemon log, kill the process,
// re-provision a fresh port + config, and retry (bounded).
func (d *Daemon) boot(sc *startConfig) {
	for attempt := 0; ; attempt++ {
		err := d.bootOnce(sc, attempt)
		if err == nil {
			return
		}
		if attempt >= portConflictRetries {
			t := d.t
			t.Fatalf("harness: daemon boot: %v", err)
		}
	}
}

// bootOnce starts one daemon process and polls /health. It returns a
// non-nil error describing why boot failed WITHOUT calling t.Fatal, so
// boot() can retry on the port-conflict class. A port conflict is
// detected from the daemon's own log (the process stays alive after the
// failed bind, so the exited-process check alone never catches it).
const portConflictRetries = 3

func (d *Daemon) bootOnce(sc *startConfig, attempt int) error {
	t := d.t
	s := d.stack

	select {
	case daemonSlots <- struct{}{}:
	default:
		// Bound concurrent daemons; fail loudly rather than queueing
		// into port exhaustion.
		return errors.New("too many concurrent scratch daemons (slot cap 2); a prior test leaked its daemon")
	}

	bin := DaemonPath(t)
	if attempt > 0 {
		// Retry on a fresh port: writeConfigs re-probes FreePort and
		// rewrites the pinned config with it (the only port consumer in
		// the template is the transport http addr).
		d.stack.writeConfigs(sc)
	}
	logFile, err := os.OpenFile(d.logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open daemon log: %w", err)
	}

	cmd := exec.Command(bin,
		"-c", filepath.Join(s.MeeptHome, "meept.json5"),
		"-d", s.StateDir,
		"-s", s.SocketPath,
	)
	cmd.Dir = s.Work // NOT the project dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(),
		"HOME="+s.Home,
		"MEEPT_HOME="+s.MeeptHome,
	)
	for k, v := range s.extraEnv {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		<-daemonSlots
		return fmt.Errorf("start daemon: %w", err)
	}
	d.cmd = cmd
	logFile.Close()

	t.Cleanup(func() { d.stop() })

	// Wait for HTTP /health (self-signed TLS). The daemon fails fast at
	// boot on config errors, so poll the process too.
	deadline := time.Now().Add(e2eBootTimeout())
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
			ForceAttemptHTTP2: false,
		},
	}
	healthURL := "https://" + d.httpAddr + "/health"
	for {
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			return fmt.Errorf("daemon exited during boot; log tail:\n%s", d.logTail())
		}
		resp, err := client.Get(healthURL) //nolint:noctx // bounded poll in test harness
		if err == nil {
			io.Copy(io.Discard, resp.Body) //nolint:errcheck
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		// Port-conflict class: the daemon logged a bind failure for its
		// assigned port but stays alive. Kill it and let boot() retry on
		// a fresh port instead of burning the full boot budget.
		if log, lerr := os.ReadFile(d.logPath); lerr == nil &&
			strings.Contains(string(log), "bind: address already in use") {
			if kerr := cmd.Process.Kill(); kerr != nil {
				t.Logf("harness: port-conflict kill failed: %v", kerr)
			}
			if _, werr := cmd.Process.Wait(); werr != nil {
				t.Logf("harness: port-conflict wait failed: %v", werr)
			}
			return errPortConflict
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("daemon not healthy within %s (%s); log tail:\n%s", e2eBootTimeout(), healthURL, d.logTail())
		}
		// A dead daemon never becomes healthy. ProcessAlive is
		// zombie-aware: a refused boot leaves an unreaped zombie child of
		// this test process until something Waits on it, and Signal(0)
		// succeeds on zombies (issue #267).
		if !ProcessAlive(cmd.Process) {
			return fmt.Errorf("daemon process died during boot; log tail:\n%s", d.logTail())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// errPortConflict signals boot() to retry with a freshly probed port.
var errPortConflict = errors.New("daemon could not bind its probed port (address already in use)")

// stop terminates the daemon (SIGTERM, then SIGKILL) exactly once. Safe to
// call from tests (A6 lifecycle checks) AND from t.Cleanup teardown — the
// sync.Once makes the second call a no-op.
func (d *Daemon) stop() {
	d.stopOnce.Do(func() {
		defer func() { <-daemonSlots }()
		if d.cmd == nil || d.cmd.Process == nil {
			return
		}
		_ = d.cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _, _ = d.cmd.Process.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = d.cmd.Process.Kill()
			<-done
		}
	})
}

// Pid returns the daemon process id (0 before boot).
func (d *Daemon) Pid() int {
	if d.cmd == nil || d.cmd.Process == nil {
		return 0
	}
	return d.cmd.Process.Pid
}

// LogPath returns the daemon's combined stdout/stderr capture file. The
// pairing suite reads it to verify the one-time pairing code was printed
// to the console (the designed delivery channel).
func (d *Daemon) LogPath() string { return d.logPath }

// LogTail returns the last 4KB of the daemon log.
func (d *Daemon) LogTail() string { return d.logTail() }

// Stop terminates the daemon (SIGTERM, then SIGKILL) exactly once — the
// exported A6 lifecycle seam over the cleanup-path stop. Safe to call from
// a test body; the later t.Cleanup stop is a no-op.
func (d *Daemon) Stop() { d.stop() }

// Stopped reports whether the daemon process has exited: true when the
// wait-child state is observed, OR the process no longer exists according
// to the OS (an ESRCH from the signal probe — the authoritative "gone"
// signal even when the goroutine's Process.Wait has not landed yet).
func (d *Daemon) Stopped() bool {
	if d.cmd == nil || d.cmd.Process == nil {
		return false
	}
	if d.cmd.ProcessState != nil && d.cmd.ProcessState.Exited() {
		return true
	}
	// Zombie-aware (issue #267): Signal(0) succeeds on an unreaped
	// zombie child of this process, which is dead, not stopped.
	return !ProcessAlive(d.cmd.Process)
}

func (d *Daemon) logTail() string {
	data, err := os.ReadFile(d.logPath)
	if err != nil {
		return fmt.Sprintf("(no daemon log at %s: %v)", d.logPath, err)
	}
	const tail = 4096
	if len(data) > tail {
		data = data[len(data)-tail:]
	}
	return string(data)
}

// HTTPBaseURL returns the daemon's https base URL.
func (s *Stack) HTTPBaseURL() string { return "https://" + s.Daemon.httpAddr }

// TasksDBPath returns the daemon's tasks.db path (data_dir/tasks.db).
func (s *Stack) TasksDBPath() string { return filepath.Join(s.StateDir, "tasks.db") }

// Env returns the sandboxed environment for CLI invocations.
func (s *Stack) Env() []string {
	env := append(os.Environ(),
		"HOME="+s.Home,
		"MEEPT_HOME="+s.MeeptHome,
	)
	for k, v := range s.extraEnv {
		env = append(env, k+"="+v)
	}
	return env
}

// CLIArgv assembles the common CLI prefix: binary + socket + state dir.
func (s *Stack) CLIArgv(t testing.TB, args ...string) []string {
	t.Helper()
	return append([]string{
		CLIPath(t),
		"--socket", s.SocketPath,
		"-d", s.StateDir,
	}, args...)
}

// RunCLI runs one meept CLI command against the sandbox and returns
// (stdout, stderr). It fails the test when the command fails unless
// ignoreError is true. The per-call wall defaults to 30s and is env-tunable
// via MEEPT_E2E_RUNCLI_TIMEOUT (see e2eCLITimeout).
func (s *Stack) RunCLI(t testing.TB, timeout time.Duration, ignoreError bool, args ...string) (string, string) {
	t.Helper()
	argv := s.CLIArgv(t, args...)
	if timeout <= 0 {
		timeout = e2eCLITimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = s.Work
	cmd.Env = s.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && !ignoreError {
		t.Fatalf("harness: meept %s failed: %v\nstdout: %s\nstderr: %s",
			strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// RegisterProject registers ProjectDir under the given name via the CLI.
// The 30s wall is the MEEPT_E2E_RUNCLI_TIMEOUT default (time.Duration(0)
// asks RunCLI to resolve it).
func (s *Stack) RegisterProject(t testing.TB, name string) {
	t.Helper()
	s.RunCLI(t, e2eCLITimeout(), false, "projects", "add", s.ProjectDir, "--name", name)
}

// CreateSession creates a named session bound to cwd and returns its id.
// The 30s wall is the MEEPT_E2E_RUNCLI_TIMEOUT default (time.Duration(0)
// asks RunCLI to resolve it).
func (s *Stack) CreateSession(t testing.TB, name, cwd string) string {
	t.Helper()
	out, _ := s.RunCLI(t, e2eCLITimeout(), false,
		"--cwd", cwd, "session", "create", name)
	// Output: "Created session: <id>"
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "Created session: "); ok {
			return strings.TrimSpace(after)
		}
	}
	t.Fatalf("harness: session create returned no id; output:\n%s", out)
	return ""
}

// ChatTurn submits one chat turn to the session and waits for the
// turn.terminal result (the CLI await path: chat.submit + bus.poll).
// Returns the terminal reply text. Fails the test on error/stall.
func (s *Stack) ChatTurn(t testing.TB, sessionID, message string, timeout time.Duration) string {
	t.Helper()
	out, stderr := s.RunCLI(t, timeout, true, "chat", "--session", sessionID, message)
	if strings.TrimSpace(out) == "" {
		t.Fatalf("harness: chat turn returned empty reply\nstderr: %s\ndaemon log tail:\n%s",
			stderr, s.Daemon.LogTail())
	}
	return strings.TrimSpace(out)
}

// SubmitChatHTTP posts to /api/v1/chat/submit and returns the ack as a map.
func (s *Stack) SubmitChatHTTP(t testing.TB, sessionID, message string) map[string]any {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"message":       message,
		"session_id":    sessionID,
		"source_client": "e2e-harness",
	})
	client := s.httpInsecureClient()
	resp, err := client.Post(s.HTTPBaseURL()+"/api/v1/chat/submit", "application/json", bytes.NewReader(payload)) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("harness: chat submit: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("harness: chat submit status %d: %s", resp.StatusCode, body)
	}
	var ack map[string]any
	if err := json.Unmarshal(body, &ack); err != nil {
		t.Fatalf("harness: chat submit ack decode: %v", err)
	}
	return ack
}

// GetTaskHTTP fetches /api/v1/tasks/{id} as a raw map.
func (s *Stack) GetTaskHTTP(t testing.TB, taskID string) map[string]any {
	t.Helper()
	client := s.httpInsecureClient()
	resp, err := client.Get(s.HTTPBaseURL() + "/api/v1/tasks/" + taskID) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("harness: get task: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("harness: get task status %d: %s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("harness: task decode: %v", err)
	}
	return out
}

// HealthJSON returns the /health payload (verify the HTTP surface).
func (s *Stack) HealthJSON(t testing.TB) map[string]string {
	t.Helper()
	client := s.httpInsecureClient()
	resp, err := client.Get(s.HTTPBaseURL() + "/health") //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("harness: health: %v", err)
	}
	defer resp.Body.Close()
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("harness: health decode: %v", err)
	}
	return out
}

func (s *Stack) httpInsecureClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// HealthOK is the non-fatal health probe: true iff /health answers 200.
// Use inside harness.WaitFor poll closures — HealthJSON fatals on the
// first refused connection, which turns a slow (not failed) config reload
// or listener rebind into a red test.
func (s *Stack) HealthOK() bool {
	client := s.httpInsecureClient()
	resp, err := client.Get(s.HTTPBaseURL() + "/health") //nolint:noctx // bounded probe
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// WaitFor polls cond every 250ms until it passes or the timeout expires.
func WaitFor(t testing.TB, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("harness: timed out after %s waiting for %s", timeout, what)
}

// PortString formats a port number as a loopback addr (test convenience).
func PortString(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

// seedRoster copies the repo's agent definitions (config/agents) and
// prompt templates (config/prompts) into the sandboxed MEEPT_HOME — the
// same seeding scripts/e2e-naive-user-chat.sh does. Without the roster
// the dispatcher's specialists never register ("agent spec not found:
// coder") and every step job falls back to a tool-less main loop.
//
// Roster quality gates are stripped from the seeded copies (issue #316
// follow-through): shipped AGENT.md files declare `gate: {command: "go
// test ./..."}`, which is meaningful against a real Go workspace but the
// hermetic project dir is NOT a module, so every mutating turn after the
// spec wiring landed failed the gate and pushed its banner into the reply
// (naive-user-chat-09). The gate MACHINERY is pinned separately
// (internal/agent/roster_gate_e2e_test.go runs the real backend); a suite
// that needs a gate firing on the wire writes its own roster via
// WithPreBootHook. A suite wanting production-shaped gates live must run
// the live e2e script, not the fake-LLM harness.
func (s *Stack) seedRoster() {
	t := s.t
	pairs := []struct{ src, dst string }{
		{filepath.Join(repoRoot, "config", "agents"), filepath.Join(s.MeeptHome, "agents")},
		{filepath.Join(repoRoot, "config", "prompts"), filepath.Join(s.MeeptHome, "prompts")},
	}
	for _, pair := range pairs {
		if _, err := os.Stat(pair.src); err != nil {
			continue // repo without the roster: nothing to seed
		}
		if err := os.MkdirAll(pair.dst, 0o755); err != nil {
			t.Fatalf("harness: mkdir %s: %v", pair.dst, err)
		}
		if err := copyDir(pair.src, pair.dst); err != nil {
			t.Fatalf("harness: seed %s: %v", pair.dst, err)
		}
	}
	if err := stripSeededRosterGates(filepath.Join(s.MeeptHome, "agents")); err != nil {
		t.Fatalf("harness: strip seeded roster gates: %v", err)
	}
}

// stripSeededRosterGates removes the `gate:` frontmatter block (the line
// plus its indented children) from every AGENT.md under dir. Only the
// first frontmatter fence is touched; body text is never edited.
func stripSeededRosterGates(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil // no seeded roster: nothing to strip
	}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(path) != "AGENT.md" {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(raw), "\n")
		// Frontmatter = between the first '---' and the next '---'.
		start := -1
		for i, ln := range lines {
			if strings.TrimRight(ln, "\r") == "---" {
				if start < 0 {
					start = i
					continue
				}
				out := stripGateBlock(lines[:start+1], lines[start+1:i])
				out = append(out, lines[i:]...)
				return os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o644)
			}
		}
		return nil // no frontmatter fence: leave the file alone
	})
}

// stripGateBlock drops the top-level `gate:` key and its indented block
// from a frontmatter body slice, returning header+body.
func stripGateBlock(header, body []string) []string {
	out := make([]string, 0, len(header)+len(body))
	out = append(out, header...)
	skipping := false
	for _, ln := range body {
		trimmed := strings.TrimRight(ln, "\r")
		if skipping {
			if strings.HasPrefix(trimmed, " ") || strings.HasPrefix(trimmed, "	") || trimmed == "" {
				continue // gate child line (or a blank run inside it)
			}
			skipping = false
		}
		if trimmed == "gate:" {
			skipping = true
			continue
		}
		out = append(out, ln)
	}
	return out
}

// copyDir recursively copies src into dst (merge, files only).
func copyDir(src, dst string) error {
	//nolint:gosec // G122/G703: test fixture copy of trusted repo content into a fresh MkdirTemp sandbox; paths derive from the walk root, no untrusted input
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
