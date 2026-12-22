package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/sysutil"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/spf13/cobra"
)

// doctor.go implements `meept doctor [--fix]` (loop-economics/06-doctor-lifecycle).
//
// Client-side checks run first (pidfile, socket, state dir, disk); if the
// daemon is reachable the richer daemon.health RPC result is shown too.
// --fix performs ONLY safe repairs: stale pidfile removal, stale socket file
// removal, orphan-child kill. Everything else is report-only.

// doctorCheck is one formatted diagnostic line.
type doctorCheck struct {
	name    string
	ok      bool
	warn    bool
	detail  string
	fixable bool // safe to repair under --fix
}

func newDoctorCmd() *cobra.Command {
	var fix bool
	var installMissing bool

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose and repair the meept installation",
		Long: `Run health checks against the local meept install.

Checks pidfile, socket, state dir writability, config parse, disk space,
and orphaned children. When the daemon is reachable its daemon.health
report is included.

--fix performs only safe repairs: removing a stale pidfile or socket file,
and killing orphaned meept child processes. Everything else is report-only.

--install-missing runs the install_hint shell command of each missing mcp
server dependency. It requires --fix and prompts before every command;
hints come from your mcp_servers.json5 and are executed verbatim.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctor(fix, installMissing)
		},
	}

	cmd.Flags().BoolVar(&fix, "fix", false, "Apply safe repairs (stale pidfile/socket removal, orphan kill)")
	cmd.Flags().BoolVar(&installMissing, "install-missing", false,
		"run install_hint commands for missing mcp server dependencies "+
			"(requires --fix; prompts before each; hints come from your mcp_servers.json5 and are executed verbatim)")
	return cmd
}

// validateDoctorFlags is the explicit flag-combination guard for doctor.
// --install-missing executes shell commands, so it may only run under the
// user's explicit --fix opt-in. This check (not cobra's
// MarkFlagsRequiredTogether) is used on purpose: required-together would
// reject `doctor --fix` alone, which must keep working.
func validateDoctorFlags(fix, installMissing bool) error {
	if installMissing && !fix {
		return fmt.Errorf("--install-missing requires --fix")
	}
	return nil
}

func runDoctor(fix, installMissing bool) error {
	if err := validateDoctorFlags(fix, installMissing); err != nil {
		return err
	}

	stateDirPath := stateDir
	if stateDirPath == "" {
		// MEEPT_HOME-aware (config.MeeptHome), same resolution as the
		// socket path below — a doctor run against an overridden home
		// must inspect that home, not ~/.meept.
		stateDirPath = config.MeeptHome()
	}
	sock := getSocketPath()
	pidFile := filepath.Join(stateDirPath, "meept.pid")

	var checks []doctorCheck

	// --- client-side checks ---

	pidAlive, pidExists := checkPIDFileClient(pidFile)
	checks = append(checks, doctorCheck{
		name:    "pidfile",
		ok:      !pidExists || pidAlive,
		detail:  pidDetail(pidFile, pidExists, pidAlive),
		fixable: pidExists && !pidAlive,
	})

	socketLive := false
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err == nil {
		if cerr := conn.Close(); cerr != nil {
			socketLive = false
		} else {
			socketLive = true
		}
	}
	socketStale := false
	if _, statErr := os.Stat(sock); statErr == nil && !socketLive {
		socketStale = true
	}
	checks = append(checks, doctorCheck{
		name:    "socket-listening",
		ok:      socketLive,
		detail:  socketDetail(sock, socketLive, socketStale),
		fixable: socketStale,
	})

	checks = append(checks, checkStateDirWritable(stateDirPath))
	checks = append(checks, checkConfigReadable())
	checks = append(checks, checkDiskFreeDoctor(stateDirPath))
	checks = append(checks, checkCoreBareDoctor())
	// Groups permissions check (agent-groups leaf 06): report-only —
	// config validity + the dispatch-divergence posture. The CLI process
	// cannot see the live registry, so the divergence leg reports the
	// posture (the live answer rides `meept groups check`). wiredSpecs
	// nil is the production posture; tests inject it.
	checks = append(checks, checkGroupsDoctorGroups(checkConfiguredGroupsDoctor())...)
	checks = append(checks, checkModelsDoctor()...)
	// Memory-pipeline checks (memory second-brain leaf 06): report-only —
	// capture/distill/recall/extras + the F7 summary line. Every degraded
	// state is a warn, never a failure.
	checks = append(checks, checkMemoryDoctor()...)
	if providerCfg, providerErr := config.LoadDefault(); providerErr == nil {
		checks = append(checks, providerChecksDoctor(providerCfg)...)
	}
	if reasoningCfg, cfgErr := llm.LoadProvidersConfigDefault(); cfgErr == nil {
		checks = append(checks, checkReasoningDoctor(reasoningCfg)...)
		checks = append(checks, checkAliasReachabilityDoctor(reasoningCfg)...)
		checks = append(checks, checkSupervisorReachabilityDoctor(reasoningCfg)...)
	}

	// Build the sweep inputs once: the report path and the --fix reaper share
	// them, so they can never disagree about what counts as an orphan. Configs
	// cover endpoints that still validate; the durable records cover endpoints
	// whose config no longer does (unmounted model volume, renamed provider),
	// which is exactly the leak a config-only scan would miss.
	orphanCfgs := runtimeConfigsForSweep()
	orphanRecords := orphanSpawnRecords()
	orphanPIDs := findOrphanRuntimePIDs(orphanCfgs, orphanRecords)
	if len(orphanPIDs) > 0 {
		checks = append(checks, doctorCheck{
			name:    "orphan-children",
			ok:      false,
			detail:  fmt.Sprintf("%d orphaned meept children: %s", len(orphanPIDs), intList(orphanPIDs)),
			fixable: true,
		})
	} else {
		checks = append(checks, doctorCheck{name: "orphan-children", ok: true, detail: "none found"})
	}

	// --- mcp catalog dependency checks (Contract B) ---
	// One line per ENABLED stdio catalog entry. A catalog-load failure is
	// a single warn line, never an abort.
	mcpChecks, mcpEntries := mcpDependencyChecksDoctor()
	checks = append(checks, mcpChecks...)

	// --- mcp pin currency (issue #167 companion) ---
	// Offline counterpart of the daemon's StartUpdateCheckerIfEnabled
	// boot lane: one check line per outdated pin. Respects the same
	// [mcp].check_updates opt-out (false = registry untouched, the lane
	// reports as skipped). Doctor is explicit-invocation, so the offline
	// single pass is safe even at boot intervals.
	checks = append(checks, mcpUpdateChecksDoctor()...)

	// --- origin-backfill gap counter (branch 02, C4) ---
	// Report-only: the counts surface the origin backfill gap; the check
	// is always ok and never blocks doctor or writes anything.
	checks = append(checks, originBackfillCheck(stateDir))

	// --- --install-missing (Contract E) ---
	// Collect the missing-with-hint servers from the check data and offer
	// to run each one's install_hint (verbatim, prompted). Runs after the
	// checks block so the diagnostics report is already on screen.
	if installMissing {
		candidates := missingInstallCandidates(mcpChecks, mcpEntries)
		if err := runInstallMissingFlow(context.Background(), candidates, os.Stdout, os.Stderr,
			os.Stdin, stdinIsTerminal(), runInstallHintFn); err != nil {
			return err
		}
	}

	// --- RPC fallback / enrichment ---
	if client, err := connectDaemon(); err == nil {
		raw, err := client.Call("daemon.health", nil)
		if err == nil {
			var health struct {
				OK      bool   `json:"ok"`
				Version string `json:"version"`
				UptimeS int64  `json:"uptime_s"`
			}
			if jsonErr := json.Unmarshal(raw, &health); jsonErr == nil {
				status := "fail"
				if health.OK {
					status = "pass"
				}
				checks = append(checks, doctorCheck{
					name:   "daemon-health",
					ok:     health.OK,
					detail: fmt.Sprintf("daemon reports %s (version %s, uptime %ds)", status, health.Version, health.UptimeS),
				})
			}
		}
		client.Close()
	}

	// --- safe repairs ---
	if fix {
		for i := range checks {
			c := &checks[i]
			if !c.fixable || c.ok {
				continue
			}
			switch c.name {
			case "pidfile":
				if err := os.Remove(pidFile); err == nil {
					// Remove the durable spawn record beside it too: a stale
					// `.cmd` record is what spares an endpoint from the boot
					// sweep and blocks the daemon's own spawn (audit finding
					// F78). Best-effort — normally none exists beside the
					// daemon's pid file, so this is a no-op.
					llm.RemoveSpawnRecord(pidFile)
					c.detail += " [removed stale pidfile]"
					c.ok = true
				}
			case "socket-listening":
				if err := os.Remove(sock); err == nil {
					c.detail += " [removed stale socket file]"
					c.ok = true
				}
			case "orphan-children":
				// Reap through the shared sweep inputs (configs + records). The
				// reaper re-scans the process table, SIGTERMs then SIGKILLs, and
				// returns only the pids CONFIRMED gone — a SIGTERM sent is not a
				// kill, so the check is repaired only when every candidate is
				// confirmed dead. Survivors keep ok=false and say how many.
				candidates, confirmed := llm.ReapOrphanRuntimesFromConfigsAndRecords(orphanCfgs, orphanRecords, 2*time.Second, slog.Default())
				if len(confirmed) == len(candidates) {
					c.detail += fmt.Sprintf(" [stopped %d/%d orphans]", len(confirmed), len(candidates))
					c.ok = true
				} else {
					c.detail += fmt.Sprintf(" [stopped %d/%d orphans; %d survived]",
						len(confirmed), len(candidates), len(candidates)-len(confirmed))
					c.ok = false
				}
			case "core.bare":
				// Repair core.bare=true by setting it to false.
				repoRoot, err := exec.Command("git", "rev-parse", "--show-toplevel").CombinedOutput()
				if err == nil {
					repoRootStr := strings.TrimSpace(string(repoRoot))
					if err := fixCoreBareRepair(repoRootStr); err == nil {
						c.detail += " [repaired core.bare=false]"
						c.ok = true
					}
				}
			}
		}
	}

	return printDoctorChecks(checks, fix)
}

func printDoctorChecks(checks []doctorCheck, fix bool) error {
	fmt.Println("meept doctor")
	fmt.Println("------------")
	failed := 0
	for _, c := range checks {
		mark := "[ok]"
		if c.warn {
			mark = "[warn]"
		} else if !c.ok {
			mark = "[fail]"
			failed++
		}
		line := fmt.Sprintf("%s %-18s %s", mark, c.name, c.detail)
		fmt.Println(strings.ToLower(line))
	}
	if failed > 0 && !fix {
		fmt.Printf("\n%d check(s) failing. re-run with --fix for safe repairs.\n", failed)
	} else if failed > 0 {
		fmt.Printf("\n%d check(s) could not be repaired automatically.\n", failed)
	} else {
		fmt.Println("\nall checks passed.")
	}
	return nil
}

func checkPIDFileClient(pidFile string) (alive, exists bool) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return false, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return false, true
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false, true
	}
	// Zombie-aware (issue #267): Signal(0) succeeds on an unreaped zombie,
	// which would report a dead daemon pid as alive.
	if serr := p.Signal(syscall.Signal(0)); serr != nil || !sysutil.PIDAlive(pid) {
		return false, true
	}
	return true, true
}

func pidDetail(pidFile string, exists, alive bool) string {
	if !exists {
		return "no pidfile (daemon not running)"
	}
	if alive {
		return "pidfile present and process alive"
	}
	return "stale pidfile points at dead process"
}

func socketDetail(sock string, live, stale bool) string {
	switch {
	case live:
		return "daemon listening on " + sock
	case stale:
		return "stale socket file with no listener"
	default:
		return "no socket file (daemon not running)"
	}
}

func checkStateDirWritable(dir string) doctorCheck {
	probe := filepath.Join(dir, ".doctor-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return doctorCheck{name: "data-dir-writable", ok: false, detail: dir + " not writable"}
	}
	if err := os.Remove(probe); err != nil {
		return doctorCheck{name: "data-dir-writable", ok: true, warn: true, detail: dir + " writable (probe cleanup failed)"}
	}
	return doctorCheck{name: "data-dir-writable", ok: true, detail: dir + " writable"}
}

func checkConfigReadable() doctorCheck {
	cfgPath := config.MeeptPath("meept.json5")
	f, err := os.Open(cfgPath)
	if err != nil {
		return doctorCheck{name: "config-parse", ok: true, warn: true, detail: "no config file (using defaults)"}
	}
	if err := f.Close(); err != nil {
		return doctorCheck{name: "config-parse", ok: true, warn: true, detail: cfgPath + " readable (close failed)"}
	}
	return doctorCheck{name: "config-parse", ok: true, detail: cfgPath + " readable"}
}

func checkDiskFreeDoctor(dir string) doctorCheck {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return doctorCheck{name: "disk-free", ok: true, warn: true, detail: "could not stat filesystem"}
	}
	// Bavail/Bsize are uint64; disk sizes fit comfortably in int64, but the
	// explicit cap makes the bound a checked invariant instead of an
	// unchecked conversion.
	// st.Bavail (uint64) and st.Bsize (uint32) are unsigned disk geometry
	// values; each is capped below before the int64 conversion, so the
	// conversion cannot overflow.
	// st.Bsize is uint32 on darwin but int64 on linux; normalize both
	// geometry values through uint64 caps before the int64 conversion.
	bsize := min(uint64(st.Bsize), uint64(1)<<30)
	bavail := min(st.Bavail, uint64(1)<<62)
	free := int64(bavail) * int64(bsize)
	const warnAt = int64(200) * 1024 * 1024
	human := fmt.Sprintf("%.0fmb", float64(free)/(1024*1024))
	if free < warnAt {
		return doctorCheck{name: "disk-free", ok: false, detail: human + " free (below 200mb threshold)"}
	}
	return doctorCheck{name: "disk-free", ok: true, detail: human + " free"}
}

// runtimeConfigsForSweep builds the runtime configs the orphan scan matches
// against: every provider with a lifecycle whose base URL is loopback,
// normalized and tagged with its endpoint key. Built ONCE per doctor run and
// shared by the report path and the --fix reaper, so the two can never
// disagree about which endpoints count.
//
// The detection replaced a scan for a MEEPT_DAEMON_CHILD environment tag: ps
// never printed that tag on macOS, so the old check could not report anything
// on this platform no matter what the daemon spawned.
func runtimeConfigsForSweep() []*llm.RuntimeConfig {
	providers, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		return nil
	}
	var cfgs []*llm.RuntimeConfig
	for _, provider := range providers.Providers {
		if provider.Lifecycle == nil || !llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
			continue
		}
		rtCfg, normErr := llm.ValidateAndNormalize(*provider.Lifecycle)
		if normErr != nil {
			continue
		}
		rtCfg.EndpointKey = llm.ComputeEndpointKey(string(rtCfg.Type), provider.Options.BaseURL)
		cfgs = append(cfgs, rtCfg)
	}
	return cfgs
}

// orphanSpawnRecords loads the durable spawn records the orphan scan matches
// against. A runtime writes its record beside its PID file under the run dir
// (config.MeeptPath("run")), and the record survives config drift: an endpoint
// whose model volume is unmounted or whose provider was renamed no longer
// validates, so runtimeConfigsForSweep skips it — but its leftover runtime still
// holds the endpoint port, and its record is the only remaining proof that meept
// spawned it with auto_stop_on_exit. A missing run dir or a corrupt record
// yields no records, never an abort.
func orphanSpawnRecords() []llm.SpawnRecord {
	records, err := llm.ScanSpawnRecords(config.MeeptPath("run"))
	if err != nil {
		return nil
	}
	return records
}

// findOrphanRuntimePIDs returns the pids of local-LLM runtime processes left
// behind by a meept process that no longer exists: the parent is init (ppid==1)
// and the command line is exactly one of the sweepable endpoint spawn commands
// or a sweepable durable spawn record's argv. Report-only — the caller (--fix)
// reaps through the SAME inputs with
// llm.ReapOrphanRuntimesFromConfigsAndRecords.
func findOrphanRuntimePIDs(cfgs []*llm.RuntimeConfig, records []llm.SpawnRecord) []int {
	orphans, err := llm.OrphanRuntimesFromConfigsAndRecords(cfgs, records)
	if err != nil {
		return nil
	}
	pids := make([]int, 0, len(orphans))
	for _, o := range orphans {
		pids = append(pids, o.PID)
	}
	return pids
}

func intList(pids []int) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

// --- origin-backfill gap counter (branch 02, C4) ---

// originBackfillCheck builds the report-only origin-backfill doctorCheck. It
// counts (a) skills whose frontmatter has no usable 'origin' key and (b)
// memory facts whose origin is 'unknown', and reports both as data in the
// detail string. The check is always ok=true: it surfaces the backfill gap,
// it never blocks doctor. Reads only: the fact store opens with mode=ro and
// the skill scan is pure filesystem reads — nothing is written, backfilled,
// or repaired here.
func originBackfillCheck(stateDir string) doctorCheck {
	nSkills := countOriginUnknownSkills(stateDir)
	nFacts := countOriginUnknownFacts(stateDir)
	return doctorCheck{
		name:   "origin-backfill",
		ok:     true,
		detail: fmt.Sprintf("%d unknown skill(s), %d unknown fact(s); report-only", nSkills, nFacts),
	}
}

// skillDirsForDoctor returns the skill directories doctor counts skills in:
// the live writer tier (<stateDir>/skills, the daemon's SkillWriter root)
// and the installed user tier (<MEEPT_HOME>/skills). The archive sibling
// (<stateDir>/skills.archived) is deliberately excluded: archived skills are
// out of scope for the backfill gap. Missing directories are skipped.
func skillDirsForDoctor(stateDir string) []string {
	var dirs []string
	if live := filepath.Join(stateDir, "skills"); live != "" {
		dirs = append(dirs, live)
	}
	if user := config.MeeptPath("skills"); user != "" {
		dirs = append(dirs, user)
	}
	return dirs
}

// isDoctorSkillFile mirrors FileSource's skill-file predicate: any .md in a
// tier counts, except the common non-skill markdown (readme/changelog/
// license/contributing) that discovery excludes.
func isDoctorSkillFile(name string) bool {
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		return false
	}
	switch strings.ToLower(name) {
	case "readme.md", "changelog.md", "license.md", "contributing.md":
		return false
	}
	return true
}

// countOriginUnknownSkills counts skill files (directory-layout SKILL.md and
// flat .md skills) whose frontmatter carries no usable 'origin' key.
// Frontmatterless files count as unknown too — a skill the writer never
// stamped is exactly the backfill gap this check surfaces.
func countOriginUnknownSkills(stateDir string) int {
	n := 0
	for _, root := range skillDirsForDoctor(stateDir) {
		if _, err := os.Stat(root); err != nil {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				// Unreadable entries are skipped, not an abort: this is a
				// report-only counter, a bad entry just isn't counted.
				return nil //nolint:nilerr // skip unreadable entry, keep counting
			}
			if d.IsDir() {
				// versions/vN bundles are historical snapshots, not live
				// skills — skip the whole versions subtree.
				if strings.HasPrefix(d.Name(), "versions") {
					return filepath.SkipDir
				}
				return nil
			}
			if !isDoctorSkillFile(d.Name()) {
				return nil
			}
			if skillOriginUnknown(path) {
				n++
			}
			return nil
		})
	}
	return n
}

// skillOriginUnknown reports whether one skill file's YAML frontmatter has
// no usable 'origin' key: no frontmatter at all, no origin key, or the key
// present with an empty value.
func skillOriginUnknown(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	fm, _, err := splitFrontmatter(string(data))
	if err != nil {
		return true
	}
	missing := true
	for line := range strings.SplitSeq(fm, "\n") {
		line = strings.TrimRight(line, " 	\r")
		if !strings.HasPrefix(line, "origin:") {
			continue
		}
		// origin: <value> — the backfill stamp; empty value == still unknown
		if strings.TrimSpace(strings.TrimPrefix(line, "origin:")) != "" {
			missing = false
		}
		break
	}
	return missing
}

// splitFrontmatter extracts the YAML frontmatter block (text between the
// leading '---' markers) from one SKILL.md file. Returns ("", "", err) when
// the file carries no frontmatter block.
func splitFrontmatter(text string) (string, string, error) {
	trimmed := strings.TrimLeft(text, " 	\n\r")
	if !strings.HasPrefix(trimmed, "---") {
		return "", "", fmt.Errorf("no frontmatter")
	}
	rest := strings.TrimPrefix(trimmed, "---")
	// skip past the opening marker's line
	rest = strings.TrimLeft(rest, " 	\r")
	if !strings.HasPrefix(rest, "\n") {
		return "", "", fmt.Errorf("no frontmatter")
	}
	rest = rest[1:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", fmt.Errorf("unterminated frontmatter")
	}
	return rest[:end], rest[end+len("\n---"):], nil
}

// countOriginUnknownFacts counts memory_facts rows whose origin is
// 'unknown' via a read-only SELECT COUNT(*) against the state dir's fact
// store. The DSN is pure read-only (mode=ro): a WAL db with a live writer
// can be read this way without the ro session leaving the file tree
// byte-changed (verified against the e2e F5 no-mutation hash). A missing or
// unreadable store counts as zero unknown facts — a doctor surface is
// report-only and must never fail the run over the gap it reports.
func countOriginUnknownFacts(stateDir string) int {
	dbPath := filepath.Join(stateDir, "memory_facts.db")
	if _, err := os.Stat(dbPath); err != nil {
		return 0
	}
	dsn := "file:" + dbPath + "?mode=ro&_pragma=busy_timeout(5000)" // modernc honors mode= (real URI param) but needs _pragma= for the timeout (bughunt 2026-11-07)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0
	}
	defer db.Close() //nolint:errcheck // read-only close, best effort
	db.SetMaxOpenConns(1)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM memory_facts WHERE origin = 'unknown'`).Scan(&n); err != nil {
		return 0
	}
	return n
}

