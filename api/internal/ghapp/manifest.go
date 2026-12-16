package ghapp

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
)

// Manifest describes the GitHub App the platform needs. Posting it to GitHub's
// "create from manifest" endpoint registers the app in one click; GitHub then
// redirects back with a temporary code that ConvertManifest exchanges for
// the app id, private key and webhook secret.
//
// Permissions are the minimum for the job: read code to build it, read
// metadata to list repos, read email addresses so people can sign in with
// the App's own OAuth client, and receive push events.
type Manifest struct {
	// Product is the display name for the creation page; not part of the manifest.
	Product        string         `json:"-"`
	Name           string         `json:"name"`
	URL            string         `json:"url"`
	HookAttributes map[string]any `json:"hook_attributes"`
	RedirectURL    string         `json:"redirect_url"`
	CallbackURLs   []string       `json:"callback_urls"`
	// SetupURL is where GitHub sends people after they install or update
	// the App; SetupOnUpdate makes that happen on updates too.
	SetupURL      string `json:"setup_url"`
	SetupOnUpdate bool   `json:"setup_on_update"`
	Description   string `json:"description"`
	// Public lets any GitHub account install the App. A private App can only
	// be installed on the account that owns it, which would limit the
	// platform to one customer.
	Public        bool              `json:"public"`
	DefaultEvents []string          `json:"default_events"`
	Permissions   map[string]string `json:"default_permissions"`
}

// product is the display name for the App's description.
func NewManifest(name, product, publicURL string) Manifest {
	return Manifest{
		Product:     product,
		Name:        name,
		URL:         publicURL,
		Description: "Deploys repositories to " + product + ".",
		Public:      true,
		RedirectURL: publicURL + "/setup/github/callback",
		// Where GitHub sends people back after they authorize sign-in.
		CallbackURLs: []string{publicURL + "/auth/callback"},
		// Where GitHub sends people after installing the App on an account:
		// the control plane records the installation for their workspace.
		SetupURL:      publicURL + "/setup/github/installed",
		SetupOnUpdate: true,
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
			"emails":   "read",
		},
	}
}

var manifestPage = template.Must(template.New("m").Parse(`<!doctype html>
<meta charset="utf-8"><title>Create the {{.Product}} GitHub App</title>
<style>body{font:16px system-ui;margin:4rem auto;max-width:36rem;padding:0 1rem}button{font:inherit;padding:.6rem 1.2rem}</style>
<h1>Create the {{.Product}} GitHub App</h1>
{{if .Org}}<p>This registers a GitHub App owned by the <b>{{.Org}}</b> organization with read-only access to code, metadata and email addresses, and a push webhook pointed at this control plane. You need to be an org owner. The App is public, so any organization or account can install it; the same App is what people sign in with. Each workspace installs it on its own organization or account.</p>
<form method="post" action="https://github.com/organizations/{{.Org}}/settings/apps/new?state={{.State}}">
{{else}}<p>This registers a GitHub App owned by your account with read-only access to code, metadata and email addresses, and a push webhook pointed at this control plane. Add <code>?org=NAME</code> to this address to create it on an organization instead. The App is public, so any organization or account can install it; the same App is what people sign in with. Each workspace installs it on its own organization or account.</p>
<form method="post" action="https://github.com/settings/apps/new?state={{.State}}">
{{end}}  <input type="hidden" name="manifest" value="{{.Manifest}}">
  <button type="submit">Continue on GitHub</button>
</form>`))

// ManifestPage renders the one-click creation form. org may be empty, in
// which case the App is created on the signed-in GitHub account. Where the
// App lives only decides who administers it; any organization or user can
// install it.
func ManifestPage(w http.ResponseWriter, org, state string, m Manifest) {
	b, _ := json.Marshal(m)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = manifestPage.Execute(w, map[string]string{"Org": org, "State": state, "Product": m.Product, "Manifest": string(b)})
}

// Conversion is what GitHub hands back for a manifest code.
type Conversion struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	PEM           string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	HTMLURL       string `json:"html_url"`
}

// ConvertManifest exchanges the temporary code for credentials. No auth is
// required for this call.
func (c *Client) ConvertManifest(ctx context.Context, code string) (Conversion, error) {
	var out Conversion
	err := c.do(ctx, http.MethodPost, "/app-manifests/"+code+"/conversions", "", map[string]any{}, &out)
	return out, err
}
