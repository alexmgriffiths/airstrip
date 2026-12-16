package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"airstrip/api/internal/domain"
)

const appDomainCols = `app_id, domain, status, certificate_arn, validation_name, validation_value, message, created_at, activated_at, tenant_id`

func scanAppDomain(row pgx.Row) (domain.AppDomain, error) {
	var d domain.AppDomain
	err := row.Scan(&d.AppID, &d.Domain, &d.Status, &d.CertificateArn, &d.ValidationName, &d.ValidationValue, &d.Message, &d.CreatedAt, &d.ActivatedAt, &d.TenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// CreateAppDomain records a custom domain as pending. ErrConflict when the
// domain is already on any app: a hostname routes to one place.
func (s *Store) CreateAppDomain(ctx context.Context, d *domain.AppDomain) error {
	if d.Status == "" {
		d.Status = domain.DomainPending
	}
	d.CreatedAt = time.Now()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_domains (app_id, domain, status, certificate_arn, validation_name, validation_value, message, created_at, tenant_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		d.AppID, d.Domain, d.Status, d.CertificateArn, d.ValidationName, d.ValidationValue, d.Message, d.CreatedAt, d.TenantID)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpdateAppDomain writes the mutable columns: status, certificate,
// validation record, message and activation time.
func (s *Store) UpdateAppDomain(ctx context.Context, d domain.AppDomain) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE app_domains SET status=$3, certificate_arn=$4, validation_name=$5, validation_value=$6, message=$7, activated_at=$8, tenant_id=$9
		WHERE app_id=$1 AND domain=$2`,
		d.AppID, d.Domain, d.Status, d.CertificateArn, d.ValidationName, d.ValidationValue, d.Message, d.ActivatedAt, d.TenantID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAppDomain(ctx context.Context, appID, name string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM app_domains WHERE app_id=$1 AND domain=$2`, appID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetAppDomain(ctx context.Context, appID, name string) (domain.AppDomain, error) {
	return scanAppDomain(s.pool.QueryRow(ctx, `SELECT `+appDomainCols+` FROM app_domains WHERE app_id=$1 AND domain=$2`, appID, name))
}

// ListAppDomains returns an app's custom domains, oldest first.
func (s *Store) ListAppDomains(ctx context.Context, appID string) ([]domain.AppDomain, error) {
	return s.queryAppDomains(ctx, `SELECT `+appDomainCols+` FROM app_domains WHERE app_id=$1 ORDER BY created_at, domain`, appID)
}

// ListAppDomainsInProgress returns every domain still on its way to
// active (pending or issuing), across all apps; what the watcher works on.
func (s *Store) ListAppDomainsInProgress(ctx context.Context) ([]domain.AppDomain, error) {
	return s.queryAppDomains(ctx, `SELECT `+appDomainCols+` FROM app_domains WHERE status IN ('pending', 'issuing') ORDER BY created_at, domain`)
}

// ActiveAppDomains returns the hostnames that are attached and should be
// routed to the app, sorted.
func (s *Store) ActiveAppDomains(ctx context.Context, appID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT domain FROM app_domains WHERE app_id=$1 AND status='active' ORDER BY domain`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) queryAppDomains(ctx context.Context, q string, args ...any) ([]domain.AppDomain, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.AppDomain
	for rows.Next() {
		d, err := scanAppDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
