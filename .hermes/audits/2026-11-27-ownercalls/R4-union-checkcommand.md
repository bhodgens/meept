# R4 — owner ruling 4a: union fence CheckCommand session-stage-decisive

One commit on top of the ruling-3b wave: `2fd306645` (parent `fdea8c095`).
Owned paths only: `internal/agent/fence_stage.go`,
`internal/agent/fence_union_test.go`, `docs/workflows/agent-groups.md`.

## What landed

`UnionFence`'s `CheckCommand` (fence_stage.go) now delegates to the
SESSION stage alone. Old shape (`first denial wins`): both stages had to
admit, so the group stage's workdir gate denied commands the session
stage admits — a managed agent whose session jail root is not itself a
group fs_root had every command with that workdir refused (S-6/M5,
2026-11-27 bughunt) while the equivalent PATH was already admitted by
the union's additive CheckPath. CAUTION honored in the commit message:
this slightly widens commands for group-restricted agents; the group
fs_roots PATH bounds still bind in full via CheckPath (an explicit
command workdir outside every group root AND the session root is
refused there), and the session stage's substitution refusal + command
token scan keep governing unchanged.

`GroupFenceStage.CheckCommand` itself is UNTOUCHED — it still governs
the group-only lanes (`InjectGroupFence` step-job posture, no session
stage exists there), and its existing pins stay green.

## Pin enumeration (old posture)

Grepped every `*_test.go` touching `UnionFence` / `GroupFenceStage` /
`composeLoopFence` across internal/, pkg/, e2e/:

- `fence_union_test.go` — D1 path pins + `TestGroupFenceStage_WorkDirPosture`
  (pins the GROUP STAGE's own CheckCommand; not the union; unchanged).
- `fence_stage_test.go` — session-stage-only compose pins (no group stage).
- `handler_fence_arming_test.go`, `dispatcher_fence_arming_test.go` —
  chat/dispatch lane arming; assert CheckPath allow/deny only; the one
  dispatcher comment mentioning "session stage ... even though the group
  stage would allow" described the denial direction that SURVIVES
  (substitution refusal) — no update needed.
- `executor_*_pins_test.go`, `fence_jail_test.go`,
  `skill_context_jail_coupling_test.go` — session-jail pins, no group stage.
- pkg/security fake stages — unrelated.

Finding: NO existing test pinned the union's both-stage CheckCommand
posture — that absence is exactly why S-6 was live. Nothing to rewrite;
one NEW pin added instead.

## New pin

`TestUnionFence_CheckCommandSessionDecisive` (fence_union_test.go):
session-admitted command (workdir == jail root, outside the group
fs_root) is ALLOWED; substitution still refused (session decisive, not
absent); group-stage-alone control asserts the old posture actually
denied (non-vacuity); union CheckPath still denies an outside path and
the session stage still refuses an outside workdir.

Non-vacuity verified empirically: with HEAD's old fence_stage.go
restored, the pin FAILS with the exact old denial
(`fence: command workdir ... denied (outside group roots [...])`);
with the fix, it passes.

## Docs

`docs/workflows/agent-groups.md` union contract paragraph updated
(first-denial-wins -> session-stage-decisive, path-bounds caveat
stated). `docs/reference/generated/agent.md` carries the old comment
text but is gomarkdoc-generated ("DO NOT EDIT") — refreshed on the next
`make docs-generate`; flagged here rather than hand-edited.

## Gates

`go test -count=1 ./internal/security/ ./pkg/security/ ./internal/agent/`
— all ok at commit HEAD. `make agents-check` OK. gofmt clean.
`go build ./...` clean.

## Shared-tree note

First commit attempt (411aa0f6e) accidentally swept a sibling session's
in-flight `git add` (tool_cron_create/schedule_create + pin file) into
my commit; I soft-reset, unstaged their files, and re-committed — the
landed 2fd306645 contains exactly the three owned paths. The sibling's
own `git commit --only` (fdea8c095, ruling 3b part b) landed cleanly
afterwards; no stash used.
