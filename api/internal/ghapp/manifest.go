package ghapp

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
)

// Manifest describes the GitHub App Runway needs. Posting it to GitHub's
// "create from manifest" endpoint registers the app in one click; GitHub then
// redirects back with a temporary code that ConvertManifest exchanges for
// the app id, private key and webhook secret.
//
// Permissions are the minimum for the job: read code to build it, read
// metadata to list repos, and receive push events.
type Manifest struct {
	Name           string            `json:"name"`
	URL            string            `json:"url"`
	HookAttributes map[string]any    `json:"hook_attributes"`
	RedirectURL    string            `json:"redirect_url"`
	Description    string            `json:"description"`
	Public         bool              `json:"public"`
	DefaultEvents  []string          `json:"default_events"`
	Permissions    map[string]string `json:"default_permissions"`
}

func NewManifest(name, publicURL string) Manifest {
	return Manifest{
		Name:        name,
		URL:         publicURL,
		Description: "Deploys repositories to the Fufild sandbox platform.",
		Public:      false,
		RedirectURL: publicURL + "/setup/github/callback",
		HookAttributes: map[string]any{
			"url":    publicURL + "/webhooks/github",
			"active": true,
		},
		// installation and installation_repositories are always delivered to
		// an app and are rejected if listed here.
		DefaultEvents: []string{"push", "repository"},
		Permissions: map[string]string{
			"contents": "read",
			"metadata": "read",
		},
	}
}

var manifestPage = template.Must(template.New("m").Parse(`<!doctype html>
<meta charset="utf-8"><title>Create the Runway GitHub App</title>
<style>body{font:16px system-ui;margin:4rem auto;max-width:36rem;padding:0 1rem}button{font:inherit;padding:.6rem 1.2rem}</style>
<h1>Create the Runway GitHub App</h1>
<p>This registers a private GitHub App on the <b>{{.Org}}</b> organization with read-only access to code and metadata, and a push webhook pointed at this control plane. You need to be an org owner.</p>
<form method="post" action="https://github.com/organizations/{{.Org}}/settings/apps/new?state={{.State}}">
  <input type="hidden" name="manifest" value="{{.Manifest}}">
  <button type="submit">Continue on GitHub</button>
</form>`))

// ManifestPage renders the one-click creation form.
func ManifestPage(w http.ResponseWriter, org, state string, m Manifest) {
	b, _ := json.Marshal(m)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = manifestPage.Execute(w, map[string]string{"Org": org, "State": state, "Manifest": string(b)})
}

// Conversion is what GitHub hands back for a manifest code.
type Conversion struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	PEM           string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
	HTMLURL       string `json:"html_url"`
}

// ConvertManifest exchanges the temporary code for credentials. No auth is
// required for this call.
func (c *Client) ConvertManifest(ctx context.Context, code string) (Conversion, error) {
	var out Conversion
	err := c.do(ctx, http.MethodPost, "/app-manifests/"+code+"/conversions", "", map[string]any{}, &out)
	return out, err
}
