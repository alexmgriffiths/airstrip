package httpserver

// Workspaces: who the caller is, which workspaces they belong to, the
// members and invitations of the one they are acting in, and its settings
// (notifications and the audit trail live in their own files).

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/features"
	"airstrip/api/internal/store"
)

type workspaceJSON struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Role      string    `json:"role,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// What the security scan does with each class of finding for this
	// workspace's apps: "warn" reports them on the deployment, "block"
	// stops the deployment.
	ScanVulnerabilities string `json:"scanVulnerabilities"`
	ScanSecrets         string `json:"scanSecrets"`
}

func toWorkspace(w domain.Workspace, role domain.WorkspaceRole) workspaceJSON {
	return workspaceJSON{
		ID: w.ID, Slug: w.Slug, Name: w.Name, Role: string(role), CreatedAt: w.CreatedAt,
		ScanVulnerabilities: string(w.ScanPolicyFor(domain.ScanVulnerabilities)),
		ScanSecrets:         string(w.ScanPolicyFor(domain.ScanSecrets)),
	}
}

type meJSON struct {
	ID        string         `json:"id"`
	Login     string         `json:"login"`
	Email     string         `json:"email"`
	Name      string         `json:"name"`
	AvatarURL string         `json:"avatarUrl"`
	Operator  bool           `json:"operator"`
	Workspace *workspaceJSON `json:"workspace"`
	// Features is every feature flag evaluated for this user and workspace.
	Features map[string]bool `json:"features"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	out := meJSON{ID: u.ID, Login: u.Login, Email: u.Email, Name: u.Name, AvatarURL: u.AvatarURL, Operator: u.Operator}
	out.Features = features.Snapshot(r.Context(), features.Context{WorkspaceID: u.WorkspaceID, UserID: u.ID})
	if u.WorkspaceID != "" {
		if ws, err := s.store.GetWorkspace(r.Context(), u.WorkspaceID); err == nil {
			j := toWorkspace(ws, u.Role)
			out.Workspace = &j
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := s.store.ListWorkspacesForUser(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]workspaceJSON, 0, len(list))
	for _, ws := range list {
		out = append(out, toWorkspace(ws.Workspace, ws.Role))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleCreateWorkspace makes a workspace with the caller as owner and
// switches them into it.
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(b.Name)
	if err := domain.ValidWorkspaceName(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ws := domain.Workspace{Slug: domain.WorkspaceSlug(name), Name: name}
	if err := s.store.CreateWorkspace(r.Context(), &ws, u.ID); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: ws.ID, ActorID: u.ID, ActorEmail: u.Email, Action: "workspace.create", Detail: map[string]any{"name": ws.Name, "slug": ws.Slug}})
	s.sessions.Issue(w, auth.Session{UserID: u.ID, WorkspaceID: ws.ID})
	writeJSON(w, http.StatusCreated, toWorkspace(ws, domain.RoleOwner))
}

