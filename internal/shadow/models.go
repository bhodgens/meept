package shadow

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bhodgens/meept/internal/llm"
)

// Preference indicates which response was preferred.
type Preference string

const (
	PreferenceStudent Preference = "student"
	PreferenceTeacher Preference = "teacher"
	PreferenceTie     Preference = "tie"
)

// Domain categorizes the type of content.
type Domain string

const (
	DomainCode      Domain = "code"
	DomainGeneral   Domain = "general"
	DomainPlanning  Domain = "planning"
	DomainDebugging Domain = "debugging"
	DomainAnalysis  Domain = "analysis"
)

// TaskType categorizes the type of task.
type TaskType string

const (
	TaskTypeChat      TaskType = "chat"
	TaskTypeToolUse   TaskType = "tool_use"
	TaskTypeReasoning TaskType = "reasoning"
	TaskTypeMultiStep TaskType = "multi_step"
)

// Message role constants.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// ShadowSchemaVersion is the schema version of the shadow record message
// payload stored in shadow_records.messages_json (session-fidelity C-C4):
//
//	version 1: [{role, content}]
//	version 2: [{role, content, reasoning?, tool_calls?: [{tool_call_id,
//	             name, arguments, result, seq}], toolset_hash?}]
//
// v2 is additive over v1: every v2 field is omitempty, so legacy v1 rows
// decode with empty new fields and new rows stay readable by v1 tools that
// ignore unknown keys. The shape version is not stored per row; the store
// reads both shapes indistinguishably.
const ShadowSchemaVersion = 2

// Classification keyword constants used across classifier, manager, and middleware.
const (
	KwFix      = "fix"
	KwFunction = "function"
	KwAnalyze  = "analyze"
	KwEvaluate = "evaluate"
	KwFirst    = "first"
	KwThen     = "then"
)

// Message represents a chat message for storage (schema v2, C-C4).
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Reasoning carries the assistant's chain-of-thought for this message
	// when the provider exposed it on a separate channel.
	Reasoning string `json:"reasoning,omitempty"`
	// ToolCalls carries the structured tool calls this assistant message
	// emitted, with their per-row dense sequence and (when captured)
	// execution result.
	ToolCalls []MessageToolCall `json:"tool_calls,omitempty"`
	// ToolsetHash is the canonical hash of the tool declaration slice
	// offered to the model for this message's request (session-fidelity
	// C-C3); resolves to the metrics tool_schema_blobs row.
	ToolsetHash string `json:"toolset_hash,omitempty"`
}

// MessageToolCall is the structured per-call record inside a shadow Message
// (schema v2, C-C4): tool_call_id/name/arguments identify the call, result
// carries the tool-role reply content when known, and seq is the dense
// 0..N-1 position of the call within its assistant message row.
type MessageToolCall struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result"`
	Seq        int    `json:"seq"`
}

// messagesFromLLM converts an llm chat history plus the captured assistant
// response into the shadow v2 message shape. Assistant history messages that
// carry tool calls become structured tool_calls entries (dense seq per
// message row) with their result filled from matching role=tool replies. The
// response itself is appended as the final assistant message carrying its
// reasoning, structured tool calls, and the request's toolset hash.
func messagesFromLLM(history []llm.ChatMessage, response *llm.Response, toolsetHash string) []Message {
	results := make(map[string]string)
	for _, m := range history {
		if m.Role == llm.RoleTool && m.ToolCallID != "" {
			results[m.ToolCallID] = m.Content
		}
	}

	out := make([]Message, 0, len(history)+1)
	for _, m := range history {
		msg := Message{
			Role:    string(m.Role),
			Content: m.Content,
		}
		if m.Role == llm.RoleAssistant && len(m.ToolCalls) > 0 {
			msg.ToolCalls = structuredToolCalls(m.ToolCalls, results)
		}
		out = append(out, msg)
	}

	if response != nil {
		resp := Message{
			Role:        RoleAssistant,
			Content:     response.Content,
			Reasoning:   response.Reasoning,
			ToolsetHash: toolsetHash,
		}
		if len(response.ToolCalls) > 0 {
			resp.ToolCalls = structuredToolCalls(response.ToolCalls, results)
		}
		out = append(out, resp)
	}
	return out
}

// structuredToolCalls maps llm tool calls to the structured shadow shape with
// a dense per-message seq and any matched tool-role result.
func structuredToolCalls(calls []llm.ToolCall, results map[string]string) []MessageToolCall {
	out := make([]MessageToolCall, 0, len(calls))
	for i, tc := range calls {
		out = append(out, MessageToolCall{
			ToolCallID: tc.ID,
			Name:       tc.Function.Name,
			Arguments:  tc.Function.Arguments,
			Result:     results[tc.ID],
			Seq:        i,
		})
	}
	return out
}

