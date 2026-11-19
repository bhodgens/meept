package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/preferences"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/skills"
)

// ContextInjector merges learning patterns and user instructions
// into system prompts for context enrichment.
type ContextInjector struct {
	learning     *selfimprove.LearningPipeline
	instructions *preferences.Store
	skillLoader  *skills.LazySkillLoader
	// planModePolicySection returns the plan-policy prompt section when plan
	// mode is active (for the prompt's session), else "". When set and the
	// returned text is non-empty, it is appended to BuildSystemPrompt so the
	// plan-mode collaboration policy reaches the model only while active.
	// Nil-safe: unset means no plan-mode injection.
	planModePolicySection func() string

	// catalogInjector owns the digest-dedup decision for the durable skill
	// catalog (dsh leaf 03 T3): MaterializeSkillCatalog consults it so a
	// re-materialization fires only when the visible skill set actually
	// changed. Method-value (not pointer) so a zero ContextInjector is usable.
	catalogInjector catalogInjector

	// Episode-start skill ranking (token-efficiency branch 04 leaf 02,
	// Q4: always rank). mu guards the episode state below; it is never
	// held across the embedding I/O inside visibleSkillLinesForEpisode.
	mu sync.Mutex
	// episodeTask is the latest task text, set once per episode via
	// SetEpisodeTask. Empty = no ranking signal (alphabetical listing).
	episodeTask string
	// rankedFor / rankedNames cache the ranked order for episodeTask so
	// every prompt build within one episode reuses the EXACT same order —
	// the skills section stays byte-stable within the episode even if the
	// embedder's cache or timings change underneath.
	rankedFor   string
	rankedNames []string
	rankedSet   bool
}

// NewContextInjector creates a new context injector.
func NewContextInjector(
	learning *selfimprove.LearningPipeline,
	instructions *preferences.Store,
) *ContextInjector {
	return &ContextInjector{
		learning:     learning,
		instructions: instructions,
	}
}

// SetSkillLoader wires the lazy skill loader for system-prompt skill injection.
// Nil-safe: passing nil is a no-op.
func (c *ContextInjector) SetSkillLoader(loader *skills.LazySkillLoader) {
	if loader != nil {
		c.skillLoader = loader
	}
}

// SetPlanModePolicySection wires the plan-mode plan:policy prompt provider. It
// returns the plan-policy section text while plan mode is active, else "". A
// nil arg is a no-op (typed-nil guard); an unset provider disables plan-mode
// injection entirely.
func (c *ContextInjector) SetPlanModePolicySection(fn func() string) {
	if fn != nil {
		c.planModePolicySection = fn
	}
}

// SetEpisodeTask marks the start of a new episode and records its task text
// as the ranking signal for the skill listing (leaf 02: "rank at episode
// start"). Called once per episode by the agent loop; subsequent
// BuildSystemPrompt calls in the same episode reuse the frozen order, so
// per-turn churn never invalidates the prompt cache. Empty taskText keeps
// the listing alphabetical (no signal). Setting the SAME text again does not
// invalidate the frozen order (idempotent within an episode). Nil-safe.
func (c *ContextInjector) SetEpisodeTask(taskText string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.episodeTask == taskText {
		return
	}
	c.episodeTask = taskText
	c.rankedFor = ""
	c.rankedNames = nil
	c.rankedSet = false
}

