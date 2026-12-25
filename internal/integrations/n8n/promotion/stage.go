package promotion

// stage.go — the C4 promotion stage machine's storage layer (master.md C4,
// leaf 06-preview). The stage lives in the plan file's `## Meta` section as
// six optional `- promo-*: value` lines, frozen verbatim by C4:
//
//	promo-stage:     none | created | tested | approved-unapplied | published | failed
//	promo-error:     <stage where failure happened: create|test|publish>
//	promo-wfid:      n8n workflow id (recorded the moment create returns)
//	promo-versionid: n8n draft version id the trace was produced from
//	promo-execid:    dry-run execution id
//	promo-applied:   RFC3339 (set only after published; mirrors the evolver
//	                 "- applied:" idempotency marker)
//
// Transitions: none -> created -> tested -> (human approves) -> published;
// any stage failure -> failed + promo-error; post-approval transient ->
// approved-unapplied (C3, NOT failed — gate test TestStageWriteTransitions).
// The workflow NAME "meept-promotion/<proposal-id>" is the natural
// idempotency key (promoWorkflowName).
//
// Ownership split (branch ruling Q1): THIS file is authored by leaf 06 and
// imported (never edited) by leaf 07's publish advance. Leaf 09's daemon
// adapter consumes the exported helpers marked FROZEN below.
//
// Write discipline: promo Meta edits and `## Preview`-class section edits
// are SURGICAL text rewrites of the plan file under plan.LockMarkdownWrite
// (same per-file bucket lock UpdatePlanStatus uses) with atomic tmp+rename.
// They never round-trip through WritePlanFromParsed because that writer
// drops unknown `##` sections — a re-render would erase the disclosure
// sections this package appends. Meta-key preservation through
// UpdatePlanStatus rewrites is guarded by the C4 gate round-trip test
// (stage_test.go part A) on the ExtraMeta substrate.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bhodgens/meept/internal/plan"
)

// C4 Meta keys (FROZEN — grep contract: only these six "promo-" keys may
// ever appear in a plan file's Meta section).
const (
	MetaKeyPromoStage     = "promo-stage"
	MetaKeyPromoError     = "promo-error"
	MetaKeyPromoWfID      = "promo-wfid"
	MetaKeyPromoVersionID = "promo-versionid"
	MetaKeyPromoExecID    = "promo-execid"
	MetaKeyPromoApplied   = "promo-applied"
)

// C4 stage values (FROZEN by master.md C4; exported for leaf 07's publish
// advance and leaf 09's bridge. The lowercase stageNone-style identifiers
// belong to the gate test file — do not redeclare them here.)
const (
	PromoStageNone              = "none"
	PromoStageCreated           = "created"
	PromoStageTested            = "tested"
	PromoStageApprovedUnapplied = "approved-unapplied"
	PromoStagePublished         = "published"
	PromoStageFailed            = "failed"
)

// promoErrorStage values (C4: which stage failed).
const (
	PromoErrorCreate  = "create"
	PromoErrorTest    = "test"
	PromoErrorPublish = "publish"
)

// promoNamePrefix is the C4 workflow-name idempotency namespace.
const promoNamePrefix = "meept-promotion/"

// promoWorkflowName builds the C4 deterministic workflow name for a
// proposal id (evo-<action>-<skill>-<seq>, contract C8). Same input always
// yields the same string — this is what makes adopt-on-crashed-create
// possible: the preview re-searches this exact name instead of creating a
// second workflow.
func promoWorkflowName(proposalID string) string {
	return promoNamePrefix + proposalID
}

// PromoWorkflowName is the exported form for leaf 07/09 consumers and for
// matching search results against a proposal (gate pins the unexported
// name; this simply forwards so production code has an exported handle).
func PromoWorkflowName(proposalID string) string {
	return promoWorkflowName(proposalID)
}

// readStage returns the C4 stage recorded in a plan's Meta lines,
// defaulting to "none" when the promo-stage key is absent (C4: all keys
// optional; a fresh promote plan starts at none). Signature pinned by the
// stage gate (stage_test.go part B).
func readStage(meta []plan.ParsedMetaKV) string {
	for _, kv := range meta {
		if kv.Key == MetaKeyPromoStage {
			return kv.Value
		}
	}
	return PromoStageNone
}

// stageValue returns the value of a promo Meta key, "" when absent.
func stageValue(meta []plan.ParsedMetaKV, key string) string {
	for _, kv := range meta {
		if kv.Key == key {
			return kv.Value
		}
	}
	return ""
}

// writeStage applies updates to a Meta slice: existing keys are
// overwritten in place, missing keys are appended in sorted key order
// (deterministic file diffs across ticks), everything unrelated is
// preserved verbatim. Signature pinned by the stage gate (part B).
func writeStage(meta []plan.ParsedMetaKV, updates map[string]string) []plan.ParsedMetaKV {
	out := make([]plan.ParsedMetaKV, len(meta))
	copy(out, meta)
	seen := make(map[string]bool, len(out))
	for _, kv := range out {
		seen[kv.Key] = true
	}
	var added []string
	for k, v := range updates {
		if v == "" {
			continue // an empty update never writes an empty Meta line
		}
		if seen[k] {
			for i := range out {
				if out[i].Key == k {
					out[i].Value = v
					break
				}
			}
			continue
		}
		added = append(added, k)
	}
	sort.Strings(added)
	for _, k := range added {
		out = append(out, plan.ParsedMetaKV{Key: k, Value: updates[k]})
	}
	return out
}

