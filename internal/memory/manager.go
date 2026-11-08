package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory/memvid"
	"github.com/bhodgens/meept/internal/memory/vector"
	"github.com/bhodgens/meept/internal/security"
)

// VectorSearchResult represents a single result from vector similarity search.
type VectorSearchResult struct {
	MemoryID         string
	Content          string
	Metadata         map[string]any
	RelevanceScore   float64
	VectorSimilarity float64
}

// VectorSearcher is the interface the Manager uses for semantic/vector search.
// This avoids an import cycle between the memory and memory/vector packages.
type VectorSearcher interface {
	Search(ctx context.Context, query string, limit int) ([]VectorSearchResult, error)
}

// Manager is the unified facade over episodic, task, and personality memory.
// It provides a single entry-point for the rest of meept to interact with
// the memory system. Supports memvid as primary backend with SQLite fallback.
type Manager struct {
	config         config.MemoryConfig
	memvidCfg      config.MemvidConfig
	distributedCfg config.DistributedMemoryConfig
	dataDir        string

	// Memvid client (primary backend when configured)
	memvid    *memvid.Client
	useMemvid bool // true if memvid is active for Store/Search

	// SQLite backends (fallback or when explicitly configured)
	episodic    *EpisodicMemory
	task        *TaskMemory
	personality *PersonalityMemory

	// Knowledge graph for relationship tracking and PageRank scoring
	graph *KnowledgeGraph

	// Distributed sync (when distributed_memory.enabled && mode == "distributed")
	distributed bool

	// Usefulness vote store (leaf: memory usefulness scoring). Lazily
	// initialized on first RecordVote; nil until then.
	voteOnce sync.Once
	voteErr  error
	votes    *voteStore

	// Typed user-memory facts (harness-eval leaf 12). Nil until
	// OpenFactStore is called; accessor is nil-safe.
	factStore *FactStore

	consolidator *Consolidator
	initialized  bool
	mu           sync.RWMutex
	logger       *slog.Logger

	// Security components for memory store validation
	sanitizer   *security.InputSanitizer
	securityCfg config.MemorySecurityConfig

	// LLM client for intelligent summarization (optional; nil falls back to date-based grouping)
	llm llm.Chatter

	// Embedder for semantic similarity clustering (optional; nil falls back to LLM/date grouping).
	// S3-3 FIX: wired through to Consolidator so MergeRelated can use semantic clustering.
	embedder EmbeddingProvider

	// Vector store for semantic search (optional; nil means semantic search unavailable)
	vectorStore VectorSearcher

	// Epistemic detector for post-Store relationship detection (optional).
	// When non-nil and a stored memory has an epistemic type, DetectRelationships
	// runs in a background goroutine. See SetEpistemicDetector.
	detector *EpistemicDetector

	// Bridge shard store (branch 09, optional). See SetBridgeStore.
	bridgeStore *BridgeStore

	// Prefetch cache and service for automatic context retrieval (Hermes pattern)
	prefetchCache    sync.Map // map[string]string - query -> cached context
	prefetchQueue    chan prefetchRequest
	prefetchShutdown chan struct{}
	prefetchWg       sync.WaitGroup
	prefetchCancel   context.CancelFunc // cancels worker context; called before Wait() in stopPrefetchServiceLocked

	// Epistemic context for background relationship detection goroutines.
	// Cancelled in Close() before prefetch shutdown so in-flight detection
	// goroutines stop promptly.
	epistemicCtx    context.Context
	epistemicCancel context.CancelFunc

	// CalibrationLogger records promote/reject verdicts on auto-claims
	// (confidence calibration dataset). Nil = disabled.
	calibration *CalibrationLogger

	// verdictAuditor receives one audit record per claim verdict (leaf
	// T03-L1). Nil = auditing disabled (best-effort, never blocks).
	verdictAuditor VerdictAuditor

	// DualStore reference for cluster-aware routing (Phase 3 dual-DB).
	// When non-nil, the manager can publish local memory writes to gossip
	// peers via the DualStore's GossipPublisher. The existing storeViaSQLite
	// / storeViaMemvid paths are unchanged — the DualStore is purely
	// additive for cluster sync. SetDualStore is nil-guarded.
	dualStore *DualStore

	// Distillation state (loop-economics leaf 15). distillQ holds pending
	// reflection "pattern" items drained on evolver-cycle timing;
	// distillSummarizer is an optional test override for the LLM path.
	distillQ          *distillQueue
	distillSummarizer DistillSummarizer
}

// prefetchRequest represents a request to prefetch context for a query.
type prefetchRequest struct {
	query    string
	maxItems int
}

// ManagerConfig holds configuration for creating a Manager.
type ManagerConfig struct {
	// Config is the memory configuration from meept.toml.
	Config config.MemoryConfig
	// MemvidConfig is the memvid service configuration.
	MemvidConfig config.MemvidConfig
	// DistributedConfig is the distributed memory sync configuration.
	DistributedConfig config.DistributedMemoryConfig
	// Logger for operations.
	Logger *slog.Logger
	// Sanitizer is the input sanitizer for memory store validation.
	Sanitizer *security.InputSanitizer
	// SecurityConfig is the memory security configuration.
	SecurityConfig config.MemorySecurityConfig
	// LLM is an optional chat client used for intelligent memory summarization.
	// If nil, the consolidator falls back to naive date-based grouping.
	LLM llm.Chatter
	// Embedder is an optional embedding provider for semantic similarity clustering.
	// If set, the consolidator's MergeRelated will cluster memories by embedding
	// similarity before falling back to LLM or date-based grouping.
	Embedder EmbeddingProvider
	// VectorStore is an optional vector store for semantic search.
	// If nil, SearchSemantic and SearchHybrid will fall back to keyword search.
	VectorStore VectorSearcher
}

// NewManager creates a new memory manager.
func NewManager(cfg ManagerConfig) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Manager{
		config:         cfg.Config,
		memvidCfg:      cfg.MemvidConfig,
		distributedCfg: cfg.DistributedConfig,
		logger:         cfg.Logger,
		sanitizer:      cfg.Sanitizer,
		securityCfg:    cfg.SecurityConfig,
		llm:            cfg.LLM,
		embedder:       cfg.Embedder,
		vectorStore:    cfg.VectorStore,
		distillQ:       &distillQueue{},
	}
}

// Initialize bootstraps every enabled memory subsystem.
func (m *Manager) Initialize(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.initialized {
		return nil
	}

	// Expand data directory path
	dataDir := m.config.DataDir
	if dataDir == "" {
		dataDir = "~/.meept/memory"
	}
	if dataDir != "" && dataDir[0] == '~' {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("failed to get home directory: %w", err)
		}
		dataDir = filepath.Join(home, dataDir[1:])
	}
	m.dataDir = dataDir

	//nolint:gosec // user config directory/file permissions
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}

	// Determine backend strategy. Backend values:
	//   - "local"  (default): built-in SQLite store, no service attempt
	//   - "sqlite": legacy alias of "local" (explicit, not fallthrough)
	//   - "memvid": legacy name - try the memvid service when [memvid]
	//     enabled = true, fall back to the local store otherwise
	//   - "": unset - historically behaved like "memvid", so it keeps
	//     that exact behavior instead of silently changing
	var wantMemvid, wantSQLite bool
	switch m.config.Backend {
	case config.MemoryBackendLocal, config.MemoryBackendSQLite:
		// Built-in local store.
		wantSQLite = true
	// Legacy value: MemoryBackendMemvid is the pre-rename name. The
	// deprecated constant is the VALUE being handled here, not a use of
	// the deprecated API — keep the symbolic reference so config
	// round-trips stay coupled to the schema constant.
	case "", config.MemoryBackendMemvid: //nolint:staticcheck // legacy memvid alias is the switch-case subject, not a deprecated-API use
		// Legacy value: attempt the memvid service (aliasing preserves the
		// old behavior exactly), falling back to the local store below.
		wantMemvid = true
		if wantMemvid && m.memvidCfg.Enabled {
			m.memvid = memvid.NewClient(memvid.ClientConfig{
				Endpoint: m.memvidCfg.Endpoint,
				Zone:     "default",
				Timeout:  time.Duration(m.memvidCfg.Timeout) * time.Second,
			})

			if m.memvid.IsAvailable(ctx) {
				m.useMemvid = true
				m.logger.Info("Memvid backend active",
					"endpoint", m.memvidCfg.Endpoint,
				)
			} else {
				m.logger.Warn("Memvid configured but unavailable, falling back to local SQLite store",
					"endpoint", m.memvidCfg.Endpoint,
				)
				m.memvid = nil
			}
		} else {
			m.logger.Info("Memvid backend selected but not enabled in [memvid] config, using the built-in local store")
		}
	default:
		// Unknown backend value: log a warning and fall back to the built-in
		// local store. Deliberately does NOT attempt memvid (unlike the
		// empty/memvid case): a typo must not silently enable a remote
		// backend the operator never named.
		m.logger.Warn("unknown memory backend value, falling back to local store", "backend", m.config.Backend)
		wantSQLite = true
	}

	// Initialize SQLite backends when needed (explicit sqlite backend, or memvid fallback)
	if wantSQLite || !m.useMemvid {
		if err := m.initSQLiteBackends(ctx); err != nil {
			return err
		}
	}

	// Personality always uses local storage (markdown files, not suited for memvid)
	if m.config.Personality.Enabled {
		personalityDir := filepath.Join(dataDir, "personality")
		m.personality = NewPersonalityMemory(PersonalityMemoryConfig{
			DataDir: personalityDir,
			Logger:  m.logger.With("subsystem", "personality"),
		})
		if err := m.personality.Load(ctx); err != nil { //nolint:mutexio // one-time init; m.mu serializes initialization, not concurrent request state
			return fmt.Errorf("failed to load personality: %w", err)
		}
		m.logger.Info("Personality model loaded")
	} else {
		m.logger.Info("Personality model disabled by configuration")
	}

	// Initialize consolidator with backend abstraction
	var consolidationBackend ConsolidationBackend
	if m.useMemvid && m.memvid != nil {
		consolidationBackend = NewMemvidConsolidationBackend(m.memvid, "episodic")
	} else {
		consolidationBackend = NewSQLiteConsolidationBackend(m.episodic, m.task, m)
	}
	m.consolidator = NewConsolidator(ConsolidatorConfig{
		Manager:  m,
		Backend:  consolidationBackend,
		Logger:   m.logger.With("subsystem", "consolidator"),
		LLM:      m.llm,
		Embedder: m.embedder,
	})

	// Initialize knowledge graph
	graphDir := filepath.Join(dataDir, "graph")
	m.graph = NewKnowledgeGraph(KnowledgeGraphConfig{
		DataDir: graphDir,
		Logger:  m.logger.With("subsystem", "graph"),
	})
	if err := m.graph.Initialize(ctx); err != nil {
		m.logger.Warn("Failed to initialize knowledge graph", "error", err)
		// Graph is optional, continue without it
		m.graph = nil
	} else {
		m.logger.Info("Knowledge graph initialized")
	}

	// Check if distributed mode is enabled
	m.distributed = m.distributedCfg.Enabled && m.distributedCfg.Mode == "distributed"

	// Create epistemic context for background relationship detection.
	// Cancelled in Close() so in-flight detection goroutines stop promptly.
	m.epistemicCtx, m.epistemicCancel = context.WithCancel(context.Background())

	backend := "sqlite"
	if m.useMemvid {
		backend = "memvid"
	}
	m.initialized = true
	m.logger.Info("MemoryManager fully initialized",
		"backend", backend,
		"data_dir", dataDir,
		"graph_enabled", m.graph != nil,
		"distributed", m.distributed,
	)
	return nil
}

