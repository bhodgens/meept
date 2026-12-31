// Package services provides the core business logic for meept operations.
// Both RPC and HTTP transports call these services to ensure consistency.
package services

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/calendar"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/pkg/security"
)

// ServiceRegistry holds all service instances.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ServiceRegistry struct {
	Chat         *ChatService
	Memory       *MemoryService
	Task         *TaskService
	Queue        *QueueService
	Session      *SessionService
	SessionStore session.Store // Exposed for MCP handler access
	Worker       *WorkerService
	Pipeline     *PipelineService
	Skills       *SkillsService
	SelfImprove  *SelfImproveService
	Cache        *CacheService
	Security     *SecurityService
	Scheduler    *SchedulerService
	Bus          *BusService
	Templates    *TemplatesService
	Daemon       *DaemonService
	Model        *ModelService
	Setup        *SetupService
	Calendar     *CalendarService
	Terminal     *TerminalService
	Project      *ProjectService
	Plan         *PlanService
	Runtime      *RuntimeService
	Search       *SearchService
	Upload       *UploadService
	Employee     *EmployeeService
	Reflection   *ReflectionService
	Prompt       *PromptService
}

// Config holds dependencies for service instantiation.
// All fields are optional; services whose dependencies are nil will not be created.
type Config struct {
	Bus              *bus.MessageBus
	AgentRegistry    *agent.AgentRegistry
	Queue            queue.Queue
	MemoryManager    *memory.Manager
	TaskRegistry     *task.Registry
	SessionStore     session.Store
	WorkerPool       *worker.Pool
	SkillRegistry    *skills.Registry
	SkillExecutor    *skills.Executor
	TemplateRegistry *templates.Registry
	SelfImprove      *selfimprove.Controller
	TokenCache       *llm.TokenCacheCoordinator
	SecurityChecker  *security.PermissionChecker
	Scheduler        *scheduler.Scheduler
	CalendarClient   *calendar.Client
	DaemonController DaemonController
	WorkingDir       string
	PidFile          string
	StateDir         string
	BinPath          string
	ProjectManager   *project.ProjectManager
	PlanManager      *plan.PlanManager
	PlanStore        plan.PlanStore
	// FallbackPlanManager/FallbackPlanStore wire the evolver sink plan
	// manager + store into the HTTP PlanService (L6). Both may be nil;
	// PlanService.SetEvolverSink ignores nils.
	FallbackPlanManager *plan.PlanManager
	FallbackPlanStore   plan.PlanStore
	RuntimeManager      *llm.RuntimeManager
	ChatTimeout         time.Duration
	UploadsDir          string
	UploadsMaxMB        int
	UploadsTypes        []string
	EmployeeManager     EmployeeManager
	ReflectionQueuePath string
	// PromptDirs optionally supplies daemon-resolved prompt tier directories.
	// When zero, NewDefaultPromptService (home-relative, no CWD) is used.
	PromptDirs PromptDirs
	// SearchArchives is the default include_archives posture for search
	// requests that omit the flag (session.aging.search_archives, default
	// false = hot-only; session-fidelity C-H3).
	SearchArchives bool
}

