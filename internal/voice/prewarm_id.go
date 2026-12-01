package voice

import "github.com/bhodgens/meept/internal/voiceframe"

// PrewarmCallIDPrefix is the reserved call-id prefix of the child prewarm
// render lane (plan 20261130-voice-opening-prewarm, Contract CP6).
//
// The SOURCE OF TRUTH is voiceframe.PrewarmCallIDPrefix: the constant is
// stdlib-only and shared by both sides of the text socket. This re-export
// is what daemon callers and the e2e suite address (voice.PrewarmCallIDPrefix);
// voicechild imports the voiceframe constant DIRECTLY and must not import
// this package.
const PrewarmCallIDPrefix = voiceframe.PrewarmCallIDPrefix