// initSQLiteBackends initializes the SQLite-based episodic and task memory.
func (m *Manager) initSQLiteBackends(ctx context.Context) error {
	if m.config.Episodic.Enabled {
		episodicDir := filepath.Join(m.dataDir, "episodic")
		episodic, err := NewEpisodicMemory(EpisodicConfig{
			DataDir: episodicDir,
			Logger:  m.logger.With("subsystem", "episodic"),
		})
		if err != nil {
			return fmt.Errorf("failed to create episodic memory: %w", err)
		}
		m.episodic = episodic
		if err := m.episodic.Initialize(ctx); err != nil {
			return fmt.Errorf("failed to initialize episodic memory: %w", err)
		}
		fts5Status := "FTS5"
		if !m.episodic.HasFTS5() {
			fts5Status = "LIKE-fallback"
		}
		m.logger.Info("Episodic memory subsystem initialized",
			"backend", "SQLite",
			"search", fts5Status,
		)
	} else {
		m.logger.Info("Episodic memory disabled by configuration")
	}

	if m.config.Task.Enabled {
		taskDir := filepath.Join(m.dataDir, "task")
		domains := m.config.Task.Domains
		if len(domains) == 0 {
			domains = []string{DomainGeneral, DomainCode, DomainCommands}
		}
		taskMem, err := NewTaskMemory(TaskMemoryConfig{
			DataDir: taskDir,
			Domains: domains,
			Logger:  m.logger.With("subsystem", "task"),
		})
		if err != nil {
			return fmt.Errorf("failed to create task memory: %w", err)
		}
		m.task = taskMem
		if err := m.task.Initialize(ctx); err != nil {
			return fmt.Errorf("failed to initialize task memory: %w", err)
		}
		fts5Status := "FTS5"
		if !m.task.HasFTS5() {
			fts5Status = "LIKE-fallback"
		}
		m.logger.Info("Task memory subsystem initialized",
			"backend", "SQLite",
			"search", fts5Status,
			"domains", domains,
		)
	} else {
		m.logger.Info("Task memory disabled by configuration")
	}

	return nil
}

// memvidZone maps a MemoryType to a memvid zone name.
func memvidZone(memType MemoryType, category string) string {
	switch memType {
	case MemoryTypeEpisodic:
		return "episodic"
	case MemoryTypeTask:
		if category != "" {
			return "task:" + category
		}
		return "task:general"
	case MemoryTypePersonality:
		return "personality"
	default:
		return "default"
	}
}

// Store persists content in the appropriate memory subsystem.
func (m *Manager) Store(ctx context.Context, mem Memory) (string, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return "", errors.New("memory manager not initialized")
	}
	// Check security configuration
	securityEnabled := m.securityCfg.Enabled
	failClosed := m.securityCfg.FailClosed
	logBlocked := m.securityCfg.LogBlocked
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	// Security scan before storage (if enabled)
	if securityEnabled && m.sanitizer != nil {
		result := m.sanitizer.Sanitize(mem.Content)
		if len(result.ThreatsDetected) > 0 {
			// Build threat summary for logging
			threats := make([]string, len(result.ThreatsDetected))
			for i, t := range result.ThreatsDetected {
				threats[i] = t.Type
			}
			if logBlocked {
				m.logger.Warn("Memory store blocked by security scanner",
					"threats", strings.Join(threats, ", "),
					"agent_id", mem.AgentID,
				)
			}
			if failClosed {
				return "", fmt.Errorf("memory content failed security scan: %s", strings.Join(threats, ", "))
			}
			// If not fail-closed, log and continue (sanitized content)
			mem.Content = result.CleanText
		}
	} else if securityEnabled && m.sanitizer == nil && failClosed {
		// Security enabled but sanitizer not available - fail closed
		return "", errors.New("memory security enabled but sanitizer not initialized")
	}

	// Character limit enforcement (after security scan)
	// Note: ProjectPath is not available on Memory struct, use empty string for global defaults
	limits := m.config.GetLimitsForProject("")
	var limit config.MemoryCategoryLimit
	switch mem.Type {
	case MemoryTypeEpisodic:
		limit = limits.Episodic
	case MemoryTypeTask:
		switch mem.Category {
		case "code":
			limit = limits.TaskCode
		case "commands":
			limit = limits.TaskCommands
		default:
			limit = limits.TaskGeneral
		}
	case MemoryTypePersonality:
		limit = limits.Personality
	default:
		// No limit for unknown types
		limit = config.MemoryCategoryLimit{Enabled: false}
	}

	// Enforce limit
	if limit.Enabled && len(mem.Content) > limit.CharacterLimit {
		return "", fmt.Errorf("memory content exceeds limit of %d characters", limit.CharacterLimit)
	}

	// Scope stamping (01-scope-schema T1): metadata["scope"] is the
	// portable storage truth (dual-store/memvid paths read metadata; the
	// SQLite scope column is query-time defense-in-depth). Empty Scope
	// stores as "global" so unscoped writers keep legacy
	// (everywhere-visible) behavior.
	scope := mem.Scope
	if scope == "" {
		scope = ScopeGlobal
	}
	if mem.Metadata == nil {
		mem.Metadata = make(map[string]any)
	}
	if _, exists := mem.Metadata["scope"]; !exists {
		mem.Metadata["scope"] = string(scope)
	}

	// Route through memvid when active
	var id string
	var storeErr error
	if useMemvid && m.memvid != nil {
		id, storeErr = m.storeViaMemvid(ctx, mem)
	} else {
		// SQLite fallback
		id, storeErr = m.storeViaSQLite(ctx, mem)
	}
	if storeErr != nil {
		return "", storeErr
	}

	// DualStore mirror: if a DualStore is wired, replicate the memory so that
	// cluster gossip peers receive it. Skipped for memories that originated
	// from a remote node (metadata["source_node"] set to a non-local value),
	// which prevents echo loops when consuming gossip events.
	//
	// The DualStore has its own separate local.db; this is a mirror write,
	// not a duplicate of the local episodic_memories.db / task.db write.
	m.maybeMirrorToDualStore(ctx, mem, id)

	// Epistemic post-Store hook: run detection in a background goroutine.
	// Uses the manager's epistemic context (cancelled in Close()) so that
	// detection does not outlive the manager. Tracked via prefetchWg so
	// that Close() waits for in-flight detection before shutting down.
	//
	// The Consolidator also runs a full pass over epistemic memories added
	// since the last consolidation to catch relationships that depend on
	// the evolving comparison set. See Consolidator.runEpistemicDetectionPass.
	m.mu.RLock()
	detector := m.detector
	epistemicCtx := m.epistemicCtx
	m.mu.RUnlock()
	if detector != nil && IsEpistemicType(mem.Type) && id != "" {
		mem.ID = id
		m.prefetchWg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					m.logger.Warn("epistemic detection panic recovered", "memory_id", id, "panic", r)
				}
			}()
			edges, derr := detector.DetectRelationships(epistemicCtx, mem)
			if derr != nil {
				if !errors.Is(derr, context.Canceled) {
					m.logger.Warn("epistemic detection failed", "memory_id", id, "error", derr)
				}
				return
			}
			if len(edges) == 0 {
				return
			}
			if perr := detector.PersistCandidateEdges(epistemicCtx, edges); perr != nil {
				if !errors.Is(perr, context.Canceled) {
					m.logger.Warn("epistemic edge persist failed", "memory_id", id, "error", perr)
				}
			}
		})
	}

	return id, nil
}

