// Package wizard implements the interactive bubbletea wizard behind
// `meept setup` (no section, terminal stdin). It is a thin UI over the setup
// Runner: each screen edits setup.Options, the plan summary shows the planned
// changes with secrets rendered as "***", confirm applies the plan, and the
// final screen shows the applied steps and verify result.
package wizard

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/setup"
)

// Screen identifies one wizard screen. The string values are stable so tests
// can target a screen through RenderScreenForTest.
type Screen string

const (
	ScreenRole        Screen = "role"
	ScreenModelSource Screen = "model-source"
	ScreenEndpoint    Screen = "endpoint"
	ScreenProvider    Screen = "provider"
	ScreenCredential  Screen = "credential"
	ScreenExposure    Screen = "exposure"
	ScreenService     Screen = "service"
	ScreenSummary     Screen = "summary"
	ScreenApplying    Screen = "applying"
	ScreenVerify      Screen = "verify"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true)
	selectedStyle = lipgloss.NewStyle().Bold(true)
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
)

// Option configures Run.
type Option func(*runConfig)

type runConfig struct {
	credentialSink func(providerID, apiKey string) error
}

// WithCredentialSink installs the callback that persists a provider api key
// entered on the credential screen. The wizard clears its input buffer before
// invoking the sink and never keeps the key in widget state after submit.
func WithCredentialSink(fn func(providerID, apiKey string) error) Option {
	return func(c *runConfig) { c.credentialSink = fn }
}

// Run starts the interactive wizard with initial options and returns the
// apply result once the user confirms and apply completes. Canceling before
// apply (ctrl+c, or esc on the role screen) returns (nil, nil) without calling
// Apply.
func Run(r setup.Runner, initial setup.Options, opts ...Option) (*setup.ApplyResult, error) {
	if r == nil {
		return nil, fmt.Errorf("wizard: nil runner")
	}
	var cfg runConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newModel(ctx, cancel, r, initial, cfg)
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return nil, fmt.Errorf("wizard: run: %w", err)
	}
	fm, ok := final.(*model)
	if !ok {
		return nil, fmt.Errorf("wizard: unexpected final model %T", final)
	}
	if fm.canceled {
		return nil, nil
	}
	if fm.fatalErr != nil {
		return nil, fm.fatalErr
	}
	if fm.result == nil {
		return nil, nil
	}
	return fm.result, nil
}

var roles = []setup.Role{setup.RoleLocal, setup.RoleServer, setup.RoleClient}

var exposureChoices = 3
var serviceChoices = 3

type sourceOption struct {
	source setup.ModelSource
	label  string
}

type planMsg struct {
	plan *setup.Plan
	err  error
}

type applyMsg struct {
	res *setup.ApplyResult
	err error
}

type verifyMsg struct {
	res *setup.VerifyResult
	err error
}

type model struct {
	ctx    context.Context
	cancel context.CancelFunc
	runner setup.Runner
	cfg    runConfig

	opts   setup.Options
	screen Screen
	cursor int

	providerCursor int
	apiKey         string
	keyErr         string
	exposureCursor int
	serviceCursor  int

	endpointField int
	baseURLInput  string
	modelIDInput  string
	endpointErr   string

	planning bool
	plan     *setup.Plan
	planErr  string
	applying bool
	applyErr string
	fatalErr error
	result   *setup.ApplyResult
	verify   *setup.VerifyResult
	status   string

	canceled      bool
	width, height int
}

func newModel(ctx context.Context, cancel context.CancelFunc, r setup.Runner, initial setup.Options, cfg runConfig) *model {
	opts := normalizeOptions(initial)
	return &model{
		ctx:            ctx,
		cancel:         cancel,
		runner:         r,
		cfg:            cfg,
		opts:           opts,
		screen:         ScreenRole,
		cursor:         roleIndex(opts.Role),
		providerCursor: providerIndex(opts.ProviderID),
		exposureCursor: exposureIndex(opts),
		serviceCursor:  serviceIndex(opts),
	}
}