// --- mcp catalog dependency checks (Contract B) ---

// mcpDependencyChecksDoctor loads the mcp catalog via the existing config
// loading path and builds the dependency checks for every enabled stdio
// entry, plus the same entries as (name, binary, hint) triples. The two
// slices are index-parallel; a load failure yields a single warn check
// (with nil entries) instead of aborting doctor. A nil/empty catalog
// yields no checks and no entries.
func mcpDependencyChecksDoctor() ([]doctorCheck, []mcpDepEntry) {
	cfg, err := config.LoadMCPConfigDefault()
	if err != nil {
		return []doctorCheck{mcpCatalogFailureCheck(err.Error())}, nil
	}
	entries := mcpDependencyEntries(cfg)
	return mcpDependencyChecks(cfg), entries
}

// mcpUpdateChecksDoctor is the offline CheckUpdates consumer (issue #167
// companion): a single registry pass over the loaded catalog, honoring the
// same [mcp].check_updates opt-out the daemon boot lane applies through
// StartUpdateCheckerIfEnabled. Outdated pins produce one non-blocking warn
// line each; a fully current catalog reports ok. A registry outage degrades
// to no notices (CheckUpdates skips unparseable/failed lookups internally),
// so this check never fails doctor on network flakiness.
func mcpUpdateChecksDoctor() []doctorCheck {
	mcpCfg, err := config.LoadMCPConfigDefault()
	if err != nil || mcpCfg == nil {
		return nil
	}
	enabled := true
	if cfg, cfgErr := config.LoadDefault(); cfgErr == nil {
		enabled = cfg.MCP.CheckUpdates
	}
	if !enabled {
		return []doctorCheck{{
			name:   "mcp-pin-updates",
			ok:     true,
			detail: "skipped ([mcp].check_updates=false)",
		}}
	}
	notices := mcp.CheckUpdates(context.Background(), mcpCfg.Servers)
	if len(notices) == 0 {
		return []doctorCheck{{
			name:   "mcp-pin-updates",
			ok:     true,
			detail: "all pinned versions current or uncheckable",
		}}
	}
	checks := make([]doctorCheck, 0, len(notices))
	for _, n := range notices {
		checks = append(checks, doctorCheck{
			name:   "mcp-pin-updates",
			ok:     true, // report-only: an outdated pin never fails doctor
			detail: n.String(),
			warn:   true,
		})
	}
	return checks
}

