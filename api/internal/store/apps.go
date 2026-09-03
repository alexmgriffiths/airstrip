package store

import (
	"context"
	"fmt"

	"runway/api/internal/domain"
)

const appCols = `a.id, a.name, a.owner_id, u.email, a.repo_id, a.repo_full_name, a.installation_id, a.default_branch,
	a.framework, a.builder, a.build_command, a.start_command, a.output_dir, a.port, a.health_path, a.root_dir,
	a.cpu, a.memory_mb, a.replicas, a.rule_priority, a.has_database, a.has_cache, a.require_auth, a.has_storage, a.storage_retention_days, a.notify, a.status, a.created_at, a.updated_at,
	a.kind, j.schedule, j.schedule_expr, j.schedule_text, j.timeout_minutes, j.enabled, a.config_managed, a.icon_type, a.pending_sha, a.pending_message`

// A job app's schedule is its "run" job; joined here so every app read carries it.
const appFrom = ` FROM apps a JOIN users u ON u.id = a.owner_id LEFT JOIN cron_jobs j ON j.app_id = a.id AND j.name = '` + domain.JobAppRunName + `' `

func scanApp(row interface{ Scan(...any) error }) (domain.App, error) {
	var a domain.App
	var schedule, scheduleExpr, scheduleText *string
	var timeout *int
	var enabled *bool
	err := row.Scan(&a.ID, &a.Name, &a.OwnerID, &a.OwnerEmail, &a.RepoID, &a.RepoFullName, &a.InstallationID, &a.DefaultBranch,
		&a.Framework, &a.Builder, &a.BuildCommand, &a.StartCommand, &a.OutputDir, &a.Port, &a.HealthPath, &a.RootDir,
		&a.CPU, &a.MemoryMB, &a.Replicas, &a.RulePriority, &a.HasDatabase, &a.HasCache, &a.RequireAuth, &a.HasStorage, &a.StorageRetentionDays, &a.Notify, &a.Status, &a.CreatedAt, &a.UpdatedAt,
		&a.Kind, &schedule, &scheduleExpr, &scheduleText, &timeout, &enabled, &a.ConfigManaged, &a.IconType, &a.PendingSHA, &a.PendingMessage)
	if err == nil && schedule != nil {
		a.Job = &domain.JobSchedule{Schedule: *schedule, ScheduleExpr: deref(scheduleExpr), ScheduleText: deref(scheduleText), TimeoutMinutes: derefInt(timeout), Enabled: enabled != nil && *enabled}
	}
	return a, wrapNotFound(err)
}

// CreateApp inserts the app and allocates its listener rule priority in the
// same transaction so two concurrent creations cannot collide.
func (s *Store) CreateApp(ctx context.Context, a *domain.App) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := tx.QueryRow(ctx, `SELECT coalesce(max(rule_priority), $1 - 1) + 1 FROM apps`, domain.FirstRulePriority).Scan(&a.RulePriority); err != nil {
		return err
	}
	if a.ID == "" {
		a.ID = NewID()
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO apps (id, name, owner_id, repo_id, repo_full_name, installation_id, default_branch,
			framework, builder, build_command, start_command, output_dir, port, health_path, root_dir,
			cpu, memory_mb, replicas, rule_priority, has_database, status, require_auth, kind)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
		a.ID, a.Name, a.OwnerID, a.RepoID, a.RepoFullName, a.InstallationID, a.DefaultBranch,
		a.Framework, a.Builder, a.BuildCommand, a.StartCommand, a.OutputDir, a.Port, a.HealthPath, a.RootDir,
		a.CPU, a.MemoryMB, a.Replicas, a.RulePriority, a.HasDatabase, a.Status, a.RequireAuth, a.Kind)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: an app with that name or repository already exists", ErrConflict)
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	created, err := s.GetAppByID(ctx, a.ID)
	if err != nil {
		return err
	}
	*a = created
	return nil
}

func (s *Store) GetAppByID(ctx context.Context, id string) (domain.App, error) {
	return scanApp(s.pool.QueryRow(ctx, `SELECT `+appCols+appFrom+`WHERE a.id = $1`, id))
}

func (s *Store) GetAppByName(ctx context.Context, name string) (domain.App, error) {
	return scanApp(s.pool.QueryRow(ctx, `SELECT `+appCols+appFrom+`WHERE a.name = $1`, name))
}

