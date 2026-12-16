package httpserver

// Operator routes: the platform-wide view. Users and the operator flag,
// every workspace with its counts, the whole audit trail, and the database
// guard's levers.

import (
	"net/http"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
)

type operatorUserJSON struct {
	ID        string    `json:"id"`
	Login     string    `json:"login"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl"`
	Operator  bool      `json:"operator"`
	CreatedAt time.Time `json:"createdAt"`
	LastSeen  time.Time `json:"lastSeen"`
}

func toOperatorUser(u domain.User) operatorUserJSON {
	return operatorUserJSON{ID: u.ID, Login: u.Login, Email: u.Email, Name: u.Name, AvatarURL: u.AvatarURL, Operator: u.Operator, CreatedAt: u.CreatedAt, LastSeen: u.LastSeen}
}

func (s *Server) handleOperatorUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]operatorUserJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toOperatorUser(u))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOperatorSetUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		Operator *bool `json:"operator"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.Operator == nil {
		writeError(w, http.StatusBadRequest, "operator is required")
		return
	}
	id := r.PathValue("id")
	if id == actor.ID && !*b.Operator {
		writeError(w, http.StatusBadRequest, "you cannot remove your own operator flag")
		return
	}
	if err := s.store.SetUserOperator(r.Context(), id, *b.Operator); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "user.operator", Detail: map[string]any{"user": id, "operator": *b.Operator}})
	u, err := s.store.GetUser(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOperatorUser(u))
}

type operatorWorkspaceJSON struct {
	workspaceJSON
	Members int `json:"members"`
	// BillingExempt: the workspace deploys without a card or a cap.
	BillingExempt bool `json:"billingExempt"`
	Apps          int  `json:"apps"`
}

func (s *Server) handleOperatorWorkspaces(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListWorkspaces(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]operatorWorkspaceJSON, 0, len(list))
	for _, ws := range list {
		exempt := false
		if b, err := s.store.GetWorkspaceBilling(r.Context(), ws.ID); err == nil {
			exempt = b.Exempt
		}
		out = append(out, operatorWorkspaceJSON{workspaceJSON: toWorkspace(ws.Workspace, ""), Members: ws.Members, Apps: ws.Apps, BillingExempt: exempt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOperatorAudit(w http.ResponseWriter, r *http.Request) {
	evs, err := s.store.ListAudit(r.Context(), "", "", queryInt(r, "limit"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAudit(evs))
}
