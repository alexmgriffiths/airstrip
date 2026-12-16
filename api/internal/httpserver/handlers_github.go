package httpserver

// GitHub App installations: the workspace's attach flow (a signed install
// link, GitHub's setup redirect, detaching), the installation webhooks,
// and the operator view of every installation.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/store"
)

// installStateTTL is how long a workspace's install link stays valid.
const installStateTTL = time.Hour

type installationJSON struct {
	ID          int64     `json:"id"`
	Account     string    `json:"account"`
	AccountType string    `json:"accountType"`
	Repos       int       `json:"repos"`
	InstalledAt time.Time `json:"installedAt"`
	Suspended   bool      `json:"suspended"`
}

// claimableJSON is an installation nobody has attached that the person
// signed in may attach themselves, because they administer the GitHub
// account it sits on.
type claimableJSON struct {
	ID          int64     `json:"id"`
	Account     string    `json:"account"`
	AccountType string    `json:"accountType"`
	InstalledAt time.Time `json:"installedAt"`
}

// handleWorkspaceGitHub is the Workspace → GitHub page: the App, a signed
// link that installs it for this workspace, and the installations attached.
func (s *Server) handleWorkspaceGitHub(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	installs, err := s.store.ListWorkspaceInstallations(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	appSlug, installURL := "", ""
	if s.gh.Configured() {
		appSlug = s.gh.AppSlug(r.Context())
	}
	if appSlug != "" {
		// ?next= carries where to land after GitHub sends the person back,
		// so an install started from onboarding returns to onboarding.
		state := s.sessions.SignState(u.WorkspaceID+stateSep+safePath(r.URL.Query().Get("next")), installStateTTL)
		installURL = "https://github.com/apps/" + appSlug + "/installations/new?state=" + url.QueryEscape(state)
	}
	out := make([]installationJSON, 0, len(installs))
	for _, in := range installs {
		j := installationJSON{ID: in.ID, Account: in.AccountLogin, AccountType: in.AccountType, InstalledAt: in.InstalledAt, Suspended: in.Suspended}
		if !in.Suspended && s.gh.Configured() {
			if repos, err := s.gh.ListReposFor(r.Context(), in.ID); err == nil {
				j.Repos = len(repos)
			} else {
				s.log.Warn("count repositories", "installation", in.ID, "err", err)
			}
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"appSlug": appSlug, "installUrl": installURL, "installations": out,
		"claimable": s.claimable(r, u),
	})
}

// claimable is the unattached installations this person may attach to their
// workspace: the ones on their own GitHub account, and the ones on an
// organization they administer. Anything we cannot confirm is left out, so
// the list only ever offers what the claim will accept.
func (s *Server) claimable(r *http.Request, u domain.User) []claimableJSON {
	out := []claimableJSON{}
	if !s.gh.Configured() {
		return out
	}
	rows, err := s.store.ListUnattachedInstallations(r.Context())
	if err != nil {
		s.log.Warn("list unattached installations", "err", err)
		return out
	}
	for _, row := range rows {
		in, err := s.gh.GetInstallation(r.Context(), row.ID)
		if err != nil {
			s.log.Warn("fetch installation", "installation", row.ID, "err", err)
			continue
		}
		ok, err := s.gh.AdministersAccount(r.Context(), in, u.Login)
		if err != nil {
			s.log.Warn("check installation account", "installation", row.ID, "err", err)
			continue
		}
		if !ok {
			continue
		}
		out = append(out, claimableJSON{ID: in.ID, Account: in.Account.Login, AccountType: in.Account.Type, InstalledAt: in.CreatedAt})
	}
	return out
}

// handleClaimGitHub attaches an unattached installation to the caller's
// workspace, after checking again that they administer the GitHub account
// it sits on. It is how an installation that arrived without a workspace
// (installed from the App's own page, or left behind by a deleted
// workspace) is picked up without an operator; the operator route stays as
// the fallback for anything this cannot see.
func (s *Server) handleClaimGitHub(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad installation id")
		return
	}
	if !s.gh.Configured() {
		writeError(w, http.StatusServiceUnavailable, "the GitHub App is not configured on this control plane")
		return
	}
	row, err := s.store.GetInstallation(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if row.WorkspaceID != "" {
		if row.WorkspaceID == u.WorkspaceID {
			writeError(w, http.StatusConflict, "this installation is already attached to this workspace")
			return
		}
		writeError(w, http.StatusConflict, "another workspace has already claimed this installation. Uninstall the app on GitHub and install it again from this workspace.")
		return
	}
	in, err := s.gh.GetInstallation(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadGateway, "GitHub would not tell us about that installation: "+err.Error())
		return
	}
	ok, err := s.gh.AdministersAccount(r.Context(), in, u.Login)
	if err != nil {
		writeError(w, http.StatusBadGateway, "GitHub would not confirm who administers "+in.Account.Login+": "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusForbidden, "you do not administer "+in.Account.Login+" on GitHub. Ask someone who does to claim it here, or install the app from this workspace instead.")
		return
	}
	row = domain.GitHubInstallation{ID: in.ID, WorkspaceID: u.WorkspaceID, AccountLogin: in.Account.Login, AccountType: in.Account.Type,
		AccountID: in.Account.ID, InstalledAt: in.CreatedAt, Suspended: in.Suspended()}
	if err := s.store.UpsertInstallation(r.Context(), row); err != nil {
		s.fail(w, err)
		return
	}
	s.deploy.Audit(r.Context(), u, "github.claimed", nil, map[string]any{"installation": id, "account": in.Account.Login})
	writeJSON(w, http.StatusOK, installationJSON{ID: in.ID, Account: in.Account.Login, AccountType: in.Account.Type,
		InstalledAt: in.CreatedAt, Suspended: in.Suspended()})
}

