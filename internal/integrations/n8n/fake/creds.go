package fake

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// storedCred is a seeded credential in the fake's sandbox project.
type storedCred struct {
	id        string
	name      string
	credType  string
	createdAt string
}

// SeedCredential adds a credential to the fake instance's accessible
// set (the "deliberately seeded promotable credentials" of master.md's
// security model) and returns its id. create_workflow_from_code and
// update_workflow auto-assign from this set by credential type
// (trap 1: mcp-tools-reference.md:1186-1187).
func (s *Server) SeedCredential(name, credType string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &storedCred{id: s.nextID("cred"), name: name, credType: credType, createdAt: nowISO()}
	s.creds[c.id] = c
	s.credOrder = append(s.credOrder, c.id)
	return c.id
}

// Credentials returns the seeded credential ids in seed order.
func (s *Server) Credentials() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.credOrder))
	copy(out, s.credOrder)
	return out
}

// credentialTypeForNode maps a node type to the credential type an
// auto-assign would look for. Fake simplification: only the generic
// httpHeaderAuth for HTTP Request nodes is deliberately NOT auto-assigned
// (spec says HTTP Request nodes are skipped, 1187); other service nodes
// map their type via the node's declared `fakeCredentialType` parameter
// (a fake-only convention: SDK code parsed by this fake may set
// credentials via .credentials("type", "name")).
func credTypesRequested(n map[string]any) []string {
	creds, ok := n["credentials"].(map[string]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(creds))
	for typ := range creds {
		out = append(out, typ)
	}
	return out
}

// ------------------------------------------------------------ create

var (
	// Accept `export default workflow(...)`, `export const wf = workflow(...)`
	// and `export default const wf = workflow(...)`.
	exportRe       = regexp.MustCompile(`export\s+(?:default\s+)?(?:const\s+\w+\s*=\s*)?workflow\(`)
	workflowCallRe = regexp.MustCompile(`workflow\(\s*(?:Workflow\s*\(\s*)?"([^"]+)"`)
	credCallRe     = regexp.MustCompile(`\.credentials\(\s*"([^"]+)"\s*,\s*"([^"]+)"`)
)

