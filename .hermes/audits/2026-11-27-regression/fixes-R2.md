# RX2 fix report — RG-2 (R3-1 HIGH): M10 consent-path go-live exposure

Scope RX2 of the 2026-11-27 regression wave. Source findings:
`03-employee-sms-voice-daemon.md` R3-1 (HIGH) + R3-8 (LOW, the L17 pin).
Re-verified at HEAD `ead9ebd86` before fixing; committed on top of the
converged wave (siblings RG-1..RG-12 landed interleaved; all my commits
carry only owned paths).

## Findings → commits

| Finding | Commit | Mechanism |
|---|---|---|
| R3-1 item 1 — no unknown-sender STOP/START dedupe | `9e790e643` | Per-sender 24h dedupe on the confirmation SEND (UNKNOWN senders only) |
| R3-1 item 3 — shipped default is unlimited on the bypass lane | `c3f9b6fd1` | Fail-closed day cap: bypassed send with `maxPerDay <= 0` refused + Warn |
| R3-1 item 2 — budget shared with the chain-send lane | *disclosed, not fixed* | See "Accepted residuals" below |
| R3-8 — vacuous L17 pin | `6b55b3569` | Pin rewritten to assert the resolution contract by consequence through the real verifier |

## What changed

### 1. Unknown-sender STOP/START confirmation dedupe (`9e790e643`)

- `consentReplyDeps.StopStartThrottle` — a `voicetelnyx.NewNonceStore(24h, n)`
  mirroring the `HelpThrottle` shape, armed in `BuildContactChain`
  (`internal/daemon/contact_wiring.go`, the consent-sender construction block).
- Applies to the confirmation **SEND only**, keyed by a resolved unknown flag
  (`consentIsUnknown` = `GetByPhone` → `ErrUnknownContact`):
  - UNKNOWN senders: first confirmation in the window sends; repeats inside the
    window are silently dropped.
  - KNOWN contacts: **never** consult the throttle — the record-flag dedupe is
    untouched (repeat STOP from a set-flag contact still sends nothing).
  - HELP passes `unknown=false` (keeps its own throttle).
- The opt-out **STATE write stays unconditional** — TCPA state always lands,
  even when the courtesy send dedupes away. The no-ghost-record invariant is
  unchanged.
- Nil throttle fails OPEN (hand-built hooks keep the legacy posture; arming is
  a production-wiring choice).

**Pins** (`sms_reply_glue_m10_test.go`, end-to-end through the armed webhook):
3 STOPs from one unknown number → exactly 1 confirmation send with the opt-out
re-asserted on every leg; 3 STARTs → 1 send; known-contact repeat STOP still
dedupes via the record flag with the throttle armed; the first unknown START
after an unknown STOP inside the window still sends (shared per-sender window,
decided semantics).

### 2. Fail-closed cap on the bypass lane (`c3f9b6fd1`)

- `SendConsentReply` on a bypass-enabled client with `maxPerDay <= 0` **refuses
  before any HTTP POST** (`errors.Is`-checkable `ErrSendCapExceeded`) with one
  loud Warn naming the knob (`voice.messaging.max_messages_per_day`).
- **Smaller-diff option chosen, stated for the record: in-client refusal**, not
  a config default change. `internal/config/schema.go` is untouched — the
  shipped 0/0 defaults stay (backward compatible for normal sends); the
  production wiring already passes `cfg.Voice.Messaging.MaxMessagesPerDay`
  straight through `WithSendCaps`, so arming the knob in `meept.json5` is the
  operator's go-live step.
- Lane scoping pinned explicitly:
  - `SendSMS2` byte-identical: "0 = unlimited" stays for allowlisted sends
    (`TestM10UnlimitedDayCapSendSMS2Unchanged`) — the refusal is scoped to the
    bypass lane because that is the lane the M14 allowlist cannot bound.
  - Armed positive cap: sends normally, admits exactly that many bypassed sends
    per UTC day, refusals consume no budget
    (`TestM10BypassArmedDayCapConsumesBudget`).
  - Unlimited-cap bypass send: refused, zero POSTs, Warn present
    (`TestM10BypassUnlimitedDayCapRefused`).
- The three pre-existing M10 pins moved to the armed posture
  (`WithSendCaps(0, 200)`) — under the new rule their old fixtures would
  refuse, which IS the fix.

### 3. L17 pin rewrite (`6b55b3569`)

- Old pin re-implemented the `voice_wiring.go` resolution guard and asserted on
  its own mirror — the production guard could be deleted and the pin stayed
  green.