// storeViaMemvid stores a memory through the memvid service.
func (m *Manager) storeViaMemvid(ctx context.Context, mem Memory) (string, error) {
	zone := memvidZone(mem.Type, mem.Category)
	client := m.memvid.WithZone(zone)

	// Enrich metadata with attribution
	metadata := mem.Metadata
	if metadata == nil {
		metadata = make(map[string]any)
	}
	metadata["type"] = string(mem.Type)
	metadata["category"] = mem.Category
	if mem.AgentID != "" {
		metadata["agent_id"] = mem.AgentID
	}
	if mem.SessionID != "" {
		metadata["session_id"] = mem.SessionID
	}
	if mem.TaskID != "" {
		metadata["task_id"] = mem.TaskID
	}

	id, err := client.Store(ctx, mem.Content, metadata)
	if err != nil {
		m.logger.Warn("Memvid store failed, trying SQLite fallback", "error", err)
		return m.storeViaSQLite(ctx, mem)
	}

	return id, nil
}

// storeViaSQLite stores a memory through the SQLite backends.
func (m *Manager) storeViaSQLite(ctx context.Context, mem Memory) (string, error) {
	switch mem.Type {
	case MemoryTypeEpisodic:
		if m.episodic == nil {
			return "", errors.New("episodic memory is disabled")
		}
		category := mem.Category
		if category == "" {
			category = "conversation"
		}
		return m.episodic.Store(ctx, mem.Content, category, mem.Metadata)

	case MemoryTypeTask:
		if m.task == nil {
			return "", errors.New("task memory is disabled")
		}
		domain := mem.Category
		if domain == "" {
			domain = DomainGeneral
		}
		return m.task.Store(ctx, mem.Content, domain, mem.Metadata)

	default:
		// Epistemic types (claim/decision/prediction/question) are stored in
		// the episodic table with their type as the category. The type tag in
		// metadata lets readers recover the true type (scanResults and GetByID
		// prefer it over the default "episodic").
		if IsEpistemicType(mem.Type) {
			if m.episodic == nil {
				return "", errors.New("episodic memory is disabled")
			}
			if mem.Metadata == nil {
				mem.Metadata = make(map[string]any)
			}
			mem.Metadata["type"] = string(mem.Type)
			return m.episodic.Store(ctx, mem.Content, string(mem.Type), mem.Metadata)
		}
		return "", fmt.Errorf("unknown memory type: %s", mem.Type)
	}
}

// maybeMirrorToDualStore replicates a locally-written memory to the DualStore
// (when wired) so that cluster gossip peers receive it via the
// GossipPublisher. It is best-effort: failures are logged at warn level and
// do not propagate to the caller, because the local write has already
// succeeded and the DualStore is a parallel sync log, not the source of truth.
//
// Echo-loop prevention: if the memory's metadata carries a "source_node"
// key referring to a remote node, the mirror is skipped. Such memories
// entered this node via gossip ingestion (DualStore.StoreRemoteMemory) and
// re-publishing them would echo back to the origin.
//
// Mutex scope: snapshots the dualStore pointer under RLock, releases, then
// performs the DualStore write (which has its own internal mutex) outside
// the Manager lock — per CLAUDE.md mutex-scope rule.
func (m *Manager) maybeMirrorToDualStore(ctx context.Context, mem Memory, id string) {
	if id == "" {
		return
	}
	m.mu.RLock()
	ds := m.dualStore
	m.mu.RUnlock()
	if ds == nil {
		return
	}

	// Skip memories that arrived from a peer (echo-loop prevention).
	if mem.Metadata != nil {
		if sn, ok := mem.Metadata["source_node"].(string); ok && sn != "" {
			return
		}
	}

	// Build a *Memory with the ID assigned by the local backend so the
	// DualStore row is queryable by the same identifier.
	mirror := mem
	mirror.ID = id
	if mirror.CreatedAt.IsZero() {
		mirror.CreatedAt = time.Now().UTC()
	}

	if err := ds.StoreMemory(ctx, &mirror); err != nil {
		m.logger.Warn("dual store mirror failed",
			"memory_id", id,
			"error", err,
		)
	}
}

// mergeDualStoreRecent merges gossip-only memories from the DualStore into
// the given local results. Local entries win on duplicate IDs; the gossip
// rows add remote-only memories to give consumers of the Manager API a
// unified view without requiring them to call DualStore directly.
//
// Mutex scope: snapshots the dualStore pointer under RLock, releases, then
// queries the DualStore (which has its own internal mutex) outside the lock.
func (m *Manager) mergeDualStoreRecent(ctx context.Context, local []MemoryResult, limit int) []MemoryResult {
	m.mu.RLock()
	ds := m.dualStore
	m.mu.RUnlock()
	if ds == nil {
		return local
	}

	// Use a budget slightly larger than limit to allow useful merge even
	// when some local slots are filled. The final trim happens upstream.
	budget := limit
	if budget <= 0 {
		budget = 50
	}

	gossip, err := ds.GetRecentMemories(ctx, budget)
	if err != nil {
		m.logger.Warn("dual store recent merge failed", "error", err)
		return local
	}
	if len(gossip) == 0 {
		return local
	}

	seen := make(map[string]bool, len(local))
	for _, r := range local {
		seen[r.Memory.ID] = true
	}
	for _, r := range gossip {
		if !seen[r.Memory.ID] {
			local = append(local, r)
			seen[r.Memory.ID] = true
		}
	}
	return local
}

// Search finds memories matching the query.
// Variadic SearchOptions (01-scope-schema C2) are additive: without them the
// behavior is byte-identical to the pre-scoping recall (no scope filtering).
func (m *Manager) Search(ctx context.Context, query MemoryQuery, opts ...SearchOption) ([]MemoryResult, error) {
	scopeFilter := resolveScopeOptions(opts)

	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	if query.Limit <= 0 {
		query.Limit = 10
	}

	// Route through memvid when active
	if useMemvid && m.memvid != nil {
		results, err := m.searchViaMemvid(ctx, query)
		if err != nil {
			m.logger.Warn("Memvid search failed, trying SQLite fallback", "error", err)
			results, err = m.searchViaSQLite(ctx, query)
			if err != nil {
				return nil, err
			}
			results = filterScopeResults(results, scopeFilter)
			return m.mergeBridges(ctx, query.Query, results, scopeFilter)
		}
		results = filterScopeResults(results, scopeFilter)
		return m.mergeBridges(ctx, query.Query, results, scopeFilter)
	}

	results, err := m.searchViaSQLite(ctx, query)
	if err != nil {
		return nil, err
	}
	results = filterScopeResults(results, scopeFilter)
	return m.mergeBridges(ctx, query.Query, results, scopeFilter)
}

// mergeBridges appends the bridge store's own-space recall to a result set
// (bughunt 2026-10-14, finding 2 recall half): bridges live in a 256-dim
// lexical-hash vector space, so the embedder-space shard search could never
// retrieve them and generated bridges were dead on arrival for recall.
// SearchBridgesByQuery queries the bridge shard in ITS space; hits convert
// to MemoryResult{Source: "bridge"} and are appended after the source units,
// capped at memory.bridges.kb (the SelectBalanced k_b contract) and deduped
// by ID. Best-effort: a missing/closed store or a search error is logged at
// debug and the source results return unchanged — bridges are a supplement,
// never a failure.
func (m *Manager) mergeBridges(ctx context.Context, queryText string, results []MemoryResult, f *scopeRecallFilter) ([]MemoryResult, error) {
	m.mu.RLock()
	bs := m.bridgeStore
	kb := m.config.Bridges.KB
	m.mu.RUnlock()
	if bs == nil || queryText == "" {
		return results, nil
	}
	if kb <= 0 {
		kb = vector.DefaultBridgeKB
	}
	bridges, err := bs.SearchBridgesByQuery(ctx, queryText, kb)
	if err != nil {
		m.logger.Debug("bridge recall skipped", "error", err)
		return results, nil
	}
	seen := make(map[string]struct{}, len(results))
	for _, r := range results {
		seen[r.Memory.ID] = struct{}{}
	}
	out := results
	appended := 0
	for _, b := range bridges {
		if appended >= kb {
			break
		}
		if _, dup := seen[b.ID]; dup {
			continue
		}
		// Scope gate (bughunt wave 2026-11-06, memory F-1): bridge rows are
		// distilled from source memories and are recalled OUTSIDE the
		// embedder-space query that filterScopeResults already pruned, so
		// the same C2 predicate must bind here or a project-scoped caller
		// can read facts derived from another project's memories.
		if !bridgeVisible(f, b) {
			continue
		}
		seen[b.ID] = struct{}{}
		out = append(out, MemoryResult{
			Memory: Memory{
				ID:      b.ID,
				Content: b.Content,
				Type:    MemoryTypeEpisodic,
				Metadata: map[string]any{
					BridgeMetaUnitType: BridgeUnitTypeValue,
				},
			},
			RelevanceScore: 0.5, // below source FTS hits; supplementary pool
			Source:         "bridge",
		})
		appended++
	}
	if appended > 0 {
		m.logger.Debug("bridge recall appended", "count", appended, "kb", kb)
	}
	return out, nil
}