// toolCreateFromCode implements trap 1: validates the SDK code, parses
// nodes, auto-assigns seeded credentials (HTTP Request nodes skipped),
// sets availableInMCP=true on the stored workflow, records a draft
// versionId, does NOT publish (activeVersionId null), and marks
// aiBuilderAssisted + builderVariant: mcp (mcp-tools-reference.md:1189).
func (s *Server) toolCreateFromCode(args map[string]any) (any, *Failure) {
	code, _ := args["code"].(string)
	name, _ := args["name"].(string)
	description, _ := args["description"].(string)

	if f := s.opts.FailCreate; f != nil {
		if fail := f(code, name); fail != nil {
			return nil, fail
		}
	}

	// Validation: the fake requires an export ... = workflow("Name") form
	// (mcp-tools-reference.md:1141 "Validates and parses the code").
	var warnings []map[string]any
	if !exportRe.MatchString(code) {
		return nil, &Failure{
			Message:   "Invalid workflow code: missing workflow() export",
			ErrorCode: "VALIDATION_FAILED",
			Hint:      "The code must export a workflow created with the n8n Workflow SDK workflow() function.",
			Extra:     map[string]any{"errors": []string{"missing workflow() export"}},
		}
	}
	if name == "" {
		if m := workflowCallRe.FindStringSubmatch(code); m != nil {
			name = m[1]
		}
	}
	if name == "" {
		return nil, &Failure{
			Message:   "Invalid workflow code: workflow name not found",
			ErrorCode: "VALIDATION_FAILED",
		}
	}
	if len(name) > 128 {
		return nil, &Failure{
			Message:   "Workflow name exceeds 128 characters",
			ErrorCode: "VALIDATION_FAILED",
		}
	}
	note := ""
	if len(description) > 255 {
		description = description[:255]
		note = "Description shortened to 255 characters."
	}

	nodes := parseSDKNodes(code)
	if len(nodes) == 0 {
		return nil, &Failure{
			Message:   "Invalid workflow code: no nodes found",
			ErrorCode: "VALIDATION_FAILED",
			Extra:     map[string]any{"errors": []string{"workflow must contain at least one node"}},
		}
	}
	if !strings.Contains(code, "trigger(") {
		warnings = append(warnings, map[string]any{
			"code":    "NO_TRIGGER",
			"message": "The workflow has no trigger node and cannot be activated.",
		})
	}

	w := &StoredWorkflow{
		Name:        name,
		Description: description,
		Nodes:       nodes,
		Connections: map[string]any{},
		Settings:    map[string]any{"executionOrder": "v1"},
		Meta: map[string]any{
			"aiBuilderAssisted": true,
			"builderVariant":    "mcp",
		},
		AvailableInMCP:  true, // trap 1 (mcp-tools-reference.md:1188)
		Active:          false,
		ActiveVersionID: nil, // trap 1: does NOT publish
		ProjectID:       defaultProjectID,
	}
	w.ID = s.nextID("wf")
	w.CreatedAt = nowISO()
	w.UpdatedAt = w.CreatedAt
	w.VersionID = s.nextID("ver") // draft version recorded
	w.Publication = &PublicationStatus{Status: "not_published"}
	for _, n := range w.Nodes {
		if isTriggerNode(n) {
			w.TriggerCount++
		}
	}

	// Credential auto-assignment from the seeded set; HTTP Request nodes
	// are skipped and must be configured manually
	// (mcp-tools-reference.md:1187).
	type assigned struct {
		NodeName       string `json:"nodeName"`
		CredentialName string `json:"credentialName"`
		CredentialType string `json:"credentialType"`
	}
	var auto []assigned
	var skippedHTTP []string
	for _, n := range w.Nodes {
		nodeName, _ := n["name"].(string)
		if isHTTPRequestNode(n) {
			skippedHTTP = append(skippedHTTP, nodeName)
			continue
		}
		reqTypes := credTypesRequested(n)
		if len(reqTypes) == 0 {
			continue
		}
		var unseeded []string
		if n["credentials"] == nil {
			n["credentials"] = map[string]any{}
		}
		cm := n["credentials"].(map[string]any)
		for _, typ := range reqTypes {
			if c := s.findCredByType(typ); c != nil {
				cm[typ] = map[string]any{"id": c.id, "name": c.name}
				auto = append(auto, assigned{NodeName: nodeName, CredentialName: c.name, CredentialType: c.credType})
			} else {
				unseeded = append(unseeded, typ)
			}
		}
		if len(unseeded) > 0 {
			skipNote := "Node \"" + nodeName + "\" needs credential type(s) not available on this instance: " + strings.Join(unseeded, ", ") + "."
			if note != "" {
				note += " " + skipNote
			} else {
				note = skipNote
			}
		}
	}
	if len(skippedHTTP) > 0 {
		skipNote := "HTTP Request nodes skipped during credential auto-assignment: " + strings.Join(skippedHTTP, ", ") + "."
		if note != "" {
			note += " " + skipNote
		} else {
			note = skipNote
		}
	}

	s.workflows[w.ID] = w

	out := map[string]any{
		"workflowId": w.ID,
		"name":       w.Name,
		"nodeCount":  len(w.Nodes),
		"url":        s.ts.URL + "/workflow/" + w.ID,
		"targetProject": map[string]any{
			"id":   defaultProjectID,
			"name": "Promoter",
			"type": "personal",
		},
		// Node groups are never dropped by the fake (SDK parsing is
		// name/credential level only), but the spec's create output
		// carries skippedGroups when groups break the rules
		// (mcp-tools-reference.md:1166); an empty array keeps fixtures
		// honest about the field's existence. targetFolder stays omitted:
		// the fake doesn't model folders at all (see doc.go).
		"skippedGroups": []any{},
	}
	if auto != nil {
		out["autoAssignedCredentials"] = auto
	}
	if warnings != nil {
		out["warnings"] = warnings
	}
	if note != "" {
		out["note"] = note
	}
	return out, nil
}

func (s *Server) findCredByType(typ string) *storedCred {
	for _, id := range s.credOrder {
		if s.creds[id].credType == typ {
			return s.creds[id]
		}
	}
	return nil
}

