# Tokens Registry - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate tests from
> 00TG-go-gate-tests.md already exist and are committed; your job is to make
> them pass. Do NOT delete, skip, weaken, or rewrite any gate test. Do NOT
> commit. Do NOT run git add. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Five new variants + `backgroundTint` role in theme/tokens.json5;
  data-driven Parse + Names() in the theme package.
- **Dependencies:** 00TG (gate tests committed), master.md contracts
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Grow the shared token file from 3 to 9 variants and make the Go theme
package variant-set-agnostic: any variant present in the file is legal as
long as it defines the full frozen role set. After this leaf, adding a 10th
theme = editing tokens.json5 + regenerating the Dart mirror — no Go changes.

The six new variants (owner ruling 2026-12-19): three proven community
palettes (nord, gruvbox, dracula), two in-house neon-family schemes (acid,
ember), and one light theme named sociopath ("a light theme for the
sociopaths"). Sociopath is the tree's only light variant, so its contrast
direction inverts: textPrimary is DARK on the light background.

## Context

- `theme/tokens.json5` — JSON5 with quoted keys, current 3 variants
  (cyberpunk, midnight, solarized) x 18 roles, #RRGGBB values.
- `theme/tokens.go` — FrozenRoles (line 14), FrozenVariants (line 22),
  Parse() validating exactly those lists, Hex(), Tokens type.
- `theme/tokens_test.go` — existing pins (cyberpunk zero-visual-diff).
- The six new variants (owner ruling): nord, gruvbox, dracula are official
  community palettes; acid + ember are in-house neon-family schemes derived
  from cyberpunk; sociopath is light. The WCAG gate test (T1 of 00TG) is the
  authority — if a role fails the contrast floor, nudge that role's hex
  toward the palette's next-lighter/darker official tone (in-house: any hue
  in family) and re-run. Document any nudge in the json5 comment.

## Verified Anchors