// BuildSystemPrompt builds a system prompt with active user instructions
// and skills injected.
//
// Per Phase 4 spec 4.2 + turbo Thread E self-reflection:
//   - Standing instructions from preferences.Store
//   - Skills: a bounded listing of the visible cached skills, one C4 line
//     each, capped at maxSkillCatalogBytes (e72b169d), in the episode's
//     frozen order. The per-turn base text is NOT a relevance
//     signal (C4: the listing is built once per episode so it is cache-stable
//     and never churns the cache with per-turn base).
//
// Line shape (C4, byte-exact):
//
//   - <name>: <description> [load: file_read <absolute SKILL.md path>]
//
// A skill whose frontmatter sets `disable-model-invocation: true` is omitted
// from the listing; it stays reachable via the skill executor path.
func (c *ContextInjector) BuildSystemPrompt(ctx context.Context, base string) string {
	var sb strings.Builder
	sb.WriteString(base)

	// Get active instructions. Re-scan disk so YAML files dropped since
	// daemon start (or written by handleAddRPC in another process) reach
	// the agent prompt — GetActive alone reads a map that starts empty.
	var instructions []*preferences.UserInstruction
	if c.instructions != nil {
		// A Discovery error is deliberately ignored: scanTier treats
		// missing dirs as empty, and a real walk error leaves the
		// previous in-memory map in place.
		_, _ = c.instructions.Discovery()
		instructions = c.instructions.GetActive()
	}

	// Listing of the visible cached skills (bounded to maxSkillCatalogBytes
	// at render time below). Order: embedding-rank
	// by the episode's task text when a ranker is wired (leaf 02, Q4:
	// always rank); alphabetical otherwise (cache-stable default).
	var skillLines []string
	if c.skillLoader != nil {
		skillLines = c.visibleSkillLinesForEpisode()
	}

	// Inject context if we have instructions or visible skills.
	if len(instructions) > 0 || len(skillLines) > 0 {
		sb.WriteString("\n\n# Active Context\n")

		// Standing instructions section
		if len(instructions) > 0 {
			sb.WriteString("\n## Standing Instructions\n")
			sb.WriteString("The following automated actions are configured and will execute when their triggers match:\n\n")
			for i, instr := range instructions {
				fmt.Fprintf(&sb, "%d. **%s** (trigger: `%s`, action: `%s`)\n",
					i+1, instr.ID, instr.Trigger, instr.Action)
				if instr.Scope == "project" {
					sb.WriteString("   _Scope: This project only_\n")
				}
			}
		}

		// Active skills section: one line per visible cached skill, bounded to
		// maxSkillCatalogBytes. The full catalog stays reachable through the skill
		// loader (each line names the SKILL.md to load); the in-prompt listing is
		// only an index. An unbounded listing can exceed a small-model context
		// window by itself and make the model call impossible — the root cause of
		// the context-overflow incident.
		if len(skillLines) > 0 {
			sb.WriteString("\n## Active Skills\n")
			sb.WriteString("The following skills provide specialized instructions. Load a skill's file when the task matches its description.\n\n")
			for _, line := range boundSkillLines(skillLines, maxSkillCatalogBytes) {
				sb.WriteString(line)
				sb.WriteByte('\n')
			}
		}

		sb.WriteString("\nWhen triggers occur, execute associated actions automatically.\n")
	}

	// Plan-mode plan:policy section — injected only while plan mode is active
	// for the prompt's session (provider set and returns non-empty). Unset or
	// inactive leaves the prompt byte-identical to before.
	if c.planModePolicySection != nil {
		if section := c.planModePolicySection(); section != "" {
			sb.WriteString("\n\n")
			sb.WriteString(section)
		}
	}

	return sb.String()
}

