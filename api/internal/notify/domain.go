package notify

import (
	"fmt"
	"strings"
)

// DomainEvent is what happened to a custom domain.
type DomainEvent string

const (
	DomainActive DomainEvent = "active"
	DomainFailed DomainEvent = "failed"
)

// Domain builds the card for a custom-domain event: the app, the hostname,
// what happened, the owner-facing reason, and a link to the app's Domains
// tab. Same shape as the deployment card so the channel reads as one feed.
func Domain(appName, host string, ev DomainEvent, reason, domainsTabURL string) Message {
	var icon, what string
	switch ev {
	case DomainActive:
		icon, what = "🌐", fmt.Sprintf("`%s` is live", host)
	case DomainFailed:
		icon, what = "❌", fmt.Sprintf("`%s` could not be set up", host)
	default:
		icon, what = "ℹ️", fmt.Sprintf("`%s` %s", host, string(ev))
	}
	lines := []string{fmt.Sprintf("%s *%s · %s*", icon, appName, what)}
	if reason != "" {
		lines = append(lines, "> "+strings.ReplaceAll(reason, "\n", "\n> "))
	}
	if ev == DomainActive {
		lines = append(lines, fmt.Sprintf("<https://%s|Open https://%s> · <%s|Domains>", host, host, domainsTabURL))
	} else {
		lines = append(lines, fmt.Sprintf("<%s|Open the Domains tab>", domainsTabURL))
	}
	fallback := fmt.Sprintf("%s: %s", appName, strings.ReplaceAll(what, "`", ""))
	if reason != "" {
		fallback += " — " + reason
	}
	return Message{Text: fallback, Blocks: []map[string]any{{"type": "section", "text": mrkdwn(strings.Join(lines, "\n"))}}}
}
