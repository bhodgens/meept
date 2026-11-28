package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/contact"
	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/telnyx"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/voice"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/pkg/security"
)

// consentHelpWindow is the per-contact HELP auto-reply throttle window
// (master §7: one HELP reply per contact per 24h — NonceStore ttl reuse,
// CheckFresh == send). consentHelpMax bounds the in-memory window.
const (
	consentHelpWindow = 24 * time.Hour
	consentHelpMax    = 10000
	// consentPendingTTL bounds a pending #132 confirmation: Resolve
	// drops older entries (lazy expiry in sms.PendingConfirms).
	consentPendingTTL = 30 * time.Minute
)

// ContactChainWiring assembles the employee contact chain (leaf 02 T4):
// the contact Store, the ChainRunner over the four channel adapters, and
// the string-shaped seam the contact tool consumes. Built by
// BuildContactChain (components.go, voice Start closure) once the voice
// wiring exists; a nil result (contact disabled, store unopenable)
// leaves the contact tool unregistered - the feature is opt-in, never a
// boot failure.
type ContactChainWiring struct {
	Store  *contact.SQLiteStore
	Runner *contact.ChainRunner

	// SMSConfirms (leaf 04/02): the pending-confirmation registry the
	// armed consent hook consumes on YES. #132's dispatch tree
	// REGISTERs here (Register(ref, to, text)) before asking a contact
	// to confirm; the inbound YES reply resolves + acks it on
	// sms.StateTopic. Nil when the sms channel never armed (messaging
	// disabled / client failure) — dispatch treats nil as "no ack lane".
	// ContactPermissionChecker is the narrow seam the out-of-allowlist
	// gate needs. *security.PermissionChecker satisfies it; nil = no
	// checker wired (the in-allowlist path stays byte-identical).
	ContactPermissionChecker interface {
		CheckPermission(action string, details map[string]string) security.CheckResult
	}

	// SecurityNotify is the configured operator notification channel
	// (nil = log only). Used to surface the deferred HITL confirmation
	// omission without changing this runner's text contract.
	SecurityNotify func(message, source string)

	// allowedNumbers holds the outbound dial allowlist used by targetAllowed.
	// Set by BuildContactChain from cfg.Voice.AllowedNumbers; nil = fail closed.
	allowedNumbers []string

	SMSConfirms *sms.PendingConfirms
}

// Run implements builtin.ContactChainRunner (the string-shaped seam:
// resolve -> chain -> rendered lowercase report, one line per attempt).
// Kept as the context-free shim for the plain seam contract: it caps the
// chain at 10 minutes internally (the historical behavior — the chain
// takes no caller ctx on this path).
func (w *ContactChainWiring) Run(person, message string, channels []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), contactChainBudget)
	defer cancel()
	return w.run(ctx, person, message, channels)
}

// RunCtx is the ctx-aware optional capability (A6-12): the contact tool
// prefers it via type assertion so the CALLER's context (turn
// cancellation, shutdown) bounds the chain, with the same 10-minute
// budget cap layered on top (context.WithTimeout over the caller ctx —
// the caller's deadline wins when it is earlier, cancellation propagates
// mid-chain, and an already-cancelled ctx stops the chain before the
// first channel attempt). ChainRunner internals honor ctx between
// channels (the ctx.Err() pre-check), during hop delays (sleepCtx), and
// per-attempt (each ChannelAttempt.Attempt takes ctx), so cancellation
// takes effect within one hop of the boundary.
func (w *ContactChainWiring) RunCtx(ctx context.Context, person, message string, channels []string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, contactChainBudget)
	defer cancel()
	return w.run(ctx, person, message, channels)
}

// contactChainBudget is the Run/RunCtx wall-clock cap for one chain run.
const contactChainBudget = 10 * time.Minute