// handleDetachGitHub takes an installation away from the workspace. Apps
// that deploy through it block the detach.
func (s *Server) handleDetachGitHub(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad installation id")
		return
	}
	in, err := s.store.GetInstallation(r.Context(), id)
	if err != nil || in.WorkspaceID != u.WorkspaceID {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	apps, err := s.store.ListAppsUsingInstallation(r.Context(), u.WorkspaceID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(apps) > 0 {
		names := make([]string, 0, len(apps))
		for _, a := range apps {
			names = append(names, a.Name)
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "apps in this workspace deploy through that installation; delete them or move them first",
			"apps":  names,
		})
		return
	}
	if err := s.store.SetInstallationWorkspace(r.Context(), id, ""); err != nil {
		s.fail(w, err)
		return
	}
	s.deploy.Audit(r.Context(), u, "github.detached", nil, map[string]any{"installation": id, "account": in.AccountLogin})
	w.WriteHeader(http.StatusNoContent)
}

// handleGitHubInstalled is the App's setup URL: GitHub sends the person
// here after they install (or update) the App, with the installation id
// and the state the workspace's install link carried. No session: the
// state is what proves which workspace asked. A bad or expired state still
// lands on the Workspace page; the installation webhook creates the row
// unattached and an operator can attach it.
func (s *Server) handleGitHubInstalled(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	target := s.cfg.PublicURL + "/workspace#github"
	id, _ := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	payload, ok := s.sessions.VerifyState(q.Get("state"))
	wsID, next, _ := strings.Cut(payload, stateSep)
	if p := safePath(next); p != "" {
		target = s.cfg.PublicURL + p
	}
	if !ok && id != 0 {
		// Installed from the App's own page on GitHub rather than through a
		// workspace's link: attach it to the workspace of whoever is signed
		// in, provided they may manage it. Otherwise it stays unattached and
		// an operator can assign it.
		if ws, err := s.claimingWorkspace(r); err == nil {
			wsID, ok = ws, true
		}
	}
	if !ok || id == 0 {
		s.log.Warn("github setup redirect without a valid state", "installation", id, "action", q.Get("setup_action"))
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	if _, err := s.store.GetWorkspace(r.Context(), wsID); err != nil {
		s.log.Warn("github setup redirect for an unknown workspace", "workspace", wsID, "installation", id)
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	row := domain.GitHubInstallation{ID: id, WorkspaceID: wsID}
	if s.gh.Configured() {
		if in, err := s.gh.GetInstallation(r.Context(), id); err == nil {
			row.AccountLogin, row.AccountType, row.AccountID = in.Account.Login, in.Account.Type, in.Account.ID
			row.InstalledAt, row.Suspended = in.CreatedAt, in.Suspended()
		} else {
			// The webhook fills the account details in.
			s.log.Warn("fetch installation", "installation", id, "err", err)
		}
	}
	if err := s.store.UpsertInstallation(r.Context(), row); err != nil {
		s.log.Error("record installation", "installation", id, "workspace", wsID, "err", err)
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	s.deploy.Audit(r.Context(), domain.User{WorkspaceID: wsID}, "github.installed", nil, map[string]any{"installation": id, "account": row.AccountLogin, "action": q.Get("setup_action")})
	s.log.Info("github installation attached", "installation", id, "workspace", wsID, "account", row.AccountLogin)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// onInstallation applies installation webhooks to the registry. A
// "created" the setup redirect has not claimed yet lands unattached;
// operators see those and attach them.
func (s *Server) onInstallation(ev ghapp.InstallationEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	in := ev.Installation
	log := s.log.With("event", ev.Event, "action", ev.Action, "installation", in.ID, "account", in.Account.Login)
	var err error
	switch {
	case ev.Event == "installation_repositories":
		// Repositories are listed live; nothing to store, but the account
		// details ride along, so keep the row fresh.
		err = s.store.UpsertInstallation(ctx, installationFromEvent(in))
	case ev.Action == "deleted":
		err = s.store.DeleteInstallation(ctx, in.ID)
	case ev.Action == "suspend":
		err = s.store.UpsertInstallation(ctx, installationFromEvent(in))
		if err == nil {
			err = s.store.SetInstallationSuspended(ctx, in.ID, true)
		}
	case ev.Action == "unsuspend":
		err = s.store.UpsertInstallation(ctx, installationFromEvent(in))
		if err == nil {
			err = s.store.SetInstallationSuspended(ctx, in.ID, false)
		}
	default: // created, new_permissions_accepted
		err = s.store.UpsertInstallation(ctx, installationFromEvent(in))
	}
	if err != nil {
		log.Error("installation webhook not applied", "err", err)
		return
	}
	log.Info("installation webhook applied")
}

func installationFromEvent(in ghapp.Installation) domain.GitHubInstallation {
	return domain.GitHubInstallation{
		ID: in.ID, AccountLogin: in.Account.Login, AccountType: in.Account.Type, AccountID: in.Account.ID,
		InstalledAt: in.CreatedAt, Suspended: in.Suspended(),
	}
}

// --- operators -----------------------------------------------------------------

type operatorInstallationJSON struct {
	ID            int64     `json:"id"`
	Account       string    `json:"account"`
	AccountType   string    `json:"accountType"`
	AccountID     int64     `json:"accountId"`
	InstalledAt   time.Time `json:"installedAt"`
	Suspended     bool      `json:"suspended"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
}

func toOperatorInstallation(in store.InstallationSummary) operatorInstallationJSON {
	return operatorInstallationJSON{ID: in.ID, Account: in.AccountLogin, AccountType: in.AccountType, AccountID: in.AccountID,
		InstalledAt: in.InstalledAt, Suspended: in.Suspended, WorkspaceID: in.WorkspaceID, WorkspaceName: in.WorkspaceName}
}

func (s *Server) handleOperatorInstallations(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ListInstallations(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]operatorInstallationJSON, 0, len(rows))
	for _, in := range rows {
		out = append(out, toOperatorInstallation(in))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleOperatorAttachInstallation attaches an installation to a workspace
// (or moves it), for the ones the webhook saw before any workspace claimed
// them.
func (s *Server) handleOperatorAttachInstallation(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad installation id")
		return
	}
	var b struct {
		WorkspaceID string `json:"workspaceId"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.WorkspaceID == "" {
		writeError(w, http.StatusBadRequest, "workspaceId is required")
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), b.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusNotFound, "no such workspace")
		return
	}
	in, err := s.store.GetInstallation(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.SetInstallationWorkspace(r.Context(), id, ws.ID); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: ws.ID, ActorID: actor.ID, ActorEmail: actor.Email, Action: "github.installed",
		Detail: map[string]any{"installation": id, "account": in.AccountLogin, "by": "operator"}})
	writeJSON(w, http.StatusOK, toOperatorInstallation(store.InstallationSummary{GitHubInstallation: domain.GitHubInstallation{
		ID: in.ID, WorkspaceID: ws.ID, AccountLogin: in.AccountLogin, AccountType: in.AccountType, AccountID: in.AccountID,
		InstalledAt: in.InstalledAt, Suspended: in.Suspended}, WorkspaceName: ws.Name}))
}

// claimingWorkspace is the current workspace of the signed-in person, when
// they are an owner or admin of it. It backs the setup redirect that arrives
// without a state token.
func (s *Server) claimingWorkspace(r *http.Request) (string, error) {
	sess, err := s.sessions.Read(r)
	if err != nil {
		return "", err
	}
	user, err := s.store.GetUser(r.Context(), sess.UserID)
	if err != nil {
		return "", err
	}
	wsID := sess.WorkspaceID
	if wsID == "" {
		wsID = user.CurrentWorkspaceID
	}
	if wsID == "" {
		return "", errNoWorkspace
	}
	m, err := s.store.GetMembership(r.Context(), wsID, user.ID)
	if err != nil {
		return "", err
	}
	if m.Role == domain.RoleMember {
		return "", errNoWorkspace
	}
	return wsID, nil
}

var errNoWorkspace = errors.New("no workspace to attach the installation to")

// stateSep joins the workspace id and the return path inside one signed
// state token.
const stateSep = "|"

// safePath keeps a return path that stays on this site: one leading slash,
// no scheme, no host. Anything else is dropped rather than followed.
func safePath(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "://") {
		return ""
	}
	return p
}
