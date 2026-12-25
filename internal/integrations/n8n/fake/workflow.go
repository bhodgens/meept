package fake

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PublicationStatus mirrors the workflow.publicationStatus object from
// mcp-tools-reference.md §get_workflow_details (lines 78-84). C1's
// PublishResult treats an absent status as "instance < 2.50"; the fake
// always emits it unless Options.NoPublicationService is set.
type PublicationStatus struct {
	Status           string          `json:"status"` // in_progress|published|partial|failed|not_published
	LiveVersionID    *string         `json:"liveVersionId"`
	PendingVersionID *string         `json:"pendingVersionId"`
	VersionID        *string         `json:"versionId"`
	ErrorMessage     *string         `json:"errorMessage"`
	Triggers         []TriggerStatus `json:"triggers"`
}

// TriggerStatus is one item of publicationStatus.triggers
// (mcp-tools-reference.md:84): nodeId, "activated"|"failed", errorMessage.
type TriggerStatus struct {
	NodeID       string  `json:"nodeId"`
	Status       string  `json:"status"`
	ErrorMessage *string `json:"errorMessage"`
}

// StoredWorkflow is the fake's in-memory workflow record. Fields are
// exported for test assertions via Server.Workflows().
type StoredWorkflow struct {
	ID              string
	Name            string
	Description     string
	Active          bool
	AvailableInMCP  bool
	IsArchived      bool
	Nodes           []map[string]any
	Connections     map[string]any
	Settings        map[string]any
	Meta            map[string]any
	VersionID       string // current draft version
	ActiveVersionID *string
	Publication     *PublicationStatus
	CreatedAt       string
	UpdatedAt       string
	TriggerCount    int

	// activationPollsLeft drives trap 3: while a publication is
	// in_progress, every get_workflow_details call decrements this;
	// hitting 0 flips the status to published.
	activationPollsLeft int
}

// NodeNames returns node names in stored (execution) order.
func (w *StoredWorkflow) NodeNames() []string {
	out := make([]string, 0, len(w.Nodes))
	for _, n := range w.Nodes {
		name, _ := n["name"].(string)
		out = append(out, name)
	}
	return out
}

// StoredVersion naming kept for the doc trap: the fake tracks versions as
// opaque id strings on StoredWorkflow.VersionID; a full version-history
// table arrives only when a leaf needs get_workflow_history.

type storedExecution struct {
	id          string
	workflowID  string
	mode        string // manual|production|test|trigger
	status      string
	startedAt   string
	stoppedAt   *string
	nodeResults []map[string]any
	pinData     map[string]json.RawMessage
	errorMsg    string
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

// Workflows returns a snapshot map for test assertions. Read it only
// while no requests are in flight (one test's world, sequential access).
func (s *Server) Workflows() map[string]*StoredWorkflow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]*StoredWorkflow, len(s.workflows))
	for k, v := range s.workflows {
		out[k] = v
	}
	return out
}

// AddWorkflow seeds a workflow directly (bypassing create validation) —
// handy for leaves that need a pre-published or REST-shaped world.
func (s *Server) AddWorkflow(w *StoredWorkflow) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.ID == "" {
		w.ID = s.nextID("wf")
	}
	if w.CreatedAt == "" {
		w.CreatedAt = nowISO()
	}
	w.UpdatedAt = w.CreatedAt
	if w.VersionID == "" {
		w.VersionID = s.nextID("ver")
	}
	if w.TriggerCount == 0 {
		for _, n := range w.Nodes {
			if isTriggerNode(n) {
				w.TriggerCount++
			}
		}
	}
	if w.Publication == nil {
		w.Publication = &PublicationStatus{Status: "not_published"}
	}
	s.workflows[w.ID] = w
	return w.ID
}

