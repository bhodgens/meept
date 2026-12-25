package n8n

// types.go — wire structs mirroring master.md C2 result fields exactly
// (source of truth: docs/plans/n8n-spec-refs/mcp-tools-reference.md, line
// map in master.md C2). Decoding is permissive: unknown fields are ignored
// (encoding/json default) because n8n adds fields between minor versions
// (leaf 01-client Notes). Optional/newer fields are pointers where absence
// matters to callers.

import "encoding/json"

// ---------------------------------------------------------------------------
// search_workflows (spec ref line 11)
// ---------------------------------------------------------------------------

// SearchQuery are the search_workflows filters. Zero values are omitted
// from the request (server defaults apply).
type SearchQuery struct {
	Query             string
	ProjectID         string
	Tags              []string
	Limit             int
	SortBy            string // "updatedAt:desc" | "updatedAt:asc" | "createdAt:desc" | "createdAt:asc" | "name:asc" | "name:desc"
	FolderID          string // "0" matches project-root workflows only
	IncludeSubfolders *bool  // nil omits (server default true)
	AvailableInMCP    *bool  // nil omits; filter available from n8n 3.7.0
}

// WorkflowPreview is one entry in a search_workflows result (spec ref
// lines 30-43). name/description/active/createdAt/updatedAt/triggerCount/
// parentFolderId are nullable per the doc table.
type WorkflowPreview struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	// TriggerCount is nullable on the wire; plain number (JSON null -> 0).
	TriggerCount   float64       `json:"triggerCount"`
	AvailableInMCP bool          `json:"availableInMCP"`
	ParentFolderID string        `json:"parentFolderId"` // "" at project root or pre-2.37
	Tags           []WorkflowTag `json:"tags"`
}

// WorkflowTag is a tag entry (id + name) shared by search/details results.
type WorkflowTag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ---------------------------------------------------------------------------
// get_workflow_details (spec ref line 55)
// ---------------------------------------------------------------------------

// Workflow is the sanitized workflow object returned by
// get_workflow_details (spec ref lines 74-107), plus TriggerInfo from the
// enclosing result. Node graph fields stay raw: the scanner (C6) consumes
// nodes/connections, and n8n's shapes vary by node type.
type Workflow struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Active          bool            `json:"active"`
	IsArchived      bool            `json:"isArchived"`
	VersionID       string          `json:"versionId"`
	ActiveVersionID string          `json:"activeVersionId"` // "" when nothing published (wire null)
	TriggerCount    int             `json:"triggerCount"`
	NodeCount       int             `json:"nodeCount"`
	CreatedAt       string          `json:"createdAt"`
	UpdatedAt       string          `json:"updatedAt"`
	Settings        json.RawMessage `json:"settings"`
	Connections     json.RawMessage `json:"connections"`
	Nodes           []Node          `json:"nodes"`
	NodeGroups      json.RawMessage `json:"nodeGroups"`
	ActiveVersion   *ActiveVersion  `json:"activeVersion"`
	Tags            []WorkflowTag   `json:"tags"`
	Meta            json.RawMessage `json:"meta"`
	ParentFolderID  string          `json:"parentFolderId"`
	Description     string          `json:"description"`
	Scopes          []string        `json:"scopes"`
	CanExecute      bool            `json:"canExecute"`
	// PublicationStatus is present only when the instance runs the
	// workflow publication service (n8n >= 2.50.0, spec ref line 78).
	// Pointer per master C1: instances < 2.50 omit it; publish logic
	// falls back to comparing ActiveVersionID.
	PublicationStatus *PublicationStatus `json:"publicationStatus"`
	// TriggerInfo: human-readable how-to-trigger text (result-level field,
	// spec ref line 107).
	TriggerInfo string `json:"-"`
}

// Node is a workflow node (credential references arrive stripped to
// id+name, spec ref notes line 111).
type Node struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	TypeVersion float64         `json:"typeVersion"`
	Position    []float64       `json:"position"`
	Parameters  json.RawMessage `json:"parameters"`
	Credentials json.RawMessage `json:"credentials"`
	Disabled    bool            `json:"disabled"`
	Notes       string          `json:"notes"`
}

// ActiveVersion is the published graph section (spec ref lines 96-100).
type ActiveVersion struct {
	SameAsDraft bool            `json:"sameAsDraft"`
	Nodes       []Node          `json:"nodes"`
	Connections json.RawMessage `json:"connections"`
	NodeGroups  json.RawMessage `json:"nodeGroups"`
}

// PublicationStatus mirrors workflow.publicationStatus (spec ref lines
// 78-84; publish_workflow embeds the same shape, spec ref line 266).
type PublicationStatus struct {
	Status string `json:"status"` // in_progress|published|partial|failed|not_published
	// Nullable wire fields decoded as plain strings (JSON null -> "").
	LiveVersionID    string              `json:"liveVersionId"`    // "" when no version is live
	PendingVersionID string              `json:"pendingVersionId"` // non-empty only when status=in_progress
	VersionID        string              `json:"versionId"`
	ErrorMessage     string              `json:"errorMessage"`
	Triggers         []TriggerActivation `json:"triggers"`
}

// TriggerActivation is one entry of publicationStatus.triggers.
type TriggerActivation struct {
	NodeID       string `json:"nodeId"`
	Status       string `json:"status"` // activated|failed
	ErrorMessage string `json:"errorMessage"`
}

// ---------------------------------------------------------------------------
// execute_workflow (spec ref line 118)
// ---------------------------------------------------------------------------

