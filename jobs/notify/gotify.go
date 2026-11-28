// Package notify sends push notifications through Gotify (notifications.by.vincent.mahn.ke).
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Msg is one notification. ClickURL opens when the notification is tapped; Gotify has no
// action buttons, so every actionable notification links to a page in reports.
type Msg struct {
	Title    string
	Message  string // Markdown
	Priority int    // Gotify priority: 0–3 silent, 4–7 normal, 8+ high
	ClickURL string
}

// Sender is what workers depend on, so tests can record notifications.
type Sender interface {
	Send(ctx context.Context, m Msg) error
}

// Gotify posts to {URL}/message with an application token. With no token it is a no-op.
type Gotify struct {
	URL    string
	Token  string
	Client *http.Client
}

func (g *Gotify) Enabled() bool { return g != nil && g.Token != "" }

func (g *Gotify) Send(ctx context.Context, m Msg) error {
	if !g.Enabled() {
		return nil
	}
	extras := map[string]any{"client::display": map[string]string{"contentType": "text/markdown"}}
	if m.ClickURL != "" {
		extras["client::notification"] = map[string]any{"click": map[string]string{"url": m.ClickURL}}
	}
	body, _ := json.Marshal(map[string]any{
		"title": m.Title, "message": m.Message, "priority": m.Priority, "extras": extras,
	})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(g.URL, "/")+"/message", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gotify-Key", g.Token)
	client := g.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gotify: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("gotify returned %d", resp.StatusCode)
	}
	return nil
}