// SetTestDuration overrides the simulated runtime for one workflow, so a
// test can force the timeout path without sleeping (trap 2).
func (s *Server) SetTestDuration(workflowID string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base := s.opts.TestDuration
	s.opts.TestDuration = func(id string) time.Duration {
		if id == workflowID {
			return d
		}
		if base != nil {
			return base(id)
		}
		return 0
	}
}

// ------------------------------------------------------------- node rules

// isTriggerNode classifies trigger nodes for pinning (trap 2) and
// triggerCount: n8n trigger types end in "Trigger"/"trigger" or are the
// webhook node; the Manual Trigger appears as n8n-nodes-base.manualTrigger.
func isTriggerNode(n map[string]any) bool {
	t, _ := n["type"].(string)
	tl := strings.ToLower(t)
	return strings.Contains(tl, "trigger") || tl == "n8n-nodes-base.webhook" ||
		strings.HasSuffix(tl, "webhook")
}

// isHTTPRequestNode: n8n-nodes-base.httpRequest — pinned in test_workflow
// and SKIPPED during credential auto-assignment
// (mcp-tools-reference.md:1187, 1283).
func isHTTPRequestNode(n map[string]any) bool {
	t, _ := n["type"].(string)
	return t == "n8n-nodes-base.httpRequest"
}

// holdsCredentials: a node with a non-empty credentials map is pinned
// during test_workflow (mcp-tools-reference.md §test_workflow intro).
func holdsCredentials(n map[string]any) bool {
	c, ok := n["credentials"].(map[string]any)
	return ok && len(c) > 0
}

// needsPinData is the trap-2 pin rule verbatim: trigger nodes, nodes with
// credentials, and HTTP Request nodes are pinned (use simulated data);
// all other nodes execute normally.
func needsPinData(n map[string]any) bool {
	return isTriggerNode(n) || holdsCredentials(n) || isHTTPRequestNode(n)
}

// ------------------------------------------------------ tools/list shape

// toolMeta is the static catalog the fake serves from tools/list. The 11
// names are exactly master.md C2's citation list; annotations carry
// readOnlyHint so protected-mode gating (trap 5) matches the doc
// semantics.
type toolMeta struct {
	name        string
	description string
	readOnly    bool
}

var catalog = []toolMeta{
	{"search_workflows", "Search for workflows with optional filters.", true},
	{"get_workflow_details", "Get detailed information about a specific workflow.", true},
	{"execute_workflow", "Execute a workflow by ID.", false},
	{"test_workflow", "Test a workflow using pin data to bypass external services.", false},
	{"prepare_workflow_pin_data", "Prepare test pin data for a workflow.", true},
	{"publish_workflow", "Publish (activate) a workflow.", false},
	{"unpublish_workflow", "Unpublish (deactivate) a workflow.", false},
	{"create_workflow_from_code", "Create a workflow from n8n Workflow SDK code.", false},
	{"update_workflow", "Apply an ordered batch of targeted partial updates to a workflow.", false},
	{"archive_workflow", "Archive a workflow by ID.", false},
	{"get_workflow_execution", "Get execution details by execution ID.", true},
}

// readOnlyHint maps tool name -> readOnlyHint annotation (fake design
// choice documented in doc.go; drives the trap-5 protected gate).
var readOnlyHint = func() map[string]bool {
	m := make(map[string]bool, len(catalog))
	for _, t := range catalog {
		m[t.name] = t.readOnly
	}
	return m
}()

func toolList() []map[string]any {
	out := make([]map[string]any, 0, len(catalog))
	for _, t := range catalog {
		out = append(out, map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": map[string]any{"type": "object"},
			"annotations": map[string]any{
				"readOnlyHint":    t.readOnly,
				"destructiveHint": !t.readOnly,
			},
		})
	}
	return out
}

// ToolNames returns the tool names the fake answers (T1 assertion).
func ToolNames() []string {
	out := make([]string, 0, len(catalog))
	for _, t := range catalog {
		out = append(out, t.name)
	}
	return out
}

// --------------------------------------------------------- tool handlers