// NewRegistry creates all services with their dependencies.
// Services whose required dependencies are nil in cfg are left as nil
// in the returned registry, allowing HTTP handlers to return 503 gracefully.
func NewRegistry(cfg Config, logger *slog.Logger) (*ServiceRegistry, error) {
	if logger == nil {
		logger = slog.Default()
	}

	reg := &ServiceRegistry{
		// ChatService is always created if Bus is available;
		// it gracefully handles nil AgentRegistry (Steer/FollowUp return ErrUnavailable).
		Chat: NewChatService(cfg.Bus, cfg.AgentRegistry, logger,
			WithSessionStore(cfg.SessionStore),
			WithChatTimeout(cfg.ChatTimeout),
		),
		Pipeline: NewPipelineService(),
		Bus:      NewBusService(cfg.Bus),
	}

	if cfg.Queue != nil {
		reg.Queue = NewQueueService(cfg.Queue)
		// Interactive stamp origin lookup (tree 04 leaf 02, D11): reuse the
		// registry's session store so request-carried session_ids resolve.
		if cfg.SessionStore != nil {
			reg.Queue.sessions = cfg.SessionStore
		}
	}
	if cfg.MemoryManager != nil {
		reg.Memory = NewMemoryService(cfg.MemoryManager)
	}
	if cfg.TaskRegistry != nil {
		reg.Task = NewTaskService(cfg.TaskRegistry)
		reg.Task.SetLogger(logger)
		if cfg.SessionStore != nil {
			reg.Task.SetSessionStore(cfg.SessionStore)
		}
		// IC2 plan join for the HTTP task list (tasks-visualization-
		// fidelity): the same batched goal_id -> plan lookup the RPC
		// task.list_extended handler uses. Nil store keeps tasks plan-less.
		if !isNilPlanStore(cfg.PlanStore) {
			ps := cfg.PlanStore
			reg.Task.SetPlanLister(func(ctx context.Context) ([]task.PlanSummary, error) {
				plans, lerr := ps.ListPlans(ctx, "", 1000)
				if lerr != nil {
					return nil, fmt.Errorf("task list plan join: %w", lerr)
				}
				out := make([]task.PlanSummary, 0, len(plans))
				for _, p := range plans {
					if p == nil {
						continue
					}
					out = append(out, task.PlanSummary{ID: p.ID, GoalID: p.GoalID, Title: p.Title})
				}
				return out, nil
			})
		}
	}
	if cfg.SessionStore != nil {
		reg.Session = NewSessionService(cfg.SessionStore)
		reg.SessionStore = cfg.SessionStore
		if cfg.ProjectManager != nil {
			reg.Session.SetProjectManager(cfg.ProjectManager)
		}
	}
	if cfg.WorkerPool != nil {
		reg.Worker = NewWorkerService(cfg.WorkerPool)
	}
	if cfg.SkillRegistry != nil {
		reg.Skills = NewSkillsService(cfg.SkillRegistry, cfg.SkillExecutor)
	}
	if cfg.TemplateRegistry != nil {
		reg.Templates = NewTemplatesService(cfg.TemplateRegistry, cfg.SkillExecutor)
	}
	if cfg.SelfImprove != nil {
		reg.SelfImprove = NewSelfImproveService(cfg.SelfImprove)
	}
	if cfg.TokenCache != nil {
		reg.Cache = NewCacheService(cfg.TokenCache)
	}
	if cfg.SecurityChecker != nil {
		reg.Security = NewSecurityService(cfg.SecurityChecker)
	}
	if cfg.Scheduler != nil {
		reg.Scheduler = NewSchedulerService(cfg.Scheduler)
	}
	if cfg.DaemonController != nil || cfg.PidFile != "" {
		reg.Daemon = NewDaemonService(cfg.PidFile, cfg.StateDir, cfg.BinPath, cfg.DaemonController)
	}
	// ModelService is always available if stateDir is set (for credential store)
	var err error
	reg.Model, err = NewModelService("", cfg.StateDir)
	if err != nil {
		slog.Warn("model service initialization failed", "error", err)
	}

	// SetupService is always available: RealEnv resolves $MEEPT_HOME at call
	// time and the setup engine needs no daemon-side dependencies.
	reg.Setup = NewSetupService(&setup.RealEnv{})

	// CalendarService is available if client is configured
	if cfg.CalendarClient != nil {
		reg.Calendar = NewCalendarService(cfg.CalendarClient)
	}

	// TerminalService is always available if bus is available
	if cfg.Bus != nil {
		reg.Terminal = NewTerminalService(cfg.WorkingDir, cfg.Bus, logger)
	}

	// RuntimeService is available if runtime manager is configured
	if cfg.RuntimeManager != nil {
		reg.Runtime = NewRuntimeService(cfg.RuntimeManager)
	}

	// ProjectService is available if ProjectManager is configured
	if cfg.ProjectManager != nil {
		reg.Project = NewProjectService(cfg.ProjectManager, cfg.SessionStore)
	}

	// PlanService is available if PlanManager and PlanStore are configured
	if cfg.PlanManager != nil && cfg.PlanStore != nil {
		reg.Plan = NewPlanService(cfg.PlanManager, cfg.PlanStore)
		// Evolver sink fallback (L6): sink plans become readable through
		// the same service. SetEvolverSink ignores nils, so a zero-value
		// FallbackPlanManager/FallbackPlanStore is a no-op.
		reg.Plan.SetEvolverSink(cfg.FallbackPlanManager, cfg.FallbackPlanStore)
	}

	// SearchService is always created with whatever dependencies are available.
	// Missing dependencies simply mean those scopes return no results.
	reg.Search = NewSearchService(cfg.SessionStore, cfg.TaskRegistry, cfg.MemoryManager, cfg.PlanStore)
	reg.Search.SetSearchArchivesDefault(cfg.SearchArchives)

	// UploadService is created when an uploads directory is configured.
	if cfg.UploadsDir != "" {
		maxMB := cfg.UploadsMaxMB
		if maxMB <= 0 {
			maxMB = 20
		}
		types := cfg.UploadsTypes
		if len(types) == 0 {
			types = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}
		}
		reg.Upload = NewUploadService(cfg.UploadsDir, maxMB, types)
	}

	// EmployeeService is created when an EmployeeManager is configured.
	if cfg.EmployeeManager != nil {
		reg.Employee = NewEmployeeService(cfg.EmployeeManager)
	}

	// ReflectionService is always available — it just needs a queue path
	// (defaults to ".meept/improvements.md" when empty).
	reg.Reflection = NewReflectionService(cfg.ReflectionQueuePath)

	// PromptService is always available — it reads from the 4-tier prompts
	// hierarchy on disk and has no external dependencies. The daemon resolves
	// the tier directories (bundled from the shipped layout, user from
	// $MEEPT_HOME, project from the active project) and passes them through
	// cfg.PromptDirs so discovery never depends on the process CWD.
	if cfg.PromptDirs != (PromptDirs{}) {
		reg.Prompt = NewPromptServiceFromDirs(cfg.PromptDirs)
	} else {
		reg.Prompt = NewDefaultPromptService()
	}

	return reg, nil
}