// RunResult is the execute_workflow result (spec ref lines 150-154):
// starts asynchronously; poll GetExecution for completion.
type RunResult struct {
	ExecutionID string `json:"executionId"` // "" if execution couldn't start (wire null)
	Status      string `json:"status"`      // "started" | "error"
	Error       string `json:"error"`
}

// ---------------------------------------------------------------------------
// get_workflow_execution (spec ref line 535)
// ---------------------------------------------------------------------------

// Execution is execution metadata from get_workflow_execution
// (spec ref lines 555-565). Data is raw and only populated when the call
// asked includeData=true (the C1 wrapper does not).
type Execution struct {
	ID             string          `json:"id"`
	WorkflowID     string          `json:"workflowId"`
	Mode           string          `json:"mode"`
	Status         string          `json:"status"`
	StartedAt      string          `json:"startedAt"`
	StoppedAt      string          `json:"stoppedAt"`
	RetryOf        string          `json:"retryOf"`
	RetrySuccessID string          `json:"retrySuccessId"`
	WaitTill       string          `json:"waitTill"`
	Data           json.RawMessage `json:"data"`
}

// ---------------------------------------------------------------------------
// create_workflow_from_code (spec ref line 1135)
// ---------------------------------------------------------------------------

// CreateResult is the create_workflow_from_code result (spec ref lines
// 1156-1181).
type CreateResult struct {
	WorkflowID              string               `json:"workflowId"`
	Name                    string               `json:"name"`
	NodeCount               int                  `json:"nodeCount"`
	URL                     string               `json:"url"`
	AutoAssignedCredentials []AssignedCredential `json:"autoAssignedCredentials"`
	SkippedGroups           []SkippedGroup       `json:"skippedGroups"`
	Warnings                []CreateWarning      `json:"warnings"`
	TargetProject           *ProjectRef          `json:"targetProject"`
	TargetFolder            *FolderRef           `json:"targetFolder"`
	Note                    string               `json:"note"`
}

// AssignedCredential is one autoAssignedCredentials entry (spec ref lines
// 1162-1165).
type AssignedCredential struct {
	NodeName       string `json:"nodeName"`
	CredentialName string `json:"credentialName"`
	CredentialType string `json:"credentialType"`
}

// SkippedGroup is one dropped node group (spec ref lines 1166-1168).
type SkippedGroup struct {
	GroupName string `json:"groupName"`
	Reason    string `json:"reason"`
}

// CreateWarning is one create-time warning (spec ref lines 1169-1173).
type CreateWarning struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	NodeName      string `json:"nodeName,omitempty"`
	ParameterPath string `json:"parameterPath,omitempty"`
}

// ProjectRef is targetProject (spec ref lines 1174-1177).
type ProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"` // personal|team
}

// FolderRef is targetFolder (spec ref line 1178).
type FolderRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ---------------------------------------------------------------------------
// test_workflow (spec ref line 168)
// ---------------------------------------------------------------------------

// TestResult is the test_workflow result (spec ref lines 191-201).
// nodeResults is only present from n8n 3.7.0 with execution:read.
type TestResult struct {
	ExecutionID string       `json:"executionId"`
	Status      string       `json:"status"` // success|error|running|waiting|canceled|crashed|new|unknown
	Error       string       `json:"error"`
	NodeResults []NodeResult `json:"nodeResults"`
	Truncated   bool         `json:"truncated"`
}

// NodeResult is one test_workflow nodeResults entry (spec ref lines
// 196-200).
type NodeResult struct {
	NodeName   string `json:"nodeName"`
	Status     string `json:"status"`
	ItemCounts []int  `json:"itemCounts"`
	Error      string `json:"error"`
}

// ---------------------------------------------------------------------------
// prepare_workflow_pin_data (spec ref line 212)
// ---------------------------------------------------------------------------

// PinSchemas is the prepare_workflow_pin_data result (spec ref lines
// 226-236). NodeSchemasToGenerate maps node name -> JSON Schema object.
type PinSchemas struct {
	NodeSchemasToGenerate map[string]json.RawMessage `json:"nodeSchemasToGenerate"`
	NodesWithoutSchema    []string                   `json:"nodesWithoutSchema"`
	NodesSkipped          []string                   `json:"nodesSkipped"`
	Coverage              PinCoverage                `json:"coverage"`
}

// PinCoverage is the coverage statistics block of PinSchemas.
type PinCoverage struct {
	WithSchemaFromExecution  float64 `json:"withSchemaFromExecution"`
	WithSchemaFromDefinition float64 `json:"withSchemaFromDefinition"`
	WithoutSchema            float64 `json:"withoutSchema"`
	Skipped                  float64 `json:"skipped"`
	Total                    float64 `json:"total"`
}

// ---------------------------------------------------------------------------
// publish_workflow (spec ref line 244)
// ---------------------------------------------------------------------------

// PublishResult is the publish_workflow result (spec ref lines 261-269).
// PublicationStatus is *PublicationStatus: absent on instances < 2.50 or
// with N8N_USE_WORKFLOW_PUBLICATION_SERVICE=false (spec ref line 274) —
// callers fall back to comparing ActiveVersionID (master C1).
type PublishResult struct {
	Success           bool               `json:"success"`
	WorkflowID        string             `json:"workflowId"`
	ActiveVersionID   string             `json:"activeVersionId"` // "" when nothing live (wire null)
	PublicationStatus *PublicationStatus `json:"publicationStatus"`
	Error             string             `json:"error"`
	// Reason: why a review blocked publication — review_pending |
	// changes_requested | review_required (TERMINAL under C7).
	Reason    string `json:"reason"`
	VersionID string `json:"versionId"`
}
