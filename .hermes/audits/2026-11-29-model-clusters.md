# Week 1129 bughunt — model attribution summary

Commit author is e2e <e2e@example.invalid> for all 67 commits; git metadata carries no model.
Evidence: /Users/caimlas/.hermes/state.db sessions.model + messages.content, matched by SHA near commit timestamp.
Full per-commit table: .hermes/audits/2026-11-29-provenance.md

| Cluster | Model (evidence-backed) | Commits | Evidence |
| Streaming voice tree (10 commits) | tencent/hy4-flash:free | f57f122aa, 7ba7be553, 66514868c, d4862daac, 7cd81d0f3, 047d70db8, 65c78a546, b8cab6512, 3fc50b895, 5acf4a608 | session 20261128_223400_dfff6a, titled 'Implement docs/plans/20261128-voice-turn-streaming/ using subagents'; 62/67 direct SHA-in-message evidence overall |
| llama-swap tree (14 commits) | glm-5.3-flash | dbe5575e5, 97e7d7057, 74ff4fd81, 2d3451cbc, c43ad8e59, b1f34634b, d36159566, d45849472, 68728742b, 94dae29e1, e45a19124, 9b961f2e0, 1497e5ee8, a49312d0f | session 20261127_215656_19c458 'Dynamic model loading for local LLM services'; subagents share same model |
| GH #183-#192 fix/merge campaign (14 commits) | qwen3.8-flash | 82d559d7a, 9ad9bb5ee, 9506c744f, ddcc67e01, 709564434, b368e2e3f, 2c8ba20d5, 1280f385f, 0913d9c84, ead9ebd86, 17aafc5dc, 9903c3bb1, fbafe6c0a, f1badb88b | session 20261125_143029_032148 'Assess meept ICM implementation' plus lane worktrees; .hermes/gh-183-192-dispatch.md records lanes |
| Plan / spike trees (6 commits) | qwen3.8-flash | 5cb9c769e, ce7517413, 21c13a2ac, def580c5a, 23518bad4, cfafe453e, 85bf112bb | sessions 20261128_220938_*, 20261128_221355_*, 20261128_225228_*, 20261127_230525_a4ce45 |
| Owner-ruling + regression fixes (20 commits) | glm-5.3-flash | 0eb57a296, 3da068f92, 705b72ccd, c25b3d1ec, eb0486aa6, 9e790e643, c3f9b6fd1, 6b55b3569, a1dcb89b5, a1b54335a, c9d700bf3, cc590b659, fdea8c095, 2fd306645, f68e82e9e, 9eec24651, e2e280281, d8ed394b4 | bughunt session 20261127_121856_103093 + fix sessions 20261127_213500_* and 20261127_230247_* |
| docs voice-omni amendment A8 (1 commit) | glm-5.3-flash | 78f86bcd9 | session 20261128_232209_e1f5f3; exact commit output 'All pre-commit checks passed' + '[main 78f86bcd9]' in that session |
| Unattributed merges (3 commits) | UNKNOWN | e07b10069, 9ad9bb5ee (partial), 2c8ba20d5 (partial) | no direct message evidence; campaign session inferred qwen3.8-flash |

Counts: hy4-flash 10, glm-5.3-flash 39, qwen3.8-flash 15, unknown 3 (of 67).
