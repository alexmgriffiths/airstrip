package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"

	"runway/api/internal/config"
	"runway/api/internal/ghapp"
)

// setupSSM is the slice of SSM the setup flow needs.
type setupSSM interface {
	PutSecure(ctx context.Context, name, value string, tags map[string]string) error
}

// setupHandler implements the one-click GitHub App creation. An admin opens
// /setup/github, is sent to GitHub with a manifest, and comes back with a
// code that is exchanged for the app's credentials. When SSM is available
// the credentials are written straight to the control plane's parameters
// (a restart then picks them up); otherwise they are shown once.
type setupHandler struct {
	cfg config.Config
	gh  *ghapp.Client
	ssm setupSSM
	log *slog.Logger
}

const setupStateCookie = "runway_setup_state"

func (h *setupHandler) start(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: setupStateCookie, Value: state, Path: "/setup", HttpOnly: true, Secure: !h.cfg.Local, SameSite: http.SameSiteLaxMode, MaxAge: 900})
	ghapp.ManifestPage(w, h.cfg.GitHubOrg, state, ghapp.NewManifest(h.cfg.PlatformName+"-"+h.cfg.Stage, h.cfg.PublicURL))
}

var setupDone = template.Must(template.New("d").Parse(`<!doctype html>
<meta charset="utf-8"><title>GitHub App created</title>
<style>body{font:16px system-ui;margin:4rem auto;max-width:40rem;padding:0 1rem}code,pre{background:#eee;padding:.2rem .4rem;border-radius:4px}pre{white-space:pre-wrap;word-break:break-all}</style>
<h1>GitHub App “{{.Name}}” created</h1>
{{if .Stored}}
<p>Its credentials were written to SSM under <code>{{.Prefix}}</code>. Restart the control plane so it picks them up, then <a href="{{.InstallURL}}">install the app on the {{.Org}} organization</a>.</p>
{{else}}
<p>SSM is not available from this control plane, so store these yourself under <code>{{.Prefix}}</code>. They are shown once.</p>
<pre>GITHUB_APP_ID={{.ID}}
GITHUB_WEBHOOK_SECRET={{.Secret}}
GITHUB_APP_PRIVATE_KEY=
{{.PEM}}</pre>
<p>Then <a href="{{.InstallURL}}">install the app on the {{.Org}} organization</a>.</p>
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
		"Name": conv.Name, "Stored": stored, "Prefix": prefix, "Org": h.cfg.GitHubOrg,
		"InstallURL": "https://github.com/apps/" + conv.Slug + "/installations/new",
		"ID":         conv.ID, "Secret": conv.WebhookSecret, "PEM": conv.PEM,
	})
}
