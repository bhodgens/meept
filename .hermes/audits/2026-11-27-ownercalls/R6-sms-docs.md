# R6 — docs: sms.md consent-lane behaviors (RX2) + glue header fix

One docs commit on top of `6b55b3569`. Owned paths only:
`docs/workflows/sms.md`, `internal/daemon/sms_reply_glue.go` (comment block only).

## What landed

`docs/workflows/sms.md`:

- `max_messages_per_day` bullet (egress-gates section): notes the RX2
  exception — the consent-reply bypass lane requires a POSITIVE value;
  with the shipped 0 default the lane refuses outright.
- "Consent semantics" STOP/START section (~:111-135) updated:
  - fail-closed bypass-lane cap: `SendConsentReply` refuses with
    `errors.Is`-checkable `ErrSendCapExceeded` + a Warn naming the knob
    before any HTTP POST when `max_messages_per_day <= 0`; arming the
    knob admits exactly that many bypassed sends per UTC day (refusals
    consume no budget); normal `SendSMS2` keeps 0 = unlimited.
  - unknown-sender 24h dedupe: one confirmation per sender per 24h
    (send only, shared STOP/START window); opt-out state write stays
    unconditional; known contacts keep the record-flag dedupe and never
    consult the throttle; HELP keeps its own 24h throttle.
  - known-gaps line gains the disclosed residual: consent confirmations
    share the client's cap budget with contact-chain sends
    (`contact_wiring.go` builds one client for both).

`internal/daemon/sms_reply_glue.go` header comment (:37-52): the old
text stopped at "the caps and every other egress gate still run" —
stale after `c3f9b6fd1`. Now also states the fail-closed refusal
(`maxPerDay <= 0` → `ErrSendCapExceeded`, go-live = arming the knob)
and the StopStartThrottle unknown-sender dedupe. Code untouched.

## Not landed (verified absent at HEAD)

- `consent_max_per_day` knob: no such key in `internal/config/schema.go`
  or anywhere in the tree; HEAD (`6b55b3569`) carries all three RX2
  commits but no Task-2a knob commit. Documented the armed-cap
  requirement per instructions.

## Verification

- `gofmt -l internal/daemon/sms_reply_glue.go` clean; `go vet
  ./internal/daemon/` silent; `make agents-check` OK.
- Doc lines cross-checked against RX2's report
  `.hermes/audits/2026-11-27-regression/fixes-R2.md` ("needed doc lines"
  section) and the code seams (`sms_reply_glue.go:315`,
  `contact_wiring.go:305`, `messaging.go:585-588`).
- Note: a sibling subagent modified `sms_reply_glue.go` concurrently;
  final comment block read back and verified coherent before commit.