// searchViaMemvid searches memories through the memvid service.
func (m *Manager) searchViaMemvid(ctx context.Context, query MemoryQuery) ([]MemoryResult, error) {
	// Determine which zone(s) to search
	var zone string
	if query.Type != "" {
		zone = memvidZone(query.Type, query.Domain)
	}
	// Empty zone = search all zones

	var mvResults []memvid.MemoryResult
	var err error

	if zone == "" {
		mvResults, err = m.memvid.SearchAllZones(ctx, query.Query, query.Limit)
	} else {
		client := m.memvid.WithZone(zone)
		mvResults, err = client.Search(ctx, query.Query, query.Limit)
	}

	if err != nil {
		return nil, err
	}

	// Convert memvid results to memory results
	results := make([]MemoryResult, 0, len(mvResults))
	for _, mr := range mvResults {
		memType := MemoryTypeEpisodic
		source := mr.Memory.Zone

		// Derive memory type from zone
		if strings.HasPrefix(mr.Memory.Zone, "task") {
			memType = MemoryTypeTask
		} else if mr.Memory.Zone == "personality" {
			memType = MemoryTypePersonality
		}

		// Extract category from metadata if available
		category := ""
		if cat, ok := mr.Memory.Metadata["category"].(string); ok {
			category = cat
		}

		// Extract attribution from metadata
		agentID := ""
		if aid, ok := mr.Memory.Metadata["agent_id"].(string); ok {
			agentID = aid
		}
		sessionID := ""
		if sid, ok := mr.Memory.Metadata["session_id"].(string); ok {
			sessionID = sid
		}
		taskID := ""
		if tid, ok := mr.Memory.Metadata["task_id"].(string); ok {
			taskID = tid
		}

		results = append(results, MemoryResult{
			Memory: Memory{
				ID:        mr.Memory.ID,
				Content:   mr.Memory.Content,
				Type:      memType,
				Category:  category,
				Metadata:  mr.Memory.Metadata,
				CreatedAt: mr.Memory.CreatedAt,
				AgentID:   agentID,
				SessionID: sessionID,
				TaskID:    taskID,
			},
			RelevanceScore: mr.RelevanceScore,
			Source:         source,
		})
	}

	// Filter by minimum relevance
	if query.MinRelevance > 0 {
		filtered := results[:0]
		for _, r := range results {
			if r.RelevanceScore >= query.MinRelevance {
				filtered = append(filtered, r)
			}
		}
		results = filtered
	}

	if len(results) > query.Limit {
		results = results[:query.Limit]
	}

	return results, nil
}

// searchViaSQLite searches memories through SQLite backends.
func (m *Manager) searchViaSQLite(ctx context.Context, query MemoryQuery) ([]MemoryResult, error) {
	var results []MemoryResult

	// Epistemic types live in the episodic table (stored with type-as-
	// category), so queries for them must search the episodic store too.
	searchEpisodic := query.Type == "" || query.Type == MemoryTypeEpisodic ||
		IsEpistemicType(query.Type)
	searchTask := query.Type == "" || query.Type == MemoryTypeTask

	if searchEpisodic && m.episodic != nil {
		episodicResults, err := m.episodic.SearchOptions(ctx, SearchParams{
			Query:       query.Query,
			Limit:       query.Limit,
			MatchAny:    query.MatchAny,
			PrefixTerms: query.PrefixTerms,
		})
		if err != nil {
			return nil, fmt.Errorf("episodic search failed: %w", err)
		}
		results = append(results, episodicResults...)
	}

	if searchTask && m.task != nil {
		taskResults, err := m.task.SearchOptions(ctx, SearchParams{
			Query:       query.Query,
			Domain:      query.Domain,
			Limit:       query.Limit,
			MatchAny:    query.MatchAny,
			PrefixTerms: query.PrefixTerms,
		})
		if err != nil {
			return nil, fmt.Errorf("task search failed: %w", err)
		}
		results = append(results, taskResults...)
	}

	// Sort by relevance descending, then by created_at descending
	sort.Slice(results, func(i, j int) bool {
		if results[i].RelevanceScore != results[j].RelevanceScore {
			return results[i].RelevanceScore > results[j].RelevanceScore
		}
		return results[i].Memory.CreatedAt.After(results[j].Memory.CreatedAt)
	})

	// Filter by minimum relevance
	if query.MinRelevance > 0 {
		filtered := results[:0]
		for _, r := range results {
			if r.RelevanceScore >= query.MinRelevance {
				filtered = append(filtered, r)
			}
		}
		results = filtered
	}

	// Apply limit
	if len(results) > query.Limit {
		results = results[:query.Limit]
	}

	return results, nil
}

// GetRecent retrieves the most recent memories.
func (m *Manager) GetRecent(ctx context.Context, limit int) ([]MemoryResult, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	// Memvid doesn't have a native "get recent" -- use a broad search
	if useMemvid && m.memvid != nil {
		results, err := m.searchViaMemvid(ctx, MemoryQuery{
			Query: "*",
			Limit: limit,
		})
		if err == nil && len(results) > 0 {
			return results, nil
		}
		if err != nil {
			m.logger.Warn("Memvid get-recent failed, trying SQLite fallback", "error", err)
		} else {
			m.logger.Debug("Memvid returned no recent memories, trying SQLite fallback")
		}
	}

	var results []MemoryResult

	if m.episodic != nil {
		episodicResults, err := m.episodic.GetRecent(ctx, limit)
		if err != nil {
			m.logger.Warn("Failed to get recent episodic memories", "error", err)
		} else {
			results = append(results, episodicResults...)
		}
	}

	if m.task != nil {
		taskResults, err := m.task.GetRecent(ctx, "", limit)
		if err != nil {
			m.logger.Warn("Failed to get recent task memories", "error", err)
		} else {
			results = append(results, taskResults...)
		}
	}

	// Merge in remote-only memories from the DualStore (gossip.db).
	// Local memories (above) win on duplicate IDs.
	results = m.mergeDualStoreRecent(ctx, results, limit)

	// Sort by created_at descending
	sort.Slice(results, func(i, j int) bool {
		return results[i].Memory.CreatedAt.After(results[j].Memory.CreatedAt)
	})

	if len(results) > limit {
		results = results[:limit]
	}

	return results, nil
}

// GetRelevantContext retrieves memories relevant to a query with smart ranking.
// Variadic SearchOptions (01-scope-schema C2) are additive: without them the
// behavior is byte-identical to the pre-scoping recall (no scope filtering).
func (m *Manager) GetRelevantContext(ctx context.Context, query string, maxItems int, opts ...SearchOption) ([]MemoryResult, error) {
	scopeFilter := resolveScopeOptions(opts)

	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	// Memvid handles cross-zone search natively
	if useMemvid && m.memvid != nil {
		results, err := m.searchViaMemvid(ctx, MemoryQuery{
			Query: query,
			Limit: maxItems,
		})
		if err == nil {
			// Scope gate (bughunt 2026-11-06, same class as memory F-1):
			// this fast path resolved scopeFilter above but returned the
			// raw rows — every OTHER recall site in the manager applies
			// filterScopeResults (the Search memvid branch does; the
			// commit 4cefbfc9 "scoped recall at ALL sites" contract).
			// searchViaMemvid never sees the C2 options.
			return filterScopeResults(results, scopeFilter), nil
		}
		m.logger.Warn("Memvid context search failed, trying SQLite fallback", "error", err)
	}

	// SQLite fallback with subsystem-budget allocation
	episodicLimit := maxItems / 2
	if episodicLimit == 0 {
		episodicLimit = maxItems
	}
	taskLimit := maxItems - episodicLimit
	if taskLimit == 0 {
		taskLimit = maxItems
	}

	var results []MemoryResult
	seenIDs := make(map[string]bool)

	// Search episodic memories
	if m.episodic != nil {
		episodicResults, err := m.episodic.Search(ctx, query, episodicLimit)
		if err != nil {
			m.logger.Warn("Episodic search failed", "error", err)
		} else {
			for _, r := range episodicResults {
				if !seenIDs[r.Memory.ID] {
					results = append(results, r)
					seenIDs[r.Memory.ID] = true
				}
			}
		}

		// Also include very recent memories for conversational continuity
		recent, err := m.episodic.GetRecent(ctx, 5)
		if err == nil {
			for _, r := range recent {
				if !seenIDs[r.Memory.ID] {
					results = append(results, r)
					seenIDs[r.Memory.ID] = true
				}
			}
		}
	}

	// Search task memories
	if m.task != nil {
		taskResults, err := m.task.Search(ctx, query, "", taskLimit)
		if err != nil {
			m.logger.Warn("Task search failed", "error", err)
		} else {
			for _, r := range taskResults {
				if !seenIDs[r.Memory.ID] {
					results = append(results, r)
					seenIDs[r.Memory.ID] = true
				}
			}
		}
	}

	// Apply graph ranking if available
	if m.graph != nil && len(results) > 0 {
		ranked, err := m.graph.RankResults(ctx, results, 0.3)
		if err != nil {
			slog.Debug("graph ranking failed, using original order", "error", err)
		} else {
			results = ranked
		}
	}

	// Scope predicate (01-scope-schema C2): applied after ranking so the
	// legacy (no-option) path keeps its exact prior ordering.
	results = filterScopeResults(results, scopeFilter)

	// Sort by relevance descending, recency as tie-breaker
	sort.Slice(results, func(i, j int) bool {
		if results[i].RelevanceScore != results[j].RelevanceScore {
			return results[i].RelevanceScore > results[j].RelevanceScore
		}
		return results[i].Memory.CreatedAt.After(results[j].Memory.CreatedAt)
	})

	if len(results) > maxItems {
		results = results[:maxItems]
	}

	return results, nil
}

// GetByIDs retrieves memories by their IDs (memvid only).
func (m *Manager) GetByIDs(ctx context.Context, ids []string) ([]Memory, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	if !useMemvid || m.memvid == nil {
		return nil, errors.New("GetByIDs requires memvid backend")
	}

	mvMemories, err := m.memvid.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}

	memories := make([]Memory, 0, len(mvMemories))
	for _, mv := range mvMemories {
		memories = append(memories, Memory{
			ID:        mv.ID,
			Content:   mv.Content,
			Metadata:  mv.Metadata,
			CreatedAt: mv.CreatedAt,
		})
	}

	return memories, nil
}