// Init implements tea.Model.
func (m *model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case planMsg:
		m.planning = false
		if msg.err != nil {
			m.plan = nil
			m.planErr = msg.err.Error()
			return m, nil
		}
		m.planErr = ""
		m.plan = msg.plan
		return m, nil
	case applyMsg:
		m.applying = false
		m.screen = ScreenVerify
		if msg.err != nil {
			m.fatalErr = fmt.Errorf("wizard: apply: %w", msg.err)
			m.applyErr = msg.err.Error()
			return m, nil
		}
		m.result = msg.res
		m.verify = nil
		if msg.res != nil && msg.res.Verify != nil {
			m.verify = msg.res.Verify
			return m, nil
		}
		runner := m.runner
		ctx := m.ctx
		return m, func() tea.Msg {
			v, err := runner.Verify(ctx)
			return verifyMsg{res: v, err: err}
		}
	case verifyMsg:
		if msg.err != nil {
			m.fatalErr = fmt.Errorf("wizard: verify: %w", msg.err)
			m.applyErr = msg.err.Error()
			return m, nil
		}
		m.verify = msg.res
		return m, nil
	}
	return m, nil
}

func (m *model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		m.canceled = true
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}
	switch m.screen {
	case ScreenRole:
		switch key {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(roles)-1 {
				m.cursor++
			}
		case "enter":
			m.opts.Role = roles[m.cursor]
			m.screen = ScreenModelSource
			m.cursor = sourceIndex(m.opts.ModelSource)
		case "esc", "q":
			m.canceled = true
			return m, tea.Quit
		}
		return m, nil

	case ScreenModelSource:
		options := sourceOptions()
		switch key {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(options)-1 {
				m.cursor++
			}
		case "esc", "backspace":
			m.screen = ScreenRole
			m.cursor = roleIndex(m.opts.Role)
		case "enter":
			if m.cursor < 0 || m.cursor >= len(options) {
				return m, nil
			}
			sel := options[m.cursor]
			m.opts.ModelSource = sel.source
			if entry, ok := catalogEntryFor(sel.source, ""); ok {
				m.opts.ProviderID = entry.ProviderID
				m.opts.ModelID = ""
				if len(entry.Models) > 0 {
					m.opts.ModelID = entry.Models[0].Name
				}
			}
			if sel.source == setup.ModelSourceManual {
				m.opts.ProviderID = "manual"
				m.opts.API = "openai"
				m.opts.BaseURL = ""
				m.opts.ModelID = ""
				m.baseURLInput = ""
				m.modelIDInput = ""
				m.endpointField = 0
				m.endpointErr = ""
				m.screen = ScreenEndpoint
			} else if sel.source == setup.ModelSourceCloud {
				m.providerCursor = providerIndex(m.opts.ProviderID)
				m.screen = ScreenProvider
			} else {
				m.exposureCursor = exposureIndex(m.opts)
				m.screen = ScreenExposure
			}
		}
		return m, nil

	case ScreenEndpoint:
		switch key {
		case "esc":
			m.endpointErr = ""
			m.screen = ScreenModelSource
			m.cursor = sourceIndex(m.opts.ModelSource)
			return m, nil
		case "backspace":
			if m.endpointField == 0 {
				runes := []rune(m.baseURLInput)
				if len(runes) > 0 {
					m.baseURLInput = string(runes[:len(runes)-1])
				}
			} else if m.endpointField == 1 {
				runes := []rune(m.modelIDInput)
				if len(runes) > 0 {
					m.modelIDInput = string(runes[:len(runes)-1])
				}
			} else {
				m.endpointField = 1
			}
			return m, nil
		case "up", "k":
			if m.endpointField == 2 {
				m.opts.API = "openai"
			}
			return m, nil
		case "down", "j":
			if m.endpointField == 2 {
				m.opts.API = "anthropic"
			}
			return m, nil
		case "enter":
			if m.endpointField == 0 {
				base := strings.TrimSpace(m.baseURLInput)
				if base == "" {
					m.endpointErr = "base url is required"
					return m, nil
				}
				if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
					m.endpointErr = "base url must start with http:// or https://"
					return m, nil
				}
				m.opts.BaseURL = base
				m.baseURLInput = base
				m.endpointField = 1
				m.endpointErr = ""
				return m, nil
			}
			if m.endpointField == 1 {
				modelID := strings.TrimSpace(m.modelIDInput)
				if modelID == "" {
					m.endpointErr = "model id is required"
					return m, nil
				}
				m.opts.ModelID = modelID
				m.modelIDInput = modelID
				m.endpointField = 2
				m.endpointErr = ""
				return m, nil
			}
			if m.opts.API != "anthropic" {
				m.opts.API = "openai"
			}
			m.endpointErr = ""
			m.apiKey = ""
			m.keyErr = ""
			m.screen = ScreenCredential
			return m, nil
		default:
			if m.endpointField > 1 {
				return m, nil
			}
			text := msg.Text
			if text == "" && len([]rune(key)) == 1 {
				text = key
			}
			if len([]rune(text)) >= 1 && text >= " " && text != "\x7f" {
				if m.endpointField == 0 {
					m.baseURLInput += text
				} else {
					m.modelIDInput += text
				}
			}
			return m, nil
		}

	case ScreenProvider:
		providers := cloudProviders()
		switch key {
		case "up", "k":
			if m.providerCursor > 0 {
				m.providerCursor--
			}
		case "down", "j":
			if m.providerCursor < len(providers)-1 {
				m.providerCursor++
			}
		case "esc", "backspace":
			m.screen = ScreenModelSource
			m.cursor = sourceIndex(m.opts.ModelSource)
		case "enter":
			if m.providerCursor < 0 || m.providerCursor >= len(providers) {
				return m, nil
			}
			entry := providers[m.providerCursor]
			m.opts.ModelSource = setup.ModelSourceCloud
			m.opts.ProviderID = entry.ProviderID
			if len(entry.Models) > 0 {
				m.opts.ModelID = entry.Models[0].Name
			}
			m.apiKey = ""
			m.keyErr = ""
			m.screen = ScreenCredential
		}
		return m, nil

	case ScreenCredential:
		switch key {
		case "esc":
			m.apiKey = ""
			m.keyErr = ""
			if m.opts.ModelSource == setup.ModelSourceManual {
				m.endpointField = 2
				m.screen = ScreenEndpoint
				return m, nil
			}
			m.screen = ScreenProvider
			m.providerCursor = providerIndex(m.opts.ProviderID)
			return m, nil
		case "backspace":
			runes := []rune(m.apiKey)
			if len(runes) > 0 {
				m.apiKey = string(runes[:len(runes)-1])
			}
			return m, nil
		case "enter":
			value := strings.TrimSpace(m.apiKey)
			// Clear the input buffer before anything else: the key value must
			// not remain in widget state after submit.
			m.apiKey = ""
			m.keyErr = ""
			if value != "" {
				if m.cfg.credentialSink == nil {
					m.keyErr = "no credential sink configured; set " + envVarFor(m.opts.ProviderID) + " in the environment instead"
					return m, nil
				}
				if err := m.cfg.credentialSink(m.opts.ProviderID, value); err != nil {
					m.keyErr = "store credential: " + err.Error()
					return m, nil
				}
			}
			m.exposureCursor = exposureIndex(m.opts)
			m.screen = ScreenExposure
			return m, nil
		default:
			text := msg.Text
			if text == "" && len([]rune(key)) == 1 {
				text = key
			}
			if len([]rune(text)) == 1 && text >= " " && text != "\x7f" {
				m.apiKey += text
			}
			return m, nil
		}

	case ScreenExposure:
		switch key {
		case "up", "k":
			if m.exposureCursor > 0 {
				m.exposureCursor--
			}
		case "down", "j":
			if m.exposureCursor < exposureChoices-1 {
				m.exposureCursor++
			}
		case "esc", "backspace":
			return m.goBack()
		case "enter":
			switch m.exposureCursor {
			case 1:
				m.opts.Exposure = setup.ExposureLAN
				m.opts.Cloud = setup.CloudOptions{}
			case 2:
				m.opts.Exposure = setup.ExposureLoopback
				m.opts.Cloud = setup.CloudOptions{Join: true, URL: setup.HostedURL}
			default:
				m.opts.Exposure = setup.ExposureLoopback
				m.opts.Cloud = setup.CloudOptions{}
			}
			if m.opts.Role == setup.RoleServer {
				m.serviceCursor = serviceIndex(m.opts)
				m.screen = ScreenService
				return m, nil
			}
			return m.startPlan()
		}
		return m, nil

	case ScreenService:
		switch key {
		case "up", "k":
			if m.serviceCursor > 0 {
				m.serviceCursor--
			}
		case "down", "j":
			if m.serviceCursor < serviceChoices-1 {
				m.serviceCursor++
			}
		case "esc", "backspace":
			return m.goBack()
		case "enter":
			switch m.serviceCursor {
			case 1:
				m.opts.Service = setup.ServiceOptions{Install: true, Scope: "system"}
			case 2:
				m.opts.Service = setup.ServiceOptions{Scope: "user"}
			default:
				m.opts.Service = setup.ServiceOptions{Install: true, Scope: "user"}
			}
			return m.startPlan()
		}
		return m, nil

	case ScreenSummary:
		switch key {
		case "enter", "y":
			if m.planning {
				return m, nil
			}
			if m.plan == nil {
				return m.startPlan()
			}
			return m.startApply()
		case "esc", "backspace":
			if m.planning {
				return m, nil
			}
			return m.goBack()
		}
		return m, nil

	case ScreenApplying:
		return m, nil

	case ScreenVerify:
		switch key {
		case "enter", "q", "esc", " ":
			return m, tea.Quit
		}
		return m, nil
	}
	return m, nil
}

