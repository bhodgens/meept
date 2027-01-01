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

// OverlayActive reports whether a view-level detail or help overlay owns the
// keys, so the app's viewport Left/Right section cycle leaves Left/Right to
// the overlay instead of switching sections underneath it (A-01).
func (m *TasksModel) OverlayActive() bool {
	return m != nil && (m.showingDetail || m.showingHelp)
}

// OverlayActive reports whether the plans detail or help overlay is open.
func (m *PlansModel) OverlayActive() bool {
	return m != nil && (m.showingDetail || m.showingHelp)
}

// OverlayActive reports whether the queue help overlay is open.
func (m *QueueModel) OverlayActive() bool {
	return m != nil && m.showingHelp
}

// FindBarVisible reports whether the chat find bar is open, so the viewport
// Left/Right section cycle leaves the caret keys to the find input (A-01).
func (m *ChatModel) FindBarVisible() bool {
	return m != nil && m.findBarVisible
}
