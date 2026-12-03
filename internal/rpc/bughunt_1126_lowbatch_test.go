package rpc

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/groups"
)

// TestNilReceiverSetters pins the repo rule "nil-guard every Set*": calling
// each of the four setters on a nil receiver must be a no-op, never a panic
// (bughunt A1-16). Before the fix, SetToolValidation, SetDiagnosisService,
// SetOverridesLoader and SetGroupsHandler all dereferenced their receiver
// without a nil guard.
func TestNilReceiverSetters(t *testing.T) {
	var h *GroupsHandler
	h.SetToolValidation(map[string]struct{}{"shell": {}}, func(string) string { return "" })
	h.SetDiagnosisService(nil)
	h.SetOverridesLoader(func() (groups.OverridesReader, error) { return nil, nil })

	var p *ProxyHandler
	p.SetGroupsHandler(nil)
}

// TestNilReceiverSettersFullSweep extends the A1-16 pin to EVERY exported
// Set* in internal/rpc (issue #188 follow-up sweep): the same class of
// unguarded-receiver setter surfaced in chat_submit, cluster_handler,
// dispatch, dispatch_trace, groups (SetKnownToolsProvider), intake_status,
// mcp, plan, projects, proxy (SetSubmitHandler), queue, backup_sync, server
// and shadow_route. Each must be a no-op on a nil receiver, never a panic.
func TestNilReceiverSettersFullSweep(t *testing.T) {
	var bs *BackupSyncHandler
	bs.SetUsersSync(nil)
	bs.SetSyncPuller(nil)

	var sh *SubmitHandler
	sh.SetSessionStore(nil)

	var ch *ClusterHandler
	ch.SetClusterQueue(nil)
	ch.SetStore(nil)

	var dh *DispatchHandler
	dh.SetSubmitter(nil)

	var sv *Server
	sv.SetDefaultModel("x")
	sv.SetDispatchSessionStore(nil)

	var gh *GroupsHandler
	gh.SetKnownToolsProvider(nil)

	var ih *IntakeStatusHandler
	ih.SetConfigFunc(nil)
	ih.SetPollerScheduledFunc(nil)

	var mh *MCPHandler
	mh.SetToolRefresher(nil)

	var ph *PlanHandler
	ph.SetEvolverSink(nil, nil)

	var prh *ProjectHandler
	prh.SetArtifactInvalidator(nil)
	prh.SetMessageBus(nil)

	var pp *ProxyHandler
	pp.SetChatProxyTimeout(time.Second)
	pp.SetSubmitHandler(nil)

	var qh *QueueHandler
	qh.SetSessionStore(nil)

	var rh *ReasoningHandler
	rh.SetGroupsHandler(nil)

	var srh *ShadowRouteHandler
	srh.SetSeam(nil)

	var ah *ACPHandler
	ah.SetApproverEnforcement(false)
	ah.SetLogger(nil)
}
