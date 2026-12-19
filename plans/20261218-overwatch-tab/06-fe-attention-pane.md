# Leaf 06: Attention Pane - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (F6 rows) exist — make them pass. Do NOT weaken gate tests. Do NOT
> commit. No read_file on source — search_files/cat. Write once, stop.
> Mockup INLINED in dispatch context — its right pane is your visual spec.

## Meta

- **Parent:** ../master.md
- **Scope:** ATTENTION pane: OW-C2 card list, in-card resolve, ALL CLEAR.
- **Dependencies:** 03 (REVIEWED), 02 (REVIEWED — item shape live)
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Concurrency Group:** C (file: attention_pane.dart only)

## Goal

Mirror the mockup's right pane:

1. Header 'ATTENTION' + 'N open · M journaled' (journaled = resolved-this-
   session local list).
2. Card anatomy: kind tag, G/ref line, age (recompute from age_secs on
   each poll, format '8m 15s'), bold question, dim why line, two option
   rows (A/B chips, label, REC marker when recommendation matches,
   + consequence text), evidence row (refs as dim mono text; tappable ONLY
   when resolve target exists in-view — else inert).
3. Option tap -> resolveAttention(item) with chosen option mapped into
   item.resolve.params (approve->approve handler; reject/stop/cancel->the
   resolve.rpc already named by the backend; if the chosen option's key
   disagrees with resolve.rpc (e.g. option A = reject), send the PAIRED
   rpc — the backend item carries both approve/reject targets for
   task_approval; for single-rpc kinds the non-matching option must be
   labeled exactly what it does in the backend (leaf 02 pins labels —
   verify against OW-C2 sample, do not invent).
4. Pending -> in-flight spinner on card; success -> card animates to
   journaled strip (mockup green 'journaled: option X'); failure -> red
   inline error, card stays.
5. Reorder: oldest ask first; blocked kind last (read-only items sink).
6. Empty queue -> 'ALL CLEAR' centered mono line + last-refresh stamp.

## Context

- overwatchProvider/attentionProvider/resolveAttention (03 — frozen)
- lib/features/overwatch/attention_pane.dart (new file)

## Verified Anchors

- OW-C2 item fields incl. resolve{rpc,params} (master, verbatim)
- task.approve/task.reject pairing (internal/rpc/task_approval.go:38-39)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `AttentionPane` widget (name frozen for 07).

### What This Leaf Consumes

- [OW-C2] attentionProvider list (project-filtered)
- resolveAttention action (03)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | card list + anatomy | Create: lib/features/overwatch/attention_pane.dart | `flutter test test/overwatch/` (attention pins) | — | F6 GREEN | Given 3 items; Then kinds/order/REC/age render |
| T2 | resolve flow incl. option->rpc mapping + journaled strip | same | same | — | GREEN | Given task_approval item, tap A (approve); Then rpc call params match; card journaled |
| T3 | error inline + ALL CLEAR + stale-safe | same | same | — | GREEN | Given failed resolve; Then error inline, no card loss |

## Self-Verification Checklist

- [ ] Only OW-C2 fields displayed; no client-side re-derivation of why
- [ ] Zero hex; own file only; analyze clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Option/rpc mapping table** (what each option key sends) — required

## Review Checklist (For Review Agent)

- [ ] No destructive action without the backend rpc the item named
- [ ] Journey states (idle/pending/journaled/error) all covered
- [ ] APPROVED or gaps
