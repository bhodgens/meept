package agent

import (
	"context"
)

// Run starts the agent loop in a continuous mode, processing messages from a channel.
// This is useful for daemon mode where messages arrive asynchronously.
func (l *AgentLoop) Run(ctx context.Context, messages <-chan *AgentMessage, responses chan<- *AgentResponse) error {
	l.logger.Info("Agent loop started")
	defer l.logger.Info("Agent loop stopped")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-messages:
			if !ok {
				return nil // Channel closed
			}

			// Process the message
			response, err := l.RunOnce(ctx, msg.Content, msg.ConversationID)

			// Send response
			select {
			case responses <- &AgentResponse{
				ConversationID: msg.ConversationID,
				Content:        response,
				Error:          err,
				ReplyTo:        msg.ID,
			}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// AgentMessage represents an incoming message to the agent.
type AgentMessage struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	Content        string `json:"content"`
	Source         string `json:"source"`
}
