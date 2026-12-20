# Leaf 03-02 — Change cards (owner requirement R4)

## DISPATCH INSTRUCTION

Implementer: give pending changes the decision-card anatomy from the picked
command-center mockup, so a user sees what a change is and what each option does.
Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 03)
- Scope: new `features/home/widgets/change_card.dart`, new
`providers/session_changes.dart`, and the drawer's changes tab.
- Dependencies: leaf 03-03 (drawer shell exists).
- Estimated context: 55K.

## Goal

Give pending changes the decision-card anatomy so a user can see what each option does.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full

## Tasks

### 1. Model (GUI-C4 verbatim)

```dart
class ChangeOption { final String key; final String label; }
class ChangeCardModel {
  final String id;
  final String question;
  final String why;
  final List<ChangeOption> options;
  final String? recommendationKey;
  final String? recommendationRationale;
  final int ageSecs;
}
```

### 2. Projection (GUI-C5)

New `providers/session_changes.dart`:

- Move `sessionPendingChangesProvider` here from
  `widgets/status_bar.dart:17`. Keep a re-export in `status_bar.dart` so it keeps
  compiling until leaf 01-04.
- Add the gate-pinned pure projection, plus a provider that wraps it:

```dart
List<ChangeCardModel> projectPendingChanges({
  required String sessionId,
  required List<String> paths,
});
final changeCardsProvider = Provider.family<List<ChangeCardModel>, String>(...);
```

  The pure function is the tested seam; the provider supplies the paths from
  `sessionPendingChangesProvider`. Derivation rules:
  - `question`: `approve <N> changes in <dir>/` where `<dir>` is the deepest
    common directory of the pending paths.
  - `why`: `<N> files · +<added>/-<removed> · oldest <age>`; omit line counts
    when the provider does not expose them and say so in a comment.
  - `options`: `[A approve all, B review one by one]` exactly as GUI-C4.
  - `recommendationKey`: `A` when every pending path's gate evidence exists;
    otherwise null. Never fabricate a rationale.
  - `ageSecs`: from the oldest pending entry.
- Zero changes yields an empty list, never a card with `0`.

### 3. Card widget

`ChangeCard`: 340-wide-friendly, bordered `surface` card, 12px padding.
Render order per GUI-C4: kind tag (`file change`) + age, question (13.5px), why
line (11.5px monospace, muted, 2px left rule), recommendation row when present
(key chip + rationale), then option rows. Option row: key chip (A/B), label,
right-aligned `apply` marker on the recommended key. Height 44 minimum, focus
ring, `Semantics(button: true)`.

### 4. Changes tab

Replace the drawer's placeholder with: one card per entry, then bulk actions
(`approve all`, `review one by one`) wired to the same resolve callback install by
the shell. Empty state: `nothing pending. every change is reviewed.`

### 5. Resolve

Option `A` calls the existing approve path used by the changes tool panel.
Option `B` opens the changes tool panel (do not reimplement review). In both
cases the card disappears on success and the footer chip count drops.

## Interface Contract

Exposes `ChangeCard`, `ChangeCardModel`, `ChangeOption`, `changeCardsProvider`.
`ChangeCard({required ChangeCardModel card, required ValueChanged<String> onResolve})`.
Shaped so a future Go `changes` source in `attention.list` can feed it unchanged.

## Self-Verification Checklist

- [ ] `TestChangeCardAnatomy`, `TestChangeCardEmptyState`,
      `TestChangeCardResolve`, `TestChangeCardFromProvider` pass.
- [ ] Approving the last change renders the empty state, not a `0` card.
- [ ] `status_bar.dart` still compiles.
- [ ] No `info` role, no hex literal.

## Review Checklist

- [ ] Card anatomy matches GUI-C4 field order exactly.
- [ ] Recommendation is only shown when the data supports it.
- [ ] Option B genuinely opens the review surface, not an alert.
- [ ] No fabricated counts or rationales.

## Q2 upgrade path (owner asked which option is architecturally superior)

The owner asked whether a real backend source is better. It is, and this leaf's
model is shaped so that change lands here without touching the widget:

- Today: `changeCardsProvider` derives cards from
  `changes.list {session_id}` via the existing client call.
- Later tree: add a `changes` kind to `attention.list`. It needs (a) a
  session->project join, because `attention.list` is goal/project scoped while
  changes are session scoped, (b) an aggregate read instead of one session at a
  time, and (c) `changes.accept` added to the OW-C2 resolve verb set.
- Migration cost inside this file becomes: point `changeCardsProvider` at the
  attention feed and delete the derivation. `ChangeCard` and `ChangeCardModel`
  do not change, which is the whole reason GUI-C4 freezes the field names.

Do not implement any of that here. Do not call `attention.list` from this leaf.

## Do NOT commit
