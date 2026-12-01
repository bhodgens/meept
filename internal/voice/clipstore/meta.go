package clipstore

import "time"

// Meta is the JSON sidecar stored at <clipKey>.json per Contract C2:
//
//	{key, text, vendor, model, voice, sample_rate, bytes, created_at}
//
// The json field names are byte-exact — the child (leaf 03) writes and
// both daemon and child (leaves 02/04) read these files; the bytes field
// is the cache-hit validation length, sample_rate the vendor's native
// output rate (24000 for qwen3; the playback path resamples from it).
type Meta struct {
	Key        string    `json:"key"`
	Text       string    `json:"text"`
	Vendor     string    `json:"vendor"`
	Model      string    `json:"model"`
	Voice      string    `json:"voice"`
	SampleRate int       `json:"sample_rate"`
	Bytes      int64     `json:"bytes"`
	CreatedAt  time.Time `json:"created_at"`

	// Class is the lifecycle class (Contract CP1). Both fields are
	// ADDITIVE and omitempty: a clip written before this tree has no
	// class in its sidecar and reads as ClassKeyed via EffectiveClass,
	// so there is no migration and no key change (class is metadata
	// only — ClipKey never takes it).
	Class string `json:"class,omitempty"`
	// Ref is the employee id or call id that produced the clip
	// (telemetry only — never a key component, never a policy input).
	Ref string `json:"ref,omitempty"`
}

// Lifecycle classes for Meta.Class (Contract CP1). ClassPersistent is
// never swept; ClassKeyed is LRU-bounded by SweepPolicy.MaxKeyed;
// ClassEphemeral is TTL-bounded by SweepPolicy.EphemeralTTL.
const (
	ClassPersistent = "persistent" // agent identity / pickup lines; NEVER swept
	ClassKeyed      = "keyed"      // personalized repeats ("hey {name}"); LRU-bounded
	ClassEphemeral  = "ephemeral"  // campaign / one-call openings; TTL-bounded
)

// EffectiveClass resolves the class a sweeper acts on. An empty class
// ("written before this tree") and any unrecognized value resolve to
// ClassKeyed: a clip is never immortal by accident, and an unknown
// class is treated as the bounded repeat default rather than
// persistent.
func (m Meta) EffectiveClass() string {
	switch m.Class {
	case ClassPersistent, ClassKeyed, ClassEphemeral:
		return m.Class
	default:
		return ClassKeyed
	}
}