- New pin derives the resolved window from a real config (voice=120,
  messaging=-1) and drives the REAL verifier entrypoint
  (`voicetelnyx.VerifyWebhookSignatureWithOptions` → `maxFuture`), asserting by
  consequence: a +90s-future webhook is ACCEPTED under the resolved 120s
  window, REJECTED under the 60s default (the non-vacuity control — if the
  guard regresses to passing the negative through, `maxFuture()` maps ≤0 to the
  default and the control's posture becomes production's, turning the pin red),
  and messaging=30 rejects (positive wins).
- Only the wiring's cfg FIELD READS are mirrored; the guard's resolution is
  exercised only through the real verifier. Not extracting the guard — that
  would touch `internal/voice` wiring contract (out of RX2 ownership).

## Verification

- Gates `go test -count=1 ./internal/telnyx/ ./internal/daemon/` green at every
  commit (final combined run: both ok); gofmt clean; `make agents-check` OK;
  all 22 pre-commit checks passed per commit.
- Red-run proof for the L17 control leg: observed live during authoring (the
  control rejected the +90s timestamp whenever the resolved window was not
  120s) — the discriminator fires.
- Post-commit targeted runs: all 10 M10/L17/reply-glue pins PASS on the
  committed tree (`--- PASS` per test enumerated in the run output).

## Go-live restatement (M10 consent path posture after RX2)

Before RX2, an attacker-shaped STOP/START storm from unlisted numbers minted
one billed confirmation per inbound text, and the shipped config armed no cap
on the lane that the allowlist cannot bound. After RX2:

1. **Per-sender confirmation budget:** an unknown number can extract at most
   ONE STOP-or-START confirmation per 24h window (shared window across
   STOP/START); known contacts remain bounded by the record flag; HELP keeps
   its 24h throttle. TCPA opt-out state writes are never throttled — compliance
   state always lands.
2. **Bypass lane is cap-gated:** consent confirmations cannot leave the daemon
   at all until the operator sets `voice.messaging.max_messages_per_day > 0`;
   with it armed, daily bypassed volume is hard-bounded by that cap (durable
   counter honored when wired). Normal `SendSMS2` behavior is unchanged.
3. **Remaining bounded exposure (disclosed, accepted):** the consent lane still
   SHARES the client's cap budget with the contact-chain send lane
   (`contact_wiring.go` builds one client for both, R3-1 item 2) — a
   confirmation burst can delay/starve chain sends on the same client until the
   day cap resets. Fixing that needs either a second client (separate budget)
   or a lane-prioritized cap; deferred as an operator-visible cost risk, not a
   correctness hole. Also still true (pre-existing, accepted at review): HELP
   auto-replies go to opted-out contacts, and unknown-number opt-out state is
   not persisted (no ghost row).
4. **Operator go-live checklist:** set `voice.messaging.max_messages_per_day`
   to a positive value (and ideally `max_messages_per_call`) in `meept.json5`
   before enabling inbound; the construction-time warning still fires on the
   unset posture.

## Doc note (needed doc lines — owner of docs/workflows/sms.md to land)

`docs/workflows/sms.md` (read-only for RX2) needs these updates in the
"Consent semantics" section:

- STOP/START confirmations from UNKNOWN numbers are deduped one per sender per
  24h (send only; the opt-out state write is unconditional); known contacts
  keep the record-flag dedupe.
- The consent-reply bypass lane REQUIRES `voice.messaging.max_messages_per_day`
  > 0: with the shipped 0 (unlimited) default, `SendConsentReply` refuses with
  a Warn ("bypass lane requires an armed per-day cap") — set the knob to arm
  TCPA-exception egress. Normal sends keep 0 = unlimited.
- The known-gaps line can gain: "consent confirmations share the client's cap
  budget with contact-chain sends" (disclosed residual).

## Disclosure ledger

- Not run: full `make test` sweep (shared-tree discipline; per-package gates +
  the 22 pre-commit checks only). Not run: the `telnyx-sms` hermetic e2e suite
  (out of RX2 scope; unit pins cover the changed seams).
- The dedupe window uses the wall clock (`NonceStore` has no injectable clock);
  pins prove the fresh-deny half of the window, same shape as the HELP
  throttle pin. TTL rollover is pinned upstream in `internal/voice/telnyx`.
- `consentIsUnknown` adds one contacts.db read per STOP/START leg (single
  handle, 5s busy timeout, 3s leg budget) — cost bounded by the existing
  per-leg timeout posture; not measured under load.