// mcpDependencyChecks builds one check per enabled stdio catalog entry.
// Disabled servers and http-transport servers produce no check: http has
// no local binary dependency, and disabled entries are not launched.
func mcpDependencyChecks(cfg *config.MCPServersConfig) []doctorCheck {
	if cfg == nil {
		return nil
	}
	var checks []doctorCheck
	for _, srv := range cfg.Servers {
		if !srv.IsEnabled() || !isStdioServer(srv) {
			continue
		}
		if len(srv.Command) == 0 {
			continue
		}
		checks = append(checks, mcpDependencyCheck(srv.Name, srv.Command[0], srv.InstallHint))
	}
	return checks
}

// isStdioServer reports whether the entry launches a local stdio process.
// Mirrors the manager's inference: explicit type, else command presence.
func isStdioServer(srv mcp.ServerConfig) bool {
	if srv.Type != "" {
		return srv.Type == "stdio"
	}
	return len(srv.Command) > 0
}

// mcpDepEntry is one enabled stdio catalog entry as (name, binary, hint):
// the data install-missing needs without string-parsing check details.
type mcpDepEntry struct {
	name        string
	command     string
	installHint string
}

// mcpDependencyEntries returns the enabled stdio entries as triples. It
// keeps mcpDependencyChecks' filtering and catalog order exactly — the
// check slice and the install candidates can never disagree about which
// servers are enabled or missing.
func mcpDependencyEntries(cfg *config.MCPServersConfig) []mcpDepEntry {
	if cfg == nil {
		return nil
	}
	var entries []mcpDepEntry
	for _, srv := range cfg.Servers {
		if !srv.IsEnabled() || !isStdioServer(srv) {
			continue
		}
		if len(srv.Command) == 0 {
			continue
		}
		entries = append(entries, mcpDepEntry{name: srv.Name, command: srv.Command[0], installHint: srv.InstallHint})
	}
	return entries
}

