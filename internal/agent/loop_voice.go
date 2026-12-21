package agent

// SetVoiceDeltaSink installs the OPTIONAL per-turn assistant-TEXT delta
// collector used by the daemon voice lane (branch 02 CT6). Passing nil CLEARS
// the sink — the daemon clears it after RunOnce so cached per-session clones
// never leak a sink into a later turn or another session. The callback is
// invoked from the LLM streaming callback goroutine; it must be fast and
// non-blocking (the StreamSink.OnDelta it is wired to is). Nil-receiver safe.
//
// FINAL-REPLY-ONLY GATE (bughunt 2026-11-29 V1, regression-fixed V2): the
// sink receives deltas from ONE reply generation only — the one producing
// the authoritative reply. Each iteration's deltas are buffered; a tool-call
// iteration discards its buffer; a final text iteration commits it as ONE
// batch after the stream completes (NO token-level streaming — the tool-call
// decision is only knowable after the full response). Guard rewrites are a
// NEW reply generation and RE-ARM the latch/buffer through voiceDeltaRearm,
// so the corrected reply's clean deltas reach the sink exactly once.
func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.voiceDeltaSink = fn
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
}

// voiceDeltaBeginIteration starts a fresh buffered capture for one reasoning
// iteration: it discards any prior unflushed buffer, retracting anything a
// prior iteration's H14c early flush already streamed (the same retraction
// the tool-call branch's discard performs — iteration boundaries are
// redundant with it but must never leave a streamed prefix from a dead
// generation sitting in the sink). Called at the top of every iteration in
// reasoningCycle.
func (l *AgentLoop) voiceDeltaBeginIteration() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.voiceDeltaStreamed == "" {
		// Nothing streamed for the prior generation: the plain reset is
		// byte-identical to the pre-H14c posture.
		l.voiceDeltaBuf.Reset()
		l.mu.Unlock()
		return
	}
	streamed := l.voiceDeltaStreamed
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
}

// voiceDeltaDiscard drops the buffered deltas of an iteration that did NOT
// produce the authoritative reply (a tool-call iteration). The buffer stays
// empty for the next iteration, and any H14c mid-stream early flush the
// iteration already sent to the sink is RETRACTED through the same control
// channel (the adapter's clear/gen machinery retires the aired audio — the
// planning chatter must never stay in the daemon's StreamSink while the
// real answer streams). Called from the reasoning goroutine.
func (l *AgentLoop) voiceDeltaDiscard() {
	if l == nil {
		return
	}
	var retract string
	l.mu.Lock()
	if streamed := l.voiceDeltaStreamed; streamed != "" {
		retract = voiceDeltaRetractPrefix(streamed)
	}
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	if retract != "" {
		l.mu.RLock()
		fn := l.voiceDeltaSink
		l.mu.RUnlock()
		l.invokeVoiceDeltaSink(fn, retract)
	}
}

// voiceDeltaRetractIfStreamed is the C1 (bughunt 2026-12-04) kill-path
// helper: every path that kills a non-authoritative reply generation MUST
// emit the H14c control-edge retraction of whatever its mid-stream early
// flush already aired — BEFORE its ledger is cleared. The labelled-guard
// early returns in reasoningCycle (budget-exhausted unbacked-claims and
// announced-action labelled deliveries) bypass voiceDeltaCommit, and
// voiceDeltaRearm's rewrite path used to clear the ledger citing a
// "commit's retraction" those returns never performed — a killed
// generation left its aired prefix live in the daemon's StreamSink with no
// retraction delta (the exactly-once contract's double-speak window).
// Callers keep their labelled byte-exact reply text UNCHANGED: this only
// retires the already-streamed prefix through the sink, then resets the
// ledger so the follow-up rearm/rewrite cannot double-retract it (the same
// one-writer discipline as voiceDeltaDiscard). No-op when nothing streamed
// or no sink is armed (chat lanes stay byte-identical).
func (l *AgentLoop) voiceDeltaRetractIfStreamed() {
	l.mu.RLock()
	streamed := l.voiceDeltaStreamed
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	if streamed == "" || fn == nil {
		return
	}
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
	l.mu.Lock()
	// Clear the ledger ONLY if nothing re-streamed while the retraction
	// was in flight (the sink callback runs on this goroutine, but a
	// concurrent forwarder could have flushed a new first sentence after
	// our snapshot); that newer prefix belongs to a live generation.
	if l.voiceDeltaStreamed == streamed {
		l.voiceDeltaStreamed = ""
		l.voiceDeltaFlushed = false
	}
	l.mu.Unlock()
}

