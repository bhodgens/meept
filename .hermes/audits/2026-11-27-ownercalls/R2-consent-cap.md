# R2 — Owner ruling 2a: dedicated consent-lane telnyx client with its own additive consent_max_per_day cap

Date: 2026-11-27 · Branch: main · Final commit: **e2e280281** (part b, includes the schema knob)
Base: 6b55b3569 (session start) → a1b54335a (part-b parent)

## What landed

**(a) Schema knob** (`internal/config/schema.go` + `config/meept.json5`):
- Additive `MessagingConfig.ConsentMaxPerDay` (json/toml `consent_max_per_day`).
  `DefaultConfig()` keeps it 0; 0/negative resolves to the wiring default
  `defaultConsentMaxPerDay = 20` (small, fail-closed, **never unlimited**).
- json5 comment documents the knob + local-drift line, ships `"consent_max_per_day": 20`.

**(b) Two-client wiring** (`internal/daemon/contact_wiring.go`):
- `BuildContactChain` (messaging enabled) constructs TWO telnyx clients over ONE
  `telnyx_api_key` broker resolution, via a shared `messagingOpts()` slice:
  - **CHAIN client**: `WithSendCaps(MaxMessagesPerCall, MaxMessagesPerDay)` +
    `WithDailySendCounter(w.dailyCounter)` — serves the contact channel
    `telnyx_sms` attempt; behavior byte-identical to before.
  - **CONSENT client**: `WithSendCaps(0, consentMax)` + `WithConsentReplyBypass()`,
    NO durable counter (the fixed `smsDayCounterScope` key would fuse the budgets).
    Feeds ONLY `consentReplyDeps.Sender` (SendConsentReply, sms_reply_glue.go).
- `defaultConsentMaxPerDay = 20` const with fail-closed rationale comment.
- Wiring retains both clients (`smsChainClient`/`smsConsentClient`) read through
  nil-safe `ChainClientForTest()`/`ConsentClientForTest()` (existing ForTest precedent).
- Arming log now carries `consent_max_per_day`.
- `sms_reply_glue.go` header comment + `docs/workflows/sms.md` updated: the
  shared-budget known gap is CLOSED; consent_max_per_day is the go-live knob.

## Pins (internal/daemon/contact_two_client_pins_test.go — all through the REAL BuildContactChain)

1. `TestTwoClientConstructionChainAndConsentAreDistinct` — two-client construction
   assert: distinct objects; bypass delivers out-of-allowlist on the consent client
   ONLY (its plain `SendSMS2` still refuses `ErrRecipientNotAllowed`).
2. `TestTwoClientCapConsumptionIndependentBudgets` — cap-consumption pin: consent
   sends exhaust the CONSENT budget (cap 3) while the chain budget is untouched.
3. `TestTwoClientConsentCapExhaustRefusesFailsClosed` — cap 2: third send refuses
   `ErrSendCapExceeded` before any HTTP POST (c3f9b6fd1 posture, now on the
   dedicated client's own small budget); refused send POSTs nothing.
4. `TestTwoClientDefaultConsentCapIsSmallFailsClosed` — unset knob resolves to 20;
   the 21st send refuses (never unlimited).
5. `TestTwoClientStopStateWriteSurvivesCapExhaustion` — cap 1: the second STOP's
   confirmation send refuses (hook error surfaces) but the durable opt-out STATE
   write still lands (state never consults the cap).

## Verification

- `go test -count=1 ./internal/telnyx/` → ok (4.2s)
- `go test -count=1 ./internal/daemon/` → ok (47.0s)
- gofmt clean; go vet clean (pre-existing `employee_service_adapter.go` break from a
  sibling lane's WIP ignored — not my paths, committed fixed by 9eec24651).
- Pre-commit hook suite (22 gates) green on the final commit.

## Shared-tree incidents (documented, not repaired — no history rewrites)

- Part (a)'s commit (8be118e1a) initially swept a sibling's staged scheduler files
  (shared index race); soft-reset and recommitted owned-paths-only.
- A later sibling's commit (d8421692b) swept my staged part-a files in turn, and
  subsequent resets dropped them from main entirely. Part (b)'s commit therefore
  carries BOTH concerns atomically (schema knob + wiring + pins) — the tree
  builds at every point on main.
- All index races were resolved by waiting on `.git/index.lock` and
  `git restore --staged <sibling paths>`; never stash, never `--no-verify`.

## Owned paths touched

`internal/daemon/contact_wiring.go`, `internal/daemon/contact_two_client_pins_test.go` (new),
`internal/daemon/sms_reply_glue.go` (comment only), `internal/config/schema.go`,
`config/meept.json5`, `docs/workflows/sms.md`. Nothing outside ownership was edited.