// run is the shared body: it NEVER mints its own background context —
// the caller (Run / RunCtx) owns the ctx and its cancel.
func (w *ContactChainWiring) run(ctx context.Context, person, message string, channels []string) string {
	if w == nil || w.Store == nil || w.Runner == nil {
		return "contact: contact chain is not wired (contact feature disabled)"
	}
	rec, err := w.Store.Resolve(ctx, person)
	if err != nil {
		return fmt.Sprintf("contact: unknown contact %q (no record by id, phone, or signal uuid)", person)
	}
	// Issue #165 / #2: an out-of-allowlist target needs human confirmation
	// through the dedicated RiskHigh action. In-allowlist targets take the
	// unchanged path below (no checker call, no new log line).
	if w.ContactPermissionChecker != nil && !w.targetAllowed(&rec) {
		result := w.ContactPermissionChecker.CheckPermission(security.ContactOutOfAllowlistAction, map[string]string{
			"contact_id": rec.ID,
			"target":     rec.Phone,
			"tool_name":  "contact",
		})
		if result.NeedsConfirm {
			// Decision 3: HITL pause is deferred. Surface the omission
			// through the configured operator channel (channel A) so a
			// refused contact is never silent. The runner text stays the
			// same: the agent still sees the refusal.
			if w.SecurityNotify != nil {
				w.SecurityNotify(
					"SECURITY: contact to "+rec.Phone+" is outside voice.allowed_numbers and needs human confirmation; interactive HITL pause is not wired in the contact chain runner. Add the number to voice.allowed_numbers or implement the relay wait.",
					"contact:out_of_allowlist:"+rec.ID)
			}
			return fmt.Sprintf("contact: target %q is outside voice.allowed_numbers and needs human confirmation before any channel is attempted", rec.Phone)
		}
		if !result.Allowed {
			return fmt.Sprintf("contact: target %q refused by permission gate (%s)", rec.Phone, result.Reason)
		}
	}
	override := normalizeChannelOverride(channels)
	report := w.Runner.Run(ctx, rec, message, override)
	return renderChainReport(person, report)
}

// SetAllowedNumbersForTest arms the outbound allowlist for hermetic seam tests.
// Nil-safe per repo setter rule. Production wiring sets this in BuildContactChain.
func (w *ContactChainWiring) SetAllowedNumbersForTest(numbers []string) {
	if w == nil {
		return
	}
	w.allowedNumbers = append([]string(nil), numbers...)
}

// AllowedTargetForTest is the hermetic seam for the allowlist predicate.
// Production callers go through Run; tests pin the normalization here.
func (w *ContactChainWiring) AllowedTargetForTest(target string) bool {
	return w != nil && w.targetAllowed(&contact.Record{Phone: target})
}

// targetAllowed reports whether the contact's phone is in the configured
// outbound dial allowlist. It mirrors internal/voice/dial.go's NormalizeE164
// comparison without importing voice here (same package is already an
// import of contact_wiring.go; NormalizeE164 is exported there).
func (w *ContactChainWiring) targetAllowed(rec *contact.Record) bool {
	if w == nil || rec == nil {
		return false
	}
	target := voice.NormalizeE164(rec.Phone)
	for _, n := range w.allowedNumbers {
		if voice.NormalizeE164(n) == target {
			return true
		}
	}
	return false
}

// normalizeChannelOverride maps the tool's string list onto C1
// channels, dropping unknown names (fail-soft: an unknown channel name
// narrows the override rather than failing the run).
func normalizeChannelOverride(channels []string) []contact.Channel {
	if len(channels) == 0 {
		return nil
	}
	out := make([]contact.Channel, 0, len(channels))
	for _, c := range channels {
		trimmed := contact.Channel(strings.TrimSpace(c))
		switch trimmed {
		case contact.ChannelTelnyxVoice, contact.ChannelSignalVoice,
			contact.ChannelSignalMsg, contact.ChannelTelnyxSMS:
			out = append(out, trimmed)
		}
	}
	return out
}

