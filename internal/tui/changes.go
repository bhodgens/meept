package tui

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Pending changes surface (leaf 05-03). The pending-changes MODAL is gone:
// `ctrl+d` opens the context panel on its changes tab, where every pending
// decision renders as one GUI-C4 card (change_card.go) and a destructive
// accept takes a deliberate second keystroke.
//
// The data path is unchanged: `changes.list` feeds the panel, and an accept
// goes through `changes.accept`, the same shared accept path
// (ResolveTool.AcceptChange) the HTTP and Flutter surfaces use.

// PendingChange is a staged file change awaiting human review. It mirrors
// the pending-change list representation used by the change review API: a
// diff preview, never full file contents.
type PendingChange struct {
	ID        string `json:"id"`
	FilePath  string `json:"file_path"`
	Diff      string `json:"diff"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// PendingChangeAPI is the small surface the changes panel needs, defined
// here so the TUI has no concrete dependency on the daemon-side registry or
// RPC client. The TUI wires an RPC-backed implementation.
type PendingChangeAPI interface {
	ListPendingChanges(sessionID string) ([]PendingChange, error)
	AcceptPendingChange(id string) error
	RejectPendingChange(id string) error
}

// PendingChangesListMsg carries a refreshed pending-changes list.
type PendingChangesListMsg struct {
	Changes []PendingChange
	Err     error
}

// PendingChangeActionResultMsg carries the outcome of an accept or reject.
type PendingChangeActionResultMsg struct {
	ID     string
	Action string // "accept" or "reject"
	Err    error
}

// changesRPCAPI implements PendingChangeAPI over the daemon's changes.* RPC
// methods. The RPC handlers share the daemon-side accept path
// (ResolveTool.AcceptChange) with the HTTP endpoints, so the TUI panel and
// the HTTP/Flutter surfaces resolve changes identically.
type changesRPCAPI struct {
	rpc *RPCClient
}

// ListPendingChanges fetches the staged changes for one session.
func (c *changesRPCAPI) ListPendingChanges(sessionID string) ([]PendingChange, error) {
	if c.rpc == nil || !c.rpc.IsConnected() {
		return nil, fmt.Errorf("not connected to daemon")
	}
	result, err := c.rpc.Call("changes.list", map[string]string{ParamSessionID: sessionID})
	if err != nil {
		return nil, fmt.Errorf("changes.list: %w", err)
	}
	var resp struct {
		Changes []PendingChange `json:"changes"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return nil, fmt.Errorf("changes.list: decode response: %w", err)
	}
	return resp.Changes, nil
}

// AcceptPendingChange applies one staged change.
func (c *changesRPCAPI) AcceptPendingChange(id string) error {
	if c.rpc == nil || !c.rpc.IsConnected() {
		return fmt.Errorf("not connected to daemon")
	}
	if _, err := c.rpc.Call("changes.accept", map[string]string{"id": id}); err != nil {
		return fmt.Errorf("changes.accept: %w", err)
	}
	return nil
}

// RejectPendingChange discards one staged change.
func (c *changesRPCAPI) RejectPendingChange(id string) error {
	if c.rpc == nil || !c.rpc.IsConnected() {
		return fmt.Errorf("not connected to daemon")
	}
	if _, err := c.rpc.Call("changes.reject", map[string]string{"id": id}); err != nil {
		return fmt.Errorf("changes.reject: %w", err)
	}
	return nil
}

// pendingChangesTickMsg triggers a periodic status-bar count refresh.
type pendingChangesTickMsg struct{}

// pendingChangesTick schedules the next count refresh. Every ticks in sync
// with the system clock, so overlapping ticks coalesce.
func (a *App) pendingChangesTick() tea.Cmd {
	return tea.Every(10*time.Second, func(_ time.Time) tea.Msg {
		return pendingChangesTickMsg{}
	})
}

