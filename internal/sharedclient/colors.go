// Package liteclient provides a minimalistic console client for meept.
package sharedclient

import "github.com/nsf/termbox-go"

// Color palette for meept-lite prompt and UI (palette B from master.md C2).
// termbox-go uses 256-color mode; each const is the nearest xterm-256 entry
// to the source hex named in its comment.
// Background is always termbox.ColorDefault to support terminal transparency.
const (
	// Prompt colors (256-color palette)
	ColorOrange = 202 // primary #FF6600 -> xterm 202 rgb(255,95,0)
	ColorWhite  = 255 // text #E8E9EC -> xterm 255 rgb(238,238,238)
	ColorGrey   = 247 // muted #9AA1AE -> xterm 247 rgb(158,158,158)

	// UI colors
	ColorMuted   = 247 // muted #9AA1AE -> xterm 247 rgb(158,158,158)
	ColorError   = 203 // error #FF4D72 -> xterm 203 rgb(255,95,95)
	ColorSuccess = 43  // success #00D9A0 -> xterm 43 rgb(0,215,175)
)

// Style represents a text style with foreground and background colors.
type Style struct {
	Fg termbox.Attribute
	Bg termbox.Attribute
}