func (m *model) goBack() (tea.Model, tea.Cmd) {
	switch m.screen {
	case ScreenModelSource:
		m.screen = ScreenRole
		m.cursor = roleIndex(m.opts.Role)
	case ScreenEndpoint:
		m.endpointErr = ""
		m.screen = ScreenModelSource
		m.cursor = sourceIndex(m.opts.ModelSource)
	case ScreenProvider:
		m.screen = ScreenModelSource
		m.cursor = sourceIndex(m.opts.ModelSource)
	case ScreenCredential:
		m.apiKey = ""
		m.keyErr = ""
		if m.opts.ModelSource == setup.ModelSourceManual {
			m.endpointField = 2
			m.screen = ScreenEndpoint
		} else {
			m.screen = ScreenProvider
			m.providerCursor = providerIndex(m.opts.ProviderID)
		}
	case ScreenExposure:
		if m.opts.ModelSource == setup.ModelSourceCloud || m.opts.ModelSource == setup.ModelSourceManual {
			m.apiKey = ""
			m.keyErr = ""
			m.screen = ScreenCredential
			if m.opts.ModelSource == setup.ModelSourceCloud {
				m.providerCursor = providerIndex(m.opts.ProviderID)
			}
		} else {
			m.screen = ScreenModelSource
			m.cursor = sourceIndex(m.opts.ModelSource)
		}
	case ScreenService:
		m.screen = ScreenExposure
		m.exposureCursor = exposureIndex(m.opts)
	case ScreenSummary:
		if m.opts.Role == setup.RoleServer {
			m.serviceCursor = serviceIndex(m.opts)
			m.screen = ScreenService
		} else {
			m.screen = ScreenExposure
			m.exposureCursor = exposureIndex(m.opts)
		}
	}
	return m, nil
}

