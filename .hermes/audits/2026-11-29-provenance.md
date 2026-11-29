# Meept bughunt 2026-11-29 — commit provenance (parent-direct)

Source: `/Users/caimlas/.hermes/state.db` tables `sessions` (model, source, started_at, title) and `messages` (content, tool_name, timestamp).
Method: for each SHA in `37e50f597..HEAD`, find a message in a `source=cli` session that names the SHA within 180 s after the commit timestamp, then confirm a message in the matched session within 600 s containing the SHA with tool output from `terminal`/`patch` (`git commit`, staged-file, or `All pre-commit checks passed` evidence). 62/67 commits have direct message evidence; 5 are matched by session timing only.
Commit author is `e2e <e2e@example.invalid>` for all 67 commits, so git metadata gives no model attribution.
Providers (from `state.db.sessions.billing_provider`): glm-5.3-flash via Z.ai; qwen3.8-flash via Alibaba MaaS (custom) and OpenRouter; tencent/hy4-flash:free via Nous. One commit (78f86bcd9) is conflicted between two sessions; parent re-verification found the verbatim `[main 78f86bcd9]` output in the glm-5.3-flash session 20261128_232209_e1f5f3.

## Model cluster counts

- glm-5.3-flash: 39 commits
- qwen3.8-flash: 15 commits
- tencent/hy4-flash:free: 10 commits
- UNKNOWN: 3 commits

## Per-commit attribution