// voiceDeltaRearm clears the one-flush-per-reply-generation latch and the
// scratch buffer for a NEW reply generation. It is called at the START of
// RunVoiceSpokenRewriteRetry, before the rewrite re-enters reasoningCycle:
// without it the already-consumed latch silently discards the corrected
// reply's deltas (regression A, 91585cde6). The daemon's SetVoiceDeltaSink
// call at turn start is the other arming point; re-arming mid-turn is safe
// because the rewrite is the ONLY path that continues a completed turn.
func (l *AgentLoop) voiceDeltaRearm() {
	if l == nil {
		return
	}
	// C1 (bughunt 2026-12-04): a rearm invoked after a kill path that
	// BYPASSED voiceDeltaCommit (the labelled-guard early returns) must
	// not silently drop the prior generation's streamed-prefix ledger
	// citing a retraction that never ran. Emit the control-edge retraction
	// of the aired prefix here when the ledger still holds one; when the
	// commit already retracted, this is a no-op (voiceDeltaCommit cleared
	// the ledger after sending its own retraction). Never a longer blind
	// timeout, never a weakened assertion: the prefix text rides the
	// retraction frame byte-identically.
	l.voiceDeltaRetractIfStreamed()
	l.mu.Lock()
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
}

// voiceDeltaCommit commits the buffered REMAINDER deltas of the
// AUTHORITATIVE final text iteration into the sink after the stream
// completes. The FIRST COMPLETE SENTENCE already streamed mid-generation
// through the forwarder's early flush (H14c). If reply trips the SPOKEN
// guard, the machine-shaped text is discarded WITHOUT advancing the
// retraction ledger: the already-streamed prefix is RETRACTED through the
// sink (a dedicated retraction delta carrying the exact prefix text — the
// daemon adapter's clear/gen machinery retires the prefix audio before the
// rewrite speaks), the scratch resets, and the adapter's rewrite re-arms
// so the corrected reply gets its own clean flush. Called only from
// reasoningCycle's final-text return path (no tool calls, no follow-up).
func (l *AgentLoop) voiceDeltaCommit(reply string) {
	if l == nil {
		return
	}
	l.mu.RLock()
	// armed = a sink exists AND this generation still has undelivered text
	// (flushed=false) OR a mid-stream early flush already delivered the
	// first sentence (H14c: flushed=true but the remainder is pending).
	// Plain strings only: a chat lane (no sink) skips the guard scan
	// byte-identically.
	armed := l.voiceDeltaSink != nil && (!l.voiceDeltaFlushed || l.voiceDeltaStreamed != "")
	streamed := l.voiceDeltaStreamed
	l.mu.RUnlock()
	if !armed {
		// No sink (chat lane) or latch already consumed — nothing to
		// commit. Skip the spoken guard entirely so a chat turn stays
		// byte-identical (no per-reply scan).
		l.voiceDeltaDiscard()
		return
	}
	// Classify OUTSIDE the lock: SpokenReplyViolation is pure and takes no
	// loop state, and holding mu while scanning the reply is needless.
	if _, trips := SpokenReplyViolation(reply); trips {
		// Machine-shaped reply: retract anything the early flush already
		// streamed (H14c: the prefix aired mid-generation cannot be
		// un-sent, so the correction handoff must retire it through the
		// adapter's clear/gen machinery — the retraction delta names the
		// exact prefix), drop the rest WITHOUT consuming the flush latch
		// (the retraction does not count as the generation's flush), so
		// the adapter's rewrite can still flush clean text.
		if streamed != "" {
			l.invokeVoiceDeltaSink(l.voiceDeltaSink, voiceDeltaRetractPrefix(streamed))
		}
		l.mu.Lock()
		l.voiceDeltaStreamed = ""
		l.mu.Unlock()
		l.voiceDeltaDiscard()
		return
	}
	l.mu.Lock()
	if l.voiceDeltaSink == nil || (l.voiceDeltaFlushed && l.voiceDeltaStreamed == "") {
		l.voiceDeltaBuf.Reset()
		l.mu.Unlock()
		return
	}
	l.voiceDeltaFlushed = true
	text := l.voiceDeltaBuf.String()
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = "" // ledger closed: the reply is now fully delivered
	l.mu.Unlock()
	if text != "" {
		l.invokeVoiceDeltaSink(l.voiceDeltaSink, text)
	}
}

// VoiceDeltaRetractMarker is the byte prefix of a RETRACTION delta the
// voice delta sink can receive (H14c open item 2): when the spoken guard
// trips on a reply whose first sentence ALREADY streamed mid-generation,
// the loop retracts that prefix through the sink as
// VoiceDeltaRetractMarker + <streamed prefix> + "\x00". The daemon adapter
// (internal/daemon/voice_employee.go loopTurnRunner.Run) consumes the
// marker as a control edge (the rewrite's clear/gen machinery retires the
// aired prefix audio) and never feeds it to the StreamSink as speakable
// text. The NUL framing can never collide with model text (the loop's
// reasoningCycle strips NULs from completions before they reach this seam
// via the delta callback — model text is valid UTF-8 prose).
const VoiceDeltaRetractMarker = "\x00voice-retract:"