func (m *model) startPlan() (tea.Model, tea.Cmd) {
	m.screen = ScreenSummary
	m.planning = true
	m.plan = nil
	m.planErr = ""
	m.applyErr = ""
	runner := m.runner
	ctx := m.ctx
	opts := m.opts
	return m, func() tea.Msg {
		plan, err := runner.Plan(ctx, opts)
		return planMsg{plan: plan, err: err}
	}
}

func (m *model) startApply() (tea.Model, tea.Cmd) {
	m.screen = ScreenApplying
	m.applying = true
	runner := m.runner
	ctx := m.ctx
	planID := m.plan.ID
	return m, func() tea.Msg {
		res, err := runner.Apply(ctx, planID)
		return applyMsg{res: res, err: err}
	}
}

// View implements tea.Model.
func (m *model) View() tea.View {
	return tea.NewView(m.render())
}

func (m *model) render() string {
	switch m.screen {
	case ScreenRole:
		return m.renderRole()
	case ScreenModelSource:
		return m.renderModelSource()
	case ScreenEndpoint:
		return m.renderEndpoint()
	case ScreenProvider:
		return m.renderProvider()
	case ScreenCredential:
		return m.renderCredential()
	case ScreenExposure:
		return m.renderExposure()
	case ScreenService:
		return m.renderService()
	case ScreenSummary:
		return m.renderSummary()
	case ScreenApplying:
		return m.renderApplying()
	case ScreenVerify:
		return m.renderVerify()
	}
	return ""
}

