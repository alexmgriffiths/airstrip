package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/egress"
)

// handleEgress answers the Egress tab: what the app's tasks looked up and
// connected to in the window. Admin only (enforced in the route table): this
// is moderation evidence, and the people deploying apps must not see it.
// Two Logs Insights queries, so it can take a few seconds; the browser
// shows the previous result meanwhile.
func (s *Server) handleEgress(w http.ResponseWriter, r *http.Request, app domain.App) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	rep, err := s.egress.Report(ctx, app, r.URL.Query().Get("range"))
	if err != nil {
		if errors.Is(err, egress.ErrUnavailable) {
			s.fail(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