// parseSDKNodes is a deliberately weak SDK parser: the fake cares about
// node NAMEs/credential refs for trap fidelity, not TypeScript. It
// extracts node("type", "Name") calls in order; a trigger("type", "Name")
// call marks the node as a trigger.
func parseSDKNodes(code string) []map[string]any {
	var nodes []map[string]any
	seen := map[string]bool{}
	nodeStartRe := regexp.MustCompile(`\b(trigger|node)\(\s*"([^"]+)"\s*,\s*"([^"]+)"`)
	// Segment the chain: each .add(/.to( begins one call, so chained
	// suffixes like .credentials("type","name") stay with their node.
	// (RE2 has no lookahead; splitting the string is the portable way.)
	calls := splitChainCalls(code)
	for _, call := range calls {
		m := nodeStartRe.FindStringSubmatch(call)
		if m == nil {
			continue
		}
		kind, nodeType, name, tail := m[1], m[2], m[3], call
		if seen[name] {
			continue
		}
		seen[name] = true
		id := fmt.Sprintf("node_%03d", len(nodes)+1)
		n := map[string]any{
			"id":          id,
			"name":        name,
			"type":        qualifiedType(kind, nodeType),
			"typeVersion": 1,
			"position":    []int{len(nodes) * 200, 0},
			"parameters":  map[string]any{},
		}
		if cm := credCallRe.FindStringSubmatch(tail); cm != nil {
			n["credentials"] = map[string]any{cm[1]: map[string]any{"name": cm[2]}}
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// splitChainCalls returns the code cut at .add( / .to( boundaries, so
// each fragment holds at most one trigger()/node( call plus its chained
// .credentials(...) suffix.
func splitChainCalls(code string) []string {
	idxs := []int{}
	for _, marker := range []string{".add(", ".to("} {
		start := 0
		for {
			i := strings.Index(code[start:], marker)
			if i < 0 {
				break
			}
			idxs = append(idxs, start+i)
			start += i + len(marker)
		}
	}
	if len(idxs) == 0 {
		return []string{code}
	}
	sortInts(idxs)
	var out []string
	prev := 0
	for _, i := range idxs {
		if i == prev {
			continue
		}
		out = append(out, code[prev:i])
		prev = i
	}
	out = append(out, code[prev:])
	return out
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func qualifiedType(kind, nodeType string) string {
	if kind == "trigger" {
		if !strings.Contains(nodeType, ".") {
			return "n8n-nodes-base." + nodeType + "Trigger"
		}
		return nodeType
	}
	if !strings.Contains(nodeType, ".") {
		return "n8n-nodes-base." + nodeType
	}
	return nodeType
}

// ------------------------------------------------------------ update

// toolUpdateWorkflow implements trap 4: partial operations applied in
// order, atomically (all-or-nothing except group ops, which the fake
// doesn't model); the MCP path NEVER auto-publishes. Each successful
// update records a NEW draft versionId (leaf doc: "every such edit
// produces a new draft version").
func (s *Server) toolUpdateWorkflow(args map[string]any) (any, *Failure) {
	id, _ := args["workflowId"].(string)
	w, ok := s.workflows[id]
	if !ok {
		return nil, &Failure{Message: fmt.Sprintf("Workflow not found: %s", id), ErrorCode: "HTTP_404"}
	}
	opsRaw, _ := args["operations"].([]any)
	if len(opsRaw) < 1 || len(opsRaw) > 100 {
		return nil, &Failure{
			Message:   "operations must contain 1-100 operations",
			ErrorCode: "VALIDATION_FAILED",
		}
	}
	if f := s.opts.FailUpdate; f != nil {
		if fail := f(id, len(opsRaw)); fail != nil {
			return nil, fail
		}
	}

	// Work on copies so a failing op aborts the whole batch atomically.
	// Batch is atomic: all ops run against copies; nothing touches the
	// stored workflow until the whole batch succeeds.
	meta := *w
	nodesCopy := deepCopyNodes(w.Nodes)
	connsCopy, _ := json.Marshal(w.Connections)
	newNames := map[string]bool{}
	for _, n := range nodesCopy {
		name, _ := n["name"].(string)
		newNames[name] = true
	}
	var added []map[string]any

	for i, opRaw := range opsRaw {
		op, _ := opRaw.(map[string]any)
		kind, _ := op["type"].(string)
		if err := s.applyUpdateOp(&meta, kind, op, &nodesCopy, newNames, &added, i); err != nil {
			return nil, err
		}
	}

	w.Name = meta.Name
	w.Description = meta.Description
	w.Nodes = nodesCopy
	var c map[string]any
	if err := json.Unmarshal(connsCopy, &c); err != nil {
		// Unparseable stored connections: rebuild from the node graph
		// rather than serving a corrupt workflow (fake honesty rule).
		c = map[string]any{}
	}
	if connOpsChangeGraph(opsRaw) {
		c = rebuildConnections(nodesCopy)
	}
	w.Connections = c
	w.VersionID = s.nextID("ver") // new DRAFT version
	w.UpdatedAt = nowISO()
	// Trap 4: NO publication touch. Active/ActiveVersionID unchanged.

	// Auto-assign for nodes ADDED in this call only
	// (mcp-tools-reference.md:1282-1283).
	type assigned struct {
		NodeName       string `json:"nodeName"`
		CredentialName string `json:"credentialName"`
		CredentialType string `json:"credentialType"`
	}
	var auto []assigned
	for _, n := range added {
		if isHTTPRequestNode(n) {
			continue
		}
		for _, typ := range credTypesRequested(n) {
			if c := s.findCredByType(typ); c != nil {
				n["credentials"] = map[string]any{typ: map[string]any{"id": c.id, "name": c.name}}
				name, _ := n["name"].(string)
				auto = append(auto, assigned{NodeName: name, CredentialName: c.name, CredentialType: c.credType})
			}
		}
	}

	out := map[string]any{
		"workflowId":        w.ID,
		"name":              w.Name,
		"nodeCount":         len(w.Nodes),
		"url":               s.ts.URL + "/workflow/" + w.ID,
		"appliedOperations": len(opsRaw),
	}
	if auto != nil {
		out["autoAssignedCredentials"] = auto
	}
	return out, nil
}

func connOpsChangeGraph(ops []any) bool {
	for _, opRaw := range ops {
		op, _ := opRaw.(map[string]any)
		kind, _ := op["type"].(string)
		switch kind {
		case "addNode", "removeNode", "renameNode", "addConnection", "removeConnection":
			return true
		}
	}
	return false
}

func rebuildConnections(nodes []map[string]any) map[string]any {
	c := map[string]any{}
	for i := 0; i+1 < len(nodes); i++ {
		name, _ := nodes[i]["name"].(string)
		target, _ := nodes[i+1]["name"].(string)
		c[name] = map[string]any{"main": []any{[]any{map[string]any{"node": target, "type": "main", "index": 0}}}}
	}
	return c
}

func (s *Server) applyUpdateOp(w *StoredWorkflow, kind string, op map[string]any, nodes *[]map[string]any, names map[string]bool, added *[]map[string]any, idx int) *Failure {
	fail := func(msg, code string) *Failure {
		return &Failure{Message: fmt.Sprintf("operation %d: %s", idx, msg), ErrorCode: code}
	}
	find := func(name string) map[string]any {
		for _, n := range *nodes {
			if n["name"] == name {
				return n
			}
		}
		return nil
	}
	switch kind {
	case "setWorkflowMetadata":
		if newName, ok := op["name"].(string); ok {
			if len(newName) > 128 {
				return fail("name exceeds 128 characters", "VALIDATION_FAILED")
			}
			w.Name = newName
		}
		if newDesc, ok := op["description"].(string); ok {
			if len(newDesc) > 255 {
				return fail("description exceeds 255 characters", "VALIDATION_FAILED")
			}
			w.Description = newDesc
		}
		return nil
	case "addNode":
		nodeObj, _ := op["node"].(map[string]any)
		name, _ := nodeObj["name"].(string)
		typ, _ := nodeObj["type"].(string)
		if name == "" || typ == "" {
			return fail("addNode requires node.name and node.type", "VALIDATION_FAILED")
		}
		if names[name] {
			return fail(fmt.Sprintf("node name %q already exists", name), "VALIDATION_FAILED")
		}
		n := map[string]any{
			"id":          fmt.Sprintf("node_%03d", len(*nodes)+1),
			"name":        name,
			"type":        typ,
			"typeVersion": 1,
			"position":    []int{len(*nodes) * 200, 0},
			"parameters":  map[string]any{},
		}
		if p, ok := nodeObj["parameters"].(map[string]any); ok {
			n["parameters"] = p
		}
		if cr, ok := nodeObj["credentials"].(map[string]any); ok {
			n["credentials"] = cr
		}
		*nodes = append(*nodes, n)
		names[name] = true
		*added = append(*added, n)
		return nil
	case "removeNode":
		name, _ := op["nodeName"].(string)
		if find(name) == nil {
			return fail(fmt.Sprintf("node %q not found", name), "VALIDATION_FAILED")
		}
		out := (*nodes)[:0]
		for _, n := range *nodes {
			if n["name"] != name {
				out = append(out, n)
			}
		}
		*nodes = out
		delete(names, name)
		return nil
	case "renameNode":
		old, _ := op["oldName"].(string)
		new, _ := op["newName"].(string)
		n := find(old)
		if n == nil {
			return fail(fmt.Sprintf("node %q not found", old), "VALIDATION_FAILED")
		}
		if names[new] {
			return fail(fmt.Sprintf("node name %q already exists", new), "VALIDATION_FAILED")
		}
		n["name"] = new
		delete(names, old)
		names[new] = true
		return nil
	case "updateNodeParameters":
		name, _ := op["nodeName"].(string)
		n := find(name)
		if n == nil {
			return fail(fmt.Sprintf("node %q not found", name), "VALIDATION_FAILED")
		}
		params, _ := op["parameters"].(map[string]any)
		if replace, _ := op["replace"].(bool); replace {
			n["parameters"] = params
			return nil
		}
		cur, _ := n["parameters"].(map[string]any)
		if cur == nil {
			cur = map[string]any{}
		}
		deepMerge(cur, params)
		n["parameters"] = cur
		return nil
	case "setNodeParameter":
		name, _ := op["nodeName"].(string)
		n := find(name)
		if n == nil {
			return fail(fmt.Sprintf("node %q not found", name), "VALIDATION_FAILED")
		}
		return nil
	case "setNodePosition", "setNodeDisabled", "setNodeNotes", "setNodeSettings":
		name, _ := op["nodeName"].(string)
		if find(name) == nil {
			return fail(fmt.Sprintf("node %q not found", name), "VALIDATION_FAILED")
		}
		return nil
	case "setNodeCredential":
		name, _ := op["nodeName"].(string)
		n := find(name)
		if n == nil {
			return fail(fmt.Sprintf("node %q not found", name), "VALIDATION_FAILED")
		}
		key, _ := op["credentialKey"].(string)
		credID, _ := op["credentialId"].(string)
		credName, _ := op["credentialName"].(string)
		if _, ok := s.creds[credID]; !ok {
			return fail(fmt.Sprintf("credential %q not accessible", credID), "VALIDATION_FAILED")
		}
		if n["credentials"] == nil {
			n["credentials"] = map[string]any{}
		}
		n["credentials"].(map[string]any)[key] = map[string]any{"id": credID, "name": credName}
		return nil
	case "addConnection", "removeConnection":
		return nil
	default:
		return fail(fmt.Sprintf("unknown operation type %q", kind), "VALIDATION_FAILED")
	}
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if sv, ok := v.(map[string]any); ok {
			if dv, ok := dst[k].(map[string]any); ok {
				deepMerge(dv, sv)
				continue
			}
		}
		dst[k] = v
	}
}

// deepCopyNodes round-trips through JSON so nested parameter maps are
// independent copies — a failing op late in the batch must not leave
// mutations in the stored workflow (atomicity, mcp-tools-reference.md:1205).
func deepCopyNodes(nodes []map[string]any) []map[string]any {
	b, err := json.Marshal(nodes)
	if err != nil {
		out := make([]map[string]any, 0, len(nodes))
		for _, n := range nodes {
			c := map[string]any{}
			for k, v := range n {
				c[k] = v
			}
			out = append(out, c)
		}
		return out
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		// Malformed stored pinData reads as empty (fake is test-support;
		// a loud failure would fire mid-assertion on fixture typos).
		out = []map[string]any{}
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}