// messagesToolsetHash returns the last non-empty toolset hash carried by a
// message slice ("" when none — legacy v1 rows).
func messagesToolsetHash(messages []Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].ToolsetHash != "" {
			return messages[i].ToolsetHash
		}
	}
	return ""
}

// ToolsetHash returns the toolset hash carried by the record's messages, or
// "" for legacy v1 records.
func (r *ShadowRecord) ToolsetHash() string {
	return messagesToolsetHash(r.Messages)
}

// ShadowRecord captures a student response and optional teacher response.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ShadowRecord struct {
	ID               string     `json:"id"`
	CreatedAt        time.Time  `json:"created_at"`
	ConversationID   string     `json:"conversation_id"`
	Messages         []Message  `json:"messages"`
	StudentModel     string     `json:"student_model"`
	StudentContent   string     `json:"student_content"`
	StudentTokensIn  int        `json:"student_tokens_in"`
	StudentTokensOut int        `json:"student_tokens_out"`
	TeacherModel     string     `json:"teacher_model,omitempty"`
	TeacherContent   string     `json:"teacher_content,omitempty"`
	QualityScore     float64    `json:"quality_score"`
	Preference       Preference `json:"preference"`
	Domain           Domain     `json:"domain"`
	TaskType         TaskType   `json:"task_type"`
	// RoutingPath captures the skill or alias context that routed this interaction
	// (e.g. "skill:coding" or "alias:default"). Populated from agent-loop context
	// at capture time. Not persisted in shadow_records — flows transiently into
	// PreferencePair via NewPreferencePair.
	RoutingPath string `json:"routing_path,omitempty"`
	// EvalPassed is an optional oracle verdict from an eval harness. When
	// non-nil it dominates heuristic correctness scoring (see scorer.go).
	// It is a transient in-memory field: the shadow_records schema does not
	// persist it, and it flows into scoring/export at capture time.
	EvalPassed    *bool `json:"eval_passed,omitempty"`
	IsHighQuality bool  `json:"is_high_quality"`
}

// NewShadowRecord creates a new shadow record with generated ID.
func NewShadowRecord(convID string, messages []Message, studentModel, studentContent string) *ShadowRecord {
	return &ShadowRecord{
		ID:             uuid.New().String(),
		CreatedAt:      time.Now().UTC(),
		ConversationID: convID,
		Messages:       messages,
		StudentModel:   studentModel,
		StudentContent: studentContent,
		Preference:     PreferenceTie,
		Domain:         DomainGeneral,
		TaskType:       TaskTypeChat,
	}
}

