package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"airstrip/api/internal/config"
	"airstrip/api/internal/ghapp"
)

// setupSSM is the slice of SSM the setup flow needs.
type setupSSM interface {
	PutSecure(ctx context.Context, name, value string, tags map[string]string) error
}

// setupHandler implements the one-click GitHub App creation. An operator
// opens /setup/github, is sent to GitHub with a manifest, and comes back
// with a code that is exchanged for the App's credentials: the app id, the
// private key, the webhook secret, and the OAuth client id and secret that
// sign-in uses. When SSM is available the credentials are written straight
// to the control plane's parameters (a restart then picks them up);
// otherwise they are shown once. Before sign-in is configured nobody can be
// an operator, so the page is open then; that is the bootstrap path.
type setupHandler struct {
	cfg config.Config
	gh  githubApp
	ssm setupSSM
	log *slog.Logger
}

const setupStateCookie = "platform_setup_state"

func (h *setupHandler) start(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: setupStateCookie, Value: state, Path: "/setup", HttpOnly: true, Secure: !h.cfg.Local, SameSite: http.SameSiteLaxMode, MaxAge: 900})
	// ?org=NAME creates the App on an organization instead of the operator's
	// own account. Where it lives only decides who administers it.
	org := r.URL.Query().Get("org")
	if !orgNameRe.MatchString(org) {
		org = ""
	}
	ghapp.ManifestPage(w, org, state, ghapp.NewManifest(h.cfg.PlatformName+"-"+h.cfg.Stage, h.cfg.ProductName, h.cfg.PublicURL))
}

var orgNameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

var setupDone = template.Must(template.New("d").Parse(`<!doctype html>
<meta charset="utf-8"><title>GitHub App created</title>
<style>body{font:16px system-ui;margin:4rem auto;max-width:40rem;padding:0 1rem}code,pre{background:#eee;padding:.2rem .4rem;border-radius:4px}pre{white-space:pre-wrap;word-break:break-all}</style>
<h1>GitHub App “{{.Name}}” created</h1>
{{if .Stored}}
<p>Its credentials were written to SSM under <code>{{.Prefix}}</code>. Restart the control plane so it picks them up. The same App signs people in; each workspace's admins install it on their own organization or account from Workspace → GitHub (<a href="{{.AppURL}}">the App's page</a>).</p>
{{else}}
<p>SSM is not available from this control plane, so store these yourself under <code>{{.Prefix}}</code>. They are shown once.</p>
<pre>GITHUB_APP_ID={{.ID}}
GITHUB_WEBHOOK_SECRET={{.Secret}}
GITHUB_CLIENT_ID={{.ClientID}}
GITHUB_CLIENT_SECRET={{.ClientSecret}}
GITHUB_APP_PRIVATE_KEY=
{{.PEM}}</pre>
<p>Then restart the control plane. Each workspace's admins install the App from Workspace → GitHub (<a href="{{.AppURL}}">the App's page</a>).</p>
{{end}}`))

func (h *setupHandler) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(setupStateCookie)
	if err != nil || c.Value == "" || c.Value != r.URL.Query().Get("state") {
		http.Error(w, "setup state mismatch; start again from /setup/github", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: setupStateCookie, Value: "", Path: "/setup", MaxAge: -1})
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}
	conv, err := h.gh.ConvertManifest(r.Context(), code)
	if err != nil {
		h.log.Error("manifest conversion failed", "err", err)
		http.Error(w, "GitHub did not accept the manifest code: "+err.Error(), http.StatusBadGateway)
		return
	}
	prefix := "/" + h.cfg.PlatformName + "/" + h.cfg.Stage + "/control-plane"
	stored := false
	if h.ssm != nil {
		tags := map[string]string{"platform": h.cfg.PlatformName, "stage": h.cfg.Stage}
		errs := []error{
			h.ssm.PutSecure(r.Context(), prefix+"/GITHUB_APP_ID", strconv.FormatInt(conv.ID, 10), tags),
			h.ssm.PutSecure(r.Context(), prefix+"/GITHUB_WEBHOOK_SECRET", conv.WebhookSecret, tags),
			h.ssm.PutSecure(r.Context(), prefix+"/GITHUB_APP_PRIVATE_KEY", conv.PEM, tags),
			h.ssm.PutSecure(r.Context(), prefix+"/GITHUB_CLIENT_ID", conv.ClientID, tags),
			h.ssm.PutSecure(r.Context(), prefix+"/GITHUB_CLIENT_SECRET", conv.ClientSecret, tags),
		}
		stored = true
		for _, e := range errs {
			if e != nil {
				h.log.Error("store github app credentials", "err", e)
				stored = false
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = setupDone.Execute(w, map[string]any{
		"Name": conv.Name, "Stored": stored, "Prefix": prefix,
		"AppURL": "https://github.com/apps/" + conv.Slug,
		"ID":     conv.ID, "Secret": conv.WebhookSecret, "PEM": conv.PEM,
		"ClientID": conv.ClientID, "ClientSecret": conv.ClientSecret,
	})
}