| SHA | Time | Model | Session | Subject |
|---|---|---|---|---|
| 82d559d7a | 11-27 15:31 | qwen3.8-flash | 20261127_145042_8d9d71 | feat(agent,security): per-session scratch root admitted by the session fenc |
| 9ad9bb5ee | 11-27 17:49 | UNKNOWN | ? | docs(hermes): campaign closeout — gh186 landed, all 10 lanes merged, final  |
| e07b10069 | 11-27 17:54 | UNKNOWN | ? | merge: feat/gh-137-session-scratch per-session scratch root in the jail |
| 9506c744f | 11-27 18:02 | qwen3.8-flash | 20261125_143029_032148 | fix(agent,daemon): thread the session id into the H4 fence seams after the  |
| ddcc67e01 | 11-27 18:50 | qwen3.8-flash | 20261125_143029_032148 | style(agent): gofmt import order in fence_stage.go (CI fmt-check) |
| 709564434 | 11-27 18:53 | qwen3.8-flash | 20261125_143029_032148 | docs(generated): refresh connectivity graphs + reference docs for #157/#137 |
| b368e2e3f | 11-27 19:30 | qwen3.8-flash | 20261127_181502_537a49 | fix(memory): fixed-width RFC3339 timestamps restore lexical ordering (#196) |
| 2c8ba20d5 | 11-27 19:39 | UNKNOWN | ? | merge: fix/gh-ts-lexical #196 fixed-width RFC3339 timestamps |
| 1280f385f | 11-27 19:47 | qwen3.8-flash | 20261125_143029_032148 | test(e2e): cme-assembler-02 pins the #193 increment-2 doc posture split |
| 0913d9c84 | 11-27 20:42 | qwen3.8-flash | 20261127_203735_168229 | fix(tui): direct-turn mode badge survives the positional hydration join (#1 |
| ead9ebd86 | 11-27 20:44 | qwen3.8-flash | 20261125_143029_032148 | merge: fix/gh-197-mode-badge direct-turn badge cmd scheduling |
| 17aafc5dc | 11-27 21:48 | glm-5.3-flash | 20261127_213500_e4912c | fix(daemon): wire the dead WithEmployeeFenceFactory seam on the goal-loop e |
| 9903c3bb1 | 11-27 21:49 | glm-5.3-flash | 20261127_213500_e4912c | fix(agent): relay Contains conversion for the three sibling sentinels (RG-4 |
| fbafe6c0a | 11-27 21:51 | glm-5.3-flash | 20261127_213500_e4912c | fix(employee): fail the raced steer round closed on retirement (RG-5) |
| f1badb88b | 11-27 21:52 | glm-5.3-flash | 20261127_213500_e4912c | fix(plan,task): accurate failPlan reason for zero-phase rows + NewStoreFrom |
| e64a79d17 | 11-27 22:08 | glm-5.3-flash | 20261127_213500_502f4b | fix(rpc,daemon): RG-3/RG-8 — config saves claim the writer lock before rele |
| 0eb57a296 | 11-27 22:14 | glm-5.3-flash | 20261127_213500_502f4b | fix(mutexio,rpc): RG-9 — register the production config-atomic-write FQNs i |
| 3da068f92 | 11-27 22:19 | glm-5.3-flash | 20261127_213500_e53db0 | fix(security,pii): RG-10 — the SwapStore fwd prune re-checks the mem row be |
| 705b72ccd | 11-27 22:24 | glm-5.3-flash | 20261127_213500_e53db0 | fix(security): RG-11 — the devnull exemption is redirect-target-scoped only |
| c25b3d1ec | 11-27 22:28 | glm-5.3-flash | 20261127_213500_e53db0 | fix(scheduler,pkg/security): RG-6 + workdir alias — spawn in the judged roo |
| eb0486aa6 | 11-27 22:30 | glm-5.3-flash | 20261127_213500_e53db0 | fix(e2e,harness): RG-7 — the fence knob renders security.fence_enabled, the |
| 9e790e643 | 11-27 22:37 | glm-5.3-flash | 20261127_213500_502f4b | fix(daemon): per-sender 24h dedupe on UNKNOWN-sender STOP/START confirmatio |
| c3f9b6fd1 | 11-27 22:39 | glm-5.3-flash | 20261127_213500_502f4b | fix(telnyx): fail-closed day cap on the consent-reply bypass lane (RG-2 ite |
| 6b55b3569 | 11-27 22:40 | glm-5.3-flash | 20261127_213500_502f4b | test(daemon): rewrite the vacuous L17 skew pin to assert the contract by co |
| a1dcb89b5 | 11-27 23:04 | glm-5.3-flash | 20261127_230247_6f3900 | refactor(employee): move test-only webhook drain out of prod code (re-land  |
| a1b54335a | 11-27 23:08 | glm-5.3-flash | 20261127_230247_98f4b4 | docs(sms): bring the consent-lane section current with the RX2 posture |
| c9d700bf3 | 11-27 23:11 | glm-5.3-flash | 20261127_230247_ba413c | fix(daemon): scope the employee clone's fence mint to the session id, not t |
| cc590b659 | 11-27 23:15 | glm-5.3-flash | 20261127_230247_1b8391 | feat(scheduler): job-level SessionRoot + FenceFactory — per-job execution-t |
| fdea8c095 | 11-27 23:18 | glm-5.3-flash | 20261127_230247_3cb75b | feat(tools): schedule_create/cron_create stamp the creator's session root i |
| 2fd306645 | 11-27 23:20 | glm-5.3-flash | 20261127_230247_3cb75b | fix(agent): union fence CheckCommand becomes session-stage-decisive (owner  |
| f68e82e9e | 11-27 23:25 | glm-5.3-flash | 20261127_215656_19c458 | docs: hierarchical implementation plan for llama-swap runtime backend |
| 9eec24651 | 11-27 23:29 | glm-5.3-flash | 20261127_230247_98f4b4 | feat(daemon): arm the scheduler's per-job execution-time fence via JobDepen |
| e2e280281 | 11-27 23:33 | glm-5.3-flash | 20261127_230247_1b8391 | fix(daemon): dedicated consent-lane telnyx client with its own consent_max_ |
| d8ed394b4 | 11-28 14:00 | glm-5.3-flash | 20261127_121856_103093 | docs(reference): regenerate gomarkdoc pages - owner-rulings wave surface (4 |
| dbe5575e5 | 11-28 14:16 | glm-5.3-flash | 20261127_215656_19c458 | feat(deps): llama-swap install + version gate via make deps (llama-swap 01/ |
| 97e7d7057 | 11-28 14:17 | glm-5.3-flash | 20261127_215656_19c458 | feat(config): llama_swap schema block with inert-absent defaults (llama-swa |
| 74ff4fd81 | 11-28 14:29 | glm-5.3-flash | 20261127_215656_19c458 | feat(llamaswap): pure YAML generator from lifecycle blocks (llama-swap 01/0 |
| 2d3451cbc | 11-28 14:30 | glm-5.3-flash | 20261127_215656_19c458 | chore(e2e): llama-swap suite path_map wiring from gate leaf (llama-swap 01  |
| c43ad8e59 | 11-28 16:05 | glm-5.3-flash | 20261127_215656_19c458 | feat(daemon): conditional llama-swap endpoint registration + atomic config  |
| b1f34634b | 11-28 16:37 | glm-5.3-flash | 20261127_215656_19c458 | feat(llm): llama-swap teardown erase route, status RunningModels, stop->unl |
| d36159566 | 11-28 16:39 | glm-5.3-flash | 20261127_215656_19c458 | feat(daemon): F-D8 classifier boot gate over llama-swap endpoint (llama-swa |
| d45849472 | 11-28 16:43 | glm-5.3-flash | 20261127_215656_19c458 | test(e2e): llama-swap branch-02 gate residuals - manifest scenarios, fake f |
| 85bf112bb | 11-28 17:13 | qwen3.8-flash | 20261127_230525_a4ce45 | feat(voice): default-on call recordings (mic+speaker), spoken-line transcri |
| cfafe453e | 11-28 17:18 | qwen3.8-flash | 20261127_230525_a4ce45 | fix(voice): widen the silence-nudge caller lookback to 2s (nudge talked ove |
| e45a19124 | 11-28 19:35 | glm-5.3-flash | 20261127_215656_19c458 | feat(llm): swap idle-TTL unload driver + dispatch-fed teardown registry; e2 |
| 68728742b | 11-28 19:37 | glm-5.3-flash | 20261127_215656_19c458 | feat(configui): llamaswap drilldown fields + workflow docs + shipped config |
| 94dae29e1 | 11-28 19:38 | glm-5.3-flash | 20261127_215656_19c458 | test(configui): llamaswap round-trip + docs presence gate; manifest path_ma |
| 9b961f2e0 | 11-28 20:01 | glm-5.3-flash | 20261127_215656_19c458 | docs(generated): refresh bus/rpc/http graphs for llama-swap wiring (llama-s |
| a49312d0f | 11-28 20:02 | glm-5.3-flash | 20261127_215656_19c458 | docs(plan): llama-swap-runtime tracking tables to COMPLETE (all leaves) |
| 1497e5ee8 | 11-28 20:02 | glm-5.3-flash | 20261127_215656_19c458 | Merge branch 'plan/llama-swap-runtime' |
| 23518bad4 | 11-28 21:20 | qwen3.8-flash | 20261127_230525_a4ce45 | fix(make): devbuild never builds the voice child AND clobbered live configs |
| 5cb9c769e | 11-28 22:14 | qwen3.8-flash | 20261128_220938_1c36b4 | docs: hierarchical spike plan tree for Haru-4B duplex-front PoC (pin-in-bet |
| ce7517413 | 11-28 22:21 | qwen3.8-flash | 20261128_220938_62cddc | docs: plan tree for voice turn-boundary fix + LLM->TTS sentence streaming ( |
| 21c13a2ac | 11-28 22:25 | qwen3.8-flash | 20261128_221355_bd3b69 | docs(plans): hierarchical tree for hosted omni-model voice leg (provider-ag |
| dbf87549e | 11-28 22:40 | glm-5.3-flash | 20261128_223833_89e759 | docs(spike): leaf 00 dispatched (IN_PROGRESS) in haru-duplex-spike tracking |
| def580c5a | 11-28 23:19 | qwen3.8-flash | 20261128_225228_21cd4f | docs(plans): voice-omni-leg tree amendment A1-A7 (qwen omni co-target, dire |
| 3fc50b895 | 11-28 23:28 | tencent/hy4-flash:free | 20261128_223400_dfff6a | feat(config): voice.caller_hot_hold_ms + keys wire |
| 5acf4a608 | 11-28 23:57 | tencent/hy4-flash:free | 20261128_223400_dfff6a | fix(voicechild): caller-hot evidence gate on barge-in-final dispatch |
| f57f122aa | 11-29 00:02 | tencent/hy4-flash:free | 20261128_223400_dfff6a | feat(voice): StreamSink + agent delta bridge + stream_reply config |
| 7ba7be553 | 11-29 00:47 | tencent/hy4-flash:free | 20261128_223400_dfff6a | feat(voice): talkloop streamed say dispatch + CT8 frame fields |
| 66514868c | 11-29 00:49 | tencent/hy4-flash:free | 20261128_223400_dfff6a | test(voice): hesitation e2e fixtures (breath vs true-stop) |
| 78f86bcd9 | 11-29 00:56 | glm-5.3-flash | 20261128_232209_e1f5f3 | docs(plans): voice-omni-leg tree amendment A8 (pre-dispatch review: said fr |
| d4862daac | 11-29 01:01 | tencent/hy4-flash:free | 20261128_223400_dfff6a | feat(voice): streaming guard pre-check + cancel drain |
| 7cd81d0f3 | 11-29 01:04 | tencent/hy4-flash:free | 20261128_223400_dfff6a | docs(voice): document voice.stream_reply in configuration reference |
| 047d70db8 | 11-29 01:31 | tencent/hy4-flash:free | 20261128_223400_dfff6a | feat(voice): stream e2e suite + sink wiring fix + cadence echo |
| 65c78a546 | 11-29 01:44 | tencent/hy4-flash:free | 20261128_223400_dfff6a | fix(voice): emit voice_play telemetry for streamed turns + regen topology |
| b8cab6512 | 11-29 02:00 | tencent/hy4-flash:free | 20261128_223400_dfff6a | merge: voice turn-boundary fix + LLM->TTS sentence streaming |

## Limits

- The `model` field records the model driving the Hermes session. A commit made by a dispatched subagent inherits the parent session's model when the subagent session has no separate model row; 15 such cases show parent model `qwen3.8-flash` or `glm-5.3-flash` matching the session model.
- Three commits have no direct message evidence (merges at 19:39 and 17:54, docs at 17:49 on 11-27); their model is inferred from the surrounding campaign session and is marked as such.
- Session ambiguity does not change the model verdict: all 40 commits that appear in more than one session have the SAME model in every candidate session (hy4 for streaming voice, qwen3.8-flash for plan trees, glm-5.3-flash for llama-swap and owner-ruling fixes).
- No git note or commit trailer records a model. Attribution is evidence-backed inference from local session telemetry, not an explicit commit signature.
