// Package telegram provides the Telegram bot integration for meept.
package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	telegramAPIBase = "https://api.telegram.org/bot"
	defaultTimeout  = 30 * time.Second
	maxMessageLen   = 4096
)

// Message represents a Telegram message.
type Message struct {
	MessageID int    `json:"message_id"`
	From      *User  `json:"from,omitempty"`
	Chat      Chat   `json:"chat"`
	Date      int64  `json:"date"`
	Text      string `json:"text,omitempty"`
}

// User represents a Telegram user.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
}

// Chat represents a Telegram chat.
type Chat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title,omitempty"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
}

// Update represents an incoming update from Telegram.
type Update struct {
	UpdateID int      `json:"update_id"`
	Message  *Message `json:"message,omitempty"`
}

// getUpdatesResponse is the API response for getUpdates.
type getUpdatesResponse struct {
	OK     bool     `json:"ok"`
	Result []Update `json:"result"`
}

// MessageHandler handles incoming messages.
type MessageHandler func(ctx context.Context, msg *Message) (string, error)

// SessionResetter is an optional interface that message handlers can implement
// to support the /new command for resetting chat sessions.
type SessionResetter interface {
	ResetSession(chatID int64)
}

// BotConfig holds configuration for the Telegram bot.
type BotConfig struct {
	Token          string  // Bot API token
	AllowedUsers   []int64 // User IDs allowed to interact (empty = all)
	AllowedChats   []int64 // Chat IDs allowed (empty = all)
	PollTimeout    int     // Long polling timeout in seconds
	MaxConnections int     // Max simultaneous connections
}

// Bot is the Telegram bot client.
type Bot struct {
	mu sync.RWMutex

	config     BotConfig
	httpClient *http.Client
	handler    MessageHandler
	resetter   SessionResetter // optional: supports /new command
	logger     *slog.Logger

	running    bool
	stopCh     chan struct{}
	lastUpdate int
}

// NewBot creates a new Telegram bot.
func NewBot(cfg BotConfig, handler MessageHandler, logger *slog.Logger) (*Bot, error) {
	if cfg.Token == "" {
		return nil, fmt.Errorf("telegram token is required")
	}
	if handler == nil {
		return nil, fmt.Errorf("message handler is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.PollTimeout == 0 {
		cfg.PollTimeout = 30
	}

	return &Bot{
		config: cfg,
		httpClient: &http.Client{
			Timeout: defaultTimeout + time.Duration(cfg.PollTimeout)*time.Second,
		},
		handler: handler,
		logger:  logger,
		stopCh:  make(chan struct{}),
	}, nil
}

// Start starts the bot's polling loop.
func (b *Bot) Start(ctx context.Context) error {
	b.mu.Lock()
	if b.running {
		b.mu.Unlock()
		return fmt.Errorf("bot is already running")
	}
	b.running = true
	b.mu.Unlock()

	b.logger.Info("telegram bot starting")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.stopCh:
			return nil
		default:
			updates, err := b.getUpdates(ctx)
			if err != nil {
				b.logger.Error("failed to get updates", "error", err)
				time.Sleep(time.Second) // Back off on error
				continue
			}

			for _, update := range updates {
				if update.Message != nil {
					go b.handleMessage(ctx, update.Message)
				}
				b.lastUpdate = update.UpdateID
			}
		}
	}
}

// Stop stops the bot.
func (b *Bot) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.running {
		close(b.stopCh)
		b.running = false
	}
}

// SetResetter sets the session resetter for /new command support.
func (b *Bot) SetResetter(r SessionResetter) {
	if b == nil {
		return
	}
	b.resetter = r
}

// getUpdates fetches updates from Telegram.
func (b *Bot) getUpdates(ctx context.Context) ([]Update, error) {
	params := url.Values{}
	params.Set("timeout", fmt.Sprintf("%d", b.config.PollTimeout))
	params.Set("offset", fmt.Sprintf("%d", b.lastUpdate+1))

	apiURL := fmt.Sprintf("%s%s/getUpdates?%s", telegramAPIBase, b.config.Token, params.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, http.NoBody)
	if err != nil {
		return nil, err
	}

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var result getUpdatesResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	if !result.OK {
		return nil, fmt.Errorf("telegram API error")
	}

	return result.Result, nil
}

// handleMessage processes an incoming message.
func (b *Bot) handleMessage(ctx context.Context, msg *Message) {
	// Check if user/chat is allowed
	if !b.isAllowed(msg) {
		// Guard against nil From (channel posts have nil From)
		if msg.From != nil {
			b.logger.Warn("unauthorized access attempt",
				"user_id", msg.From.ID,
				"chat_id", msg.Chat.ID)
		} else {
			b.logger.Warn("unauthorized access attempt",
				"chat_id", msg.Chat.ID)
		}
		return
	}

	// Guard against nil From for logging (channel posts have nil From)
	fromUsername := ""
	if msg.From != nil {
		fromUsername = msg.From.Username
	}
	b.logger.Info("received message",
		"from", fromUsername,
		"chat_id", msg.Chat.ID,
		"text", truncate(msg.Text, 50))

	// Check for bot commands
	if strings.HasPrefix(msg.Text, "/") {
		b.handleCommand(ctx, msg)
		return
	}

	// Send typing indicator
	_ = b.SendTyping(ctx, msg.Chat.ID)

	// Process message through handler
	response, err := b.handler(ctx, msg)
	if err != nil {
		b.logger.Error("handler error", "error", err)
		response = fmt.Sprintf("Error: %v", err)
	}

	// Send response
	if response != "" {
		formatted := FormatResponse(response)
		if err := b.SendMessage(ctx, msg.Chat.ID, formatted); err != nil {
			b.logger.Error("failed to send response", "error", err)
		}
	}
}

