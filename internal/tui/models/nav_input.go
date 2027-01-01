package models

// InputFocused reports whether a view's sub-input owns text entry, so the
// app's viewport Left/Right section cycle can leave the keys to that input
// (the same guard the view models use for text entry).
//
// Plans: the reject-reason reason prompt captures every keystroke while open.
func (m *PlansModel) InputFocused() bool {
	return m != nil && m.rejectInputActive
}

// InputFocused reports whether the memory view's search input owns the keys.
func (m *MemoryModel) InputFocused() bool {
	return m != nil && m.focusedSearch
}
