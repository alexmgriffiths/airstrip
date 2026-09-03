package httpserver

import (
	"errors"
	"net/http"

	"runway/api/internal/auth"
	"runway/api/internal/deploy"
	"runway/api/internal/domain"
)

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request, app domain.App) {
	res, err := s.deploy.Metrics(r.Context(), app, r.URL.Query().Get("range"))
	if err != nil {
		if errors.Is(err, deploy.ErrAWSUnavailable) {
			s.fail(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetNotify(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		On bool `json:"on"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.deploy.SetNotify(r.Context(), u, app, b.On)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

func (s *Server) handleAdminNotifications(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"slackConfigured": s.deploy.SlackConfigured(r.Context())})
}

func (s *Server) handleAdminSetSlack(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		WebhookURL string `json:"webhookUrl"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.deploy.SetSlackWebhook(r.Context(), u, b.WebhookURL); err != nil {
		s.failValidation(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slackConfigured": s.deploy.SlackConfigured(r.Context())})
}

func (s *Server) handleAdminTestSlack(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.deploy.TestSlack(r.Context(), u); err != nil {
		if errors.Is(err, deploy.ErrNotAttached) {
			writeError(w, http.StatusConflict, "no Slack webhook is configured")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