// mcpDependencyCheck builds the doctorCheck for one enabled stdio server.
// Bare command names are resolved via exec.LookPath; absolute paths are
// stat()'d instead (LookPath rejects absolute paths containing path
// separators on some platforms). Missing binaries are data in the detail,
// never an abort.
func mcpDependencyCheck(name, command0, installHint string) doctorCheck {
	_, found := lookupBinary(command0)
	check := doctorCheck{
		name: "mcp:" + name,
		ok:   found,
	}
	if found {
		check.detail = command0 + " found in path"
		return check
	}
	check.detail = command0 + " not found"
	if installHint != "" {
		check.detail += " — install: " + installHint
	}
	return check
}

// mcpCatalogFailureCheck is the single warn line emitted when the catalog
// itself cannot be loaded; doctor continues with the remaining checks.
func mcpCatalogFailureCheck(errText string) doctorCheck {
	return doctorCheck{
		name:   "mcp:catalog",
		ok:     false,
		warn:   true,
		detail: "could not load mcp catalog — " + errText,
	}
}

// lookupBinary resolves command0: bare names via exec.LookPath, absolute
// paths via os.Stat (+ executable bit enforcement via Mode().Perm()).
func lookupBinary(command0 string) (string, bool) {
	if filepath.IsAbs(command0) {
		info, err := os.Stat(command0)
		if err != nil {
			return "", false
		}
		return command0, info.Mode().Perm()&0o111 != 0
	}
	if path, err := exec.LookPath(command0); err == nil {
		return path, true
	}
	return "", false
}

