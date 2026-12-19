# Leaf 03-03 — Context drawer shell

## DISPATCH INSTRUCTION

Implementer: build the collapsible right drawer with plan, tools and changes
tabs. The changes tab starts as a placeholder that leaf 03-02 fills.
Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 03)
- Scope: new `features/home/widgets/context_drawer.dart`.
- Dependencies: leaf 01-01 (`GuiShell` mounts it).
- Estimated context: 50K.

## Goal

Build the collapsible plan, tools and changes drawer that hosts the change cards.

**Budget:** 25 min wall | 80 tool calls | thinking tier: full

## Tasks

### 1. Shell

`ContextDrawer({required ContextTab tab, required ValueChanged<ContextTab> onTab, required bool open, required VoidCallback onClose})`
with `enum ContextTab { plan, tools, changes }` in tab order.

- Width 340 when open, 0 when closed (zero width, not an invisible 340 gap —
  GUI-C2).
- Header: three pill tabs (selected = `surfaceAlt` + `primary` text) and a close
  button with `Semantics(label: 'close context panel')`.
- Body scrolls independently.

### 2. Plan tab

Reuse the plan data the `PlansTab` already loads (do not call a new RPC). Render:
active plan name, phase, leaf, owner, gate command as a small key/value grid;
then the phase's leaves as status rows (`done | run | todo`) using the existing
status colours (`secondary` for done, `warning` for run, muted for todo);
then a blockers block with the `none.` empty state.

### 3. Tools tab

List the current turn's tool calls when available; otherwise render
`no tool calls this turn`. Each row: name, target, duration in ms, monospace.

### 4. Changes tab

Placeholder this leaf: `change cards land in leaf 03-02`. Keep the container
shape (a single column) so the next leaf only swaps the body.

### 5. Keyboard

`cmd+\` / `ctrl+\` toggles open. `esc` closes when the drawer has focus and no
dialog is open. Wire in `GuiShell`, not here.

## Interface Contract

```dart
enum ContextTab { plan, tools, changes }
class ContextDrawer extends ConsumerWidget { /* constructor above */ }
```

Exposes `ContextTab` and `ContextDrawer`. Leaf 03-02 fills the changes body
through `ChangeCard`.

## Self-Verification Checklist

- [ ] Drawer opens and closes to exactly 0 width.
- [ ] Tab order is plan, tools, changes.
- [ ] `cmd+\` toggles; `esc` closes.
- [ ] Plan tab renders without a new RPC call (verify by watching the network
      stub in the e2e harness).
- [ ] No `info` role, no hex literal.

## Review Checklist

- [ ] Collapse changes only the drawer width; rail and column unmoved.
- [ ] All three tabs reachable by keyboard.
- [ ] Close button has a semantic label.
- [ ] No new RPC introduced.

## Do NOT commit
