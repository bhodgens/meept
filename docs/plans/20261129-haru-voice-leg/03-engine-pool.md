# Haru Engine Instance Pool - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests ALREADY EXIST and are committed (internal/voicechild/
> haru_e2e_test.go e2e_haru_pool:1). Your job: make them pass. Do NOT
> delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once
> and stop.

## Meta

- **Parent:** ../master.md (Contract CH4)
- **Scope:** speech.cpp engine pool: spawn, health, lease, recycle
- **Dependencies:** 01T gate (committed); 02 (haru seam types, compile-level only)
- **Estimated Context:** ~60K
- **Concurrency Group:** B

## Goal

A process pool that makes speech.cpp's one-conversation-per-instance
limit a managed resource: Acquire returns a READY instance address,
release recycles it, dead instances respawn. This is the concurrency
mechanism that lets N agents use the Haru leg simultaneously.

## Context

- speech.cpp frozen facts: ONE conversation per process (second dial
  gets HTTP 409 conversation_in_progress); ~10.2 GB RSS per F16
  instance; serve-level --temperature flag only (0.6; default = 100%
  silence per spike); --max-seconds session cap; loopback bind only;
  binary: `speech serve <model> --host 127.0.0.1 --port N
  --add-voice me=<wav> --temperature T --max-seconds S`
- Daemon runtime lifecycle rules (MUST follow): internal/daemon/AGENTS.md
  - spawn guard: probe the port first, refuse into a served endpoint
  - pid-file ownership tokens; adopted processes are never killed
  - supervisor mode (`--supervise-parent`) for children; escape hatch
    supervise:false available
  - sweep-before-spawn ordering belongs to the daemon; the pool only
    owns its own children
- A2 placement: internal/voicechild may NOT import
  internal/voicechild/providers - so this pool lives IN providers and is
  mounted via cmd/meept-voice factory injection (the e2e tests exercise
  it through the providers package directly)

## Verified Anchors

- internal/voicechild/providers/providers.go - provider package conventions
- internal/llm/runtime*.go or internal/daemon runtime process files -
  RuntimeProcess.Start/Stop patterns (spawn guard, pid file, ownership
  token); grep `supervise-parent` for the supervisor handoff shape
- internal/voicechild/haru_e2e_test.go (committed gate) - e2e_haru_pool:1
  defines lease exclusivity behavior; the pool fake in the same file
  shows the lease surface your real pool must match
- internal/config/schema.go - VoiceHaruConfig fields (CH1) are the pool's config source

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package providers (internal/voicechild/providers/haru_engine.go):
  type HaruEngineConfig struct { ... }   // CH4 verbatim fields
  func NewHaruEnginePool(cfg HaruEngineConfig) *HaruEnginePool
  func (p *HaruEnginePool) Acquire(ctx) (addr string, release func(), err error)
  // Semantics:
  // - instance = one speech.cpp process on 127.0.0.1:(BasePort+i)
  // - READY = process alive AND WS port accepting AND (first lease after
  //   spawn) a probe dialogue completed OR /health-style TCP accept seen
  // - Acquire blocks bounded by ctx; ErrPoolExhausted (new) when all
  //   leases held; err wraps cause on spawn failure
  // - release(): marks idle; KV-recycle policy: after MaxSeconds total
  //   uptime OR on error, instance is stopped + respawned lazily on
  //   next Acquire (KV cache growth bound)
  // - stop(): shuts all owned instances (daemon-shutdown hook; the cmd
  //   wiring in 04 registers it)
  // - NO kill of non-owned pids; pid files under os.TempDir()-style
  //   meept state dir matching daemon conventions