// GetStats returns aggregate statistics across all subsystems.
func (m *Manager) GetStats(ctx context.Context) (*MemoryStats, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	stats := &MemoryStats{}

	// Get stats from memvid if active
	if useMemvid && m.memvid != nil {
		health, err := m.memvid.Health(ctx)
		if err == nil {
			stats.TotalCount = health.Memories
			return stats, nil
		}
		m.logger.Warn("Memvid health check failed", "error", err)
	}

	// SQLite stats
	var oldest, newest []time.Time

	if m.episodic != nil {
		count, err := m.episodic.Count(ctx)
		if err == nil {
			stats.EpisodicCount = count
		}

		ts, err := m.episodic.GetOldestTimestamp(ctx)
		if err == nil && ts != nil {
			oldest = append(oldest, *ts)
		}

		ts, err = m.episodic.GetNewestTimestamp(ctx)
		if err == nil && ts != nil {
			newest = append(newest, *ts)
		}
	}

	if m.task != nil {
		count, err := m.task.Count(ctx)
		if err == nil {
			stats.TaskCount = count
		}

		ts, err := m.task.GetOldestTimestamp(ctx)
		if err == nil && ts != nil {
			oldest = append(oldest, *ts)
		}

		ts, err = m.task.GetNewestTimestamp(ctx)
		if err == nil && ts != nil {
			newest = append(newest, *ts)
		}
	}

	stats.TotalCount = stats.EpisodicCount + stats.TaskCount

	if len(oldest) > 0 {
		sort.Slice(oldest, func(i, j int) bool {
			return oldest[i].Before(oldest[j])
		})
		stats.Oldest = &oldest[0]
	}

	if len(newest) > 0 {
		sort.Slice(newest, func(i, j int) bool {
			return newest[i].After(newest[j])
		})
		stats.Newest = &newest[0]
	}

	return stats, nil
}

// Consolidate runs memory consolidation (SQLite backend only).
func (m *Manager) Consolidate(ctx context.Context) (*ConsolidationReport, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	m.mu.RUnlock()

	if m.consolidator == nil {
		return nil, errors.New("consolidator not initialized")
	}

	hours := m.config.ConsolidationIntervalHours
	if hours <= 0 {
		hours = 24
	}

	return m.consolidator.Run(ctx, hours)
}

// StartPeriodicConsolidation starts background consolidation on the
// consolidator's own ticker. This is the ALWAYS-ON driver for the four
// consolidator passes (episodic decay, L0 prune, knowledge ingest/index,
// bridge generation): nothing else drives them on a stock install — the
// scheduler-based memory_consolidate job exists but is never seeded by
// default, so without this call the passes were inert on a fresh boot
// (bughunt M3). The daemon passes a Run-scoped ctx, so shutdown cancels it;
// Consolidator.Stop (from Manager.Close) is the second stop path. Idempotent:
// the consolidator's ticker goroutine is guarded by its own start flag
// (tickerActive in Consolidator), so a repeat Start is a no-op until Stop.
func (m *Manager) StartPeriodicConsolidation(ctx context.Context) {
	m.mu.RLock()
	if !m.initialized || m.consolidator == nil {
		m.mu.RUnlock()
		return
	}
	m.mu.RUnlock()

	hours := m.config.ConsolidationIntervalHours
	if hours <= 0 {
		hours = 6
	}

	interval := time.Duration(hours) * time.Hour
	m.consolidator.StartPeriodicConsolidation(ctx, interval, hours)
}

// Episodic returns the episodic memory subsystem (SQLite backend only).
func (m *Manager) Episodic() *EpisodicMemory {
	return m.episodic
}

// Task returns the task memory subsystem (SQLite backend only).
func (m *Manager) Task() *TaskMemory {
	return m.task
}

// Personality returns the personality memory subsystem.
func (m *Manager) Personality() *PersonalityMemory {
	return m.personality
}

// Config returns the memory configuration.
func (m *Manager) Config() config.MemoryConfig {
	return m.config
}

// MemvidClient returns the memvid client if active.
func (m *Manager) MemvidClient() *memvid.Client {
	return m.memvid
}

// IsMemvidActive returns true if memvid is the active backend.
func (m *Manager) IsMemvidActive() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.useMemvid
}

// Backend returns the active backend name.
func (m *Manager) Backend() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.useMemvid {
		return "memvid"
	}
	return "sqlite"
}

// Graph returns the knowledge graph if enabled.
func (m *Manager) Graph() *KnowledgeGraph {
	return m.graph
}

// SearchWithGraph searches memories and applies graph-aware ranking.
// The alpha parameter controls PageRank influence: 0 = pure relevance, 1 = pure PageRank.
func (m *Manager) SearchWithGraph(ctx context.Context, query MemoryQuery, alpha float64, opts ...SearchOption) ([]MemoryResult, error) {
	results, err := m.Search(ctx, query, opts...)
	if err != nil {
		return nil, err
	}

	// Apply PageRank re-ranking if graph is available
	if m.graph != nil && len(results) > 0 {
		results, err = m.graph.RankResults(ctx, results, alpha)
		if err != nil {
			m.logger.Warn("Graph ranking failed", "error", err)
			// Return unranked results
		}
	}

	return results, nil
}

// GetRelatedMemories returns memories related to the given memory via the knowledge graph.
func (m *Manager) GetRelatedMemories(ctx context.Context, memoryID string, limit int) ([]MemoryResult, error) {
	if m.graph == nil {
		return nil, errors.New("knowledge graph not enabled")
	}

	// Get related IDs from graph
	relatedIDs, err := m.graph.GetRelatedMemoryIDs(ctx, memoryID, limit)
	if err != nil {
		return nil, err
	}

	if len(relatedIDs) == 0 {
		return nil, nil
	}

	// Fetch full memory content
	if m.useMemvid && m.memvid != nil {
		memories, err := m.GetByIDs(ctx, relatedIDs)
		if err != nil {
			return nil, err
		}

		results := make([]MemoryResult, len(memories))
		for i, mem := range memories {
			pr, _ := m.graph.GetPageRank(ctx, mem.ID)
			results[i] = MemoryResult{
				Memory:         mem,
				RelevanceScore: pr,
				Source:         "graph",
			}
		}
		return results, nil
	}

	// MEM-16 FIX: Use direct GetByID lookups instead of FTS Search() on UUIDs.
	// FTS5 tokenizes hyphens, so searching for a UUID like "abc-123" fails
	// because the tokenized index stores "abc" and "123" separately.
	// GetByID queries WHERE id = ? which is O(1) and correct.
	var results []MemoryResult
	for _, id := range relatedIDs {
		// Try episodic first
		if m.episodic != nil {
			epResult, err := m.episodic.GetByID(ctx, id)
			if err == nil && epResult != nil {
				pr, _ := m.graph.GetPageRank(ctx, id)
				epResult.RelevanceScore = pr
				epResult.Source = "graph:episodic"
				results = append(results, *epResult)
				continue
			}
		}

		// Try task memory
		if m.task != nil {
			taskResult, err := m.task.GetByID(ctx, id)
			if err == nil && taskResult != nil {
				pr, _ := m.graph.GetPageRank(ctx, id)
				taskResult.RelevanceScore = pr
				taskResult.Source = "graph:task"
				results = append(results, *taskResult)
			}
		}
	}

	return results, nil
}

// AddMemoryRelation creates a relationship between two memories.
func (m *Manager) AddMemoryRelation(ctx context.Context, sourceID, targetID string, edgeType EdgeType, weight float64) error {
	if m.graph == nil {
		return errors.New("knowledge graph not enabled")
	}

	return m.graph.AddEdge(ctx, MemoryEdge{
		SourceID: sourceID,
		TargetID: targetID,
		EdgeType: edgeType,
		Weight:   weight,
	})
}

// RecordSessionMemories creates temporal edges between memories from a session.
func (m *Manager) RecordSessionMemories(ctx context.Context, sessionID string, memoryIDs []string) error {
	if m.graph == nil {
		return nil // Silently skip if graph not available
	}

	return m.graph.CreateTemporalEdges(ctx, sessionID, memoryIDs)
}

// UpdateGraphMetrics recomputes PageRank and community detection.
func (m *Manager) UpdateGraphMetrics(ctx context.Context) error {
	if m.graph == nil {
		return errors.New("knowledge graph not enabled")
	}

	if err := m.graph.ComputePageRank(ctx); err != nil {
		return fmt.Errorf("PageRank computation failed: %w", err)
	}

	if _, err := m.graph.DetectCommunities(ctx); err != nil {
		return fmt.Errorf("community detection failed: %w", err)
	}

	return nil
}

// GetGraphStats returns statistics about the knowledge graph.
func (m *Manager) GetGraphStats(ctx context.Context) (*GraphStats, error) {
	if m.graph == nil {
		return nil, errors.New("knowledge graph not enabled")
	}

	return m.graph.GetStats(ctx)
}

// StoreOptions holds options for versioned memory storage.
type StoreOptions struct {
	CreateVersion bool
	ParentID      string
}

// StoreVersioned stores a memory with version tracking.
// If CreateVersion is true and mem.ID is set, it creates a new version of the memory.
func (m *Manager) StoreVersioned(ctx context.Context, mem Memory, opts StoreOptions) (string, error) {
	if opts.CreateVersion && mem.ID != "" {
		// Mark old version as non-current
		if err := m.markVersionNonCurrent(ctx, opts.ParentID); err != nil {
			m.logger.Warn("Failed to mark version non-current", "error", err)
		}
		// The old version is no longer a current fact: bridges citing it
		// as evidence are cascade-invalidated (branch 09 B03).
		m.invalidateBridgesForMemoryLogged(ctx, opts.ParentID)

		// Get current version number
		currentVersion := m.getCurrentVersion(ctx, mem.ID)

		// Create new version
		newMem := mem
		newMem.ID = "" // Will get new ID
		if newMem.Metadata == nil {
			newMem.Metadata = make(map[string]any)
		}
		newMem.Metadata["parent_id"] = opts.ParentID
		newMem.Metadata["version"] = currentVersion + 1
		newMem.Metadata["is_current"] = 1

		return m.Store(ctx, newMem)
	}
	return m.Store(ctx, mem)
}