func (m *model) renderRole() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - role") + "\n\n")
	b.WriteString("what is this meept instance for?\n\n")
	labels := map[setup.Role]string{
		setup.RoleLocal:  "local   - everything on this machine",
		setup.RoleServer: "server  - serve models and agents to meept clients",
		setup.RoleClient: "client  - connect to another meept instance",
	}
	for i, role := range roles {
		if i == m.cursor {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(labels[role]))
		} else {
			fmt.Fprintf(&b, "  %s\n", labels[role])
		}
	}
	b.WriteString("\n" + dimStyle.Render("up/down select  enter next  q or ctrl+c cancel"))
	return b.String()
}

func (m *model) renderModelSource() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - model source") + "\n\n")
	b.WriteString("where should models run?\n\n")
	for i, opt := range sourceOptions() {
		if i == m.cursor {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(opt.label))
		} else {
			fmt.Fprintf(&b, "  %s\n", opt.label)
		}
	}
	b.WriteString("\n" + dimStyle.Render("up/down select  enter next  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderEndpoint() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - manual endpoint") + "\n\n")
	b.WriteString("enter the manual endpoint details:\n\n")
	baseLabel := "base url: "
	if m.endpointField == 0 {
		fmt.Fprintf(&b, "> %s%s\n", selectedStyle.Render(baseLabel), m.baseURLInput)
	} else {
		fmt.Fprintf(&b, "  %s%s\n", baseLabel, m.baseURLInput)
	}
	modelLabel := "model id: "
	if m.endpointField == 1 {
		fmt.Fprintf(&b, "> %s%s\n", selectedStyle.Render(modelLabel), m.modelIDInput)
	} else {
		fmt.Fprintf(&b, "  %s%s\n", modelLabel, m.modelIDInput)
	}
	b.WriteString("\ntransport:\n")
	selectedTransport := transportIndex(m.opts.API)
	for i, label := range transportLabels() {
		if i == selectedTransport {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(label))
		} else {
			fmt.Fprintf(&b, "  %s\n", label)
		}
	}
	if strings.TrimSpace(m.endpointErr) != "" {
		fmt.Fprintf(&b, "%s\n", dimStyle.Render("error: "+m.endpointErr))
	}
	b.WriteString("\n" + dimStyle.Render("type to edit  up/down select transport  enter next  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderProvider() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - cloud provider") + "\n\n")
	b.WriteString("choose the cloud provider:\n\n")
	providers := cloudProviders()
	if len(providers) == 0 {
		b.WriteString("  no cloud providers in the catalog\n")
	}
	for i, entry := range providers {
		label := providerLabel(entry)
		if i == m.providerCursor {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(label))
		} else {
			fmt.Fprintf(&b, "  %s\n", label)
		}
	}
	b.WriteString("\n" + dimStyle.Render("up/down select  enter next  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderCredential() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - credential") + "\n\n")
	fmt.Fprintf(&b, "provider: %s\n\n", m.opts.ProviderID)
	shown := maskSecret(m.apiKey)
	if shown == "" {
		shown = "(empty)"
	}
	fmt.Fprintf(&b, "api key (hidden): %s\n", shown)
	hint := "leave blank to use " + envVarFor(m.opts.ProviderID) + " from the environment or a stored credential."
	if m.opts.ModelSource == setup.ModelSourceManual {
		hint = "api key is optional for manual endpoints: leave blank for no auth, or use " + envVarFor(m.opts.ProviderID) + " from the environment or a stored credential."
	}
	fmt.Fprintf(&b, "%s\n", dimStyle.Render(hint))
	if strings.TrimSpace(m.keyErr) != "" {
		fmt.Fprintf(&b, "%s\n", dimStyle.Render("error: "+m.keyErr))
	}
	b.WriteString("\n" + dimStyle.Render("type to enter a key  enter save  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderExposure() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - exposure") + "\n\n")
	b.WriteString("how should this instance be reachable?\n\n")
	items := exposureItems()
	for i, label := range items {
		if i == m.exposureCursor {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(label))
		} else {
			fmt.Fprintf(&b, "  %s\n", label)
		}
	}
	b.WriteString("\n" + dimStyle.Render("up/down select  enter next  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderService() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - service") + "\n\n")
	b.WriteString("install the meept daemon as a service?\n\n")
	items := serviceItems()
	for i, label := range items {
		if i == m.serviceCursor {
			fmt.Fprintf(&b, "> %s\n", selectedStyle.Render(label))
		} else {
			fmt.Fprintf(&b, "  %s\n", label)
		}
	}
	b.WriteString("\n" + dimStyle.Render("up/down select  enter next  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderSummary() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - plan") + "\n\n")
	if m.planning {
		b.WriteString("building plan...\n")
		b.WriteString("\n" + dimStyle.Render("ctrl+c cancel"))
		return b.String()
	}
	if strings.TrimSpace(m.planErr) != "" {
		fmt.Fprintf(&b, "could not build plan: %s\n", m.planErr)
		b.WriteString("\n" + dimStyle.Render("enter retry  esc back  ctrl+c cancel"))
		return b.String()
	}
	if m.plan == nil {
		b.WriteString("no plan yet\n")
		return b.String()
	}
	b.WriteString("review the changes before applying:\n\n")
	for _, step := range m.plan.Steps {
		fmt.Fprintf(&b, "step %s (%s) - %s\n", step.ID, step.Action, step.Title)
		if len(step.Changes) == 0 {
			b.WriteString("  no changes\n")
		}
		for _, change := range step.Changes {
			fmt.Fprintf(&b, "  %s\n", renderChange(change))
		}
		for _, warning := range step.Warnings {
			fmt.Fprintf(&b, "  warning: %s\n", warning)
		}
	}
	for _, warning := range m.plan.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", warning)
	}
	b.WriteString("\n" + dimStyle.Render("enter apply  esc back  ctrl+c cancel"))
	return b.String()
}

