package llm

// WithFrozenPrompt marks the request's message list as a FROZEN snapshot:
// the context firewall must not reduce, rewrite, or chunk it. The only
// transform that still applies is the window-independent oversized-system
// bound (safety) inside processMessages. Default is false — callers that do
// not opt in are byte-identical to the unfrozen pipeline.
func WithFrozenPrompt(enabled bool) ChatOption {
	return func(o *chatOptions) {
		o.frozenPrompt = enabled
	}
}