// visibleSkillLinesForEpisode returns one C4 listing line per visible skill
// in the episode's frozen order. The SOURCE is the DURABLE catalog discovery
// snapshot (dsh 04-tool-surface/03-skill-catalog T4, wiring remediation
// DSH-4): a fresh SkillIndex.List() enumeration, not merely the loader's
// live cache — a skill present in discovery but not yet cache-loaded (no
// fuzzy hit yet) must still be listed. The prior CachedNames() source made
// the listing depend on the process cache, so the prompt lost skills on
// restart until something loaded them. Falls back to the cache-derived
// entry set when the index is unavailable (loader wired without an index —
// the historical shape), preserving byte-identical behavior there. The
// order is computed ONCE per episode (first build after SetEpisodeTask) and
// cached, so every subsequent build in the same episode emits byte-identical
// listing bytes — the prompt-cache stability contract. Ranking is
// order-only: the SET of lines equals the alphabetical set exactly (no cap,
// no hiding below the disable-model-invocation rule from leaf 01).
func (c *ContextInjector) visibleSkillLinesForEpisode() []string {
	entries := c.discoveryEntries()
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names) // deterministic fallback (alphabetical)

	c.mu.Lock()
	task := c.episodeTask
	ordered := c.rankedNames
	frozen := c.rankedSet && c.rankedFor == task
	c.mu.Unlock()

	if !frozen {
		// Compute the episode's order OUTSIDE every lock: RankedNames may
		// hit the embedding endpoint, and the mutexio invariant forbids
		// holding a mutex across I/O. Concurrent first builds of one
		// episode may each compute, but the ranking is deterministic, so
		// whichever store wins produces byte-identical listings.
		ranked := c.rankSkillNames(task, names)
		c.mu.Lock()
		c.rankedFor = task
		c.rankedNames = ranked
		c.rankedSet = true
		c.mu.Unlock()
		ordered = ranked
	}

	// Order-only merge: the listing SET must equal the current visible
	// cache. Skills cached AFTER the episode's order froze (a mid-episode
	// refresh landing new names) are appended in alphabetical order —
	// ranking never hides a skill, and a stale frozen order must never
	// drop one. Names in the frozen order that left the cache resolve to
	// nil below and vanish with them, which is the cache's own contract.
	if len(ordered) != len(names) {
		inOrdered := make(map[string]bool, len(ordered))
		for _, n := range ordered {
			inOrdered[n] = true
		}
		merged := make([]string, 0, len(names))
		merged = append(merged, ordered...)
		for _, n := range names {
			if !inOrdered[n] {
				merged = append(merged, n)
			}
		}
		ordered = merged
	}

	var out []string
	for _, name := range ordered {
		// Resolve per name: index first (the durable discovery snapshot —
		// covers skills present on disk but not yet cache-loaded), then the
		// loader cache (a name that left the index mid-episode but is still
		// cache-warm keeps its line). Both absent: the skill vanished from
		// discovery AND cache, so its line vanishes with it.
		//
		// The hidden flag is OR'd across sources: the loader's parsed
		// frontmatter is authoritative for cache-warm skills (the index
		// entry may pre-date a frontmatter change or a discovery pass that
		// omitted the key), so a cache hit that says hidden must hide the
		// line even when the index snapshot claims visible (DSH-4
		// regression: TestSkillsListingHidesModelInvocationDisabled).
		var s *skills.SkillIndexEntry
		hidden := false
		if e := c.entryByName(name, entries); e != nil {
			s = e
			hidden = e.DisableModelInvocation
		}
		if cached := c.skillLoader.Get(name); cached != nil {
			if cached.DisableModelInvocation {
				hidden = true
			}
			if s == nil {
				s = &skills.SkillIndexEntry{
					Name:                   cached.Name,
					Description:            cached.Description,
					Path:                   cached.Path,
					DisableModelInvocation: cached.DisableModelInvocation,
				}
			}
		}
		if s == nil || hidden {
			continue
		}
		desc := s.Description
		if desc == "" {
			desc = "(no description)"
		}
		out = append(out, fmt.Sprintf("- %s: %s [load: file_read %s]", s.Name, desc, s.Path))
	}
	return out
}

// discoveryEntries enumerates the durable discovery snapshot: the loader's
// index List() when wired, else (index nil — the loader-owns-its-index
// historical shape) the cache-derived entry set. Both empty yields nil and
// the caller suppresses the listing. The disable-model-invocation filter is
// NOT applied here — visibleSkillLinesForEpisode applies it per line so the
// mid-episode merge (appended names, dropped names) sees the same rule.
func (c *ContextInjector) discoveryEntries() []skills.SkillIndexEntry {
	if c.skillLoader == nil {
		return nil
	}
	if idx := c.skillLoader.Index(); idx != nil {
		listed := idx.List()
		entries := make([]skills.SkillIndexEntry, 0, len(listed))
		for _, e := range listed {
			if e == nil {
				continue
			}
			entries = append(entries, *e)
		}
		return entries
	}
	var entries []skills.SkillIndexEntry
	for _, name := range c.skillLoader.CachedNames() {
		if s := c.skillLoader.Get(name); s != nil {
			entries = append(entries, skills.SkillIndexEntry{
				Name:                   s.Name,
				Description:            s.Description,
				Path:                   s.Path,
				DisableModelInvocation: s.DisableModelInvocation,
			})
		}
	}
	return entries
}

// entryByName finds one entry in the discovery snapshot by name.
func (c *ContextInjector) entryByName(name string, entries []skills.SkillIndexEntry) *skills.SkillIndexEntry {
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i]
		}
	}
	return nil
}

// MaterializeSkillCatalog builds the durable skill catalog from the CURRENT
// discovery snapshot and decides, through the digest-dedup injector, whether
// it changed since the last materialization (dsh 04-tool-surface/03-skill-catalog
// T3, wiring remediation DSH-4). Returns the rendered C4 listing and whether
// the caller should append it as a session record: true for the first call
// (a fresh injector always materializes a baseline) and whenever the visible
// skill set changed since. The caller persists the rendered block itself
// (source kind "skill-catalog" session record) — the injector stays
// session-agnostic; per-session dedup lives in the caller's handling of the
// returned bool keyed on its session identity. Nil-safe.
func (c *ContextInjector) MaterializeSkillCatalog() (rendered string, changed bool) {
	if c == nil || c.skillLoader == nil {
		return "", false
	}
	cat := NewSkillCatalog(c.discoveryEntries())
	if !c.catalogInjector.ShouldMaterialize(cat) {
		return cat.Render(), false
	}
	c.catalogInjector.MarkMaterialized(cat)
	return cat.Render(), true
}