// markVersionNonCurrent marks a memory version as non-current.
func (m *Manager) markVersionNonCurrent(ctx context.Context, id string) error {
	if m.episodic == nil {
		return errors.New("episodic memory not available")
	}

	db := m.episodic.store.GetDB()

	_, err := db.ExecContext(ctx, "UPDATE episodic_memories SET is_current = 0 WHERE id = ?", id)
	return err
}

// getCurrentVersion returns the current version number for a memory.
// It uses the SQL version and parent_id columns directly.
// MEM-13 FIX: accept context so cancellation/deadline propagates to the DB call.
func (m *Manager) getCurrentVersion(ctx context.Context, id string) int {
	if m.episodic == nil {
		return 0
	}

	db := m.episodic.store.GetDB()
	var err error

	// Find the parent_id of this memory (if it's a version) using the SQL column
	var parentID sql.NullString
	row := db.QueryRowContext(ctx, `
		SELECT parent_id
		FROM episodic_memories
		WHERE id = ?
		LIMIT 1
	`, id)

	err = row.Scan(&parentID)
	if err != nil {
		// Memory might not exist yet, start at version 0
		return 0
	}

	// Determine the root ID: if this memory has a parent, use that; otherwise use id
	rootID := id
	if parentID.Valid && parentID.String != "" {
		rootID = parentID.String
	}

	// Get max version from the SQL column for all memories in the version chain
	// G-aggravator 2 (bughunt 2026-09-04): on legacy TEXT-affinity chains
	// MAX(version) string-compares ('' sorts high) and Scan(int) errors →
	// silent 0 → version numbering restarts. CAST forces numeric compare.
	var maxVersion int
	err = db.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(CAST(version AS INTEGER)), 0)
		FROM episodic_memories
		WHERE id = ? OR parent_id = ?
	`, rootID, rootID).Scan(&maxVersion)

	if err != nil {
		// A swallowed error here restarts version numbering at 1 and mints
		// duplicate chain versions — log loudly instead of silently.
		m.logger.Warn("getCurrentVersion query failed; version numbering may restart",
			"id", id,
			"error", err,
		)
		return 0
	}

	return maxVersion
}

// GetVersionHistory retrieves all versions of a memory by traversing the
// full parent_id chain using a recursive CTE, handling arbitrary depth.
func (m *Manager) GetVersionHistory(ctx context.Context, id string) ([]Memory, error) {
	if m.episodic == nil {
		return nil, errors.New("episodic memory not available")
	}

	db := m.episodic.store.GetDB()

	// Find all versions using the SQL parent_id column
	rows, err := db.QueryContext(ctx, `
		WITH RECURSIVE version_chain AS (
			SELECT id, content, category, metadata_json, created_at, last_accessed_at, parent_id
			FROM episodic_memories
			WHERE id = ?
			UNION ALL
			SELECT e.id, e.content, e.category, e.metadata_json, e.created_at, e.last_accessed_at, e.parent_id
			FROM episodic_memories e
			INNER JOIN version_chain vc ON e.id = vc.parent_id
			WHERE vc.parent_id IS NOT NULL
		)
		SELECT id, content, category, metadata_json, created_at, last_accessed_at
		FROM version_chain
		ORDER BY created_at ASC
	`, id)

	if err != nil {
		return nil, fmt.Errorf("failed to query version history: %w", err)
	}
	defer rows.Close()

	var memories []Memory
	for rows.Next() {
		var mem Memory
		var metaJSON string
		var lastAccessedStr sql.NullString
		var createdAtStr string

		err := rows.Scan(&mem.ID, &mem.Content, &mem.Category, &metaJSON, &createdAtStr, &lastAccessedStr)
		if err != nil {
			return nil, fmt.Errorf("failed to scan memory: %w", err)
		}

		if t, err := time.Parse(time.RFC3339Nano, createdAtStr); err == nil {
			mem.CreatedAt = t
		}

		mem.Metadata = ParseMetadata(metaJSON)
		mem.Type = MemoryTypeEpisodic

		if lastAccessedStr.Valid {
			if t, err := time.Parse(time.RFC3339Nano, lastAccessedStr.String); err == nil {
				mem.LastAccessedAt = &t
			}
		}

		memories = append(memories, mem)
	}

	return memories, rows.Err()
}

// GetByID retrieves a memory by its ID.
func (m *Manager) GetByID(ctx context.Context, id string) (*Memory, error) {
	if m.episodic == nil {
		return nil, errors.New("episodic memory not available")
	}

	db := m.episodic.store.GetDB()

	row := db.QueryRowContext(ctx, `
		SELECT id, content, category, metadata_json, created_at, last_accessed_at
		FROM episodic_memories
		WHERE id = ? AND (is_current = 1 OR is_current = '')
	`, id)

	var mem Memory
	var metaJSON string
	var createdAtStr string
	var lastAccessedStr sql.NullString
	err := row.Scan(&mem.ID, &mem.Content, &mem.Category, &metaJSON, &createdAtStr, &lastAccessedStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrNotFound) {
			// Try task memory.
			if m.task != nil {
				taskMem, taskErr := m.task.GetByID(ctx, id)
				if taskErr == nil {
					return &taskMem.Memory, nil
				}
				// Surface read-validation failures (e.g., malformed
				// distilled JSON) instead of masking them as not-found.
				if errors.Is(taskErr, ErrMalformedDistilled) {
					return nil, fmt.Errorf("get memory %s: %w", id, taskErr)
				}
			}
			return nil, ErrNotFound
		}
		return nil, err
	}
	if t, err := time.Parse(time.RFC3339Nano, createdAtStr); err == nil {
		mem.CreatedAt = t
	}
	// Handle empty string or NULL for last_accessed_at
	if lastAccessedStr.Valid && lastAccessedStr.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, lastAccessedStr.String); err == nil {
			mem.LastAccessedAt = &t
		}
	}

	mem.Metadata = ParseMetadata(metaJSON)
	// Scope recovery (01-scope-schema): metadata["scope"] is the portable
	// truth; missing marker = legacy row -> global.
	mem.Scope = scopeFromMetadata(mem.Metadata)
	// Distilled memories (leaf 15) must carry well-formed structured JSON;
	// malformed stored entries are rejected at read.
	if verr := ValidateDistilledContent(mem.Category, mem.Content); verr != nil {
		return nil, fmt.Errorf("get memory %s: %w", id, verr)
	}
	if t := memoryTypeFromCategory(mem.Category, MemoryTypeEpisodic); t != "" {
		// Prefer an explicit type tag in metadata, then the category.
		if raw, ok := mem.Metadata["type"].(string); ok && IsEpistemicType(MemoryType(raw)) {
			mem.Type = MemoryType(raw)
		} else {
			mem.Type = t
		}
	} else {
		mem.Type = MemoryTypeEpisodic
	}
	return &mem, nil
}

// GetExpiredMemories returns memories that haven't been accessed in the specified number of days.
func (m *Manager) GetExpiredMemories(ctx context.Context, days int) ([]Memory, error) {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	// Memvid backend doesn't support expiration tracking yet
	if useMemvid && m.memvid != nil {
		return nil, errors.New("expiration tracking not supported for memvid backend")
	}

	// SQLite backend implementation
	if m.episodic == nil {
		return nil, errors.New("episodic memory is disabled")
	}

	cutoffDays := days
	if cutoffDays <= 0 {
		cutoffDays = 90 // Default to 90 days
	}
	cutoffTime := time.Now().AddDate(0, 0, -cutoffDays)

	db := m.episodic.store.GetDB()

	cutoffISO := cutoffTime.UTC().Format(time.RFC3339Nano)
	rows, err := db.QueryContext(ctx, `
		SELECT id, content, category, metadata_json, created_at, last_accessed_at
		FROM episodic_memories
		WHERE COALESCE(NULLIF(last_accessed_at, ''), created_at) < ?
		ORDER BY COALESCE(NULLIF(last_accessed_at, ''), created_at) ASC
	`, cutoffISO)

	if err != nil {
		return nil, fmt.Errorf("failed to query expired memories: %w", err)
	}
	defer rows.Close()

	var memories []Memory
	for rows.Next() {
		var id, content, category, metaJSON, createdAtStr string
		var lastAccessedStr sql.NullString
		err := rows.Scan(&id, &content, &category, &metaJSON, &createdAtStr, &lastAccessedStr)
		if err != nil {
			return nil, fmt.Errorf("failed to scan memory: %w", err)
		}

		createdAt, _ := time.Parse(time.RFC3339Nano, createdAtStr)
		var lastAccessed *time.Time
		if lastAccessedStr.Valid && lastAccessedStr.String != "" {
			if t, err := time.Parse(time.RFC3339Nano, lastAccessedStr.String); err == nil {
				lastAccessed = &t
			}
			// If parse fails, leave lastAccessed as nil rather than zero time
		}

		memories = append(memories, Memory{
			ID:             id,
			Content:        content,
			Type:           MemoryTypeEpisodic,
			Category:       category,
			Metadata:       ParseMetadata(metaJSON),
			CreatedAt:      createdAt,
			LastAccessedAt: lastAccessed,
		})
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating expired memories: %w", err)
	}

	return memories, nil
}

// Delete removes a memory by ID from the appropriate backend.
func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return errors.New("memory manager not initialized")
	}
	useMemvid := m.useMemvid
	m.mu.RUnlock()

	// Route through memvid when active
	if useMemvid && m.memvid != nil {
		// Memvid doesn't support direct deletion by ID yet
		return errors.New("delete by ID not supported for memvid backend")
	}

	// Try episodic memory first
	if m.episodic != nil {
		err := m.episodic.Delete(ctx, id)
		if err == nil {
			m.invalidateBridgesForMemoryLogged(ctx, id)
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("failed to delete from episodic memory: %w", err)
		}
	}

	// Try task memory
	if m.task != nil {
		err := m.task.Delete(ctx, id)
		if err == nil {
			m.invalidateBridgesForMemoryLogged(ctx, id)
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("failed to delete from task memory: %w", err)
		}
	}

	return fmt.Errorf("memory with ID %s not found", id)
}

// StartPrefetchService starts the background prefetch service.
func (m *Manager) StartPrefetchService(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.prefetchQueue != nil {
		return // Already started
	}

	// Create a cancellable child context so that stopPrefetchServiceLocked
	// can cancel in-flight workers before calling Wait(). Without this,
	// workers blocked in GetRelevantContext→m.mu.RLock() would deadlock
	// against Close()'s m.mu.Lock().
	prefetchCtx, cancel := context.WithCancel(ctx)
	m.prefetchCancel = cancel

	m.prefetchQueue = make(chan prefetchRequest, 10)
	m.prefetchShutdown = make(chan struct{})

	m.prefetchWg.Go(func() {
		for {
			select {
			case req := <-m.prefetchQueue:
				m.prefetchWg.Go(func() {
					m.doPrefetch(prefetchCtx, req)
				})
			case <-m.prefetchShutdown:
				return
			}
		}
	})

	m.logger.Info("Prefetch service started")
}

// doPrefetch performs the actual prefetch operation in the background.
func (m *Manager) doPrefetch(ctx context.Context, req prefetchRequest) {
	// Perform the search to warm the cache
	results, err := m.GetRelevantContext(ctx, req.query, req.maxItems)
	if err != nil {
		m.logger.Warn("Prefetch failed", "query", req.query, "error", err)
		return
	}

	// Convert results to context string
	var contextBuilder strings.Builder
	for i, result := range results {
		if i > 0 {
			contextBuilder.WriteString("\n\n")
		}
		contextBuilder.WriteString(result.Memory.Content)
	}

	// Store in cache
	cacheKey := m.generatePrefetchCacheKey(req.query, req.maxItems)
	m.prefetchCache.Store(cacheKey, contextBuilder.String())

	m.logger.Debug("Prefetch completed", "query", req.query, "items", len(results))
}

// GetCachedPrefetch retrieves prefetched context from cache.
func (m *Manager) GetCachedPrefetch(query string, maxItems int) (string, bool) {
	cacheKey := m.generatePrefetchCacheKey(query, maxItems)
	if cached, ok := m.prefetchCache.Load(cacheKey); ok {
		return cached.(string), true
	}
	return "", false
}

// QueuePrefetch queues a query for background prefetching.
func (m *Manager) QueuePrefetch(query string, maxItems int) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.prefetchQueue == nil {
		return // Service not started
	}

	select {
	case m.prefetchQueue <- prefetchRequest{query: query, maxItems: maxItems}:
		m.logger.Debug("Prefetch queued", "query", query, "max_items", maxItems)
	default:
		m.logger.Warn("Prefetch queue full, dropping request", "query", query)
	}
}

// StopPrefetchService stops the prefetch service.
func (m *Manager) StopPrefetchService() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopPrefetchServiceLocked()
}

// stopPrefetchServiceLocked stops the prefetch service assuming the caller
// already holds m.mu. Used by Close() to avoid unlock/relock during shutdown.
func (m *Manager) stopPrefetchServiceLocked() {
	if m.prefetchQueue == nil {
		return // Not running
	}

	// Cancel the worker context BEFORE Wait() so that in-flight
	// GetRelevantContext calls return promptly via ctx.Err() propagation.
	// Without this, workers blocked in GetRelevantContext→m.mu.RLock()
	// would deadlock against Close()'s exclusive m.mu.Lock().
	if m.prefetchCancel != nil {
		m.prefetchCancel()
	}

	close(m.prefetchShutdown)
	m.prefetchWg.Wait()

	close(m.prefetchQueue)
	m.prefetchQueue = nil
	m.prefetchShutdown = nil
	m.prefetchCancel = nil

	// Clear cache
	m.prefetchCache = sync.Map{}

	m.logger.Info("Prefetch service stopped")
}

// generatePrefetchCacheKey creates a unique cache key for a query and maxItems combination.
func (m *Manager) generatePrefetchCacheKey(query string, maxItems int) string {
	return fmt.Sprintf("%s:%d", query, maxItems)
}

// Close gracefully shuts down all subsystems.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.initialized {
		return nil
	}

	var lastErr error

	if m.consolidator != nil {
		m.consolidator.Stop()
	}

	// Cancel epistemic context before prefetch shutdown: epistemic goroutines
	// are tracked by prefetchWg, so they must be cancelled before Wait()
	// inside stopPrefetchServiceLocked.
	if m.epistemicCancel != nil {
		m.epistemicCancel()
		m.epistemicCancel = nil
		m.epistemicCtx = nil
	}

	// MEM-5 FIX: Stop prefetch service before closing other subsystems
	m.stopPrefetchServiceLocked()

	if m.episodic != nil {
		if err := m.episodic.Close(); err != nil { //nolint:mutexio // teardown under init/closed flag guard; no concurrent work expected
			lastErr = err
		}
		m.episodic = nil
	}

	if m.task != nil {
		if err := m.task.Close(); err != nil { //nolint:mutexio // teardown under init/closed flag guard; no concurrent work expected
			lastErr = err
		}
		m.task = nil
	}

	if m.personality != nil {
		if err := m.personality.Close(); err != nil { //nolint:mutexio // teardown under init/closed flag guard; no concurrent work expected
			lastErr = err
		}
		m.personality = nil
	}

	if m.graph != nil {
		if err := m.graph.Close(); err != nil { //nolint:mutexio // teardown under init/closed flag guard; no concurrent work expected
			lastErr = err
		}
		m.graph = nil
	}

	m.memvid = nil
	m.useMemvid = false
	m.distributed = false
	m.initialized = false
	m.logger.Info("MemoryManager closed")
	return lastErr
}

// Compile-time assertion that Manager implements io.Closer.
var _ io.Closer = (*Manager)(nil)

// IsDistributed returns true if distributed memory sync is enabled.
func (m *Manager) IsDistributed() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.distributed
}

// Stats returns a snapshot of memory statistics (context-free convenience wrapper).
func (m *Manager) Stats() *MemoryStats {
	stats, err := m.GetStats(context.Background())
	if err != nil {
		return &MemoryStats{}
	}
	return stats
}

// IsInitialized returns true if the memory manager was successfully initialized.
// This should be checked before using memory tools to avoid "not initialized" errors.
func (m *Manager) IsInitialized() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.initialized
}

// DistributedConfig returns the distributed memory configuration.
func (m *Manager) DistributedConfig() config.DistributedMemoryConfig {
	return m.distributedCfg
}

// SearchSemantic performs vector similarity search for memories.
// If the vector store is not configured, it falls back to keyword search.
// Variadic SearchOptions (01-scope-schema C2) apply the scope predicate to
// derived/embedding-space results too (T4: the same filter everywhere).
func (m *Manager) SearchSemantic(ctx context.Context, query string, limit int, opts ...SearchOption) ([]MemoryResult, error) {
	scopeFilter := resolveScopeOptions(opts)
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	m.mu.RUnlock()

	if limit <= 0 {
		limit = 10
	}

	// If vector store is available, use semantic search
	if m.vectorStore != nil {
		results, err := m.vectorStore.Search(ctx, query, limit)
		if err != nil {
			return nil, fmt.Errorf("semantic search failed: %w", err)
		}

		memResults := make([]MemoryResult, 0, len(results))
		for _, r := range results {
			mem := Memory{
				ID:       r.MemoryID,
				Content:  r.Content,
				Metadata: r.Metadata,
			}
			mem.Scope = scopeFromMetadata(mem.Metadata)
			memResults = append(memResults, MemoryResult{
				Memory:         mem,
				RelevanceScore: r.RelevanceScore,
				Source:         "semantic",
			})
		}
		return m.mergeBridges(ctx, query, filterScopeResults(memResults, scopeFilter), scopeFilter)
	}

	// Fallback to keyword search. MatchAny + PrefixTerms (bughunt 2026-10-14,
	// .github/ISSUES/searchsemantic-keyword-fallback-and-binds.md): the
	// default AND-bind required EVERY query token to appear, and the FTS5
	// tokenizer does not stem, so even MatchAny returned 0 hits for
	// "deploy friday afternoons" over stored "user deploys on Fridays".
	// OR + prefix matching widens recall; FTS rank still orders best first.
	// The ranking-preserving token-overlap re-rank (issue option b) is the
	// deferred follow-up.
	m.logger.Debug("Vector store not configured, falling back to keyword search for SearchSemantic")
	return m.Search(ctx, MemoryQuery{
		Query:       query,
		Limit:       limit,
		MatchAny:    true,
		PrefixTerms: true,
	}, opts...)
}

// SearchHybrid performs a hybrid search combining keyword and vector similarity.
// If the vector store is not configured, it falls back to keyword search.
// Variadic SearchOptions (01-scope-schema C2) apply the scope predicate to
// derived/embedding-space results too (T4: the same filter everywhere).
func (m *Manager) SearchHybrid(ctx context.Context, query string, limit int, opts ...SearchOption) ([]MemoryResult, error) {
	scopeFilter := resolveScopeOptions(opts)
	m.mu.RLock()
	if !m.initialized {
		m.mu.RUnlock()
		return nil, errors.New("memory manager not initialized")
	}
	m.mu.RUnlock()

	if limit <= 0 {
		limit = 10
	}

	// If vector store is available, perform hybrid search
	if m.vectorStore != nil {
		// Get keyword results. MatchAny + PrefixTerms (bughunt 2026-10-14,
		// same near-miss blindness as the SearchSemantic fallback): the
		// hybrid merge re-ranks by score, so the wider OR+prefix pool only
		// improves what the re-rank sees.
		keywordResults, err := m.searchViaSQLite(ctx, MemoryQuery{
			Query:       query,
			Limit:       limit * 2, // Fetch more to re-rank
			MatchAny:    true,
			PrefixTerms: true,
		})
		if err != nil {
			keywordResults = []MemoryResult{}
		}

		// Get vector results
		vectorResults, err := m.vectorStore.Search(ctx, query, limit*2)
		if err != nil {
			vectorResults = []VectorSearchResult{}
		}

		// Build score maps for merging
		keywordScores := make(map[string]float64)
		for _, r := range keywordResults {
			keywordScores[r.Memory.ID] = r.RelevanceScore
		}
		vectorScores := make(map[string]float64)
		for _, r := range vectorResults {
			vectorScores[r.MemoryID] = r.VectorSimilarity
		}

		// Merge results: use keyword results as base, enrich with vector scores
		combined := make(map[string]*MemoryResult)
		for i := range keywordResults {
			r := keywordResults[i]
			combined[r.Memory.ID] = &r
		}

		// Add vector-only results
		for _, vr := range vectorResults {
			if _, exists := combined[vr.MemoryID]; !exists {
				mem := Memory{
					ID:       vr.MemoryID,
					Content:  vr.Content,
					Metadata: vr.Metadata,
				}
				mem.Scope = scopeFromMetadata(mem.Metadata)
				combined[vr.MemoryID] = &MemoryResult{
					Memory: mem,
					Source: "hybrid",
				}
			}
		}

		// Calculate combined scores (equal weighting)
		const alpha = 0.5
		results := make([]MemoryResult, 0, len(combined))
		for id, r := range combined {
			kwScore := keywordScores[id]
			vecScore := vectorScores[id]
			r.RelevanceScore = (1-alpha)*kwScore + alpha*vecScore
			r.Source = "hybrid"
			results = append(results, *r)
		}

		// Sort by combined score descending
		sort.Slice(results, func(i, j int) bool {
			return results[i].RelevanceScore > results[j].RelevanceScore
		})

		results = filterScopeResults(results, scopeFilter)

		if len(results) > limit {
			results = results[:limit]
		}

		return results, nil
	}

	// Fallback to keyword search. MatchAny + PrefixTerms (bughunt 2026-10-14,
	// same near-miss blindness as the SearchSemantic fallback).
	m.logger.Debug("Vector store not configured, falling back to keyword search for SearchHybrid")
	return m.Search(ctx, MemoryQuery{
		Query:       query,
		Limit:       limit,
		MatchAny:    true,
		PrefixTerms: true,
	}, opts...)
}

// GetVectorSearcher returns the underlying vector searcher if configured.
// Returns nil if vector search is not configured.
func (m *Manager) GetVectorSearcher() VectorSearcher {
	return m.vectorStore
}

// Embedder returns the configured embedding provider, or nil if none is set.
// Callers should nil-check before use.
func (m *Manager) Embedder() EmbeddingProvider {
	return m.embedder
}

// LLM returns the manager's chat client (consolidation summarization +
// distill summarization), or nil if none is set. Exposed for wiring tests
// that assert which client the daemon construction site preferred.
// DataDir returns the manager's resolved data directory. Used by callers
// that need to co-locate derived artifacts (e.g. the rejected-candidate
// calibration log) with the memory stores.
func (m *Manager) DataDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dataDir
}

func (m *Manager) LLM() llm.Chatter {
	return m.llm
}

// SetL0Prune forwards the L0 retention closure (tree 01 L3) onto the
// consolidator so the daemon wires L0 retention without reaching into
// manager internals. Nil-safe: a nil closure leaves the consolidator's
// default (pass disabled). Requires Initialize to have run (the
// consolidator is constructed there); before that the call is a no-op.
func (m *Manager) SetL0Prune(fn func(ctx context.Context)) {
	m.mu.RLock()
	c := m.consolidator
	m.mu.RUnlock()
	if c == nil {
		return
	}
	c.SetL0Prune(fn)
}

// SetEpistemicDetector configures the detector used by the post-Store hook
// to run LLM-driven relationship detection for epistemic memories.
// Pass nil to disable the hook (defence-in-depth: a nil detector is a no-op).
func (m *Manager) SetEpistemicDetector(d *EpistemicDetector) {
	if d == nil {
		return
	}
	m.mu.Lock()
	m.detector = d
	m.mu.Unlock()
}

// SetCalibrationLogger wires the claim-verdict calibration logger. Nil-safe
// (a nil logger disables calibration logging).
func (m *Manager) SetCalibrationLogger(c *CalibrationLogger) {
	m.mu.Lock()
	m.calibration = c
	m.mu.Unlock()
}

// SetBridgeStore wires the bridge shard store (branch 09). When set, the
// consolidator's periodic pass can generate bridging facts into it (still
// gated on memory.bridges.enabled). Nil-safe (a nil store disables the
// bridge pass).
func (m *Manager) SetBridgeStore(bs *BridgeStore) {
	m.mu.Lock()
	m.bridgeStore = bs
	m.mu.Unlock()
}

// BridgeStore returns the configured bridge store, or nil if none is set.
func (m *Manager) BridgeStore() *BridgeStore {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.bridgeStore
}

// ListBridgesScoped lists every persisted bridge record through the same C2
// scope predicate the recall lane uses (bughunt 2026-11-07 agent-fixes F-H:
// the visibility/dashboard lane returned ALL bridges — including rows
// distilled from another project's memories — while mergeBridges recall was
// already scope-gated by 78a1da70; the leak claim closed only for recall).
// No options = unfiltered (the single-user, owner-trusted posture —
// byte-identical to the old service method). Under multiuser, callers pass
// WithScopeFilter + WithMultiUserEnabled exactly like Search does, and an
// unresolved identity fails closed (Flag 3): global rows stay visible,
// project/user rows hide.
func (m *Manager) ListBridgesScoped(ctx context.Context, opts ...SearchOption) ([]BridgeRecord, error) {
	m.mu.RLock()
	bs := m.bridgeStore
	m.mu.RUnlock()
	if bs == nil {
		return nil, nil
	}
	records, err := bs.ListBridges(ctx)
	if err != nil {
		return nil, err
	}
	f := resolveScopeOptions(opts)
	if f == nil {
		return records, nil
	}
	out := make([]BridgeRecord, 0, len(records))
	for _, b := range records {
		if bridgeVisible(f, b) {
			out = append(out, b)
		}
	}
	return out, nil
}

// Consolidator returns the manager's consolidator (nil before Initialize).
// Exposed for daemon boot wiring (branch 09 B06): the bridge generation and
// verification components attach to the consolidator, not the manager.
func (m *Manager) Consolidator() *Consolidator {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.consolidator
}

// invalidateBridgesForMemoryLogged is the mutation-seam wrapper around
// invalidateBridgesForMemory (branch 09 B03): best-effort provenance cascade
// on source-memory mutation, logged at debug on success and warn on failure.
// Never fails the source mutation itself.
func (m *Manager) invalidateBridgesForMemoryLogged(ctx context.Context, memoryID string) {
	m.mu.RLock()
	bs := m.bridgeStore
	m.mu.RUnlock()
	if bs == nil {
		return
	}
	if err := invalidateBridgesForMemory(ctx, bs, memoryID); err != nil {
		m.logger.Warn("bridge cascade-invalidation failed", "memory_id", memoryID, "error", err)
	} else {
		m.logger.Debug("bridge cascade-invalidation complete", "memory_id", memoryID)
	}
}

// CalibrationLogger returns the configured calibration logger, or nil.
func (m *Manager) CalibrationLogger() *CalibrationLogger {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.calibration
}

// EpistemicDetector returns the configured detector, or nil if none is set.
func (m *Manager) EpistemicDetector() *EpistemicDetector {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.detector
}

// SetDualStore wires the cluster-aware DualStore so that memory writes can
// be mirrored to gossip peers and merged reads can include gossip data.
// Nil values are ignored per CLAUDE.md nil-guard convention; passing nil
// after a prior non-nil store detaches the manager from cluster sync but
// does NOT close the DualStore (the caller — typically the daemon — owns
// the lifecycle).
func (m *Manager) SetDualStore(ds *DualStore) {
	if ds == nil {
		return
	}
	m.mu.Lock()
	m.dualStore = ds
	m.mu.Unlock()
}

// DualStore returns the wired DualStore, or nil when cluster routing is not
// configured. Callers must nil-check.
func (m *Manager) DualStore() *DualStore {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dualStore
}

// GetFactStore returns the typed user-memory fact store, or nil when
// OpenFactStore has not been called. Nil-safe by design (harness-eval
// leaf 12).
func (m *Manager) GetFactStore() *FactStore {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.factStore
}

// OpenFactStore opens (creating if needed) the memory_facts database at
// dbPath and installs it on the Manager. Idempotent: a second call returns
// the existing store.
func (m *Manager) OpenFactStore(dbPath string) (*FactStore, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.factStore != nil {
		return m.factStore, nil
	}
	fs, err := NewFactStore(dbPath)
	if err != nil {
		return nil, err
	}
	m.factStore = fs
	return fs, nil
}

// ScopedManager returns a ScopedMemoryManager that filters all operations
// to memories belonging to the given botID.
func (m *Manager) ScopedManager(botID string) *ScopedMemoryManager {
	return &ScopedMemoryManager{manager: m, botID: botID, logger: m.logger}
}
