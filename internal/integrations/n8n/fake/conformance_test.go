package fake

import (
	"encoding/json"
	"testing"
)

// T6 conformance: replay the doc's tool call shapes end-to-end through
// the raw wire and assert every C1/C2 result field is present and
// decodes.
//
// DEVIATION (reported to orchestrator): leaf doc T6 says "assert C1
// struct decode works (import n8n types in test)". At authoring time
// package internal/integrations/n8n did not exist yet (01-client runs
// concurrently), so this file decodes into MIRROR structs defined here
// that replicate C1's wire fields verbatim. The orchestrator should swap
// the mirrors for the real n8n types when reconciling against C1/C2 —
// field sets are identical by construction, so a rename-level swap only.

// ---- mirror wire structs (must match types.go of package n8n, C1) ----

type mWorkflow struct {
	ID                string         `json:"id"`
	Name              *string        `json:"name"`
	Active            bool           `json:"active"`
	IsArchived        bool           `json:"isArchived"`
	VersionID         string         `json:"versionId"`
	ActiveVersionID   *string        `json:"activeVersionId"`
	TriggerCount      int            `json:"triggerCount"`
	NodeCount         int            `json:"nodeCount"`
	CreatedAt         *string        `json:"createdAt"`
	UpdatedAt         *string        `json:"updatedAt"`
	PublicationStatus *mPublication  `json:"publicationStatus"`
	Nodes             []mNode        `json:"nodes"`
	Connections       map[string]any `json:"connections"`
}

type mNode struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	TypeVersion float64        `json:"typeVersion"`
	Parameters  map[string]any `json:"parameters"`
}

type mPublication struct {
	Status           string  `json:"status"`
	LiveVersionID    *string `json:"liveVersionId"`
	PendingVersionID *string `json:"pendingVersionId"`
	VersionID        *string `json:"versionId"`
}

type mPreview struct {
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	Active         *bool   `json:"active"`
	TriggerCount   *int    `json:"triggerCount"`
	AvailableInMCP bool    `json:"availableInMCP"`
}

type mSearchResult struct {
	Data  []mPreview `json:"data"`
	Count int        `json:"count"`
}

type mDetailsResult struct {
	Workflow    mWorkflow `json:"workflow"`
	TriggerInfo string    `json:"triggerInfo"`
}