// planMetaFromContent parses the `## Meta` key/value lines of a plan file
// body. Unknown keys (origin/proposal_id/action/applied/promo-*) land in
// ExtraMeta; the structured plan_id/project/status keys are not needed by
// the stage machine.
func planMetaFromContent(content string) []plan.ParsedMetaKV {
	parsed, err := plan.ParsePlanContent(content)
	if err != nil {
		return nil
	}
	return parsed.ExtraMeta
}

// WritePromoMeta surgically stamps Meta keys on a plan FILE (FROZEN seam
// for leaf 09: the daemon adapter delegates here). Unlike
// plan.UpdatePlanStatus this never re-renders the document: only the
// named `- key: value` lines inside the `## Meta` block change, so
// third-party sections (e.g. `## Preview`) survive untouched. The
// read-modify-write is serialized with every other plan.md rewriter via
// plan.LockMarkdownWrite and committed atomically (tmp + rename),
// matching the markPlanApplied/UpdatePlanStatus writer discipline.
func WritePromoMeta(path string, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	unlock := plan.LockMarkdownWrite(path)
	defer unlock()

	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return fmt.Errorf("promotion meta: read plan: %w", err)
	}
	content, err := setMetaLines(string(data), updates)
	if err != nil {
		return err
	}
	return writePlanFileAtomic(path, content)
}

// setMetaLines rewrites (or inserts) `- key: value` lines inside the
// `## Meta` block, preserving every other byte of the document. Keys
// absent from the block are appended at the end of the block in sorted
// order (deterministic across ticks).
func setMetaLines(content string, updates map[string]string) (string, error) {
	lines := strings.Split(content, "\n")
	start := -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "## Meta" {
			start = i
			break
		}
	}
	if start < 0 {
		return "", fmt.Errorf("promotion meta: no `## Meta` section in %d lines", len(lines))
	}
	end := len(lines) // exclusive index of the line after the Meta block
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = i
			break
		}
	}

	// Replace existing keys inside the block; collect missing ones.
	var missing []string
	for k, v := range updates {
		if v == "" {
			continue
		}
		replaced := false
		for i := start + 1; i < end; i++ {
			if line, ok := matchMetaKey(lines[i], k); ok && line {
				lines[i] = "- " + k + ": " + v
				replaced = true
				break
			}
		}
		if !replaced {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return strings.Join(lines, "\n"), nil
	}
	// Append missing keys after the last `- ...` line of the block (or
	// right after the heading when the block is empty).
	insertAt := start + 1
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "- ") {
			insertAt = i + 1
		}
	}
	sort.Strings(missing)
	block := make([]string, 0, len(missing))
	for _, k := range missing {
		block = append(block, "- "+k+": "+updates[k])
	}
	out := make([]string, 0, len(lines)+len(block))
	out = append(out, lines[:insertAt]...)
	out = append(out, block...)
	out = append(out, lines[insertAt:]...)
	return strings.Join(out, "\n"), nil
}

// matchMetaKey reports whether a line is `- <key>: ...` for exactly key
// (own matcher, independent of plan.reMetaKV: surgical edits must not
// depend on the parser's key character class).
func matchMetaKey(line, key string) (matched, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "- ") {
		return false, false
	}
	rest := t[2:]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return false, false
	}
	return strings.TrimSpace(rest[:colon]) == key, true
}

// ReplacePlanSection idempotently writes a `## <heading>` section into a
// plan file (FROZEN seam for leaf 09 — the preview's `## Preview`
// disclosure and the failure `## Promotion failed` notice go through
// here). An existing block with the same heading is replaced wholesale
// (one occurrence, current content); otherwise the section is inserted
// before `## Notes`, or appended at the end when the file has no Notes
// section. Same lock + atomic-commit discipline as WritePromoMeta.
func ReplacePlanSection(path, heading, body string) error {
	if heading == "" {
		return fmt.Errorf("promotion section: empty heading")
	}
	unlock := plan.LockMarkdownWrite(path)
	defer unlock()

	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return fmt.Errorf("promotion section: read plan: %w", err)
	}
	lines := strings.Split(string(data), "\n")
	hLine := "## " + heading

	start := -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == hLine {
			start = i
			break
		}
	}
	end := len(lines)
	if start >= 0 {
		for i := start + 1; i < len(lines); i++ {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
				end = i
				break
			}
		}
	}

	block := []string{hLine, ""}
	if b := strings.TrimRight(body, "\n"); b != "" {
		block = append(block, strings.Split(b, "\n")...)
		block = append(block, "")
	}

	out := make([]string, 0, len(lines)+len(block))
	if start < 0 {
		// New section: insert before `## Notes` when present, else append.
		insertAt := len(lines)
		for i, ln := range lines {
			if strings.TrimSpace(ln) == "## Notes" {
				insertAt = i
				break
			}
		}
		out = append(out, lines[:insertAt]...)
		out = append(out, block...)
		out = append(out, lines[insertAt:]...)
	} else {
		// Replace the existing block in place (one occurrence).
		out = append(out, lines[:start]...)
		out = append(out, block...)
		out = append(out, lines[end:]...)
	}
	return writePlanFileAtomic(path, strings.Join(out, "\n"))
}

// writePlanFileAtomic commits content to path via unique-tmp + rename +
// 0644, the same scratch-name discipline as internal/plan's mkdirAndWrite
// and lifecycle's markPlanApplied (concurrent writers must not share a
// tmp path).
func writePlanFileAtomic(path, content string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".promo-*.tmp")
	if err != nil {
		return fmt.Errorf("promotion write: create scratch: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after write failure
		return fmt.Errorf("promotion write: write file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after close failure
		return fmt.Errorf("promotion write: close scratch: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil { //nolint:gosec // plan file, user-readable by design
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after chmod failure
		return fmt.Errorf("promotion write: chmod: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after rename failure
		return fmt.Errorf("promotion write: commit file: %w", err)
	}
	return nil
}
