package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/tts"
	"github.com/bhodgens/meept/internal/tui/models"
)

func newStateChatModel() *models.ChatModel {
	style := lipgloss.NewStyle()
	return models.NewChatModelWithConfig(nil, style, style, style, "once",
		models.InputBehaviorConfig{EnterBehavior: "shift_sends"},
		models.ChatConfig{LivenessTimeout: 120 * time.Second})
}

func TestStateCommandsRegistered(t *testing.T) {
	cmds := sharedclient.BuiltinCommands()
	for _, name := range []string{"steer", "verbose", "tts"} {
		found := false
		for _, c := range cmds {
			if c == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("/%s not registered in sharedclient.builtinCommands", name)
		}
		if !IsBuiltin(name) {
			t.Errorf("IsBuiltin(%s) = false, want true", name)
		}
	}
}

func TestStateCommandsHelp(t *testing.T) {
	h := NewCommandHandler(nil)
	for _, name := range []string{"steer", "verbose", "tts"} {
		res := h.executeSync(&SlashCommand{Name: "help", Args: []string{name}})
		if res.IsError {
			t.Fatalf("/help %s = error: %q", name, res.Output)
		}
		if !strings.Contains(res.Output, "usage: /"+name) {
			t.Errorf("/help %s missing usage line: %q", name, res.Output)
		}
		if strings.ToLower(res.Output) != res.Output {
			t.Errorf("/help %s not lowercase:\n%s", name, res.Output)
		}
	}
	general := h.executeSync(&SlashCommand{Name: "help"})
	for _, name := range []string{"/steer", "/verbose", "/tts"} {
		if !strings.Contains(general.Output, name) {
			t.Errorf("general help missing %s", name)
		}
	}
}

func TestSteerCommandGuardAndToggle(t *testing.T) {
	chat := newStateChatModel()
	h := NewCommandHandler(nil, WithChatModelGetter(func() *models.ChatModel { return chat }))

	res := h.executeSync(&SlashCommand{Name: "steer"})
	if !res.IsError || res.Output != "steer mode requires an active agent" {
		t.Fatalf("/steer without active agent = {%q,%v}, want error 'steer mode requires an active agent'", res.Output, res.IsError)
	}
	if res.ToggleSteer {
		t.Error("/steer guard must not request a toggle")
	}

	chat.SetAgentActive(true, "")
	res = h.executeSync(&SlashCommand{Name: "steer"})
	if res.IsError || !res.ToggleSteer {
		t.Fatalf("/steer active agent = {%q,%v,toggle=%v}, want ToggleSteer flag", res.Output, res.IsError, res.ToggleSteer)
	}
	if res.Output != "" {
		t.Errorf("/steer toggle output = %q, want empty (App helper prints status)", res.Output)
	}

	// explicit on/off: no-op when already in that state, toggle otherwise
	chat.SetSteerMode(true)
	res = h.executeSync(&SlashCommand{Name: "steer", Args: []string{"on"}})
	if res.IsError || res.ToggleSteer || res.Output != "steer mode: on" {
		t.Fatalf("/steer on while on = {%q,%v,toggle=%v}", res.Output, res.IsError, res.ToggleSteer)
	}
	res = h.executeSync(&SlashCommand{Name: "steer", Args: []string{"off"}})
	if res.IsError || !res.ToggleSteer {
		t.Fatalf("/steer off while on = {%q,%v,toggle=%v}, want ToggleSteer", res.Output, res.IsError, res.ToggleSteer)
	}
	bad := h.executeSync(&SlashCommand{Name: "steer", Args: []string{"maybe"}})
	if !bad.IsError || !strings.Contains(bad.Output, "invalid argument") {
		t.Errorf("/steer maybe = {%q,%v}, want invalid argument error", bad.Output, bad.IsError)
	}
}

func TestVerboseCommandCycleAndSet(t *testing.T) {
	h := NewCommandHandler(nil)

	bare := h.executeSync(&SlashCommand{Name: "verbose"})
	if bare.IsError || !bare.CycleVerbosity {
		t.Fatalf("/verbose = {%q,%v,cycle=%v}, want CycleVerbosity", bare.Output, bare.IsError, bare.CycleVerbosity)
	}

	cases := []struct {
		arg  string
		want int
	}{
		{"quiet", 0}, {"0", 0},
		{"normal", 1}, {"1", 1},
		{"verbose", 2}, {"2", 2},
		{"VERBOSE", 2},
	}
	for _, tc := range cases {
		res := h.executeSync(&SlashCommand{Name: "verbose", Args: []string{tc.arg}})
		if res.IsError || res.SetVerbosity == nil {
			t.Fatalf("/verbose %s = {%q,%v,set=%v}, want SetVerbosity", tc.arg, res.Output, res.IsError, res.SetVerbosity)
		}
		if *res.SetVerbosity != tc.want {
			t.Errorf("/verbose %s level = %d, want %d", tc.arg, *res.SetVerbosity, tc.want)
		}
		// B-06: the status-bar confirmation comes from the App's shared
		// setVerbosity; the command itself prints nothing (one line, not two).
		if res.Output != "" {
			t.Errorf("/verbose %s output = %q, want empty (status bar confirms once)", tc.arg, res.Output)
		}
	}

	bad := h.executeSync(&SlashCommand{Name: "verbose", Args: []string{"loud"}})
	if !bad.IsError || !strings.Contains(bad.Output, "invalid verbosity") {
		t.Errorf("/verbose loud = {%q,%v}, want invalid verbosity error", bad.Output, bad.IsError)
	}
}