// handleSwitchWorkspace changes the workspace the session acts in.
func (s *Server) handleSwitchWorkspace(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		ID string `json:"id"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := s.store.GetMembership(r.Context(), b.ID, u.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, "you are not a member of that workspace")
		return
	}
	if err := s.store.SetCurrentWorkspace(r.Context(), u.ID, b.ID); err != nil {
		s.fail(w, err)
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), b.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.sessions.Issue(w, auth.Session{UserID: u.ID, WorkspaceID: ws.ID})
	writeJSON(w, http.StatusOK, toWorkspace(ws, m.Role))
}

// handlePatchWorkspace changes the current workspace's settings: its name,
// and what the security scan does with each class of finding. Any subset;
// each change is audited on its own.
func (s *Server) handlePatchWorkspace(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Name                *string `json:"name"`
		ScanVulnerabilities *string `json:"scanVulnerabilities"`
		ScanSecrets         *string `json:"scanSecrets"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if b.Name != nil {
		name := strings.TrimSpace(*b.Name)
		if err := domain.ValidWorkspaceName(name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.store.RenameWorkspace(r.Context(), u.WorkspaceID, name); err != nil {
			s.fail(w, err)
			return
		}
		s.deploy.Audit(r.Context(), u, "workspace.rename", nil, map[string]any{"name": name})
	}
	if b.ScanVulnerabilities != nil || b.ScanSecrets != nil {
		vulns := ws.ScanPolicyFor(domain.ScanVulnerabilities)
		secrets := ws.ScanPolicyFor(domain.ScanSecrets)
		if b.ScanVulnerabilities != nil {
			vulns = domain.ScanPolicy(*b.ScanVulnerabilities)
		}
		if b.ScanSecrets != nil {
			secrets = domain.ScanPolicy(*b.ScanSecrets)
		}
		if !vulns.Valid() || !secrets.Valid() {
			writeError(w, http.StatusBadRequest, "scanVulnerabilities and scanSecrets must be warn or block")
			return
		}
		if err := s.store.SetWorkspaceScanPolicy(r.Context(), u.WorkspaceID, vulns, secrets); err != nil {
			s.fail(w, err)
			return
		}
		s.deploy.Audit(r.Context(), u, "workspace.scan_policy", nil, map[string]any{"vulnerabilities": vulns, "secrets": secrets})
	}
	ws, err = s.store.GetWorkspace(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toWorkspace(ws, u.Role))
}

// --- members -----------------------------------------------------------------

type memberJSON struct {
	UserID    string    `json:"userId"`
	Login     string    `json:"login"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl"`
	Role      string    `json:"role"`
	JoinedAt  time.Time `json:"joinedAt"`
}

func toMember(m domain.Member) memberJSON {
	return memberJSON{UserID: m.UserID, Login: m.Login, Email: m.Email, Name: m.Name, AvatarURL: m.AvatarURL, Role: string(m.Role), JoinedAt: m.JoinedAt}
}

func (s *Server) writeMembers(w http.ResponseWriter, r *http.Request, workspaceID string) {
	members, err := s.store.ListMembers(r.Context(), workspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]memberJSON, 0, len(members))
	for _, m := range members {
		out = append(out, toMember(m))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	s.writeMembers(w, r, u.WorkspaceID)
}

// handleSetMemberRole changes a member's role. Only an owner can grant or
// take away ownership, and the last owner cannot be demoted.
func (s *Server) handleSetMemberRole(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Role string `json:"role"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	role := domain.WorkspaceRole(b.Role)
	if !role.Valid() {
		writeError(w, http.StatusBadRequest, "role must be owner, admin or member")
		return
	}
	target := r.PathValue("userId")
	cur, err := s.store.GetMembership(r.Context(), u.WorkspaceID, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	if (role == domain.RoleOwner || cur.Role == domain.RoleOwner) && !u.IsOwner() {
		writeError(w, http.StatusForbidden, "only an owner can change who owns the workspace")
		return
	}
	if cur.Role == domain.RoleOwner && role != domain.RoleOwner {
		if n, err := s.store.CountOwners(r.Context(), u.WorkspaceID); err != nil {
			s.fail(w, err)
			return
		} else if n <= 1 {
			writeError(w, http.StatusConflict, "a workspace needs at least one owner; make someone else an owner first")
			return
		}
	}
	if err := s.store.SetMemberRole(r.Context(), u.WorkspaceID, target, role); err != nil {
		s.fail(w, err)
		return
	}
	s.deploy.Audit(r.Context(), u, "member.role", nil, map[string]any{"user": target, "role": role})
	s.writeMembers(w, r, u.WorkspaceID)
}

// handleRemoveMember takes someone out of the workspace. Owners only; a
// member may leave on their own through the same route with their own id.
// The last owner may leave too: the longest-standing admin (else the
// longest-standing member) becomes owner in their place. Only the last
// person in a workspace is refused — an empty workspace is deleted, not
// left behind.
func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	target := r.PathValue("userId")
	if target != u.ID && !u.IsOwner() {
		writeError(w, http.StatusForbidden, "only an owner can remove members")
		return
	}
	cur, err := s.store.GetMembership(r.Context(), u.WorkspaceID, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	if cur.Role == domain.RoleOwner {
		n, err := s.store.CountOwners(r.Context(), u.WorkspaceID)
		if err != nil {
			s.fail(w, err)
			return
		}
		members, err := s.store.CountMembers(r.Context(), u.WorkspaceID)
		if err != nil {
			s.fail(w, err)
			return
		}
		if n <= 1 && members <= 1 {
			writeError(w, http.StatusConflict, "this is the only person in the workspace; delete the workspace instead")
			return
		}
	}
	promoted, err := s.store.RemoveMember(r.Context(), u.WorkspaceID, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	action := "member.remove"
	if target == u.ID {
		action = "member.leave"
	}
	s.deploy.Audit(r.Context(), u, action, nil, map[string]any{"user": target})
	s.auditPromotion(r, u, promoted)
	if target == u.ID {
		// The session's workspace is gone; the next request picks another.
		s.sessions.Issue(w, auth.Session{UserID: u.ID})
	}
	w.WriteHeader(http.StatusNoContent)
}

// auditPromotion records a workspace whose last owner left and who took it
// over, so the change of hands is in the workspace's own trail.
func (s *Server) auditPromotion(r *http.Request, actor domain.User, p store.OwnerPromotion) {
	if p.UserID == "" {
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: p.WorkspaceID, ActorID: actor.ID, ActorEmail: actor.Email,
		Action: "workspace.owner_promoted", Detail: map[string]any{"user": p.UserID, "from": string(p.FromRole)}})
}

// handleDeleteWorkspace closes a workspace down. Owners only, and only once
// its apps are gone: everything else that belongs to it (members, invites,
// the GitHub App installations it attached, its billing row and metered
// usage) goes with it. The caller lands in another of their workspaces, or
// in none.
func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if !u.IsOwner() {
		writeError(w, http.StatusForbidden, "only an owner can delete the workspace")
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Audited before the row goes, so the trail names the workspace.
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: ws.ID, ActorID: u.ID, ActorEmail: u.Email,
		Action: "workspace.deleted", Detail: map[string]any{"name": ws.Name, "slug": ws.Slug}})
	if err := s.store.DeleteWorkspace(r.Context(), u.WorkspaceID); err != nil {
		if errors.Is(err, store.ErrOutstandingBilling) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, store.ErrHasApps) {
			writeError(w, http.StatusConflict, "this workspace still has apps. Delete its apps first, then delete the workspace.")
			return
		}
		s.fail(w, err)
		return
	}
	// Whichever workspace the user is left with, if any.
	next := ""
	if list, err := s.store.ListWorkspacesForUser(r.Context(), u.ID); err == nil && len(list) > 0 {
		next = list[0].ID
		_ = s.store.SetCurrentWorkspace(r.Context(), u.ID, next)
	}
	s.sessions.Issue(w, auth.Session{UserID: u.ID, WorkspaceID: next})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": ws.Name, "workspaceId": next})
}

// handleCloseAccount deletes the signed-in user. It refuses while they are
// the only owner of a workspace that has apps and nobody else in it: those
// apps outlive the account, so they are handed on or deleted first.
// Workspaces that were theirs alone and empty go with the account; a
// workspace they were the last owner of gets a new owner.
func (s *Server) handleCloseAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	res, err := s.store.DeleteUser(r.Context(), u.ID)
	if errors.Is(err, store.ErrOutstandingBilling) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	var sole *store.ErrSoleOwner
	if errors.As(err, &sole) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":      "you are the only owner of " + plural(len(sole.Workspaces), "a workspace", "workspaces") + " with apps in " + plural(len(sole.Workspaces), "it", "them") + ". Transfer ownership or delete these workspaces first.",
			"workspaces": sole.Workspaces,
		})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, p := range res.Promotions {
		s.auditPromotion(r, u, p)
	}
	// The user row is gone, so this row is platform-level: it is the record
	// that the account closed.
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: u.ID, ActorEmail: u.Email, Action: "user.deleted",
		Detail: map[string]any{"login": u.Login, "workspacesDeleted": res.DeletedWorkspaces}})
	s.sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// --- invites -----------------------------------------------------------------

type inviteJSON struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	InvitedBy string    `json:"invitedBy"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	URL       string    `json:"url,omitempty"` // only at creation
}

func toInvite(i domain.Invite) inviteJSON {
	return inviteJSON{ID: i.ID, Email: i.Email, Role: string(i.Role), InvitedBy: i.InvitedBy, CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt}
}

func (s *Server) handleListInvites(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	invites, err := s.store.ListInvites(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]inviteJSON, 0, len(invites))
	for _, i := range invites {
		out = append(out, toInvite(i))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleCreateInvite mints a one-time link. The token is returned once, in
// url; only its hash is kept.
func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	email := strings.ToLower(strings.TrimSpace(b.Email))
	if err := domain.ValidEmail(email); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	role := domain.WorkspaceRole(b.Role)
	if role == "" {
		role = domain.RoleMember
	}
	if !role.Valid() {
		writeError(w, http.StatusBadRequest, "role must be owner, admin or member")
		return
	}
	if role == domain.RoleOwner && !u.IsOwner() {
		writeError(w, http.StatusForbidden, "only an owner can invite another owner")
		return
	}
	token, hash := store.NewInviteToken()
	inv := domain.Invite{WorkspaceID: u.WorkspaceID, Email: email, Role: role, InvitedBy: u.Email}
	if err := s.store.CreateInvite(r.Context(), &inv, hash); err != nil {
		s.fail(w, err)
		return
	}
	s.deploy.Audit(r.Context(), u, "invite.create", nil, map[string]any{"email": email, "role": role})
	out := toInvite(inv)
	out.URL = s.cfg.PublicURL + "/invite/" + token
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleDeleteInvite(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("id")
	if err := s.store.DeleteInvite(r.Context(), u.WorkspaceID, id); err != nil {
		s.fail(w, err)
		return
	}
	s.deploy.Audit(r.Context(), u, "invite.revoke", nil, map[string]any{"invite": id})
	w.WriteHeader(http.StatusNoContent)
}

// handleGetInvite is what the invite page shows before sign-in: which
// workspace, which address, which role. No auth; the token is the secret.
func (s *Server) handleGetInvite(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.GetInviteByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if inv.AcceptedAt != nil || inv.Expired(time.Now()) {
		writeError(w, http.StatusGone, store.ErrInviteUsed.Error())
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), inv.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": toWorkspace(ws, ""),
		"email":     inv.Email,
		"role":      inv.Role,
		"invitedBy": inv.InvitedBy,
		"expiresAt": inv.ExpiresAt,
	})
}

// handleAcceptInvite joins the signed-in user to the workspace, provided
// their email matches the invitation, and switches them into it.
func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	inv, err := s.store.GetInviteByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !strings.EqualFold(inv.Email, u.Email) {
		writeError(w, http.StatusForbidden, "this invitation was sent to "+inv.Email+"; sign in with the GitHub account that has that address")
		return
	}
	m, err := s.store.AcceptInvite(r.Context(), inv.ID, u.ID)
	if errors.Is(err, store.ErrInviteUsed) {
		writeError(w, http.StatusGone, err.Error())
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), inv.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: ws.ID, ActorID: u.ID, ActorEmail: u.Email, Action: "invite.accept", Detail: map[string]any{"invite": inv.ID, "role": m.Role, "invitedBy": inv.InvitedBy}})
	s.sessions.Issue(w, auth.Session{UserID: u.ID, WorkspaceID: ws.ID})
	writeJSON(w, http.StatusOK, toWorkspace(ws, m.Role))
}

// --- workspace audit ---------------------------------------------------------

func (s *Server) handleWorkspaceAudit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	limit := queryInt(r, "limit")
	evs, err := s.store.ListAudit(r.Context(), u.WorkspaceID, "", limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAudit(evs))
}
