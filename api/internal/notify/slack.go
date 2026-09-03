// Package notify posts deployment events to a Slack incoming webhook. One
// sandbox-wide webhook, configured by an admin; each app can opt out.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"runway/api/internal/domain"
)

// Event is what happened to a deployment.
type Event string

const (
	EventStarted    Event = "started"
	EventLive       Event = "live"
	EventFailed     Event = "failed"
	EventRolledBack Event = "rolled_back"
)

// Links the message points at.
type Links struct {
	App         string // https://echo.sandbox.fufild.com
	Deployments string // https://runway.../apps/echo/deployments
	Commit      string // https://github.com/org/repo/commit/sha, "" if unknown
}

// Message is a Slack webhook payload: a plain fallback plus Block Kit blocks.
type Message struct {
	Text   string           `json:"text"`
	Blocks []map[string]any `json:"blocks,omitempty"`
}

func mrkdwn(s string) map[string]any { return map[string]any{"type": "mrkdwn", "text": s} }

// Deployment builds the rich card: what happened, which commit, the phases,
// and where to look next.
func Deployment(app domain.App, d domain.Deployment, ev Event, reason string, links Links) Message {
	sha := d.CommitSHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	commit := "`" + sha + "`"
	if links.Commit != "" {
		commit = fmt.Sprintf("<%s|%s>", links.Commit, sha)
	}
	var icon, headline string
	switch ev {
	case EventStarted:
		icon, headline = "🔵", fmt.Sprintf("*%s · #%d started*", app.Name, d.Number)
	case EventLive:
		icon, headline = "✅", fmt.Sprintf("*%s · #%d went live*", app.Name, d.Number)
		if d.Trigger == domain.TriggerRollback {
			icon, headline = "↩️", fmt.Sprintf("*%s · #%d rolled back and is live*", app.Name, d.Number)
		}
	case EventRolledBack:
		icon, headline = "↩️", fmt.Sprintf("*%s · rolling back as #%d*", app.Name, d.Number)
	default:
		icon, headline = "❌", fmt.Sprintf("*%s · #%d failed*", app.Name, d.Number)
	}
	if d.FinishedAt != nil && ev == EventLive {
		headline += " in " + fmtDuration(d.FinishedAt.Sub(d.StartedAt))
	}
	who := d.TriggeredBy
	how := "pushed to " + app.DefaultBranch
	if d.Trigger != domain.TriggerPush {
		how = string(d.Trigger) + " by " + who
	}
	msg := strings.TrimSpace(d.CommitMessage)
	if msg == "" {
		msg = "No commit message"
	}
	lines := []string{icon + " " + headline, fmt.Sprintf("%s %s · %s", commit, msg, how)}
	if reason != "" {
		lines = append(lines, "> "+reason)
	}
	lines = append(lines, phases(d, ev))
	link := fmt.Sprintf("<%s|Deployments>", links.Deployments)
	if ev == EventLive {
		link = fmt.Sprintf("<%s|Open %s> · %s", links.App, app.Name, link)
	}
	lines = append(lines, link)
	fallback := fmt.Sprintf("%s #%d %s: %s (%s)", app.Name, d.Number, strings.ReplaceAll(string(ev), "_", " "), msg, sha)
	return Message{Text: fallback, Blocks: []map[string]any{{"type": "section", "text": mrkdwn(strings.Join(lines, "\n"))}}}
}

func phases(d domain.Deployment, ev Event) string {
	tick := func(p domain.Phase, skippedOK bool) string {
		switch p {
		case domain.PhaseSucceeded:
			return "✓"
		case domain.PhaseFailed:
			return "✗"
		case domain.PhaseRunning:
			return "…"
		case domain.PhaseSkipped:
			if skippedOK {
				return "–"
			}
			return "–"
		}
		return "·"
	}
	scan := "·"
	if d.ScanPassed != nil {
		if *d.ScanPassed {
			scan = "✓"
		} else {
			scan = "✗"
		}
	} else if d.BuildStatus == domain.PhaseSkipped {
		scan = "–"
	}
	live := "·"
	if ev == EventLive {
		live = "✓"
	}
	return fmt.Sprintf("Build %s · Scan %s · Rollout %s · Live %s", tick(d.BuildStatus, true), scan, tick(d.RolloutStatus, false), live)
}

func fmtDuration(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm %ds", s/60, s%60)
}

// AllowRequest tells the admins someone wants a repository made deployable.
func AllowRequest(by, repo, note, adminURL string) Message {
	text := fmt.Sprintf("🙋 *%s wants to deploy `%s`.*", by, repo)
	if note != "" {
		text += "\n> " + strings.ReplaceAll(note, "\n", "\n> ")
	}
	text += fmt.Sprintf("\nAllow it under <%s|Admin → Deployable repositories>.", adminURL)
	return Message{Text: by + " wants to deploy " + repo, Blocks: []map[string]any{{"type": "section", "text": mrkdwn(text)}}}
}

// Test is the message "Send a test" posts.
func Test(by string) Message {
	return Message{Text: "Runway is connected.", Blocks: []map[string]any{{"type": "section", "text": mrkdwn("👋 *Runway is connected.* Deployment updates for every app will land here. Test sent by " + by + ".")}}}
}

// Send posts one message. Slack answers "ok" on success.
func Send(ctx context.Context, webhookURL string, m Message) error {
	if !strings.HasPrefix(webhookURL, "https://hooks.slack.com/") {
		return errors.New("that is not a Slack incoming webhook URL")
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("slack: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var b bytes.Buffer
		_, _ = b.ReadFrom(res.Body)
		return fmt.Errorf("slack answered %d: %s", res.StatusCode, strings.TrimSpace(b.String()))
	}
	return nil
}
