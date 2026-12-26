# Agent Reference: Configuration

Moved from the root `AGENTS.md` to keep the root under the size cap. Update the
root pointer and this file in the same commit.

## Configuration

All config uses **JSON5** format. Templates in `config/`, copied on
`make install`.

- **Main**: `~/.meept/meept.json5`
- **Kanban**: the `[kanban]` block in `config/meept.json5` ships uncommented with
  `"enabled": true` and `"sidecar_enabled": true` (board + loopback sidecar
  default-on; set either to `false` to opt out). Installed homes older than this
  block lack it and fall back to the same package defaults — see the
  `// drift:` annotation on the template block and `config-drift-check.py`.
- **Models**: `config/models.json5` (capability-based resolution)
- **Refusal supervisor**: the `refusal_supervisor` block in
  `~/.meept/meept.json5` (opt-in judge lane for near-boundary replies;
  default off). Field table, validation, and e2e scenarios:
  `docs/workflows/refusal-supervisor.md`; also summarized under
  `docs/configuration/llm.md` ("Refusal supervisor").
- **MCP servers**: `~/.meept/mcp_servers.json5` (23 preconfigured, 8 enabled
  by default — incl. `obscura` browser MCP, enabled; `excel` xlsx fallback,
  disabled). Save paths (TUI/RPC toggle, config-UI section save) round-trip
  through the placeholder-preserving lane (`config.LoadMCPConfigPlaceholderPreserving`
  / `config.SaveMCPConfigPlaceholderPreserving`), so `${VAR}` and
  `${secret:...}` references in headers/env survive every save as literal
  placeholders — never re-persisted as their expanded secret values (#332).
  Header values are masked (`***`) on every read surface: the config-UI
  headers drilldown and the HTTP `/api/v1/mcp/servers` responses.
  Every stdio entry carries `install_hint`; `meept doctor`
  surfaces it and `meept doctor --fix --install-missing` runs hints
  opt-in (consent per command). Daemon/launchd/menubar launches augment
  PATH via `internal/daemon/daemonpath.go` `DaemonPath()` (menubar keeps
  a synced Swift copy) — keep new guaranteed dirs in both.
- **Skills**: `config/skills/` ships via `make install` / `make sync-config`
  into `~/.meept/skills/` (merge, no-clobber: user-modified files are kept,
  new defaults land as `<file>.new` — see `scripts/install-sync.py`).
  Frontmatter `requires-tools:` gates
  execution on tool availability (see docs/workflows/skills.md).
- **Home dir**: everything meept reads/writes lives under one home —
  `$MEEPT_HOME` when the env var is set, else `~/.meept`
  (`config.MeeptHome()` / `MeeptPath()` in internal/config/home.go are THE
  resolution points; config paths carrying the `~/.meept` prefix are
  redirected through it too). Set `MEEPT_HOME` consistently for daemon,
  CLI, and `make sync-config` — they all honor it.
- **ACP agents**: `~/.meept/acp_agents.json5` (catalog of external ACP
  agents; `[acp] enabled` defaults false — no subprocesses until opted in)
- **UI theme** (TUI + GUI): shared tokens in `theme/tokens.json5` (9
  built-in variants), user overrides in `~/.meept/theme.json5`; select per
  client via `rendering.ui_theme` or the TUI `/theme` command — see
  `docs/configuration/theming.md`.
- **Client**: `~/.meept/client.json5` (TUI keybindings)
- **Voice config**: all `[voice]` keys live in `~/.meept/meept.json5`;
  the full table is in `docs/workflows/voice.md` and the as-built wire
  contract in `docs/workflows/voice-sidecar.md`. Two turn-boundary
  windows are worth calling out here: `voice.turn_confirm_ms` (int,
  default 900; per-employee `employee_leg[].turn_confirm_ms` overrides)
  aggregates breath-pause finals into one turn, and
  `voice.caller_hot_hold_ms` (int, default 300; per-employee
  `employee_leg[].caller_hot_hold_ms` overrides) is the caller-hot
  evidence-hold window — 0 disables that gate and reproduces today's
  immediate barge-in-final dispatch byte-identically. Both ride the
  child over the additive C1 `keys` line (`caller_hot_ms` is
  omitempty: 0/absent = legacy bytes). A third voice key,
  `voice.stream_reply` (bool, default true), turns on LLM-to-TTS
  sentence streaming: each completed assistant sentence is spoken while
  the rest of the reply is still generating. Explicit `false` restores
  the legacy post-completion path byte-identically. It is global-only;
  with `supervisor_enabled=true` the per-sentence post-completion flow
  stays unchanged regardless of this flag.
- **Voice opening keys**: `voice.opening.*`, `voice.inbound.*`, and
  `voice.clip_store.*` govern the prewarmed opening lane. All are additive
  and opt-in: an absent block keeps the pre-feature behavior byte-identical.
  Full description, lifecycle, and telemetry: `docs/workflows/voice-opening.md`.

  | key | type | default | effect |
  |-----|------|---------|--------|
  | `voice.opening.enabled` | bool | `false` | opt-in switch; the other `voice.opening` defaults apply only when true |
  | `voice.opening.lines` | []string | none | class-agnostic opening pool (fallback bucket) |
  | `voice.opening.branches` | map[string][]string | none | class -> lines for `yes`, `no`, `who_is_this`, `voicemail` |
  | `voice.opening.generate` | bool | `false` | compose with the LLM when both pools are empty |
  | `voice.opening.variants` | int | `3` | compose variants per class, clamped 1-5 |
  | `voice.opening.budget_ms` | int | `0` | compose + render budget; `0` never waits |
  | `voice.opening.class` | string | `ephemeral` | store class for rendered openings: `ephemeral`, `keyed`, `persistent` |
  | `voice.opening.persona` | string | none | compose persona override |
  | `voice.opening.goal` | string | none | compose call objective |
  | `voice.inbound.answer_hold_ms` | int | `0` | bounded pre-answer hold; `0` answers immediately, ceiling 3500 ms |
  | `voice.inbound.personalized_greeting` | bool | `false` | tier-2 known-caller line |
  | `voice.inbound.known_caller_lines` | []string | none | templates with a `{name}` slot |
  | `voice.clip_store.max_keyed` | int | `0` | LRU cap on `keyed` clips; `0` with a zero TTL means no sweep pass |
  | `voice.clip_store.ephemeral_ttl_min` | int | `0` | TTL for `ephemeral` clips in minutes |
  | `employee_leg[].opening_lines` | []string | none | per-employee opening pool |
  | `employee_leg[].opening` | bool or absent | absent | tri-state override of the global switch; `false` is a hard off |

  A sweep pass needs at least one of `max_keyed` / `ephemeral_ttl_min`
  positive; inside a pass, a zero field takes the store default (500 clips,
  60 minutes).
- **Log level**: `log_level` field in `~/.meept/meept.json5` (NOT env vars)
- **Hygiene** (worktree/scratch hygiene enforcement, plan
  20261221-worktree-hygiene): the `hygiene` block in `~/.meept/meept.json5`
  is the daemon-level posture for worktree placement, extra scratch roots,
  and the merge closeout gate. Absent block = the shipped defaults (an
  older installed home behaves identically). Tilde-prefixed roots are
  ~-expanded at load; the session scratch dir is always admitted and is
  NOT listed in `scratch_roots` (that list is the EXTRA daemon-level roots).

  | key | type | default | effect |
  |-----|------|---------|--------|
  | `hygiene.worktree_root` | string | `""` | daemon-level worktree root override; when set, worktrees are created under `<root>/<projectID>/<id>` (WIRED, issue #318: consumed by `CreateWorktree` via `projects.worktree_root`); empty = per-project `<project>/.git-worktrees` |
  | `hygiene.scratch_roots` | []string | `[]` | extra writable scratch roots admitted to the session path jail (tilde-expanded at load) |
  | `hygiene.big_scratch_root` | string | `""` | one additional large-scratch root; empty = none admitted |
  | `hygiene.closeout_gate` | string | `"warn"` | merge-closeout gate posture: `off` \| `warn` \| `push`; unknown values fail config load with a named error; WIRED (issue #318): the default posture of `meept worktree audit` when `--mode` is absent, so the bare `meept worktree audit` hook is config-driven (`--mode` overrides) |
  | `hygiene.prune_merged_worktrees` | bool | `false` | opt-in sweep that prunes worktrees whose branch is fully merged |
  | `hygiene.scratch_max_age_days` | int | `14` | scratch-entry age before hygiene sweeps consider it stale; negative values fail config load; ADVISORY (issue #318): consumed by the upcoming hygiene worker (plans/20261221-worktree-hygiene-worker-design.md), no runtime effect until it lands |
- **Legacy `[projects]` worktree knobs**: the four dormant worktree keys in
  the `[projects]` block of `~/.meept/meept.json5` are dispositioned by plan
  20261221-worktree-hygiene (contract C7). All stay parseable — older
  configs load unchanged.

  | key | disposition | effect |
  |-----|-------------|--------|
  | `projects.worktree_per_plan` | DEPRECATED | no effect; config load emits one Warn naming `hygiene.*` as the successor |
  | `projects.worktree_isolation_threshold` | DEPRECATED | no effect; config load emits one Warn naming `hygiene.*` as the successor |
  | `projects.max_worktrees_per_project` | WIRED | `CreateWorktree` refuses creation past the limit with a named error; `0` = unlimited (template default `10`) |
  | `projects.cleanup_orphaned_worktrees` | WIRED (consumed-by-prune) | read by `meept worktree prune` (leaf 06) as the auto-posture alias OR'd with `hygiene.prune_merged_worktrees`; the startup orphan sweep also honors it |
- **Log size cap**: `daemon.log_max_bytes` bounds `~/.meept/meept.log` (default
  256 MiB, 3 retained generations, worst case 3x). Enforced in-process by
  `internal/logrotate` — a spawner holds the log fd open for the daemon's whole
  life, so a parent-side rotate leaves the daemon appending to an unlinked file
  and the cap stops binding.

See `docs/configuration/` for full reference.