- theme/tokens.json5:5-64 - three variant blocks - append five more + one role each
- theme/tokens.go:14-22 - FrozenRoles/FrozenVariants - the hard-coded lists this leaf makes permissive
- theme/tokens.go:32-63 - Parse - add Names + file-driven variant validation
- theme/tokens_test.go - existing pins - must stay green untouched
- ui/flutter_ui/test/theme/tokens_data_parity_test.dart - reads json5 - will RED until 04 regenerates the mirror (expected; do NOT touch 04's file)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// package theme
func Names(data []byte) ([]string, error)   // variant keys in file order
func (t Tokens) Names() []string            // sorted keys of the map
var FrozenRoles = [... 19 entries ..., "backgroundTint"]
// Parse now: requires cyberpunk/midnight/solarized present (baseline),
// accepts any additional variant whose key matches ^[a-z0-9][a-z0-9-]*$
// and whose role set == FrozenRoles exactly.
```

### What This Leaf Consumes

- none beyond master.md C1 (this leaf OWNS C1)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Add backgroundTint to the three existing variants | Modify: theme/tokens.json5 | `go test ./theme/ -run TestRoleSetComplete` | missing role | pass | Given any variant; Then backgroundTint present, #RRGGBB |
| T2 | Add six new variant blocks | Modify: theme/tokens.json5 | `go test ./theme/ -run TestVariantSet` | 3 != 9 | pass | Given file; Then names == the 9 in master's list |
| T3 | Data-driven Parse + Names | Modify: theme/tokens.go; Test: theme/tokens_test.go (extend) | `go test ./theme/` | TestParseExtraVariant fails | pass | Given a file with a 9th complete variant; Then Parse succeeds and Names includes it |
| T4 | WCAG contrast gate green for all 8 | Modify: theme/tokens.json5 values only (nudge hexes) | `go test ./theme/ -run TestContrastWCAG` | fails on nudges needed | pass | Given every variant; Then AA floors per 00TG T1 note |

### Starting hex table for T2 (gate may force small nudges)

nord:      primary #88C0D0  primaryBright #8FBCBB  primaryDark #5E81AC
           primaryGlow #81A1C1  accent #B48EAD  secondary #A3BE8C
           success #A3BE8C  warning #EBCB8B  error #BF616A  info #81A1C1
           background #2E3440  surface #3B4252  surfaceAlt #434C5E
           border #4C566A  textPrimary #ECEFF4  textMuted #94A4B8
           terminalGreen #A3BE8C  terminalAmber #EBCB8B
           backgroundTint #3E4F63

gruvbox:   primary #FE8019  primaryBright #FABD2F  primaryDark #AF600A
           primaryGlow #FEAE54  accent #D3869B  secondary #8EC07C
           success #B8BB26  warning #FABD2F  error #FB4934  info #83A598
           background #282828  surface #3C3836  surfaceAlt #504945
           border #665C54  textPrimary #EBDBB2  textMuted #BDAE96
           terminalGreen #B8BB26  terminalAmber #FABD2F
           backgroundTint #4A3F33

dracula:   primary #BD93F9  primaryBright #D6ACFF  primaryDark #9A75D6
           primaryGlow #E3CDFF  accent #FF79C6  secondary #8BE9FD
           success #50FA7B  warning #F1FA8C  error #FF5555  info #8BE9FD
           background #282A36  surface #343746  surfaceAlt #44475A
           border #6272A4  textPrimary #F8F8F2  textMuted #A9B5DE
           terminalGreen #50FA7B  terminalAmber #FFB86C
           backgroundTint #3E405C

acid (in-house, neon lime-on-charcoal — cyberpunk's sibling):
           primary #B6FF3C  primaryBright #D2FF7A  primaryDark #7ACC1F
           primaryGlow #E0FF9E  accent #3CFFD2  secondary #3CFFD2
           success #66FF66  warning #F5E663  error #FF4D6D  info #4DD2FF
           background #0A0F0A  surface #141B14  surfaceAlt #1E281E
           border #2E3D2E  textPrimary #DDF5DD  textMuted #77907A
           terminalGreen #66FF66  terminalAmber #F5E663
           backgroundTint #14290F

ember (in-house, warm red-amber — cyberpunk drifted hotter):
           primary #FF5C33  primaryBright #FF8A66  primaryDark #CC3A1F
           primaryGlow #FFB199  accent #FFAA33  secondary #FFC300
           success #B8E986  warning #FFC300  error #FF2D55  info #58A6FF
           background #120D0B  surface #1F1712  surfaceAlt #2B211A
           border #43342A  textPrimary #F2E8E1  textMuted #9A8878
           terminalGreen #B8E986  terminalAmber #FFC300
           backgroundTint #33150A

sociopath (LIGHT theme — note inverted text direction; near-white paper,
ink text, saturated accents dark enough for 4.5:1 on white):
           primary #B42318  primaryBright #D92D20  primaryDark #7A271A
           primaryGlow #F97066  accent #93370D  secondary #067647
           success #067647  warning #B54708  error #D92D20  info #175CD3
           background #FAFAF8  surface #F2F1EE  surfaceAlt #E9E8E4
           border #C9C7C0  textPrimary #161616
           textMuted #6A6A64  terminalGreen #067647  terminalAmber #B54708
           backgroundTint #F3E9DC

backgroundTint for the three existing variants (T1):
cyberpunk #33200A  midnight #292E42  solarized #0A4250

Owner ruling (d) 2026-12-19 — the only permitted pre-existing-hex edit:
midnight textMuted #565F89 -> #767FA8 (WCAG muted floor fix; 2.76:1 -> 4.37:1
against #1A1B26). Add a dated json5 comment: "// textMuted nudged 2026-12-19
for AA contrast (was #565F89)". Note ui/flutter_ui/test/theme/
app_palette_test.dart:26 pins the old hex — leaf 04 owns that file update.

## Self-Verification Checklist

- [ ] `go test ./theme/` fully green (new gate tests + pre-existing pins)
- [ ] tokens.json5 keeps the header comment updated (19 roles, 9 variants; sociopath marked light in its comment)
- [ ] No changes outside the owned files; tokens_test.go extended, not rewritten
- [ ] Nudges (if any) documented in json5 comments naming the palette tone used
- [ ] gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** `go test ./theme/ -v` tail
3. **Deviations:** [hex nudges made for contrast, per variant/role + reason]

## Review Checklist (For Review Agent)

- [ ] 9 variants x 19 roles, hexes valid, names lowercase
- [ ] Pre-existing cyberpunk/midnight/solarized hexes UNCHANGED except the
      added backgroundTint (zero-visual-diff guarantee)
- [ ] Parse accepts complete extras, rejects incomplete/unknown-role variants
- [ ] Contrast gate green with honest math (spot-check one ratio by hand)

Output: APPROVED or specific gaps with file + line references.

## Notes

- JSON5 note from W0: hujson Standardize needs quoted keys — keep all keys
  quoted exactly as the existing blocks.
- Do NOT regenerate the Dart mirror here; that is leaf 04's owned file.
  After your commit, `flutter test
  test/theme/tokens_data_parity_test.dart` is expected RED until 04 lands.
