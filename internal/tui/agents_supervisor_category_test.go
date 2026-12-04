package tui

import (
	"testing"
)

// Bughunt C-5 (TUI half) pins: the event-sourced SupervisorCategory must
// survive a roster refresh. The agents.roster rows carry no
// supervisor_category key (the roster RPC serves no such field), so the
// wholesale p.agents replace in the agentsListMsg handler used to wipe
// the element until the next escalation event. The fix merges the cached
// category back onto every fresh row; the pin red-proofs by asserting
// the category AFTER a second roster fetch, which the pre-fix overwrite
// path fails.

// TestAgentsSupervisorCategorySurvivesRosterRefresh drives the exact
// sequence an operator produces: escalation event -> roster refetch
// ("r" key / polling) -> drill-in detail render. The roster fake cannot
// answer agents.get (employee-only RPC, same as the daemon for registry
// agents), so the detail-surface half is pinned separately below via a
// direct agentsDetailMsg apply.
func TestAgentsSupervisorCategorySurvivesRosterRefresh(t *testing.T) {
	f := &rosterFakeRPC{}
	p := NewAgentsPanel(f)
	p.SetSize(160, 40)
	cmd := p.Init()
	for i := 0; i < 4 && cmd != nil; i++ {
		msg := cmd()
		cmd = p.Update(msg)
	}

	// The C-RS5 escalation event lands (same shape App.Update forwards
	// from the agent.model_escalated WS frame).
	p.Update(supervisorStateMsg{agentID: "a-1", category: "soft_decline"})
	if p.agents[0].SupervisorCategory != "soft_decline" {
		t.Fatalf("event apply: category = %q, want soft_decline",
			p.agents[0].SupervisorCategory)
	}

	// The next roster fetch replaces p.agents wholesale. The merged
	// category must survive it.
	if cmd := p.Update(p.fetchAgents()); cmd != nil {
		p.Update(cmd())
	}
	if p.agents[0].SupervisorCategory != "soft_decline" {
		t.Fatalf("roster refresh wiped the event-sourced category: got %q, want soft_decline (C-5)",
			p.agents[0].SupervisorCategory)
	}
}

// TestAgentsSupervisorCategoryDetailStamp pins the detail surface: a
// fresh agentsDetailMsg whose agent row carries NO supervisor_category
// (agents.get serves none) must be stamped from the event cache before
// the detail view renders, so a drill-in does not hide the element the
// list row still shows.
func TestAgentsSupervisorCategoryDetailStamp(t *testing.T) {
	f := &rosterFakeRPC{}
	p := NewAgentsPanel(f)
	p.SetSize(160, 40)
	cmd := p.Init()
	for i := 0; i < 4 && cmd != nil; i++ {
		msg := cmd()
		cmd = p.Update(msg)
	}

	p.Update(supervisorStateMsg{agentID: "a-1", category: "soft_decline"})
	// The drill-in response arrives exactly as the daemon builds it: the
	// agent row has NO supervisor_category (the RPC serves none).
	p.Update(agentsDetailMsg{detail: &AgentDetail{
		Agent: AgentSummary{ID: "a-1", Name: "Alpha"},
	}})
	if p.detail == nil || p.detail.Agent.SupervisorCategory != "soft_decline" {
		got := ""
		if p.detail != nil {
			got = p.detail.Agent.SupervisorCategory
		}
		t.Fatalf("detail row lost the cached category on drill-in: got %q, want soft_decline (C-5)", got)
	}
}

// TestAgentsSupervisorCategoryClearViaEvent pins the clear half: an
// empty category (a non-supervisor escalation payload) clears both the
// row and the cache, so a subsequent roster refresh stays cleared.
func TestAgentsSupervisorCategoryClearViaEvent(t *testing.T) {
	f := &rosterFakeRPC{}
	p := NewAgentsPanel(f)
	p.SetSize(160, 40)
	cmd := p.Init()
	for i := 0; i < 4 && cmd != nil; i++ {
		msg := cmd()
		cmd = p.Update(msg)
	}

	p.Update(supervisorStateMsg{agentID: "a-1", category: "soft_decline"})
	p.Update(supervisorStateMsg{agentID: "a-1", category: ""})
	if p.agents[0].SupervisorCategory != "" {
		t.Fatalf("clear event: category = %q, want \"\"", p.agents[0].SupervisorCategory)
	}
	if cmd := p.Update(p.fetchAgents()); cmd != nil {
		p.Update(cmd())
	}
	if p.agents[0].SupervisorCategory != "" {
		t.Fatalf("roster refresh resurrected a cleared category: got %q", p.agents[0].SupervisorCategory)
	}
}

// TestAgentsSupervisorCategoryMergeIsPerAgent pins the cache keying: an
// event for one agent must not stamp another agent's row on refresh.
func TestAgentsSupervisorCategoryMergeIsPerAgent(t *testing.T) {
	f := &rosterFakeRPC{}
	p := NewAgentsPanel(f)
	p.SetSize(160, 40)
	cmd := p.Init()
	for i := 0; i < 4 && cmd != nil; i++ {
		msg := cmd()
		cmd = p.Update(msg)
	}

	p.Update(supervisorStateMsg{agentID: "b-1", category: "policy_redirect"})
	if cmd := p.Update(p.fetchAgents()); cmd != nil {
		p.Update(cmd())
	}
	if p.agents[1].SupervisorCategory != "policy_redirect" {
		t.Fatalf("b-1 category after refresh = %q, want policy_redirect", p.agents[1].SupervisorCategory)
	}
	if p.agents[0].SupervisorCategory != "" {
		t.Fatalf("roster refresh resurrected a cleared category: got %q", p.agents[0].SupervisorCategory)
	}
}