// ---------------------------------------------------------------------------
// Durable skill catalog (dsh 04-tool-surface/03-skill-catalog, master C9).
//
// Replaces the process-cache-only relist with a digest-stable snapshot of
// every visible model-invocable skill sourced from DISCOVERY — not merely the
// live loader cache. The catalog is rendered once per digest period and is
// meant to be persisted as a session record, so a resume/replay rebuilds the
// same listing from the session store instead of the in-memory cache. The
// digest dedup is what lets materialization fire only when the visible set
// actually changes.
// ---------------------------------------------------------------------------

// skillCatalog is an immutable, digest-stable snapshot of a visible skill set.
// It is source-agnostic: callers build it from a fresh discovery / index
// snapshot OR from reconstructed entries parsed back out of a rendered (and
// thus persisted) catalog message.
type skillCatalog struct {
	entries  []skills.SkillIndexEntry // visible-only, name-sorted
	digest   string
	rendered string
}

// NewSkillCatalog builds a catalog from a discovery snapshot (the full indexed
// / discovered skill set). Skills with disable-model-invocation are omitted
// (visibleSkillLines parity). The digest is stable across input order and is
// sha256 over the name-sorted "name	description" pairs.
func NewSkillCatalog(entries []skills.SkillIndexEntry) *skillCatalog {
	visible := make([]skills.SkillIndexEntry, 0, len(entries))
	for _, e := range entries {
		if e.DisableModelInvocation {
			continue
		}
		visible = append(visible, e)
	}
	// Name-sort the visible set so both the digest and the rendered listing
	// are deterministically ordered regardless of the caller's input order
	// (e.g. an unordered cache map). Without this, a catalog rebuilt from a
	// differently-ordered input hashes differently and the render churns.
	sort.Slice(visible, func(i, j int) bool {
		return visible[i].Name < visible[j].Name
	})
	c := &skillCatalog{entries: visible}
	c.digest = catalogDigest(visible)
	c.rendered = renderCatalog(visible)
	return c
}

// Digest returns the stable sha256 digest of the visible skill set.
func (c *skillCatalog) Digest() string {
	if c == nil {
		return ""
	}
	return c.digest
}

// Render returns the C4-format listing: one "- name: desc [load: file_read
// path]" line per visible skill, name-sorted, joined by newlines.
func (c *skillCatalog) Render() string {
	if c == nil {
		return ""
	}
	return c.rendered
}