// handleCommand processes bot commands (/start, /help, /status, /new).
func (b *Bot) handleCommand(ctx context.Context, msg *Message) {
	parts := strings.SplitN(msg.Text, " ", 2)
	cmd := strings.TrimPrefix(parts[0], "/")

	// Strip @botname suffix if present
	if atIdx := strings.Index(cmd, "@"); atIdx > 0 {
		cmd = cmd[:atIdx]
	}

	switch cmd {
	case "start":
		_ = b.SendMessage(ctx, msg.Chat.ID,
			"Hello! I'm Meept, your AI assistant\\. Send me a message to get started\\.")

	case "help":
		_ = b.SendMessage(ctx, msg.Chat.ID, helpMessage)

	case "status":
		_ = b.SendMessage(ctx, msg.Chat.ID,
			"Meept daemon is running\\. Send a message to chat\\.")

	case "new":
		// Reset session if a resetter is configured
		if b.resetter != nil {
			b.resetter.ResetSession(msg.Chat.ID)
		}
		_ = b.SendMessage(ctx, msg.Chat.ID,
			"Started a new conversation session\\.")

	default:
		// Unknown command - treat as regular message
		response, err := b.handler(ctx, msg)
		if err != nil {
			b.logger.Error("handler error for command", "error", err, "command", cmd)
			response = fmt.Sprintf("Error: %v", err)
		}
		if response != "" {
			formatted := FormatResponse(response)
			_ = b.SendMessage(ctx, msg.Chat.ID, formatted)
		}
	}
}

const helpMessage = `*Meept Bot Commands*

/start \\- Start conversation
/help \\- Show this help
/status \\- Check daemon status
/new \\- Start new session

Just send me a message to chat\\!`

// SendMessage sends a message to a chat.
func (b *Bot) SendMessage(ctx context.Context, chatID int64, text string) error {
	// Split long messages
	messages := splitMessage(text, maxMessageLen)

	for _, msg := range messages {
		params := url.Values{}
		params.Set("chat_id", fmt.Sprintf("%d", chatID))
		params.Set("text", msg)
		params.Set("parse_mode", "MarkdownV2")

		apiURL := fmt.Sprintf("%s%s/sendMessage", telegramAPIBase, b.config.Token)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL,
			strings.NewReader(params.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := b.httpClient.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("telegram API returned %d", resp.StatusCode)
		}
	}

	return nil
}

// SendTyping sends a "typing" action to indicate the bot is processing.
func (b *Bot) SendTyping(ctx context.Context, chatID int64) error {
	params := url.Values{}
	params.Set("chat_id", fmt.Sprintf("%d", chatID))
	params.Set("action", "typing")

	apiURL := fmt.Sprintf("%s%s/sendChatAction", telegramAPIBase, b.config.Token)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL,
		strings.NewReader(params.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()

	return nil
}

// isAllowed checks if the message sender is authorized.
// C-07 FIX: Deny by default when allowlists are empty to prevent
// unauthorized access to the bot.
func (b *Bot) isAllowed(msg *Message) bool {
	// C-07: Fail closed - require at least one allowlist to be configured
	// and the sender must be in it. Empty allowlists deny all access.
	hasUserAllowlist := len(b.config.AllowedUsers) > 0
	hasChatAllowlist := len(b.config.AllowedChats) > 0

	// If no allowlists configured, deny by default
	if !hasUserAllowlist && !hasChatAllowlist {
		b.logger.Debug("Telegram bot: denying request - no allowlists configured")
		return false
	}

	// Check user allowlist
	if hasUserAllowlist && msg.From != nil {
		if !slices.Contains(b.config.AllowedUsers, msg.From.ID) {
			return false
		}
		// User is in allowlist
		return true
	}

	// Check chat allowlist
	if hasChatAllowlist {
		if slices.Contains(b.config.AllowedChats, msg.Chat.ID) {
			return true
		}
	}

	return false
}

// splitMessage splits a long message into chunks.
func splitMessage(text string, maxLen int) []string {
	if len(text) <= maxLen {
		return []string{text}
	}

	var messages []string
	for text != "" {
		end := min(maxLen, len(text))

		// Try to split at newline or space
		if end < len(text) {
			for i := end - 1; i > end-200 && i > 0; i-- {
				if text[i] == '\n' || text[i] == ' ' {
					end = i + 1
					break
				}
			}
		}

		messages = append(messages, text[:end])
		text = text[end:]
	}

	return messages
}

// truncate truncates a string to maxLen.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