// refreshPendingChanges fetches the session's pending changes. One call
// feeds both the status chip count and the panel cards, so the count can
// never disagree with what the panel shows.
//
// The list is KEYED to the session that fetched it (D-04): a refresh for a
// different session — or a session-less app — drops the old list before the
// fetch starts, a result that lands after a session switch is discarded, and
// a mismatch error clears the list instead of leaving another session's
// changes on screen.
func (a *App) refreshPendingChanges() tea.Cmd {
	a.syncPendingChangesSession()
	api := a.changesAPI
	if api == nil || a.currentSession == nil {
		return nil
	}
	sessionID := a.currentSession.ID
	return func() tea.Msg {
		changes, err := api.ListPendingChanges(sessionID)
		if err != nil {
			if isPendingChangesMismatchError(err) {
				// A mismatch is not transient: clear the keyed list
				// instead of keeping changes that belong elsewhere.
				return PendingChangesListMsg{Changes: nil}
			}
			// Keep the list on a transient error: a failed poll must not
			// erase the cards the operator is looking at.
			return PendingChangesListMsg{Err: err}
		}
		if a.pendingChangesSessionID() != sessionID {
			// The session switched while this fetch was in flight; drop
			// the stale result rather than installing it under the new one.
			return nil
		}
		return PendingChangesListMsg{Changes: changes}
	}
}

// syncPendingChangesSession drops the cached pending-changes list when the
// active session changed, and keys the new list to the current session. It
// is idempotent and runs on every refresh, so the SessionLoadedMsg handler's
// refresh call (app.go:1498) clears the previous session's changes at once.
func (a *App) syncPendingChangesSession() {
	sessionID := ""
	if a.currentSession != nil {
		sessionID = a.currentSession.ID
	}
	if a.panel.ChangesSessionID == sessionID {
		return
	}
	a.pendingChanges = nil
	a.pendingChangesCount = 0
	a.resetChangesInteraction()
	a.panel.ChangesSessionID = sessionID
}

// pendingChangesSessionID reads the bound session id under loadSessionMu,
// the lock app.go's session handlers write it with.
func (a *App) pendingChangesSessionID() string {
	a.loadSessionMu.Lock()
	defer a.loadSessionMu.Unlock()
	if a.currentSession == nil {
		return ""
	}
	return a.currentSession.ID
}

// isPendingChangesMismatchError reports whether a changes.list error is a
// session-mismatch refusal (not a transient transport failure): those clear
// the cached list instead of keeping stale cards.
func isPendingChangesMismatchError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "mismatch") ||
		strings.Contains(msg, "different session") ||
		strings.Contains(msg, "belongs to session")
}

// applyPendingChanges installs a fetched list and keeps the panel's
// selection inside it.
func (a *App) applyPendingChanges(changes []PendingChange) {
	a.pendingChanges = changes
	a.pendingChangesCount = len(changes)

	if len(changes) == 0 {
		a.resetChangesInteraction()
		return
	}
	cards := a.changeCards()
	if a.panel.Card > len(cards)-1 {
		a.panel.Card = max(len(cards)-1, 0)
	}
	if a.panel.File > len(changes)-1 {
		a.panel.File = max(len(changes)-1, 0)
	}
}

// resetChangesInteraction drops the card/per-file interaction state after a
// resolve or a session change.
func (a *App) resetChangesInteraction() {
	a.panel.Card = 0
	a.panel.Armed = ""
	a.panel.PerFile = false
	a.panel.File = 0
}

// changeGroup is one card's worth of pending changes: the changes that share
// a directory, which is what GUI-C4's "approve N changes in <dir>/" asks
// about.
type changeGroup struct {
	dir     string
	changes []PendingChange
}