// renderChainReport renders the ChainReport as lowercase per-channel
// outcome lines (C6; the UI convention). Attempts render in run order.
func renderChainReport(person string, rep contact.ChainReport) string {
	var b strings.Builder
	for _, att := range rep.Attempts {
		line := fmt.Sprintf("%s: %s", att.Channel, att.Outcome)
		if att.Err != "" && att.Outcome != string(voice.OutcomeAnswered) {
			// Non-terminal outcomes carry their err for honest reporting
			// but the line stays lowercase and short.
			line += fmt.Sprintf(" (%s)", att.Err)
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	if len(rep.Attempts) == 0 {
		fmt.Fprintf(&b, "contact: no channels attempted for %s\n", person)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// BuildContactChain assembles the chain from the voice wiring's live
// parts. Called from the voice Start closure (components.go) after
// WireVoice returns: w.Outcomes (armed by the release hook) and
// w.Signal (the signal leg, nil when disabled) are both live. Fail-soft:
// an error degrades the contact feature (nil wiring, logged reason),
// never the boot.
func BuildContactChain(cfg *config.Config, w *VoiceWiring, ledger effects.Ledger, audit *auditlog.Store, broker brokerValue, log *slog.Logger) (*ContactChainWiring, error) {
	if w == nil || w.outcomes == nil {
		return nil, fmt.Errorf("contact wiring: voice wiring or outcome collector missing")
	}
	baseDir := config.MeeptPath("contact")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("contact wiring: store dir: %w", err)
	}
	store, err := contact.NewStore(filepath.Join(baseDir, "contacts.db"))
	if err != nil {
		return nil, fmt.Errorf("contact wiring: store: %w", err)
	}

	// telnyx_sms client + consent glue (leaf 04/02 hoist): the leaf-12
	// attempt (broker key; disabled config = DisabledSMSAttempt refuses
	// before any HTTP). Leaf 02-send-leg/02: the attempt sends through
	// SendSMS2 with a per-message webhook_url derived from
	// [voice.messaging].webhook_base_url — exactly the path
	// internal/comm/http registers the messaging webhook on. Empty base
	// -> empty WebhookURL -> the body key is omitted and Telnyx's
	// account-level webhook applies (D3: disabled-default posture stays
	// byte-identical). Leaf 04/02 hoists the construction out of the
	// attempts closure: the SAME client doubles as the consent hook's
	// DIRECT sender (the TCPA courtesy-confirmation path that bypasses
	// the D5 opt-out consult — sms_reply_glue.go), so one key
	// resolution, one client per enabled messaging block.
	var smsClient *telnyx.Client
	var smsConfirms *sms.PendingConfirms
	if cfg.Voice.Messaging.Enabled {
		apiKey := ""
		if broker != nil {
			if v, err := broker("telnyx_api_key"); err == nil {
				apiKey = v
			}
		}
		client, cerr := telnyx.NewClient(telnyxBaseURL(),
			telnyx.WithAPIKey(apiKey),
			telnyx.WithProfileID(cfg.Voice.Messaging.ProfileID),
			telnyx.WithFromNumber(cfg.Voice.Messaging.FromNumber),
			// Issue #165: arm the outbound egress gates from the operator's
			// messaging block. Empty allowlist / zero caps keep the legacy
			// all/unlimited posture and emit the construction warning.
			telnyx.WithAllowedNumbers(cfg.Voice.Messaging.AllowedNumbers),
			telnyx.WithSendCaps(cfg.Voice.Messaging.MaxMessagesPerCall, cfg.Voice.Messaging.MaxMessagesPerDay),
			// Issue #165 follow-up: share the daemon's durable day counter
			// with the dialer so the per-day SMS cap survives a restart.
			// Nil (no capped config) keeps the in-process fallback.
			telnyx.WithDailySendCounter(w.dailyCounter),
			// M10: this same client doubles as the consent hook's DIRECT
			// sender (sms_reply_glue.go). TCPA STOP/START/HELP
			// confirmations go to arbitrary inbound senders the operator
			// cannot pre-list, so the recipient-allowlist gate must be
			// skippable for that path: WithConsentReplyBypass exempts ONLY
			// SendConsentReply from the allowlist (caps and every other
			// gate unchanged; each bypassed send logs a Warn).
			telnyx.WithConsentReplyBypass())
		if cerr != nil {
			log.Warn("contact wiring: telnyx messaging client failed; sms channel skipped", "error", cerr)
		} else {
			smsClient = client
			smsConfirms = sms.NewPendingConfirms(nil, consentPendingTTL)
			// Consent reply glue (leaf 04/02): build the production
			// ReplyHook over the chain's live parts (ONE contacts.db
			// handle, the hoisted sender client, the wiring's bus) and
			// late-arm it through the slot the armed OnInbound closure
			// reads per event — same D6 timing as setSMSAttempt: the
			// chain is built AFTER WireVoice returns. Empty StopReply
			// falls back to the sms-pkg wording defaults; empty
			// HelpReply keeps HELP silent (the hook's own guards).
			// Arming is INDEPENDENT of inbound_enabled at the hook
			// level: the webhook seam itself only fires when armed
			// (voice_wiring.go §6), so a hook built for an enabled
			// messaging block is inert until the D3 switch opens.
			w.setConsentReplyHook(newConsentReplyHook(consentReplyDeps{
				Contacts:     store,
				Sender:       client,
				Bus:          w.bus,
				HelpThrottle: voicetelnyx.NewNonceStore(consentHelpWindow, consentHelpMax),
				// R3-1 fix (bughunt 2026-11-27): the same 24h NonceStore
				// shape bounds the UNKNOWN-sender STOP/START confirmation
				// to one per sender per window — an unlisted-number STOP
				// storm each minted a billed confirmation before this.
				// KNOWN contacts keep the record-flag dedupe; the TCPA
				// state write stays unconditional either way.
				StopStartThrottle: voicetelnyx.NewNonceStore(consentHelpWindow, consentHelpMax),
				Confirms:          smsConfirms,
				StopReply:         cfg.Voice.Messaging.StopReply,
				HelpReply:         cfg.Voice.Messaging.HelpReply,
				Logger:            log,
			}))
			log.Info("contact wiring: consent reply hook armed",
				"inbound_enabled", cfg.Voice.Messaging.InboundEnabled)
		}
	}

	attempts := func(store *contact.SQLiteStore) map[contact.Channel]contact.ChannelAttempt {
		m := make(map[contact.Channel]contact.ChannelAttempt, 4)
		// telnyx_voice: the EXISTING dial path (dialForTool, gated by
		// allowlist + effects ledger as today) + the outcome collector
		// fed from the release hook.
		if dial := w.dialForTool(); dial != nil {
			m[contact.ChannelTelnyxVoice] = voice.NewTelnyxVoiceAttempt(dial, w.outcomes.Lookup)
		}
		// signal_voice + signal_msg: the Signal leg (nil when disabled).
		if w.Signal != nil && w.Signal.Leg != nil {
			leg := w.Signal.Leg
			// Leaf 03 (tree 20261110-voice-callleg): the voice
			// attempt places through the CallLeg contract —
			// voice.NewSignalAdapter(leg), constructed HERE at
			// the single leg-construction site (signal_wiring.go
			// arms the leg; this is its only production caller).
			// The adapter calls THROUGH the same leg: identical
			// gates, identical effect keys. Its Events() lane is
			// intentionally unconsumed by the chain today
			// (terminal classification still rides w.outcomes).
			m[contact.ChannelSignalVoice] = leg.VoiceAttempt(voice.NewSignalAdapter(leg), w.outcomes.Lookup)
			m[contact.ChannelSignalMsg] = leg.MessageAttempt()
		}
		// telnyx_sms: the attempt over the hoisted client (nil client —
		// messaging disabled or client construction failure — leaves
		// the channel unregistered, the historical degraded posture).
		if smsClient != nil {
			var webhookURL string
			if base := strings.TrimRight(cfg.Voice.Messaging.WebhookBaseURL, "/"); base != "" {
				webhookURL = base + "/api/v1/voice/messaging/webhook"
			}
			att := telnyx.NewSMSAttempt(smsClient, telnyx.SMSAttemptConfig{
				FromNumber:  cfg.Voice.Messaging.FromNumber,
				ProfileID:   cfg.Voice.Messaging.ProfileID,
				WaitSeconds: cfg.Voice.Messaging.DLRWaitSeconds,
				WebhookURL:  webhookURL,
			}, log)
			// D6 late-arming (leaf 03/02): the chain is built AFTER
			// WireVoice, so hand the live DLR pending-map owner to
			// the armed messaging OnFinalized seam through the slot
			// the closure reads per event.
			w.setSMSAttempt(att)
			m[contact.ChannelTelnyxSMS] = att
		}
		return m
	}

	delay := time.Duration(cfg.Contact.HopDelayMS) * time.Millisecond
	delays := map[contact.Channel]time.Duration{
		contact.ChannelTelnyxVoice: delay,
		contact.ChannelSignalVoice: delay,
		contact.ChannelSignalMsg:   delay,
	}
	runner := contact.NewChainRunner(attempts(store), delays)
	if ledger != nil || audit != nil {
		runner = runner.WithSinks(contact.ChainSinks{Effects: ledger, Audit: audit})
	}
	return &ContactChainWiring{
		Store:          store,
		Runner:         runner,
		SMSConfirms:    smsConfirms,
		allowedNumbers: cfg.Voice.AllowedNumbers,
	}, nil
}

// Close releases the contacts store (daemon Stop path).
func (w *ContactChainWiring) Close() {
	if w != nil && w.Store != nil {
		_ = w.Store.Close()
	}
}

// brokerValue is the narrow secrets seam (the components SecretBroker's
// Value method shape); the concrete *secrets.Broker satisfies it.
type brokerValue func(key string) (string, error)

// Compile-time pins: the wiring satisfies the tool seam; the landed
// adapters satisfy the chain seam (leaf 11a/11b/12 surfaces).
var (
	_ builtin.ContactChainRunner    = (*ContactChainWiring)(nil)
	_ builtin.ContactCtxChainRunner = (*ContactChainWiring)(nil)
	_ contact.ChannelAttempt        = (*telnyx.SMSAttempt)(nil)
)