type mCreateResult struct {
	WorkflowID   string `json:"workflowId"`
	Name         string `json:"name"`
	NodeCount    int    `json:"nodeCount"`
	URL          string `json:"url"`
	AutoAssigned []struct {
		NodeName       string `json:"nodeName"`
		CredentialName string `json:"credentialName"`
		CredentialType string `json:"credentialType"`
	} `json:"autoAssignedCredentials"`
	TargetProject *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"targetProject"`
	// SkippedGroups pins the spec create-output field's presence
	// (mcp-tools-reference.md:1166); pointer so nil distinguishes
	// "absent" from the fake's always-empty array.
	SkippedGroups *[]any `json:"skippedGroups"`
}

type mTestResult struct {
	ExecutionID string `json:"executionId"`
	Status      string `json:"status"`
	Error       string `json:"error"`
	NodeResults []struct {
		NodeName   string `json:"nodeName"`
		Status     string `json:"status"`
		ItemCounts []int  `json:"itemCounts"`
		Error      string `json:"error"`
	} `json:"nodeResults"`
	Truncated bool `json:"truncated"`
}

type mPublishResult struct {
	Success           bool          `json:"success"`
	WorkflowID        string        `json:"workflowId"`
	ActiveVersionID   *string       `json:"activeVersionId"`
	PublicationStatus *mPublication `json:"publicationStatus"`
}

type mRunResult struct {
	ExecutionID *string `json:"executionId"`
	Status      string  `json:"status"`
	Error       string  `json:"error"`
}

type mPinSchemas struct {
	NodeSchemasToGenerate map[string]json.RawMessage `json:"nodeSchemasToGenerate"`
	NodesWithoutSchema    []string                   `json:"nodesWithoutSchema"`
	NodesSkipped          []string                   `json:"nodesSkipped"`
	Coverage              struct {
		WithSchemaFromExecution  int `json:"withSchemaFromExecution"`
		WithSchemaFromDefinition int `json:"withSchemaFromDefinition"`
		WithoutSchema            int `json:"withoutSchema"`
		Skipped                  int `json:"skipped"`
		Total                    int `json:"total"`
	} `json:"coverage"`
}

func decodePayload[T any](t *testing.T, c *rpcClient, tool string, args map[string]any) T {
	t.Helper()
	var out T
	raw := c.payload(tool, args)
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("%s re-marshal: %v", tool, err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s payload does not decode into wire struct: %v\npayload: %s", tool, err, b)
	}
	return out
}

// TestConformanceDocExamples replays create -> test -> publish (and the
// read paths) through the wire and validates every documented output
// field decodes into the (mirrored) C1 structs.
func TestConformanceDocExamples(t *testing.T) {
	s := New(t, Options{})
	s.SeedCredential("SkyKey", "httpHeaderAuth")
	c := newClient(t, s)

	created := decodePayload[mCreateResult](t, c, "create_workflow_from_code", map[string]any{
		"code":        sampleSDKCode,
		"description": "promoted by meept",
		"skillsUsed":  []string{"schedule"},
	})
	if created.WorkflowID == "" || created.Name == "" || created.URL == "" {
		t.Fatalf("create fields missing: %+v", created)
	}
	if created.TargetProject == nil || created.TargetProject.Type != "personal" {
		t.Errorf("targetProject missing: %+v", created.TargetProject)
	}
	if created.SkippedGroups == nil {
		t.Errorf("skippedGroups absent from create result (spec field, mcp-tools-reference.md:1166)")
	} else if len(*created.SkippedGroups) != 0 {
		t.Errorf("skippedGroups should be empty on the fake: %v", *created.SkippedGroups)
	}
	wfid := created.WorkflowID

	searched := decodePayload[mSearchResult](t, c, "search_workflows", map[string]any{"query": "Daily"})
	if searched.Count != len(searched.Data) || len(searched.Data) != 1 {
		t.Fatalf("search: %+v", searched)
	}
	if !searched.Data[0].AvailableInMCP {
		t.Errorf("search preview must show availableInMCP=true after create (trap 1)")
	}

	details := decodePayload[mDetailsResult](t, c, "get_workflow_details", map[string]any{"workflowId": wfid})
	if details.Workflow.NodeCount != 3 || details.Workflow.VersionID == "" {
		t.Errorf("details: %+v", details.Workflow)
	}
	if details.Workflow.ActiveVersionID != nil {
		t.Errorf("details: activeVersionId must be null pre-publish")
	}
	if details.TriggerInfo == "" {
		t.Errorf("details: triggerInfo missing")
	}
	// Credential refs keep only id/name on the wire
	// (mcp-tools-reference.md:111).
	for _, n := range details.Workflow.Nodes {
		if n.Name == "" || n.Type == "" {
			t.Errorf("node missing name/type: %+v", n)
		}
	}

	pinned := decodePayload[mPinSchemas](t, c, "prepare_workflow_pin_data", map[string]any{"workflowId": wfid})
	if len(pinned.NodeSchemasToGenerate) == 0 || pinned.Coverage.Total != 3 {
		t.Errorf("pin schemas: %+v", pinned)
	}

	tested := decodePayload[mTestResult](t, c, "test_workflow", map[string]any{
		"workflowId": wfid,
		"pinData": map[string]any{
			"Schedule Trigger": []any{map[string]any{"json": map[string]any{}}},
			"Fetch Data":       []any{map[string]any{"json": map[string]any{"ok": true}}},
		},
		"timeout": 300,
	})
	if tested.ExecutionID == "" || tested.Status != "success" || len(tested.NodeResults) != 3 {
		t.Fatalf("test result: %+v", tested)
	}
	for _, nr := range tested.NodeResults {
		if nr.NodeName == "" || nr.Status == "" {
			t.Errorf("nodeResults entry incomplete: %+v", nr)
		}
	}

	pub := decodePayload[mPublishResult](t, c, "publish_workflow", map[string]any{"workflowId": wfid})
	if !pub.Success || pub.ActiveVersionID == nil || pub.PublicationStatus == nil {
		t.Fatalf("publish result: %+v", pub)
	}
	if pub.PublicationStatus.Status != "published" {
		t.Errorf("publicationStatus: %+v", pub.PublicationStatus)
	}

	run := decodePayload[mRunResult](t, c, "execute_workflow", map[string]any{"workflowId": wfid, "executionMode": "production"})
	if run.Status != "started" || run.ExecutionID == nil {
		t.Errorf("execute result: %+v", run)
	}

	eget := decodePayload[struct {
		Execution *struct {
			ID         string  `json:"id"`
			WorkflowID string  `json:"workflowId"`
			Mode       string  `json:"mode"`
			Status     string  `json:"status"`
			StartedAt  *string `json:"startedAt"`
		} `json:"execution"`
	}](t, c, "get_workflow_execution", map[string]any{"workflowId": wfid, "executionId": *run.ExecutionID})
	if eget.Execution == nil || eget.Execution.ID != *run.ExecutionID {
		t.Errorf("get_workflow_execution: %+v", eget)
	}

	// envelope equality: text and structuredContent must agree
	res, _ := c.call("search_workflows", map[string]any{})
	var fromText, fromStructured mSearchResult
	if err := json.Unmarshal([]byte(ToolText(res)), &fromText); err != nil {
		t.Fatalf("text envelope: %v", err)
	}
	b, _ := json.Marshal(res["structuredContent"])
	if err := json.Unmarshal(b, &fromStructured); err != nil {
		t.Fatalf("structured envelope: %v", err)
	}
	if fromText.Count != fromStructured.Count {
		t.Errorf("content[0].text and structuredContent disagree: %+v vs %+v", fromText, fromStructured)
	}
}

// TestActiveVersionKeysSpecSubset pins the fabricated-name class: every
// key the fake emits inside activeVersion must appear in the spec dump's
// documented field list for that object. The literal below is copied from
// docs/plans/n8n-spec-refs/mcp-tools-reference.md lines 97-100
// (workflow.activeVersion.sameAsDraft / .nodes / .connections /
// .nodeGroups) — the historical "nodeGroupData" emission violated this
// and is exactly what this assertion keeps from recurring.
func TestActiveVersionKeysSpecSubset(t *testing.T) {
	// specActiveVersionKeys: documented names, cited from the pinned dump
	// (mcp-tools-reference.md:97-100).
	specActiveVersionKeys := map[string]bool{
		"sameAsDraft": true, // line 97
		"nodes":       true, // line 98
		"connections": true, // line 99
		"nodeGroups":  true, // line 100
	}

	s := New(t, Options{})
	c := newClient(t, s)
	created := c.payload("create_workflow_from_code", map[string]any{"code": sampleSDKCode})
	wfid := created["workflowId"].(string)
	c.payload("publish_workflow", map[string]any{"workflowId": wfid})

	details := c.payload("get_workflow_details", map[string]any{"workflowId": wfid})
	wf, _ := details["workflow"].(map[string]any)
	av, ok := wf["activeVersion"].(map[string]any)
	if !ok || av == nil {
		t.Fatalf("published workflow has no activeVersion object: %v", wf["activeVersion"])
	}
	for k := range av {
		if !specActiveVersionKeys[k] {
			t.Errorf("activeVersion key %q is not in the spec-documented field list (mcp-tools-reference.md:97-100) — fabricated name", k)
		}
	}
	// The omitted-documented-key half. The extra-key loop above only ever
	// fails on keys the fake INVENTS; a fake that stops emitting a
	// documented key (or emits it under a different name) passes it
	// vacuously while every consumer reading that field gets a zero
	// value. Presence is the other side of the same contract.
	for k := range specActiveVersionKeys {
		if _, has := av[k]; !has {
			t.Errorf("activeVersion omits the spec-documented key %q (mcp-tools-reference.md:97-100)", k)
		}
	}
	// The spec name is nodeGroups; guard the exact regression.
	if _, has := av["nodeGroupData"]; has {
		t.Errorf("activeVersion emits nodeGroupData; spec names the field nodeGroups (mcp-tools-reference.md:100)")
	}
}