// changeCardGroups buckets changes by directory in sorted order, so the card
// order is stable across fetches.
func changeCardGroups(changes []PendingChange) []changeGroup {
	byDir := make(map[string][]PendingChange, len(changes))
	order := make([]string, 0, len(changes))
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		dir := path.Dir(change.FilePath)
		if dir == "" {
			dir = "."
		}
		if !seen[dir] {
			seen[dir] = true
			order = append(order, dir)
		}
		byDir[dir] = append(byDir[dir], change)
	}
	sort.Strings(order)
	groups := make([]changeGroup, 0, len(order))
	for _, dir := range order {
		groups = append(groups, changeGroup{dir: dir, changes: byDir[dir]})
	}
	return groups
}

// changeCards builds the panel's change cards from the session's pending
// changes, one card per directory. The card the operator selected carries
// the armed option so its row renders the armed marker.
func (a *App) changeCards() []ChangeCard {
	groups := changeCardGroups(a.pendingChanges)
	cards := make([]ChangeCard, 0, len(groups))
	for i, group := range groups {
		card := a.changeCardFor(group)
		if i == a.panel.Card {
			card.Arm(a.panel.Armed)
		}
		cards = append(cards, card)
	}
	return cards
}

// changeCardFor renders one directory group as a GUI-C4 card. Every field is
// derived from the fetched changes — no render-time RPC.
func (a *App) changeCardFor(group changeGroup) ChangeCard {
	count := len(group.changes)
	noun := "changes"
	if count == 1 {
		noun = "change"
	}
	question := fmt.Sprintf("approve %d %s in the working tree?", count, noun)
	if group.dir != "." {
		question = fmt.Sprintf("approve %d %s in %s/?", count, noun, group.dir)
	}

	added, removed := changeDiffStat(group.changes)
	why := fmt.Sprintf("%d %s · +%d/-%d", count, pluralFiles(count), added, removed)
	if oldest := changeOldestAge(group.changes); oldest > 0 {
		why += " · oldest " + changeCardAgeLabel(oldest)
	}

	card := ChangeCard{
		ID:       a.changeCardID(group.dir),
		Question: question,
		Why:      why,
		Options: []ChangeOption{
			{Key: "A", Label: "approve all"},
			{Key: "B", Label: "review one by one"},
		},
		AgeSecs: changeOldestAge(group.changes),
	}
	// The recommendation is data-gated: a small, additive-only group in one
	// directory is safe to approve wholesale; anything that removes lines or
	// spans many files gets no recommendation.
	if count <= 3 && removed == 0 {
		card.RecommendationKey = "A"
		card.RecommendationRationale = "only additive changes in one folder"
	}
	return card
}

// changeCardID is the card's stable id: the session plus the directory
// group, so a card survives refetches and the resolve path can find the
// changes it owns.
func (a *App) changeCardID(dir string) string {
	if a.currentSession == nil {
		return "chg:" + dir
	}
	return "chg:" + a.currentSession.ID + ":" + dir
}