func (m *model) renderApplying() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - apply") + "\n\n")
	b.WriteString("applying plan...\n")
	b.WriteString("this can take a few minutes if a runtime install or model pull is involved.\n")
	b.WriteString("\n" + dimStyle.Render("ctrl+c exits without waiting"))
	return b.String()
}

func (m *model) renderVerify() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("meept setup - verify") + "\n\n")
	if strings.TrimSpace(m.applyErr) != "" {
		fmt.Fprintf(&b, "apply failed: %s\n", m.applyErr)
	}
	if m.result != nil {
		if len(m.result.Results) > 0 {
			b.WriteString("steps:\n")
			for _, res := range m.result.Results {
				status := res.Status
				if status == "failed" {
					fmt.Fprintf(&b, "  %s: failed - %s\n", res.ID, res.Message)
					continue
				}
				fmt.Fprintf(&b, "  %s: %s - %s\n", res.ID, status, res.Message)
			}
			b.WriteString("\n")
		}
		if res := m.result.Results; hasFailedStep(res) {
			for _, step := range res {
				if step.Status == "failed" {
					fmt.Fprintf(&b, "failing step %s: %s\n", step.ID, step.Message)
				}
			}
			b.WriteString("\n")
		}
	}
	verify := m.verifyResult()
	if verify == nil {
		b.WriteString("verify: no result\n")
	} else {
		b.WriteString("verify:\n")
		for _, check := range verify.Checks {
			label := "ok"
			switch {
			case check.OK:
				label = "ok"
			case check.Warn:
				label = "warn"
			default:
				label = "fail"
			}
			fmt.Fprintf(&b, "  [%s] %s: %s\n", label, check.Name, check.Detail)
		}
		if verify.ModelProbe != nil {
			probeState := "ok"
			if !verify.ModelProbe.OK {
				probeState = "fail"
			}
			fmt.Fprintf(&b, "  model probe [%s] %s (%dms): %s\n", probeState, verify.ModelProbe.Model, verify.ModelProbe.LatencyMS, verify.ModelProbe.Detail)
		}
	}
	fmt.Fprintf(&b, "\nok: %t\n", m.verifyOK())
	b.WriteString("\n" + dimStyle.Render("enter or q finish"))
	return b.String()
}