func (s *Store) GetAppByRepoID(ctx context.Context, repoID int64) (domain.App, error) {
	return scanApp(s.pool.QueryRow(ctx, `SELECT `+appCols+appFrom+`WHERE a.repo_id = $1`, repoID))
}

// ListApps returns every app when ownerID is empty, otherwise only that
// owner's apps. Newest first.
func (s *Store) ListApps(ctx context.Context, ownerID string) ([]domain.App, error) {
	q := `SELECT ` + appCols + appFrom
	args := []any{}
	if ownerID != "" {
		q += `WHERE a.owner_id = $1 `
		args = append(args, ownerID)
	}
	q += `ORDER BY a.created_at DESC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAppsByStatus is used by the worker to find apps mid-deletion.
func (s *Store) ListAppsByStatus(ctx context.Context, status domain.AppStatus) ([]domain.App, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+appCols+appFrom+`WHERE a.status = $1 ORDER BY a.updated_at`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpdateAppSettings persists the user-editable build and runtime fields.
func (s *Store) UpdateAppSettings(ctx context.Context, a domain.App) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE apps SET framework=$2, builder=$3, build_command=$4, start_command=$5, output_dir=$6, port=$7,
			health_path=$8, root_dir=$9, cpu=$10, memory_mb=$11, replicas=$12, require_auth=$13, updated_at=now()
		WHERE id = $1`,
		a.ID, a.Framework, a.Builder, a.BuildCommand, a.StartCommand, a.OutputDir, a.Port,
		a.HealthPath, a.RootDir, a.CPU, a.MemoryMB, a.Replicas, a.RequireAuth)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateAppRepo(ctx context.Context, id, fullName, defaultBranch string) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET repo_full_name=$2, default_branch=$3, updated_at=now() WHERE id=$1`, id, fullName, defaultBranch)
	return err
}

func (s *Store) SetAppStatus(ctx context.Context, id string, status domain.AppStatus) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET status=$2, updated_at=now() WHERE id=$1`, id, status)
	return err
}

func (s *Store) SetAppHasDatabase(ctx context.Context, id string, has bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET has_database=$2, updated_at=now() WHERE id=$1`, id, has)
	return err
}

func (s *Store) SetAppStorage(ctx context.Context, id string, has bool, retentionDays int) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET has_storage=$2, storage_retention_days=$3, updated_at=now() WHERE id=$1`, id, has, retentionDays)
	return err
}

func (s *Store) SetAppNotify(ctx context.Context, id string, on bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET notify=$2, updated_at=now() WHERE id=$1`, id, on)
	return err
}

func (s *Store) SetAppHasCache(ctx context.Context, id string, has bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET has_cache=$2, updated_at=now() WHERE id=$1`, id, has)
	return err
}

func (s *Store) DeleteApp(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM apps WHERE id=$1`, id)
	return err
}

func deref(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// SetAppConfigManaged records which settings the repo's runway.json owns.
func (s *Store) SetAppConfigManaged(ctx context.Context, id string, keys []string) error {
	if keys == nil {
		keys = []string{}
	}
	_, err := s.pool.Exec(ctx, `UPDATE apps SET config_managed=$2 WHERE id=$1`, id, keys)
	return err
}

// SetPendingPush remembers (or with "" clears) a push that must deploy once
// the current rollout ends.
func (s *Store) SetPendingPush(ctx context.Context, id, sha, message string) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET pending_sha=$2, pending_message=$3 WHERE id=$1`, id, sha, message)
	return err
}

// SetAppIcon stores the repo's icon (empty data clears it).
func (s *Store) SetAppIcon(ctx context.Context, id string, data []byte, contentType string) error {
	if len(data) == 0 {
		_, err := s.pool.Exec(ctx, `UPDATE apps SET icon=NULL, icon_type='' WHERE id=$1`, id)
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE apps SET icon=$2, icon_type=$3 WHERE id=$1`, id, data, contentType)
	return err
}

// GetAppIcon returns the icon bytes and type; ErrNotFound when there is none.
func (s *Store) GetAppIcon(ctx context.Context, id string) ([]byte, string, error) {
	var data []byte
	var ctype string
	err := s.pool.QueryRow(ctx, `SELECT icon, icon_type FROM apps WHERE id=$1 AND icon IS NOT NULL`, id).Scan(&data, &ctype)
	if err != nil {
		return nil, "", wrapNotFound(err)
	}
	return data, ctype, nil
}
