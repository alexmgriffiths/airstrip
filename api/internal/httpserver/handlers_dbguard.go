package httpserver

// The database guard as the API sees it: the per-app block on App, the
// admin overview of the shared instance, and the three levers.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/dbguard"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/provision"
)

type databaseLimitsJSON struct {
	Connections      int    `json:"connections"`
	StorageGB        int    `json:"storageGb"`
	StatementTimeout string `json:"statementTimeout"`
	IdleTransaction  string `json:"idleTransaction"`
	LockTimeout      string `json:"lockTimeout"`
	WorkMem          string `json:"workMem"`
	TempDisk         string `json:"tempDisk"`
}

type databaseJSON struct {
	Limits     databaseLimitsJSON `json:"limits"`
	State      string             `json:"state"`
	ReadOnly   bool               `json:"readOnly"`
	Until      *time.Time         `json:"until"`
	Reason     string             `json:"reason"`
	SizeBytes  int64              `json:"sizeBytes"`
	MeasuredAt *time.Time         `json:"measuredAt"`
}

// limitsFor is what one app's database comes with: the tier's connection
// cap and storage on top of the platform's session defaults.
func (s *Server) limitsFor(tier domain.AppTier) provision.Limits {
	if s.guard != nil {
		return s.guard.LimitsFor(tier)
	}
	return provision.LimitsFor(tier)
}

// limits is the standard tier's, for the operator's instance-wide view.
func (s *Server) limits() provision.Limits { return s.limitsFor(domain.TierStandard) }

func toLimits(l provision.Limits) databaseLimitsJSON {
	return databaseLimitsJSON{
		Connections: l.Connections, StorageGB: l.StorageGB, StatementTimeout: l.StatementTimeout,
		IdleTransaction: l.IdleInTransaction, LockTimeout: l.LockTimeout, WorkMem: l.WorkMem, TempDisk: l.TempFileLimit,
	}
}

func (s *Server) toDatabase(a domain.App) *databaseJSON {
	l := s.limitsFor(a.Tier)
	state := a.DBState
	if state == "" {
		state = domain.DBStateOK
	}
	reason := a.DBStateReason
	if reason == "" && a.DBReadOnly {
		reason = dbguard.ReadOnlyReason(a.DBSizeBytes, l.StorageGB)
	}
	return &databaseJSON{
		Limits: toLimits(l), State: string(state), ReadOnly: a.DBReadOnly, Until: a.DBStateUntil,
		Reason: reason, SizeBytes: a.DBSizeBytes, MeasuredAt: a.DBMeasuredAt,
	}
}

// --- operator ----------------------------------------------------------------

type adminDatabaseJSON struct {
	Enabled  bool                   `json:"enabled"`
	Instance adminInstanceJSON      `json:"instance"`
	Apps     []adminDatabaseAppJSON `json:"apps"`
	Limits   databaseLimitsJSON     `json:"limits"`
}

type adminInstanceJSON struct {
	MaxConnections int        `json:"maxConnections"`
	Connections    int        `json:"connections"`
	CPUPercent     *float64   `json:"cpuPercent"`
	StorageBytes   int64      `json:"storageBytes"`
	AllocatedBytes *int64     `json:"allocatedBytes"`
	SampledAt      *time.Time `json:"sampledAt"`
}

type adminDatabaseAppJSON struct {
	Name         string     `json:"name"`
	Slug         string     `json:"slug"`
	WorkspaceID  string     `json:"workspaceId"`
	OwnerEmail   string     `json:"ownerEmail"`
	Backends     int        `json:"backends"`
	Limit        int        `json:"limit"`
	ActiveShare  float64    `json:"activeShare"`
	SizeBytes    int64      `json:"sizeBytes"`
	State        string     `json:"state"`
	ReadOnly     bool       `json:"readOnly"`
	Until        *time.Time `json:"until"`
	Incidents24h int        `json:"incidents24h"`
}

func (s *Server) handleOperatorDatabase(w http.ResponseWriter, r *http.Request) {
	out := adminDatabaseJSON{Apps: []adminDatabaseAppJSON{}, Limits: toLimits(s.limits())}
	if s.guard == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	snap := s.guard.Snapshot()
	out.Enabled = true
	out.Instance = adminInstanceJSON{MaxConnections: snap.MaxConnections, Connections: snap.Backends, StorageBytes: snap.TotalSizeBytes}
	if !snap.SampledAt.IsZero() {
		at := snap.SampledAt
		out.Instance.SampledAt = &at
	}
	for _, a := range snap.Apps {
		state := a.State
		if state == "" {
			state = domain.DBStateOK
		}
		out.Apps = append(out.Apps, adminDatabaseAppJSON{
			Name: a.Name, Slug: a.Slug, WorkspaceID: a.WorkspaceID, OwnerEmail: a.OwnerEmail, Backends: a.Backends, Limit: a.Limit, ActiveShare: a.ActiveShare,
			SizeBytes: a.SizeBytes, State: string(state), ReadOnly: a.ReadOnly, Until: a.Until, Incidents24h: a.Incidents24h,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleOperatorDatabaseAction is lift, cooldown or suspend on one app's
// database, addressed by slug since operators work across workspaces.
func (s *Server) handleOperatorDatabaseAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := auth.UserFrom(r.Context())
		app, err := s.store.GetAppBySlug(r.Context(), r.PathValue("slug"))
		if err != nil {
			s.fail(w, err)
			return
		}
		if !app.HasDatabase {
			writeError(w, http.StatusConflict, "this app has no database")
			return
		}
		if s.guard == nil {
			writeError(w, http.StatusServiceUnavailable, "the database guard is not running on this control plane")
			return
		}
		switch action {
		case "lift":
			err = s.guard.Lift(r.Context(), actor, app)
		case "cooldown":
			err = s.guard.Cooldown(r.Context(), actor, app)
		case "suspend":
			err = s.guard.Suspend(r.Context(), actor, app)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- self-serve recovery -----------------------------------------------------

// handleResumeDatabase lifts a cooldown or a suspension on the workspace's
// own say-so. Once every 24 hours per app: a second attempt inside the
// window is a 429 that says when the next one is allowed.
func (s *Server) handleResumeDatabase(w http.ResponseWriter, r *http.Request, app domain.App) {
	actor, _ := auth.UserFrom(r.Context())
	if !app.HasDatabase {
		writeError(w, http.StatusConflict, "this app has no database")
		return
	}
	if s.guard == nil {
		writeError(w, http.StatusServiceUnavailable, "the database guard is not running on this control plane")
		return
	}
	err := s.guard.Resume(r.Context(), actor, app)
	var soon *dbguard.TooSoonError
	switch {
	case errors.As(err, &soon):
		w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(soon.RetryAt).Seconds()), 1)))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":   soon.Error(),
			"retryAt": soon.RetryAt.UTC(),
		})
		return
	case errors.Is(err, dbguard.ErrNotHeld):
		writeError(w, http.StatusConflict, "the database is running normally; there is nothing to resume")
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	updated, err := s.store.GetAppByID(r.Context(), app.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toDatabase(updated))
}
