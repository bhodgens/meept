# Context Engineering Tree — Open Questions (sibling doc, NOT a leaf)

Companion to docs/plans/20261202-context-engineering/. Kept outside the
tree dir because check_plan_tree.py treats every .md in a tree dir as a
leaf.

Decided at authoring (2026-12-02, user ratified via recommendation batch):

| # | Decision | Value |
|---|----------|-------|
| D1 | Tree location | docs/plans/20261202-context-engineering/ |
| D2 | Deferred items included in-tree | attention proxy = spike-gated branch 08; AKV client = leaf 06-03 |
| D3 | Cache price default | 0.1 global ([agent.prompt_masking].cache_price_ratio); per-model override via models.json5 field; local endpoints configured 0.03 |
| D4 | Feature-test tier | hermetic e2e suite e2e/suites/context-engineering/ (root 00T) |
| D5 | Opt-in defaults | every new behavior default false; flagoff_test.go pins byte-identical baseline |
| D6 | C8 signature deviation (2026-12-02) | SelectBlocks carries a 4th param `importance map[string]float64` (keyed by message index; empty map = lexical-only) so branch 08 plugs in without re-plumbing; master C8 was amended to the 4-arg shape as canonical |

Open (user decision before or during execution):

| # | Question | Rec | Impact |
|---|----------|-----|--------|
| Q1 | Spike model for 08-00 (attention proxy): Qwen3-0.6B per ReCAP, or an existing local GGUF from /Volumes/LLMs? | Qwen3-0.6B (paper-validated, 2-3% of agent params) | leaf 08-00 pins the model + feedback-layer set; wrong choice costs one spike re-run |
| Q2 | `agent.append_only_prompt` flips default true after a soak period? | decide after phase-2 e2e evidence lands; not part of this tree | a later default-flip commit + template + home config (three surfaces, per context-reduction default-drift rule) |
| Q3 | ObsDrop vLLM profile: which vLLM version to pin? | 0.27.1 (ObsDrop README target) | leaf 06-02 docs the profile; version drift = plugin breakage risk noted in docs |