func TestTTSCommandUnavailableAndToggle(t *testing.T) {
	chat := newStateChatModel() // no tts manager
	h := NewCommandHandler(nil, WithChatModelGetter(func() *models.ChatModel { return chat }))

	res := h.executeSync(&SlashCommand{Name: "tts"})
	if !res.IsError || res.Output != "tts unavailable" {
		t.Fatalf("/tts without manager = {%q,%v}, want 'tts unavailable'", res.Output, res.IsError)
	}
	if res.ToggleTTS {
		t.Error("/tts unavailable must not request a toggle")
	}

	mgr, err := tts.NewManager(tts.Config{Engine: "platform"})
	if err != nil {
		t.Fatalf("platform tts manager: %v", err)
	}
	chat.InitTTS(mgr, true)

	res = h.executeSync(&SlashCommand{Name: "tts"})
	if res.IsError || !res.ToggleTTS {
		t.Fatalf("/tts with manager enabled = {%q,%v,toggle=%v}, want ToggleTTS", res.Output, res.IsError, res.ToggleTTS)
	}

	noop := h.executeSync(&SlashCommand{Name: "tts", Args: []string{"on"}})
	if noop.IsError || noop.ToggleTTS || noop.Output != "tts: on" {
		t.Fatalf("/tts on while on = {%q,%v,toggle=%v}", noop.Output, noop.IsError, noop.ToggleTTS)
	}
	off := h.executeSync(&SlashCommand{Name: "tts", Args: []string{"off"}})
	if off.IsError || !off.ToggleTTS {
		t.Fatalf("/tts off while on = {%q,%v,toggle=%v}, want ToggleTTS", off.Output, off.IsError, off.ToggleTTS)
	}
	bad := h.executeSync(&SlashCommand{Name: "tts", Args: []string{"maybe"}})
	if !bad.IsError || !strings.Contains(bad.Output, "invalid argument") {
		t.Errorf("/tts maybe = {%q,%v}, want invalid argument error", bad.Output, bad.IsError)
	}
}

func TestAppDispatchStateCommandFlags(t *testing.T) {
	app := createTestApp()
	app.verbosity = VerbosityNormal
	app.chat.SetVerbosity(1)

	// /verbose bare -> cycle
	app.Update(CommandResultMsg{Result: &CommandResult{CycleVerbosity: true}})
	if app.verbosity != VerbosityVerbose {
		t.Errorf("cycle: app.verbosity = %v, want verbose", app.verbosity)
	}
	if app.chat.Verbosity() != 2 {
		t.Errorf("cycle: chat gutter verbosity = %d, want 2", app.chat.Verbosity())
	}
	if !strings.Contains(app.statusMessage, "verbosity: verbose") {
		t.Errorf("cycle: statusMessage = %q", app.statusMessage)
	}
	if app.clientConfig.Chat.Verbosity != "verbose" {
		t.Errorf("cycle: clientConfig verbosity = %q, want verbose", app.clientConfig.Chat.Verbosity)
	}

	// /verbose quiet -> explicit set (0 must be distinguishable from unset)
	level := 0
	app.Update(CommandResultMsg{Result: &CommandResult{SetVerbosity: &level}})
	if app.verbosity != VerbosityQuiet {
		t.Errorf("set: app.verbosity = %v, want quiet", app.verbosity)
	}
	if app.chat.Verbosity() != 0 {
		t.Errorf("set: chat gutter verbosity = %d, want 0", app.chat.Verbosity())
	}
	if app.clientConfig.Chat.Verbosity != "quiet" {
		t.Errorf("set: clientConfig verbosity = %q, want quiet", app.clientConfig.Chat.Verbosity)
	}

	// /steer with no active agent -> status hint, no toggle
	app.Update(CommandResultMsg{Result: &CommandResult{ToggleSteer: true}})
	if app.chat.IsSteerMode() {
		t.Error("ToggleSteer flag toggled steer mode with no active agent")
	}
	if !strings.Contains(app.statusMessage, "steer mode requires an active agent") {
		t.Errorf("steer guard statusMessage = %q", app.statusMessage)
	}

	// /steer with active agent -> toggles and adds a system line (same as ctrl+s)
	app.chat.SetAgentActive(true, "")
	before := len(app.chat.GetMessages())
	app.Update(CommandResultMsg{Result: &CommandResult{ToggleSteer: true}})
	if !app.chat.IsSteerMode() {
		t.Error("ToggleSteer flag did not enable steer mode with an active agent")
	}
	msgs := app.chat.GetMessages()
	if len(msgs) == before || !strings.Contains(msgs[len(msgs)-1].Content, "steer mode: on") {
		t.Errorf("ToggleSteer did not add the steer mode status line: %v", msgs[len(msgs)-1:])
	}

	// /tts with no manager -> "tts unavailable" status hint
	app.Update(CommandResultMsg{Result: &CommandResult{ToggleTTS: true}})
	if app.chat.IsTTSEnabled() {
		t.Error("ToggleTTS flag toggled TTS without a manager")
	}
	if app.statusMessage != "tts unavailable" {
		t.Errorf("tts unavailable statusMessage = %q, want 'tts unavailable'", app.statusMessage)
	}
}