// voiceDeltaRetractPrefix wraps a retraction payload for the voice delta
// sink: the sink receives the literal prefix wrapped in the marker frame
// the daemon adapter strips before any say/StreamSink consumption. The
// marker names a RETRACTION (drop the already-streamed prefix audio via
// the clear/gen machinery), never speakable text, and the payload inside
// is byte-identical to what was streamed so the adapter can reconcile
// exactly what to retire.
func voiceDeltaRetractPrefix(streamed string) string {
	return VoiceDeltaRetractMarker + streamed + "\x00"
}

// voiceDeltaGuardSuppressed reports whether the machine-shaped spoken-guard
// shapes classify on s (the first sentence a forwarder is about to
// early-flush). Pure and lock-free; cheap on short sentence text.
func voiceDeltaGuardSuppressed(s string) bool {
	_, trips := SpokenReplyViolation(s)
	return trips
}

// voiceDeltaForwarder snapshots the sink for one reasoning iteration. The
// returned closure is nil-safe and BUFFERS deltas into per-turn scratch
// instead of forwarding them wholesale: a tool-planning iteration's chatter
// must never reach the sink. H14c (open item 2): the buffer is flushed
// MID-STREAM as soon as it holds one COMPLETE sentence of the authoritative
// reply generation — the early flush arms at the first sentence terminator,
// so the daemon's StreamSink drain registers the first-sentence boundary
// while the model is still generating and the token-level retraction
// (EventRetract) becomes genuinely mid-generation-capable. The
// tool-call decision is only knowable after the full response, so the
// flush is RETRACTABLE rather than unconditional: a tool-call iteration
// discards its buffer before any terminator can flush (V1), and a final
// text iteration that trips the SPOKEN guard at commit records the
// streamed prefix for the adapter's clear/gen retirement instead of
// dropping it (no double text). Everything after the first terminator
// stays buffered and reaches the sink as the post-commit remainder batch;
// across the two deltas the reply text passes exactly once. Reasoning and
// tool-args ride separate channels and never enter the delta callback.
func (l *AgentLoop) voiceDeltaForwarder() func(string) {
	if l == nil {
		return func(string) {}
	}
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	if fn == nil {
		return func(string) {}
	}
	return func(delta string) {
		var flushed string
		l.mu.Lock()
		l.voiceDeltaBuf.WriteString(delta)
		// H14c: early-flush the FIRST COMPLETE SENTENCE of this
		// iteration's text. The terminator set matches voice.StreamSink's
		// sentenceTerminatorIndex ('.', '!', '?', '\n') — the daemon drain
		// that consumes these deltas splits on exactly these bytes, so
		// the prefix this flushes is a whole sentence to it. Byte index
		// (terminators are single-byte ASCII) + 1 = the rune boundary the
		// sentence ends on. One flush per reply generation: after the
		// latch fires, deltas only accumulate for the final commit.
		if !l.voiceDeltaFlushed {
			if i := l.voiceDeltaSentenceIndex(); i >= 0 {
				sentence := l.voiceDeltaBuf.String()[:i+1]
				if !voiceDeltaGuardSuppressed(sentence) {
					flushed = sentence
					rest := l.voiceDeltaBuf.String()[i+1:]
					l.voiceDeltaBuf.Reset()
					l.voiceDeltaBuf.WriteString(rest)
					l.voiceDeltaFlushed = true
					l.voiceDeltaStreamed = flushed
				}
			}
		}
		l.mu.Unlock()
		if flushed != "" {
			l.invokeVoiceDeltaSink(fn, flushed)
		}
	}
}

// voiceDeltaSentenceIndex returns the byte index of the first sentence
// terminator ('.', '!', '?', '\n') in the buffered text, or -1 when no
// complete sentence is buffered yet. The set matches the voice.StreamSink
// drain terminator set exactly (voice/stream.go sentenceTerminatorIndex).
func (l *AgentLoop) voiceDeltaSentenceIndex() int {
	text := l.voiceDeltaBuf.String()
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '.', '!', '?', '\n':
			return i
		}
	}
	return -1
}

// voiceDeltaRetractStreamed retracts everything the current generation's
// early flush delivered (the control-edge delta the daemon adapter
// consumes) and resets the flush ledger so a fresh attempt can early-flush
// again. No-op when nothing streamed.
func (l *AgentLoop) voiceDeltaRetractStreamed() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.voiceDeltaStreamed == "" {
		l.mu.Unlock()
		return
	}
	streamed := l.voiceDeltaStreamed
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
}