func (m *model) verifyResult() *setup.VerifyResult {
	if m.verify != nil {
		return m.verify
	}
	if m.result != nil {
		return m.result.Verify
	}
	return nil
}

func (m *model) verifyOK() bool {
	if m.result == nil || !m.result.OK {
		return false
	}
	verify := m.verifyResult()
	if verify == nil {
		return false
	}
	for _, check := range verify.Checks {
		if !check.OK && !check.Warn {
			return false
		}
	}
	return true
}

func hasFailedStep(results []setup.StepResult) bool {
	for _, res := range results {
		if res.Status == "failed" {
			return true
		}
	}
	return false
}

func renderChange(change setup.Change) string {
	if change.Secret {
		old := "(none)"
		if strings.TrimSpace(change.Old) != "" {
			old = "***"
		}
		return fmt.Sprintf("%s: %s -> ***", change.Path, old)
	}
	old := change.Old
	if strings.TrimSpace(old) == "" {
		old = "(none)"
	}
	return fmt.Sprintf("%s: %s -> %s", change.Path, old, change.New)
}

func exposureItems() []string {
	return []string{
		"loopback - this machine only (recommended)",
		"lan - reachable from your network",
		"connect to a cloud instance at " + hostedHost(),
	}
}

func serviceItems() []string {
	return []string{
		"user service (recommended)",
		"system service",
		"skip service install",
	}
}

func transportLabels() []string {
	return []string{
		"openai-compatible (default)",
		"anthropic-compatible",
	}
}

func transportIndex(api string) int {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "anthropic", "anthropic_messages":
		return 1
	}
	return 0
}

func hostedHost() string {
	raw := strings.TrimRight(strings.TrimSpace(setup.HostedURL), "/")
	raw = strings.TrimPrefix(raw, "https://")
	raw = strings.TrimPrefix(raw, "http://")
	return raw
}

func maskSecret(value string) string {
	n := len([]rune(value))
	if n == 0 {
		return ""
	}
	if n > 64 {
		n = 64
	}
	return strings.Repeat("*", n)
}

func envVarFor(providerID string) string {
	for _, entry := range setup.Catalog() {
		if entry.ProviderID == providerID && entry.EnvVar != "" {
			return entry.EnvVar
		}
	}
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return "API_KEY"
	}
	return strings.ToUpper(strings.ReplaceAll(providerID, "-", "_")) + "_API_KEY"
}

func sourceOptions() []sourceOption {
	seen := make(map[setup.ModelSource]bool)
	var out []sourceOption
	for _, entry := range setup.Catalog() {
		if seen[entry.Source] {
			continue
		}
		seen[entry.Source] = true
		out = append(out, sourceOption{source: entry.Source, label: sourceLabel(entry)})
	}
	return out
}

func sourceLabel(entry setup.CatalogEntry) string {
	names := make([]string, 0, len(entry.Models))
	for _, model := range entry.Models {
		label := model.Name
		if label == "" {
			label = model.ID
		}
		var extra []string
		if model.Recommended {
			extra = append(extra, "recommended")
		}
		if model.SizeBytes > 0 {
			size := model.Size
			if size == "" {
				size = fmt.Sprintf("%.1f gb", float64(model.SizeBytes)/1e9)
			}
			extra = append(extra, size)
		}
		if len(extra) > 0 {
			label += " (" + strings.Join(extra, ", ") + ")"
		}
		names = append(names, label)
	}
	label := string(entry.Source)
	if len(names) > 0 {
		label += ": " + strings.Join(names, ", ")
	}
	return label
}

func providerLabel(entry setup.CatalogEntry) string {
	label := entry.ProviderID
	names := make([]string, 0, len(entry.Models))
	for _, model := range entry.Models {
		name := model.Name
		if name == "" {
			name = model.ID
		}
		names = append(names, name)
	}
	if len(names) > 0 {
		label += ": " + strings.Join(names, ", ")
	}
	if entry.EnvVar != "" {
		label += " (env: " + entry.EnvVar + ")"
	}
	return label
}