func (s *Server) toolSearchWorkflows(args map[string]any) (any, *Failure) {
	query, _ := args["query"].(string)
	limit := 200
	if v, ok := args["limit"].(json.Number); ok {
		if n, err := v.Int64(); err == nil {
			if n > 200 {
				n = 200 // maximum result limit (mcp-tools-reference.md:47)
			}
			if n > 0 {
				limit = int(n)
			}
		}
	}
	var availFilter *bool
	if v, ok := args["availableInMCP"].(bool); ok {
		availFilter = &v
	}
	sortBy, _ := args["sortBy"].(string)

	type preview struct {
		ID             string           `json:"id"`
		Name           *string          `json:"name"`
		Description    *string          `json:"description"`
		Active         *bool            `json:"active"`
		CreatedAt      *string          `json:"createdAt"`
		UpdatedAt      *string          `json:"updatedAt"`
		TriggerCount   *int             `json:"triggerCount"`
		AvailableInMCP bool             `json:"availableInMCP"`
		Tags           []map[string]any `json:"tags"`
	}

	var items []preview
	for _, w := range s.workflows {
		if w.IsArchived {
			continue
		}
		if availFilter != nil && w.AvailableInMCP != *availFilter {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(w.Name), strings.ToLower(query)) &&
			!strings.Contains(strings.ToLower(w.Description), strings.ToLower(query)) {
			continue
		}
		name := w.Name
		desc := w.Description
		active := w.Active
		trig := w.TriggerCount
		items = append(items, preview{
			ID: w.ID, Name: &name, Description: &desc, Active: &active,
			CreatedAt: &w.CreatedAt, UpdatedAt: &w.UpdatedAt,
			TriggerCount: &trig, AvailableInMCP: w.AvailableInMCP,
			Tags: []map[string]any{},
		})
	}
	// Default sort updatedAt:desc (mcp-tools-reference.md:23).
	if sortBy == "name:asc" || sortBy == "name" {
		sortByPreview(items, func(a, b preview) bool { return *a.Name < *b.Name })
	} else {
		sortByPreview(items, func(a, b preview) bool { return *a.UpdatedAt > *b.UpdatedAt })
	}
	count := len(items) // count is total matches, before the limit cut
	if len(items) > limit {
		items = items[:limit]
	}
	return map[string]any{"data": items, "count": count}, nil
}

func sortByPreview[T any](items []T, less func(a, b T) bool) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && less(items[j], items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func (s *Server) toolGetWorkflowDetails(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{
			Message:   fmt.Sprintf("Workflow not found: %s", id),
			ErrorCode: "HTTP_404",
		}
	}
	// Trap 3: each details poll advances an in_progress publication.
	s.advancePublication(w)

	detailLevel, _ := args["detailLevel"].(string)
	nodeCount := len(w.Nodes)
	activeVersion := buildActiveVersion(w)

	out := map[string]any{
		"workflow": map[string]any{
			"id":                w.ID,
			"name":              w.Name,
			"active":            w.Active,
			"isArchived":        w.IsArchived,
			"versionId":         w.VersionID,
			"activeVersionId":   w.ActiveVersionID,
			"triggerCount":      w.TriggerCount,
			"nodeCount":         nodeCount,
			"createdAt":         w.CreatedAt,
			"updatedAt":         w.UpdatedAt,
			"settings":          w.Settings,
			"tags":              []map[string]any{},
			"meta":              w.Meta,
			"description":       w.Description,
			"availableInMCP":    w.AvailableInMCP,
			"activeVersion":     activeVersion,
			"publicationStatus": w.Publication,
		},
		"triggerInfo": triggerInfoText(w),
	}
	if detailLevel != "execution" {
		wf := out["workflow"].(map[string]any)
		wf["connections"] = w.Connections
		wf["nodes"] = sanitizeNodes(w.Nodes)
	}
	return out, nil
}