// catalogDigest computes sha256 over the name-sorted entries, hashing the
// exact strings a resuming session must reproduce (name + rendered
// description). The load path is intentionally NOT part of the identity: it is
// derivable from the name via current discovery and may legitimately move
// between sessions.
func catalogDigest(entries []skills.SkillIndexEntry) string {
	sorted := make([]skills.SkillIndexEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	h := sha256.New()
	for _, e := range sorted {
		h.Write([]byte(e.Name))
		h.Write([]byte("	"))
		h.Write([]byte(catalogDescription(e.Description)))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// catalogDescription returns the description text a catalog line renders (and
// digests): an empty description renders as "(no description)" so a catalog
// rebuilt from its rendered form hashes identically to the original.
func catalogDescription(desc string) string {
	if desc == "" {
		return "(no description)"
	}
	return desc
}

// maxSkillCatalogBytes bounds the in-context skill catalog. A full listing of
// every discovered skill reaches hundreds of KB on large installs — larger
// than a 32k-token model window by itself — which makes the model call
// impossible (context-overflow incident). The catalog is an INDEX: its full
// contents stay discoverable through the skill loader (each line carries the
// SKILL.md path to load via file_read); only the rendered listing is bounded.
// 12 KB is ~3k tokens at the heuristic 4-bytes/token ratio, leaving ample
// room in a 32k window. Small catalogs are byte-identical (no truncation).
const maxSkillCatalogBytes = 12_000

// boundSkillLines truncates a C4 listing to at most maxBytes (newlines
// included), appending a notice when entries were dropped. The notice does
// NOT start with "- " so ParseSkillCatalogMessage ignores it. Callers pass a
// name-sorted (renderCatalog) or episode-frozen (prompt) list, so truncation
// is deterministic and the digest/dedup stays stable.
func boundSkillLines(lines []string, maxBytes int) []string {
	if maxBytes <= 0 || len(lines) == 0 {
		return lines
	}
	// Reserve room for the elision notice so the bounded output — including
	// the notice — never exceeds the byte budget.
	const noticeReserve = 128
	budget := maxBytes - noticeReserve
	if budget < 0 {
		budget = 0
	}
	total, kept := 0, 0
	for _, line := range lines {
		n := len(line)
		if kept > 0 { // the joined output carries a newline between lines
			n++
		}
		if total+n > budget {
			break
		}
		total += n
		kept++
	}
	if kept >= len(lines) {
		return lines
	}
	notice := fmt.Sprintf("[%d more skills available via the skill loader; load a SKILL.md by the path on its line]", len(lines)-kept)
	out := make([]string, kept+1)
	copy(out, lines[:kept])
	out[kept] = notice
	return out
}

// renderCatalog emits the C4 listing lines for the (name-sorted) visible
// entries, bounded to maxSkillCatalogBytes so the rendered/persisted catalog
// can never exceed a small-model context window.
func renderCatalog(entries []skills.SkillIndexEntry) string {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, fmt.Sprintf("- %s: %s [load: file_read %s]",
			e.Name, catalogDescription(e.Description), e.Path))
	}
	return strings.Join(boundSkillLines(lines, maxSkillCatalogBytes), "\n")
}

// ParseSkillCatalogMessage reconstructs a catalog from its rendered form (the
// persisted session record). It re-derives name + description per C4 line and
// recomputes the digest, so a resume that reads the old session record
// reproduces the same digest without the live loader cache.
func ParseSkillCatalogMessage(rendered string) (*skillCatalog, error) {
	entries := make([]skills.SkillIndexEntry, 0)
	for line := range strings.SplitSeq(rendered, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "- ") {
			continue
		}
		rest := strings.TrimPrefix(line, "- ")
		// Strip the "[load: file_read <path>]" trailer, if present.
		if i := strings.Index(rest, " [load: file_read "); i >= 0 {
			rest = rest[:i]
		}
		// Split "name: desc" on the first ": ".
		name, desc := rest, ""
		if i := strings.Index(rest, ": "); i >= 0 {
			name, desc = rest[:i], rest[i+2:]
		}
		if name == "" {
			continue
		}
		entries = append(entries, skills.SkillIndexEntry{Name: name, Description: desc})
	}
	return NewSkillCatalog(entries), nil
}

// catalogInjector owns the digest-dedup decision for materializing a durable
// skill-catalog session record: it re-materializes only when the visible skill
// set actually changed (the digest differs from the last materialized one).
// A fresh injector (lastDigest "") always materializes the first catalog so a
// new session gets a baseline even if a zero-length set.
type catalogInjector struct {
	lastDigest string
}

// ShouldMaterialize reports whether a catalog's visible set differs from the
// last one this injector materialized.
func (inj *catalogInjector) ShouldMaterialize(c *skillCatalog) bool {
	if inj == nil || c == nil {
		return false
	}
	return inj.lastDigest != c.Digest()
}

// MarkMaterialized records a catalog's digest as the most recently
// materialized one.
func (inj *catalogInjector) MarkMaterialized(c *skillCatalog) {
	if inj == nil || c == nil {
		return
	}
	inj.lastDigest = c.Digest()
}

// rankSkillNames asks the skill index for an embedding-ranked order of the
// alphabetical fallback, if an embedder is wired. Without a ranker (no
// index, no embedder, empty task) the fallback order is returned untouched.
// RankedNames itself degrades silently on any embedding failure.
func (c *ContextInjector) rankSkillNames(taskText string, fallback []string) []string {
	if strings.TrimSpace(taskText) == "" || c.skillLoader == nil {
		return fallback
	}
	idx := c.skillLoader.Index()
	if idx == nil {
		return fallback
	}
	return idx.RankedNames(taskText, fallback)
}

// HasActiveInstructions returns true if there are active user instructions.
func (c *ContextInjector) HasActiveInstructions() bool {
	if c.instructions == nil {
		return false
	}
	return len(c.instructions.GetActive()) > 0
}

// HasLearnedPatterns returns true if there are learned patterns available.
func (c *ContextInjector) HasLearnedPatterns(ctx context.Context) bool {
	if c.learning == nil {
		return false
	}
	patterns, _ := c.learning.Retrieve(ctx, "general", "all", 1)
	return len(patterns) > 0
}

// GetActiveInstructions returns all active user instructions.
func (c *ContextInjector) GetActiveInstructions() []*preferences.UserInstruction {
	if c.instructions == nil {
		return nil
	}
	return c.instructions.GetActive()
}