// --- --install-missing executor (Contract E) ---

// runInstallFn is the runner signature shared by runInstallHint and the
// test stubs that swap in for it.
type runInstallFn func(ctx context.Context, hint string, stdout, stderr io.Writer) error

// runInstallHintFn is the seam for runInstallHint. Tests swap it to record
// or stub hint execution; production code always calls the var, so flow
// tests can prove the consent boundary without executing anything.
var runInstallHintFn runInstallFn = runInstallHint

// stdinIsTerminal reports whether os.Stdin is a character device (a TTY).
// Piped or redirected stdin means no human can answer the consent prompts,
// so install-missing refuses up front.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// missingInstallCandidates pairs the enabled-stdio entries with their
// index-parallel checks and returns the missing ones that carry an
// install_hint, in catalog order. A missing binary without a hint cannot
// be installed, so it is not offered. Data-driven — no string parsing of
// check details.
func missingInstallCandidates(checks []doctorCheck, entries []mcpDepEntry) []mcpDepEntry {
	if len(entries) != len(checks) {
		return nil
	}
	var missing []mcpDepEntry
	for i, c := range checks {
		if c.ok || entries[i].installHint == "" || c.name != "mcp:"+entries[i].name {
			continue
		}
		missing = append(missing, entries[i])
	}
	return missing
}