// MessagesJSON returns the messages as a JSON string.
func (r *ShadowRecord) MessagesJSON() string {
	data, err := json.Marshal(r.Messages)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// SetMessagesFromJSON parses messages from JSON.
func (r *ShadowRecord) SetMessagesFromJSON(data string) error {
	return json.Unmarshal([]byte(data), &r.Messages)
}

// HasTeacherResponse returns true if teacher response is available.
func (r *ShadowRecord) HasTeacherResponse() bool {
	return r.TeacherContent != ""
}

// PreferencePair represents a DPO training pair.
type PreferencePair struct {
	ID               string     `json:"id"`
	SourceRecordID   string     `json:"source_record_id"`
	PromptMessages   []Message  `json:"prompt_messages"`
	ChosenResponse   string     `json:"chosen_response"`
	ChosenModel      string     `json:"chosen_model"`
	RejectedResponse string     `json:"rejected_response"`
	RejectedModel    string     `json:"rejected_model"`
	Margin           float64    `json:"margin"`
	Domain           Domain     `json:"domain,omitempty"`
	TaskType         TaskType   `json:"task_type,omitempty"`
	RoutingPath      string     `json:"routing_path,omitempty"` // alias/skill context from the original decision
	ExportedAt       *time.Time `json:"exported_at,omitempty"`
}

// NewPreferencePair creates a preference pair from a shadow record.
func NewPreferencePair(record *ShadowRecord, studentScore, teacherScore float64) *PreferencePair {
	pair := &PreferencePair{
		ID:             uuid.New().String(),
		SourceRecordID: record.ID,
		PromptMessages: record.Messages,
		Domain:         record.Domain,
		TaskType:       record.TaskType,
		RoutingPath:    record.RoutingPath,
	}

	margin := teacherScore - studentScore

	if margin > 0 {
		// Teacher is better
		pair.ChosenResponse = record.TeacherContent
		pair.ChosenModel = record.TeacherModel
		pair.RejectedResponse = record.StudentContent
		pair.RejectedModel = record.StudentModel
		pair.Margin = margin
	} else {
		// Student is better or tie
		pair.ChosenResponse = record.StudentContent
		pair.ChosenModel = record.StudentModel
		pair.RejectedResponse = record.TeacherContent
		pair.RejectedModel = record.TeacherModel
		pair.Margin = -margin
	}

	return pair
}

// PromptJSON returns the prompt messages as JSON.
func (p *PreferencePair) PromptJSON() string {
	data, err := json.Marshal(p.PromptMessages)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// SetPromptFromJSON parses prompt messages from JSON.
func (p *PreferencePair) SetPromptFromJSON(data string) error {
	return json.Unmarshal([]byte(data), &p.PromptMessages)
}

// ToolsetHash returns the toolset hash carried by the pair's prompt messages,
// or "" for legacy v1 pairs.
func (p *PreferencePair) ToolsetHash() string {
	return messagesToolsetHash(p.PromptMessages)
}

// FewShotExample represents a high-quality example for in-context learning.
type FewShotExample struct {
	ID                string    `json:"id"`
	SourceRecordID    string    `json:"source_record_id"`
	Domain            Domain    `json:"domain"`
	TaskType          TaskType  `json:"task_type"`
	UserMessage       string    `json:"user_message"`
	AssistantResponse string    `json:"assistant_response"`
	QualityScore      float64   `json:"quality_score"`
	UsageCount        int       `json:"usage_count"`
	CreatedAt         time.Time `json:"created_at"`
	EmbeddingJSON     string    `json:"embedding_json,omitempty"`
}

// NewFewShotExample creates a few-shot example from a shadow record.
func NewFewShotExample(record *ShadowRecord) *FewShotExample {
	// Get the last user message
	var userMsg string
	for _, v := range slices.Backward(record.Messages) {
		if v.Role == RoleUser {
			userMsg = v.Content
			break
		}
	}

	// Use the best response (teacher if available and better, else student)
	response := record.StudentContent
	if record.HasTeacherResponse() && record.Preference == PreferenceTeacher {
		response = record.TeacherContent
	}

	return &FewShotExample{
		ID:                uuid.New().String(),
		SourceRecordID:    record.ID,
		Domain:            record.Domain,
		TaskType:          record.TaskType,
		UserMessage:       userMsg,
		AssistantResponse: response,
		QualityScore:      record.QualityScore,
		UsageCount:        0,
		CreatedAt:         time.Now().UTC(),
	}
}

// Adapter represents a trained LoRA/soft-prompt adapter.
type Adapter struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	ModelBase        string    `json:"model_base"`
	AdapterType      string    `json:"adapter_type"` // "lora", "soft_prompt"
	AdapterPath      string    `json:"adapter_path"`
	SourceTrainingDB string    `json:"source_training_db"`
	TrainingRecords  int       `json:"training_records"`
	IsActive         bool      `json:"is_active"`
	CreatedAt        time.Time `json:"created_at"`
}

// NewAdapter creates a new adapter record.
func NewAdapter(name, modelBase, adapterType, path string) *Adapter {
	return &Adapter{
		ID:          uuid.New().String(),
		Name:        name,
		ModelBase:   modelBase,
		AdapterType: adapterType,
		AdapterPath: path,
		IsActive:    false,
		CreatedAt:   time.Now().UTC(),
	}
}

// TrainingRun tracks a training session for reproducibility.
type TrainingRun struct {
	ID          string     `json:"id"`
	AdapterID   string     `json:"adapter_id"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	RecordsUsed int        `json:"records_used"`
	ConfigJSON  string     `json:"config_json"`
	FinalLoss   float64    `json:"final_loss"`
	EvalScore   float64    `json:"eval_score"`
}

// NewTrainingRun creates a new training run record.
func NewTrainingRun(adapterID string, config any) *TrainingRun {
	configData, err := json.Marshal(config)
	if err != nil {
		configData = []byte("{}")
	}
	return &TrainingRun{
		ID:         uuid.New().String(),
		AdapterID:  adapterID,
		StartedAt:  time.Now().UTC(),
		ConfigJSON: string(configData),
	}
}

// Complete marks the training run as completed.
func (r *TrainingRun) Complete(finalLoss, evalScore float64) {
	now := time.Now().UTC()
	r.CompletedAt = &now
	r.FinalLoss = finalLoss
	r.EvalScore = evalScore
}

// ShadowStats holds statistics about shadow training data.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ShadowStats struct {
	TotalRecords      int            `json:"total_records"`
	HighQualityCount  int            `json:"high_quality_count"`
	PreferencePairs   int            `json:"preference_pairs"`
	FewShotExamples   int            `json:"fewshot_examples"`
	RecordsByDomain   map[string]int `json:"records_by_domain"`
	RecordsByTaskType map[string]int `json:"records_by_task_type"`
	AvgQualityScore   float64        `json:"avg_quality_score"`
	TeacherQueries    int            `json:"teacher_queries_today"`
	TeacherCostToday  float64        `json:"teacher_cost_today"`
}

// NewShadowStats creates an empty stats object.
func NewShadowStats() *ShadowStats {
	return &ShadowStats{
		RecordsByDomain:   make(map[string]int),
		RecordsByTaskType: make(map[string]int),
	}
}