func buildActiveVersion(w *StoredWorkflow) map[string]any {
	if w.ActiveVersionID == nil {
		return nil
	}
	same := *w.ActiveVersionID == w.VersionID
	return map[string]any{
		"sameAsDraft":   same,
		"nodes":         sanitizeNodes(w.Nodes),
		"connections":   w.Connections,
		"nodeGroupData": []any{},
	}
}

// sanitizeNodes strips credential material like the real MCP surface
// (mcp-tools-reference.md:111: each credential ref keeps only id/name).
func sanitizeNodes(nodes []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		c := map[string]any{}
		for k, v := range n {
			c[k] = v
		}
		if creds, ok := n["credentials"].(map[string]any); ok {
			slim := map[string]any{}
			for typ, ref := range creds {
				if rm, ok := ref.(map[string]any); ok {
					keep := map[string]any{}
					if id, ok := rm["id"]; ok {
						keep["id"] = id
					}
					if name, ok := rm["name"]; ok {
						keep["name"] = name
					}
					slim[typ] = keep
				} else {
					slim[typ] = ref
				}
			}
			c["credentials"] = slim
		}
		out = append(out, c)
	}
	return out
}

func triggerInfoText(w *StoredWorkflow) string {
	var names []string
	for _, n := range w.Nodes {
		if isTriggerNode(n) {
			name, _ := n["name"].(string)
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "This workflow has no trigger nodes."
	}
	return fmt.Sprintf("Trigger nodes: %s. Use execute_workflow with triggerNodeName to run it.",
		strings.Join(names, ", "))
}

func (s *Server) toolExecuteWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	mode, _ := args["executionMode"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	if w.IsArchived {
		return nil, &Failure{Message: "Workflow is archived and cannot be executed", ErrorCode: "HTTP_400"}
	}
	if mode == "production" && !w.Active {
		// Trap 5 exact string (mcp-tools-reference.md:1139-1146, 161;
		// leaf doc anchor).
		return nil, &Failure{Message: NotActiveExecuteMessage, ErrorCode: "HTTP_400"}
	}
	execID := s.nextID("exec")
	s.executions[execID] = &storedExecution{
		id:         execID,
		workflowID: id,
		mode:       mode,
		status:     "running",
		startedAt:  nowISO(),
	}
	// "Returns the execution ID immediately without waiting"
	// (mcp-tools-reference.md:120): mark it finished right away so
	// get_workflow_execution has a terminal record.
	if e, ok := s.executions[execID]; ok {
		e.status = "success"
		t := nowISO()
		e.stoppedAt = &t
	}
	return map[string]any{"executionId": execID, "status": "started"}, nil
}

func (s *Server) toolTestWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	if f := s.opts.FailTest; f != nil {
		if fail := f(id); fail != nil {
			return nil, fail
		}
	}
	pinData := map[string]json.RawMessage{}
	if raw, ok := args["pinData"].(map[string]any); ok {
		for k, v := range raw {
			b, _ := json.Marshal(v)
			pinData[k] = b
		}
	}

	timeoutS := 300
	if v, ok := args["timeout"].(json.Number); ok {
		if n, err := v.Int64(); err == nil && n > 0 {
			if n > 3600 {
				n = 3600 // maximum (mcp-tools-reference.md:183)
			}
			timeoutS = int(n)
		}
	}

	execID := s.nextID("exec")
	var (
		nodeResults []map[string]any
		truncated   bool
		overallErr  string
		status      = "success"
	)

	// Trap 2 timeout model: TestDuration is a declared duration, never a
	// real sleep (sleep-free synchronization rule).
	declared := time.Duration(0)
	if s.opts.TestDuration != nil {
		declared = s.opts.TestDuration(id)
	}
	if declared > time.Duration(timeoutS)*time.Second {
		status = "error"
		overallErr = fmt.Sprintf("Test execution timed out after %ds", timeoutS)
		s.executions[execID] = &storedExecution{
			id: execID, workflowID: id, mode: "test", status: status,
			startedAt: nowISO(), errorMsg: overallErr, pinData: pinData,
		}
		return map[string]any{
			"executionId": execID, "status": status, "error": overallErr,
		}, nil
	}

	for _, n := range w.Nodes {
		name, _ := n["name"].(string)
		if name == "" {
			continue
		}
		entry := map[string]any{"nodeName": name}
		if needsPinData(n) {
			// Pinned node: serves pin data. Missing pin data for a
			// node that requires it fails that node.
			if _, has := pinData[name]; !has {
				entry["status"] = "error"
				entry["error"] = fmt.Sprintf("Missing pin data for node \"%s\"", name)
				if status != "error" {
					status = "error"
					overallErr = fmt.Sprintf("Missing pin data for node \"%s\"", name)
				}
			} else {
				entry["status"] = "success"
				entry["itemCounts"] = []int{1}
			}
		} else {
			// Logic node executes normally.
			entry["status"] = "success"
			entry["itemCounts"] = []int{1}
		}
		if len(nodeResults) >= 50 {
			truncated = true // nodeResults leaves out the EARLIEST nodes (spec:196-201)
			nodeResults = append(nodeResults[1:], entry)
			continue
		}
		nodeResults = append(nodeResults, entry)
	}

	out := map[string]any{"executionId": execID, "status": status}
	if overallErr != "" {
		out["error"] = overallErr
	}
	if nodeResults != nil {
		out["nodeResults"] = nodeResults
	}
	if truncated {
		out["truncated"] = true
	}
	t := nowISO()
	s.executions[execID] = &storedExecution{
		id: execID, workflowID: id, mode: "test", status: status,
		startedAt: nowISO(), stoppedAt: &t, nodeResults: nodeResults,
		pinData: pinData, errorMsg: overallErr,
	}
	return out, nil
}