// runInstallMissingFlow drives the per-server install loop. stdout/stderr
// carry all output; r is the consent stream; tty reports whether stdin is
// interactive — the refusal is printed before any prompt; run executes a
// consented hint. A failed install prints its result line and the loop
// continues to the next server.
func runInstallMissingFlow(ctx context.Context, entries []mcpDepEntry, stdout, stderr io.Writer,
	r io.Reader, tty bool, run runInstallFn) error {
	if !tty {
		fmt.Fprintln(stdout, "--install-missing requires an interactive terminal")
		return nil
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "no missing mcp dependencies.")
		return nil
	}
	for _, e := range entries {
		fmt.Fprintf(stdout, "install for %s: %s\n", e.name, e.installHint)
		if !confirmInstall(r, stdout, e.installHint) {
			continue
		}
		err := run(ctx, e.installHint, stdout, stderr)
		if err == nil {
			fmt.Fprintf(stdout, "installed %s: ok\n", e.name)
			continue
		}
		fmt.Fprintf(stdout, "installed %s: failed (%v)\n", e.name, err)
	}
	return nil
}

// confirmInstall writes the prompt to w, reads exactly one line from r,
// and accepts only y/yes case-insensitively. Empty input or EOF is a
// refusal — it never hangs and never auto-consents.
func confirmInstall(r io.Reader, w io.Writer, hint string) bool {
	fmt.Fprintf(w, "run this command? [y/N] ")
	line, _ := bufio.NewReader(r).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

// runInstallHint executes the catalog's install_hint verbatim under sh -c
// with a 10m ceiling. meept never constructs or rewrites the command. It
// is a plain function; tests stub the runInstallHintFn var above.
func runInstallHint(ctx context.Context, hint string, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", hint)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// checkAliasReachabilityDoctor is the doctor twin of the daemon's boot-time
// alias-reachability audit (internal/llm/alias_audit.go). It runs the SAME
// static predicate (registered=nil: doctor is offline and cannot see the
// live pool or OAuth-registered providers) and prints one line per alias in
// the [ok]/[warn] style. Report-only per docs/agents/opt-in-defaults.md:
// findings are [warn], NEVER [fail] — an unreachable alias member is a
// config condition to surface, not an install failure.
func checkAliasReachabilityDoctor(cfg *llm.ProvidersConfig) []doctorCheck {
	if cfg == nil {
		return nil
	}
	findings := llm.AuditAliasReachability(cfg, nil)
	if len(findings) == 0 {
		return []doctorCheck{{
			name:   "alias-reachability",
			ok:     true,
			detail: "no model_aliases configured",
		}}
	}

	// Aggregate per alias, preserving AuditAliasReachability's sorted
	// alias order and member order within each alias.
	type aliasAgg struct {
		members   int
		reachable int
		bad       []llm.AliasFinding
		noMembers bool
	}
	order := make([]string, 0)
	aggs := map[string]*aliasAgg{}
	for _, f := range findings {
		a, ok := aggs[f.Alias]
		if !ok {
			a = &aliasAgg{}
			aggs[f.Alias] = a
			order = append(order, f.Alias)
		}
		if f.Reason == llm.AliasReasonNoMembers {
			a.noMembers = true
			continue
		}
		a.members++
		if f.Reachable {
			a.reachable++
		} else {
			a.bad = append(a.bad, f)
		}
	}

	var checks []doctorCheck
	for _, alias := range order {
		a := aggs[alias]
		name := "aliases:" + alias
		if a.noMembers {
			checks = append(checks, doctorCheck{
				name:   name,
				ok:     true,
				warn:   true,
				detail: "alias has no members; turns resolving it will fail — " + llm.AliasFixHint(llm.AliasReasonNoMembers),
			})
			continue
		}
		if len(a.bad) == 0 {
			checks = append(checks, doctorCheck{
				name:   name,
				ok:     true,
				detail: fmt.Sprintf("%d/%d reachable", a.reachable, a.members),
			})
			continue
		}
		for _, f := range a.bad {
			checks = append(checks, doctorCheck{
				name:   name,
				ok:     true,
				warn:   true,
				detail: fmt.Sprintf("member %s unreachable: %s — %s", f.Member, f.Reason, llm.AliasFixHint(f.Reason)),
			})
		}
		if a.reachable == 0 {
			checks = append(checks, doctorCheck{
				name:   name,
				ok:     true,
				warn:   true,
				detail: fmt.Sprintf("alias %s has no reachable members; turns resolving it will fail", alias),
			})
		}
	}
	return checks
}

// checkSupervisorReachabilityDoctor is the doctor twin of the supervisor
// judge's model resolution (refusal-supervisor branch 03 leaf 01, R10).
// It resolves the EFFECTIVE judge slot the same way
// supervisorJudgeModelRef does and NAMES it in the output line:
//
//   - models.json5 supervisor_model set    => that slot is audited (its
//     alias members / direct ref checked against the same static
//     registration predicate as the alias-reachability twin);
//   - supervisor_model empty               => the classifier_model lane
//     serves the judge, and the line SAYS so;
//   - classifier lane also empty           => warn (the judge would fall
//     to the small_model tier or resolve nothing).
//
// Findings are [warn], NEVER [fail] (report-only per
// docs/agents/opt-in-defaults.md posture) — the doctor exit stays CLEAN
// in every row. Offline-safe: registered=nil static predicate, exactly
// like checkAliasReachabilityDoctor; doctor never sees the live pool.
func checkSupervisorReachabilityDoctor(cfg *llm.ProvidersConfig) []doctorCheck {
	if cfg == nil {
		return nil
	}

	slot := cfg.SupervisorModel
	if slot == "" {
		// Empty slot: the classifier lane serves the judge — say so.
		// An unconfigured classifier lane degrades to a warn (the judge
		// resolution would fall to the small_model tier or fail); a
		// configured one is a plain pass line.
		if cfg.ClassifierModel == "" {
			return []doctorCheck{{
				name:   "supervisor-reachability",
				ok:     true,
				warn:   true,
				detail: "models.json5 supervisor_model empty; classifier_model also empty — the judge lane has no slot and falls to the small_model tier (supervisor feature off unless enabled)",
			}}
		}
		return []doctorCheck{{
			name:   "supervisor-reachability",
			ok:     true,
			warn:   true,
			detail: "models.json5 supervisor_model empty; the classifier lane (classifier_model) serves the judge",
		}}
	}

	// A configured slot is audited: alias names audit every member via
	// AuditAliasReachability (registered=nil static predicate); direct
	// provider/model refs resolve via ResolveModelRef, falling back to a
	// config-wide model lookup (the provider key may differ from the
	// runtime registration — what matters is that the MODEL is defined
	// in models.json5 somewhere servable). Anything unresolvable is an
	// unreachable finding — [warn], never [fail] (doctor runs OFFLINE:
	// a static verdict is reported, never trusted as a hard failure).
	var findings []llm.AliasFinding
	if entry, isAlias := cfg.ModelAliases[slot]; isAlias {
		findings = llm.AuditAliasReachability(&llm.ProvidersConfig{
			DisabledProviders: cfg.DisabledProviders,
			ModelAliases:      map[string]llm.ModelAliasEntry{slot: entry},
			Providers:         cfg.Providers,
		}, nil)
	} else if mc := llm.ResolveModelRef(slot, cfg); mc != nil {
		findings = []llm.AliasFinding{{Alias: slot, Member: slot, ProviderID: mc.ProviderID, Reachable: true, Reason: llm.AliasReasonOK}}
	} else if providerID := supervisorSlotModelProvider(slot, cfg); providerID != "" {
		findings = []llm.AliasFinding{{Alias: slot, Member: slot, ProviderID: providerID, Reachable: true, Reason: llm.AliasReasonOK}}
	} else {
		findings = []llm.AliasFinding{{Alias: slot, Member: slot, ProviderID: slot, Reachable: false, Reason: llm.AliasReasonUnknownProvider}}
	}

	checks := make([]doctorCheck, 0, len(findings)+1)
	for _, f := range findings {
		if f.Reachable {
			checks = append(checks, doctorCheck{
				name:   "supervisor-reachability",
				ok:     true,
				detail: fmt.Sprintf("models.json5 supervisor_model %q member %s reachable", slot, f.Member),
			})
			continue
		}
		checks = append(checks, doctorCheck{
			name:   "supervisor-reachability",
			ok:     true,
			warn:   true,
			detail: fmt.Sprintf("models.json5 supervisor_model %q member %s unreachable: %s — %s", slot, f.Member, f.Reason, llm.AliasFixHint(f.Reason)),
		})
	}
	return checks
}

// supervisorSlotModelProvider finds the provider serving the MODEL part
// of a slot ref anywhere in the config's providers (first match in
// sorted provider order — deterministic). Empty = no provider defines
// the model (an unreachable verdict for the caller).
func supervisorSlotModelProvider(slot string, cfg *llm.ProvidersConfig) string {
	_, modelID, hasSlash := strings.Cut(slot, "/")
	if !hasSlash || modelID == "" {
		return ""
	}
	providers := make([]string, 0, len(cfg.Providers))
	for id := range cfg.Providers {
		providers = append(providers, id)
	}
	sort.Strings(providers)
	for _, id := range providers {
		if _, ok := cfg.Providers[id].Models[modelID]; ok {
			return id
		}
	}
	return ""
}

// checkCoreBareDoctor reports the core.bare state in .git/config and repairs it
// under --fix. The repair is safe: setting core.bare=false in a working-tree
// repo is harmless and restores git status/go build -buildvcs functionality.
func checkCoreBareDoctor() doctorCheck {
	repoRoot, err := exec.Command("git", "rev-parse", "--show-toplevel").CombinedOutput()
	if err != nil {
		// Not a git repo or git not available — report as warning, not failure.
		return doctorCheck{
			name:    "core.bare",
			ok:      true,
			warn:    true,
			detail:  "not a git worktree (git rev-parse failed)",
			fixable: false,
		}
	}
	repoRootStr := strings.TrimSpace(string(repoRoot))

	// Check current value
	bareVal, err := exec.Command("git", "-C", repoRootStr, "config", "core.bare").CombinedOutput()
	if err != nil {
		return doctorCheck{
			name:    "core.bare",
			ok:      false,
			detail:  "git config core.bare failed: " + strings.TrimSpace(string(bareVal)),
			fixable: false,
		}
	}
	bareValStr := strings.TrimSpace(string(bareVal))

	if bareValStr == "true" {
		return doctorCheck{
			name:    "core.bare",
			ok:      false,
			warn:    true,
			detail:  "core.bare=true (breaks git status and go build -buildvcs)",
			fixable: true,
		}
	}
	return doctorCheck{
		name:    "core.bare",
		ok:      true,
		detail:  "core.bare=false (ok)",
		fixable: false,
	}
}

// fixCoreBareRepair applies the core.bare=false fix under --fix.
func fixCoreBareRepair(repoRoot string) error {
	_, err := exec.Command("git", "-C", repoRoot, "config", "core.bare", "false").CombinedOutput()
	return err
}
