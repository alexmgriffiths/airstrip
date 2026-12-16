package httpserver

import (
	"errors"
	"net/http"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/domains"
)

// Custom domains: docs/API.md "Domains".

type domainRecordJSON struct {
	Type    string `json:"type"`    // always "CNAME"
	Name    string `json:"name"`    // what to create at the DNS provider
	Value   string `json:"value"`   // what it must point at
	Purpose string `json:"purpose"` // "route" (the domain itself) or "certificate" (ACM validation)
}

type domainJSON struct {
	Domain      string             `json:"domain"`
	Status      string             `json:"status"`
	Records     []domainRecordJSON `json:"records"`
	Message     string             `json:"message"`
	CreatedAt   time.Time          `json:"createdAt"`
	ActivatedAt *time.Time         `json:"activatedAt"`
}

func (s *Server) toDomain(app domain.App, d domain.AppDomain) domainJSON {
	// One record: the domain points at the app's platform address, and the
	// edge issues the certificate once it does. Nothing else to create.
	records := []domainRecordJSON{{Type: "CNAME", Name: d.Domain, Value: app.Slug + "." + s.cfg.BaseDomain, Purpose: "route"}}
	return domainJSON{Domain: d.Domain, Status: string(d.Status), Records: records, Message: d.Message, CreatedAt: d.CreatedAt, ActivatedAt: d.ActivatedAt}
}

var errDomainsNotWired = errors.New("custom domains are not available on this control plane")

func (s *Server) failDomain(w http.ResponseWriter, err error) {
	var blocked *domains.BlockedError
	switch {
	case errors.As(err, &blocked):
		writeJSON(w, http.StatusPaymentRequired, map[string]string{"error": blocked.Message, "reason": blocked.Reason})
	case errors.Is(err, domain.ErrBadDomain), errors.Is(err, domains.ErrTooMany), errors.Is(err, domains.ErrNotWeb):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domains.ErrTaken):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, domains.ErrUnavailable), errors.Is(err, errDomainsNotWired):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		s.fail(w, err)
	}
}

func (s *Server) handleListDomains(w http.ResponseWriter, r *http.Request, app domain.App) {
	if s.domains == nil {
		writeJSON(w, http.StatusOK, []domainJSON{})
		return
	}
	list, err := s.domains.List(r.Context(), app.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]domainJSON, 0, len(list))
	for _, d := range list {
		out = append(out, s.toDomain(app, d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddDomain(w http.ResponseWriter, r *http.Request, app domain.App) {
	if s.domains == nil {
		s.failDomain(w, errDomainsNotWired)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Domain string `json:"domain"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	d, err := s.domains.Add(r.Context(), u, app, b.Domain)
	if err != nil {
		s.failDomain(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.toDomain(app, d))
}

func (s *Server) handleRemoveDomain(w http.ResponseWriter, r *http.Request, app domain.App) {
	if s.domains == nil {
		s.failDomain(w, errDomainsNotWired)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := s.domains.Remove(r.Context(), u, app, r.PathValue("domain")); err != nil {
		s.failDomain(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