func (s *Server) toolPreparePinData(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	nodeSchemas := map[string]any{}
	var withoutSchema, skipped []string
	withSchema := 0
	for _, n := range w.Nodes {
		name, _ := n["name"].(string)
		if !needsPinData(n) {
			skipped = append(skipped, name)
			continue
		}
		if isTriggerNode(n) || isHTTPRequestNode(n) {
			// Nodes with output schemas (fake: trigger/http get one).
			nodeSchemas[name] = map[string]any{
				"type":       "object",
				"properties": map[string]any{"json": map[string]any{"type": "object"}},
			}
			withSchema++
			continue
		}
		// Credential node without a known output schema.
		withoutSchema = append(withoutSchema, name)
	}
	total := len(w.Nodes)
	return map[string]any{
		"nodeSchemasToGenerate": nodeSchemas,
		"nodesWithoutSchema":    withoutSchema,
		"nodesSkipped":          skipped,
		"coverage": map[string]any{
			"withSchemaFromExecution":  0,
			"withSchemaFromDefinition": withSchema,
			"withoutSchema":            len(withoutSchema),
			"skipped":                  len(skipped),
			"total":                    total,
		},
	}, nil
}

func (s *Server) toolPublishWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	versionID, _ := args["versionId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	if w.IsArchived {
		return nil, &Failure{Message: "Workflow is archived and cannot be published", ErrorCode: "HTTP_400"}
	}
	if f := s.opts.FailPublish; f != nil {
		if fail := f(id, versionID); fail != nil {
			return nil, fail
		}
	}
	target := w.VersionID
	if versionID != "" {
		target = versionID
	}

	// Trap 3 / mcp-tools-reference.md:263-274: with the publication
	// service, success is true only when status reaches "published".
	polls := s.opts.PublishActivationPolls
	immediate := polls <= 0
	vid := target
	w.ActiveVersionID = &vid
	if immediate {
		w.Active = true
		w.Publication = &PublicationStatus{
			Status: "published", LiveVersionID: &vid, VersionID: &vid, PendingVersionID: nil,
			Triggers: s.triggerStatuses(w, "activated"),
		}
		w.activationPollsLeft = 0
	} else {
		w.Active = false
		w.Publication = &PublicationStatus{
			Status: "in_progress", LiveVersionID: nil, VersionID: &vid, PendingVersionID: &vid,
			Triggers: []TriggerStatus{},
		}
		w.activationPollsLeft = polls
	}

	out := map[string]any{
		"success":           immediate,
		"workflowId":        w.ID,
		"activeVersionId":   w.ActiveVersionID,
		"publicationStatus": w.Publication,
	}
	return out, nil
}

