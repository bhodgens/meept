package voiceframe

// PrewarmCallIDPrefix is the reserved call-id prefix of the child prewarm
// render lane (plan 20261130-voice-opening-prewarm, Contract CP6). It is
// the SOURCE OF TRUTH for the reserved prewarm call id, shared by both
// sides of the text socket: the daemon composes "prewarm:<employee>" on a
// clip_render it fires before a call exists, and the child recognises the
// prefix on the same frame and renders into the clip store with NO live
// call pipeline. internal/voice re-exports it as voice.PrewarmCallIDPrefix
// for daemon callers; this package stays stdlib-only, so importing it
// never drags one side's world into the other.
//
// The id is additive C1 usage: no new frame event and no change to the
// byte-exact frame keys. A call id that does not carry the prefix keeps
// today's semantics exactly (a live call, or a silent no-op for an unknown
// call), so an old child degrades by never answering clip_ready.
const PrewarmCallIDPrefix = "prewarm:"
