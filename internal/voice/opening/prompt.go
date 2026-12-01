package opening

import (
	"strconv"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// buildMessages renders the completion prompt for one Input.
//
// The system line states the task and the output shape: one opening line
// per variant, newline-separated, no numbering and no commentary, so the
// response can be split on newlines (CP5 completion encoding, 2026-12-01).
//
// The user block carries the employee persona, the call goal and the caller
// name. The prior-call summary is included ONLY when the caller is known —
// a summary for an unknown caller would invite the model to invent history.
// Persona text is never logged (no log call exists in this package).
func buildMessages(in Input) []llm.ChatMessage {
	variants := clampVariants(in.Variants)

	var sys strings.Builder
	sys.WriteString("You write opening lines a voice agent speaks at the start of a phone call. ")
	sys.WriteString("Return exactly one short, natural, speakable opening line per line of your reply. ")
	sys.WriteString("Write no numbering, no quotes, no bullets, no explanation - only the lines. ")
	sys.WriteString("Each line must stand alone and be understood when heard once. ")
	sys.WriteString("Return ")
	sys.WriteString(strconv.Itoa(variants))
	if variants == 1 {
		sys.WriteString(" line.")
	} else {
		sys.WriteString(" lines.")
	}

	var user strings.Builder
	user.WriteString("Persona: ")
	user.WriteString(strings.TrimSpace(in.Persona))
	user.WriteString("\nGoal: ")
	user.WriteString(strings.TrimSpace(in.Goal))
	if name := strings.TrimSpace(in.Caller.Name); name != "" {
		user.WriteString("\nCaller name: ")
		user.WriteString(name)
	}
	if in.Caller.Known && strings.TrimSpace(in.Caller.LastCallSummary) != "" {
		user.WriteString("\nPrior call: ")
		user.WriteString(strings.TrimSpace(in.Caller.LastCallSummary))
	}
	user.WriteString("\nOpening lines:")

	return []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: sys.String()},
		{Role: llm.RoleUser, Content: user.String()},
	}
}