```

### What This Leaf Consumes

- [Gate e2e_haru_pool:1] - lease exclusivity executable spec - committed
- [CH1 VoiceHaruConfig] - config source (fields only; decode lives in 01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pool core: HaruEngineConfig/Pool/Acquire/release with lease map + cond/channel tokens; e2e_haru_pool:1 GREEN (pool fake = TCP listeners; the REAL pool is behind a spawn hook the test replaces - design for that seam) | Create: internal/voicechild/providers/haru_engine.go | `go test -tags e2e ./internal/voicechild/ -run TestE2EHaruPool` | pool absent | e2e GREEN: 2 leases distinct, release->reuse | Given MaxInstances=2; When concurrent Acquire x2; Then distinct addrs; after release, reuse |
| T2 | Real spawn path: launch speech.cpp via a spawnFn seam (pool takes `spawn func(cfg) (proc, error)` in NewHaruEnginePool options); implement spawnFn with the daemon spawn-guard (port probe FIRST), pid file + ownership token, supervisor wrap | Modify: internal/voicechild/providers/haru_engine.go (+ haru_engine_proc.go) | `go build ./... && go vet ./internal/voicechild/providers/` | n/a (new) | compiles; spawn-guard unit test GREEN | Given a served port; When spawnFn; Then refused without spawning (unit test with a stub listener) |
| T3 | Health/readiness: TCP accept probe with backoff; READY gate before lease; dead-instance detection on release/Acquire -> lazy respawn | Modify: internal/voicechild/providers/haru_engine.go | `go test ./internal/voicechild/providers/ -run TestHaruEngine` (new unit file haru_engine_test.go) | n/a | unit GREEN: readiness gating + respawn | Given a killed instance; When Acquire; Then respawned + READY or ctx error |
| T4 | Recycle + stop: MaxSeconds uptime recycle on release; Pool.Stop() drains leases and stops owned instances (never foreign pids) | Modify: internal/voicechild/providers/haru_engine.go + test | `go test ./internal/voicechild/providers/ -run TestHaruEngine` | n/a | unit GREEN | Given an instance past MaxSeconds; When released; Then marked for respawn; Stop() ends all owned |
| T5 | Config plumb: constructor from VoiceHaruConfig-shaped fields (BinaryPath, ModelPath, VoiceRef, BasePort, MaxInstances, Temperature, MaxSeconds) with CH1 defaults applied for zero values | Modify: internal/voicechild/providers/haru_engine.go | `go test ./internal/voicechild/providers/ -run TestHaruEngineConfig` | n/a | unit GREEN | Given zero-valued config; When NewHaruEnginePool; Then defaults 8100/1/0.6/600 applied |

## Self-Verification Checklist

- [ ] e2e_haru_pool:1 GREEN; new unit tests GREEN
- [ ] Spawn guard: port-probe BEFORE exec (unit-pinned with a stub listener)
- [ ] Ownership: pid files + tokens; no foreign-kill path exists (grep the code: kill only after token match)
- [ ] Acquire is ctx-bounded (no unbounded block); ErrPoolExhausted defined
- [ ] No I/O under mutex (root C4): readiness probes outside the lease lock
- [ ] gofmt; go vet; gate tests untouched
- [ ] Wiring note: exported symbols have production callers OR a doc-comment naming the 04/cmd mount (grep check in report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** e2e + unit runs (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] CH4 surface verbatim; one-conversation limit enforced by lease design (no dial-sharing possible)
- [ ] Daemon lifecycle rules honored: spawn guard, pid ownership, supervisor, no foreign kill
- [ ] C4: no I/O under mutex; ctx-bounded Acquire
- [ ] Defaults match CH1 (8100/1/0.6/600); 8091 collision note respected
- [ ] Gate tests untouched

Output: APPROVED or specific gaps with file + line references.

## Notes

- The spawnFn seam is what keeps this unit-testable without a real 10 GB
  model load - do NOT let tests spawn real speech.cpp.
- Real-model smoke is OUT of scope (the daemon wiring leaf + owner run
  covers it); the pool's contract is the seam, not the binary.
- RSS math belongs in docs (06): 3-4 F16 instances max on the 64 GB box
  with the daemon resident.
