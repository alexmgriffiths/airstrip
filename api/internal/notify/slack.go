// Package notify posts deployment events to a Slack incoming webhook. One
// webhook per workspace, configured by a workspace admin; each app can opt out.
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

	"airstrip/api/internal/domain"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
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
	App         string // https://echo-7f3k.{baseDomain}
	Deployments string // https://{platform}.../apps/echo/deployments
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

// Test is the message "Send a test" posts.
func Test(product, by string) Message {
	return Message{Text: product + " is connected.", Blocks: []map[string]any{{"type": "section", "text": mrkdwn("👋 *" + product + " is connected.* Deployment updates for every app in this workspace will land here. Test sent by " + by + ".")}}}
}

// client traces every webhook post as a child of the caller's span.
var client = &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)}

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
	res, err := client.Do(req)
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

// DatabaseEvent is what the database guard did to one app's database.
type DatabaseEvent string

const (
	DBNotice      DatabaseEvent = "notice"
	DBCooldown    DatabaseEvent = "cooldown"
	DBSuspended   DatabaseEvent = "suspended"
	DBLifted      DatabaseEvent = "lifted"
	DBReadOnly    DatabaseEvent = "read_only"
	DBWritable    DatabaseEvent = "writable"
	DBSizeWarning DatabaseEvent = "size_warning"
)

// Database builds the card for a guard event: the app, what happened, the
// owner-facing reason, and a link to the app's Database tab. The reason is
// the same text the app's owner sees in the UI, so it never mentions any
// other app.
func Database(appName string, ev DatabaseEvent, reason, databaseTabURL string) Message {
	var icon, what string
	switch ev {
	case DBNotice:
		icon, what = "⚠️", "database heads-up"
	case DBCooldown:
		icon, what = "🧊", "database cooling down"
	case DBSuspended:
		icon, what = "⛔", "database suspended"
	case DBLifted:
		icon, what = "✅", "database limits restored"
	case DBReadOnly:
		icon, what = "🔒", "database is read-only"
	case DBWritable:
		icon, what = "🔓", "database is writable again"
	case DBSizeWarning:
		icon, what = "📦", "database nearly full"
	default:
		icon, what = "ℹ️", "database "+string(ev)
	}
	lines := []string{fmt.Sprintf("%s *%s · %s*", icon, appName, what)}
	if reason != "" {
		lines = append(lines, "> "+strings.ReplaceAll(reason, "\n", "\n> "))
	}
	lines = append(lines, fmt.Sprintf("<%s|Open the Database tab>", databaseTabURL))
	fallback := fmt.Sprintf("%s: %s", appName, what)
	if reason != "" {
		fallback += " — " + reason
	}
	return Message{Text: fallback, Blocks: []map[string]any{{"type": "section", "text": mrkdwn(strings.Join(lines, "\n"))}}}
}