// advancePublication flips an in_progress publication to published once
// the configured poll budget is spent (called from get_workflow_details).
func (s *Server) advancePublication(w *StoredWorkflow) {
	if w.Publication == nil || w.Publication.Status != "in_progress" {
		return
	}
	if w.activationPollsLeft <= 0 {
		return
	}
	w.activationPollsLeft--
	if w.activationPollsLeft > 0 {
		return
	}
	vid := w.Publication.PendingVersionID
	w.Publication.Status = "published"
	w.Publication.LiveVersionID = vid
	w.Publication.PendingVersionID = nil
	w.Publication.Triggers = s.triggerStatuses(w, "activated")
	w.Active = true
}

func (s *Server) triggerStatuses(w *StoredWorkflow, status string) []TriggerStatus {
	var out []TriggerStatus
	for _, n := range w.Nodes {
		if !isTriggerNode(n) {
			continue
		}
		nid, _ := n["id"].(string)
		out = append(out, TriggerStatus{NodeID: nid, Status: status})
	}
	if out == nil {
		out = []TriggerStatus{}
	}
	return out
}

func (s *Server) toolUnpublishWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	w.Active = false
	w.ActiveVersionID = nil
	w.Publication = &PublicationStatus{Status: "not_published"}
	w.activationPollsLeft = 0
	w.UpdatedAt = nowISO()
	return map[string]any{"success": true, "workflowId": w.ID}, nil
}

func (s *Server) toolArchiveWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	// Idempotent — skips already-archived workflows
	// (mcp-tools-reference.md:1312).
	w.IsArchived = true
	w.Active = false
	w.ActiveVersionID = nil
	w.UpdatedAt = nowISO()
	return map[string]any{"archived": true, "workflowId": w.ID, "name": w.Name}, nil
}

func (s *Server) toolGetWorkflowExecution(args map[string]any) (any, *Failure) {
	// workflowId is REQUIRED by the tool (mcp-tools-reference.md:539) —
	// the lookup is scoped by workflow, mirroring n8n param validation.
	wfID, _ := args["workflowId"].(string)
	if wfID == "" {
		return nil, &Failure{Message: "Missing required parameter: workflowId", ErrorCode: "HTTP_400"}
	}
	execID, _ := args["executionId"].(string)
	e, ok := s.executions[execID]
	if !ok || e.workflowID != wfID {
		return nil, &Failure{Message: fmt.Sprintf("Execution not found: %s", execID), ErrorCode: "HTTP_404"}
	}
	out := map[string]any{
		"execution": map[string]any{
			"id":             e.id,
			"workflowId":     e.workflowID,
			"mode":           e.mode,
			"status":         e.status,
			"startedAt":      e.startedAt,
			"stoppedAt":      e.stoppedAt,
			"retryOf":        nil,
			"retrySuccessId": nil,
			"waitTill":       nil,
		},
	}
	if include, _ := args["includeData"].(bool); include {
		rd := map[string]any{"runData": []any{}, "lastNodeExecuted": ""}
		if e.nodeResults != nil {
			rd["runData"] = e.nodeResults
		}
		if e.pinData != nil {
			rd["pinData"] = e.pinData
		}
		if e.errorMsg != "" {
			rd["error"] = e.errorMsg
		}
		out["data"] = map[string]any{"resultData": rd}
	}
	return out, nil
}