func cloudProviders() []setup.CatalogEntry {
	var out []setup.CatalogEntry
	for _, entry := range setup.Catalog() {
		if entry.Source == setup.ModelSourceCloud {
			out = append(out, entry)
		}
	}
	return out
}

func catalogEntryFor(source setup.ModelSource, providerID string) (setup.CatalogEntry, bool) {
	for _, entry := range setup.Catalog() {
		if entry.Source != source {
			continue
		}
		if providerID == "" || entry.ProviderID == providerID {
			return entry, true
		}
	}
	return setup.CatalogEntry{}, false
}

func withCatalogDefaults(opts setup.Options) setup.Options {
	entry, ok := catalogEntryFor(opts.ModelSource, opts.ProviderID)
	if !ok {
		return opts
	}
	if opts.ProviderID == "" {
		opts.ProviderID = entry.ProviderID
	}
	if strings.TrimSpace(opts.ModelID) == "" && len(entry.Models) > 0 {
		opts.ModelID = entry.Models[0].Name
	}
	return opts
}

func normalizeOptions(in setup.Options) setup.Options {
	opts := in
	if opts.Role == "" {
		opts.Role = setup.RoleLocal
	}
	if opts.Exposure == "" {
		opts.Exposure = setup.ExposureLoopback
	}
	if opts.Service.Scope == "" {
		opts.Service.Scope = "user"
	}
	if opts.ModelSource == "" {
		opts.ModelSource = setup.ModelSourceLocalLlama
	}
	if opts.ModelSource == setup.ModelSourceManual {
		switch strings.ToLower(strings.TrimSpace(opts.API)) {
		case "anthropic", "anthropic_messages":
			opts.API = "anthropic"
		default:
			opts.API = "openai"
		}
	}
	return withCatalogDefaults(opts)
}

func roleIndex(role setup.Role) int {
	for i, r := range roles {
		if r == role {
			return i
		}
	}
	return 0
}

func sourceIndex(source setup.ModelSource) int {
	for i, opt := range sourceOptions() {
		if opt.source == source {
			return i
		}
	}
	return 0
}

func providerIndex(providerID string) int {
	for i, entry := range cloudProviders() {
		if entry.ProviderID == providerID {
			return i
		}
	}
	return 0
}

func exposureIndex(opts setup.Options) int {
	if opts.Cloud.Join {
		return 2
	}
	if opts.Exposure == setup.ExposureLAN {
		return 1
	}
	return 0
}

func serviceIndex(opts setup.Options) int {
	if opts.Service.Install && opts.Service.Scope == "system" {
		return 1
	}
	return 0
}

// RenderState is the pure input to RenderScreenForTest.
type RenderState struct {
	Screen  Screen
	Options setup.Options
	Plan    *setup.Plan
	Cursor  int
	APIKey  string
	Status  string
	Result  *setup.ApplyResult
	Verify  *setup.VerifyResult
	Err     string
}

// RenderScreenForTest renders one wizard screen without starting a TUI. It is
// the stable seam for asserting screen text (the hosted.meept.dev exposure
// option, masked secrets in the summary and credential screens).
func RenderScreenForTest(state RenderState) string {
	opts := normalizeOptions(state.Options)
	scr := state.Screen
	if scr == "" {
		scr = ScreenRole
	}
	m := &model{
		opts:     opts,
		screen:   scr,
		cursor:   state.Cursor,
		apiKey:   state.APIKey,
		plan:     state.Plan,
		result:   state.Result,
		verify:   state.Verify,
		applyErr: state.Err,
		status:   state.Status,
	}
	m.baseURLInput = opts.BaseURL
	m.modelIDInput = opts.ModelID
	switch scr {
	case ScreenEndpoint:
		m.endpointField = clampCursor(state.Cursor, 3)
	case ScreenProvider:
		m.providerCursor = state.Cursor
	case ScreenCredential:
		m.keyErr = state.Err
		m.applyErr = ""
	case ScreenExposure:
		m.exposureCursor = clampCursor(state.Cursor, exposureChoices)
	case ScreenService:
		m.serviceCursor = clampCursor(state.Cursor, serviceChoices)
	}
	return m.render()
}

func clampCursor(cursor, count int) int {
	if cursor < 0 {
		return 0
	}
	if cursor >= count {
		return count - 1
	}
	return cursor
}