// pluralFiles renders "file"/"files" for the why line.
func pluralFiles(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

// changeDiffStat counts added and removed lines across a group's diffs,
// skipping the +++/--- file headers.
func changeDiffStat(changes []PendingChange) (added, removed int) {
	for _, change := range changes {
		for _, line := range strings.Split(change.Diff, "\n") {
			switch {
			case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			case strings.HasPrefix(line, "+"):
				added++
			case strings.HasPrefix(line, "-"):
				removed++
			}
		}
	}
	return added, removed
}

// changeOldestAge returns the age in seconds of the oldest change in the
// group; 0 when no created_at parses (the why line then omits the age).
func changeOldestAge(changes []PendingChange) int {
	oldest := time.Time{}
	for _, change := range changes {
		if change.CreatedAt == "" {
			continue
		}
		created, err := time.Parse(time.RFC3339, change.CreatedAt)
		if err != nil {
			continue
		}
		if oldest.IsZero() || created.Before(oldest) {
			oldest = created
		}
	}
	if oldest.IsZero() {
		return 0
	}
	return max(int(time.Since(oldest).Seconds()), 0)
}

// changeIDsForCard returns the change ids one card owns, looked up by the
// card's directory group.
func (a *App) changeIDsForCard(cardID string) []string {
	for _, group := range changeCardGroups(a.pendingChanges) {
		if a.changeCardID(group.dir) != cardID {
			continue
		}
		ids := make([]string, 0, len(group.changes))
		for _, change := range group.changes {
			ids = append(ids, change.ID)
		}
		return ids
	}
	return nil
}

// handleChangesPanelKey answers keys on the changes tab: card selection,
// option arming, and activation. Every other tab keeps the generic body
// scroller.
func (a *App) handleChangesPanelKey(key string) (tea.Cmd, bool) {
	if a.panel.PerFile {
		return a.handleChangeFileKey(key)
	}
	cards := a.changeCards()
	if len(cards) == 0 {
		return nil, false
	}
	switch key {
	case "j", KeyDown:
		a.selectChangeCard(a.panel.Card + 1)
		return nil, true
	case "k", KeyUp:
		a.selectChangeCard(a.panel.Card - 1)
		return nil, true
	case "a", "A":
		a.panel.Armed = "A"
		return nil, true
	case "b", "B":
		a.panel.Armed = "B"
		return nil, true
	case KeyEnter:
		return a.activateChangeOption(cards), true
	case KeyEsc:
		if a.panel.Armed != "" {
			a.panel.Armed = ""
			return nil, true
		}
		a.panel.Focused = false
		a.resetChangesInteraction()
		return nil, true
	}
	return nil, false
}

// selectChangeCard moves the card selection, clamps it and scrolls the body
// to the selected card.
func (a *App) selectChangeCard(idx int) {
	cards := a.changeCards()
	if len(cards) == 0 {
		return
	}
	idx = min(max(idx, 0), len(cards)-1)
	if idx == a.panel.Card {
		return
	}
	a.panel.Card = idx
	a.panel.Armed = ""
	a.panel.Scroll = a.changeCardOffset(idx)
}

// changeCardOffset is the body line offset of one card, so selecting a card
// scrolls it into view (cards are separated by one blank line).
func (a *App) changeCardOffset(idx int) int {
	cards := a.changeCards()
	width := a.panelViewWidth()
	offset := 0
	for i := 0; i < idx && i < len(cards); i++ {
		offset += len(strings.Split(cards[i].Render(width), "\n")) + 1
	}
	bodyH := max(a.sectionHeight()-1, 1)
	return max(min(offset, max(len(a.panelBodyLines(width))-bodyH, 0)), 0)
}

// activateChangeOption resolves the selected card's armed option. The
// activation goes through the card's OnResolve seam, so the action cannot
// run without the card seeing the choice, and a destructive approve-all
// always costs the second keystroke (arm, then enter).
func (a *App) activateChangeOption(cards []ChangeCard) tea.Cmd {
	armed := a.panel.Armed
	if armed == "" {
		a.statusMessage = "choose a or b first"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	card := cards[min(max(a.panel.Card, 0), len(cards)-1)]
	var cmd tea.Cmd
	card.OnResolve = func(optionKey string) {
		cmd = a.changeOptionCmd(card.ID, optionKey)
	}
	card.Resolve(armed)
	a.panel.Armed = ""
	return cmd
}

// changeOptionCmd turns a resolved option into work. Option A accepts every
// change the card owns through the shared accept path; option B opens the
// per-file list, which is the non-destructive review.
func (a *App) changeOptionCmd(cardID, optionKey string) tea.Cmd {
	switch optionKey {
	case "B":
		a.panel.PerFile = true
		a.panel.File = 0
		return nil
	case "A":
		ids := a.changeIDsForCard(cardID)
		if len(ids) == 0 {
			return nil
		}
		return a.resolveChangeAction("accept", ids)
	default:
		return nil
	}
}

// handleChangeFileKey answers keys in the per-file list: j/k move, a accept,
// r reject, esc back to the cards.
func (a *App) handleChangeFileKey(key string) (tea.Cmd, bool) {
	switch key {
	case "j", KeyDown:
		a.panel.File = min(a.panel.File+1, max(len(a.pendingChanges)-1, 0))
		return nil, true
	case "k", KeyUp:
		a.panel.File = max(a.panel.File-1, 0)
		return nil, true
	case "a", "A":
		return a.resolveSelectedChange("accept"), true
	case "r", "R":
		return a.resolveSelectedChange("reject"), true
	case KeyEsc:
		a.panel.PerFile = false
		return nil, true
	case KeyEnter:
		return nil, true
	}
	return nil, false
}

// resolveSelectedChange resolves the highlighted file in the per-file list.
func (a *App) resolveSelectedChange(action string) tea.Cmd {
	if len(a.pendingChanges) == 0 {
		return nil
	}
	idx := min(max(a.panel.File, 0), len(a.pendingChanges)-1)
	return a.resolveChangeAction(action, []string{a.pendingChanges[idx].ID})
}

// resolveChangeAction runs one accept/reject over the given ids through the
// injected API. The first failure stops the batch and is reported, so a
// partially applied approve-all says which change failed.
func (a *App) resolveChangeAction(action string, ids []string) tea.Cmd {
	api := a.changesAPI
	return func() tea.Msg {
		if len(ids) == 0 {
			return PendingChangeActionResultMsg{Action: action}
		}
		if api == nil {
			return PendingChangeActionResultMsg{
				ID:     ids[0],
				Action: action,
				Err:    fmt.Errorf("pending changes api unavailable"),
			}
		}
		for _, id := range ids {
			var err error
			switch action {
			case "accept":
				err = api.AcceptPendingChange(id)
			case "reject":
				err = api.RejectPendingChange(id)
			default:
				err = fmt.Errorf("unknown action %q", action)
			}
			if err != nil {
				return PendingChangeActionResultMsg{ID: id, Action: action, Err: err}
			}
		}
		return PendingChangeActionResultMsg{Action: action}
	}
}

// panelChangeFileLines is the per-file list body (option B): the changes the
// selected card owns, one row per file, with the destructive accept left to
// the card that owns them.
func (a *App) panelChangeFileLines(width int) []string {
	changes := a.pendingChanges
	if len(changes) == 0 {
		return []string{changeCardsEmpty}
	}
	inner := max(width-2, 8)
	surface := Current().Surface
	headerStyle := lipgloss.NewStyle().Foreground(Current().TextMuted).Background(surface)
	rowStyle := lipgloss.NewStyle().Foreground(Current().TextPrimary).Background(surface)
	selectedStyle := lipgloss.NewStyle().Foreground(Current().Primary).Background(surface).Bold(true)
	helpStyle := lipgloss.NewStyle().Foreground(Current().TextMuted).Background(surface)

	lines := make([]string, 0, len(changes)+3)
	lines = append(lines, headerStyle.Render(fitCells(fmt.Sprintf("review one by one · %d %s", len(changes), pluralFiles(len(changes))), inner)))
	for i, change := range changes {
		marker := "  "
		if i == a.panel.File {
			marker = "▸ "
		}
		row := fitCells(marker+tailCells(change.FilePath, inner-2), inner)
		if i == a.panel.File {
			lines = append(lines, selectedStyle.Render(row))
			continue
		}
		lines = append(lines, rowStyle.Render(row))
	}
	lines = append(lines, helpStyle.Render(fitCells("a accept · r reject · esc back", inner)))
	return lines
}

// tailCells keeps the tail of s when it does not fit, so a deep file path
// still ends at the file name.
func tailCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return "…" + ansi.TruncateLeft(s, ansi.StringWidth(s)-width+1, "")
}

// pastTenseChangeAction maps an action to its lowercase past tense for
// status bar messages ("accepted" / "rejected").
func pastTenseChangeAction(action string) string {
	switch action {
	case "accept":
		return "accepted"
	case "reject":
		return "rejected"
	default:
		return action + "ed"
	}
}