// Start starts all startable services.
//
// DESIGN NOTE: The ServiceRegistry acts as a container/state-holder, not a
// lifecycle manager. The individual services (Chat, Memory, Task, Queue, etc.)
// are stateless request handlers that delegate to long-lived subsystems
// (MessageBus, AgentLoop, MemoryManager) which are started and stopped by the
// daemon's Components layer directly. Therefore Start/Stop are intentional
// no-ops — there are no background goroutines or resources owned by the
// registry itself. If a future service needs background lifecycle management,
// it should be added to internal/daemon/components.go instead.
//
// STATUS (deadcode wave-3): deliberately unwired API surface. The daemon
// never calls Start/Stop on the registry (boot: daemon.go wires each
// service's RPC handlers; shutdown: Daemon.Stop runs registry.StopAll for
// internal/registry components and Components.Stop/stopComponents for the
// owned subsystems). They are kept as the documented seam where a future
// registry-owned lifecycle would hook in — not dead code to delete.
func (r *ServiceRegistry) Start(ctx context.Context) error {
	return nil
}

// Stop stops all services gracefully (intentional no-op, never called —
// see Start's DESIGN NOTE and STATUS for the rationale).
func (r *ServiceRegistry) Stop(ctx context.Context) error {
	slog.Info("Stopping service registry")
	if r != nil && r.Setup != nil {
		if err := r.Setup.Stop(ctx); err != nil {
			slog.Warn("setup service stop", "error", err)
		}
	}
	return nil
}
