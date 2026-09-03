package store

import (
	"context"
	"log/slog"
	"time"
)

// AuditSQLRetention is how long the statement text of a SQL console query
// stays in audit_log. The row itself (who, when, which app, read or write,
// row count, the statement's SHA-256) is kept; only the text, which can
// carry customer data in its literals, is dropped.
const AuditSQLRetention = 90 * 24 * time.Hour

// RedactAuditSQL removes the "sql" field from db.query / db.write events
// older than olderThan and marks them redacted. It returns how many rows it
// changed. Idempotent.
func (s *Store) RedactAuditSQL(ctx context.Context, olderThan time.Duration) (int64, error) {
	cutoff := time.Now().Add(-olderThan)
	tag, err := s.pool.Exec(ctx, `
		UPDATE audit_log
		SET detail = (detail - 'sql') || '{"sqlRedacted": true}'::jsonb
		WHERE action IN ('db.query', 'db.write')
		  AND detail ->> 'sql' IS NOT NULL
		  AND at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RunAuditRetention applies RedactAuditSQL once at start and then every
// interval until ctx is cancelled. One control plane replica runs it; the
// statement is idempotent, so a second runner would only waste a query.
func (s *Store) RunAuditRetention(ctx context.Context, log *slog.Logger, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		n, err := s.RedactAuditSQL(ctx, AuditSQLRetention)
		switch {
		case err != nil && ctx.Err() == nil:
			log.Warn("audit retention sweep failed", "err", err)
		case n > 0:
			log.Info("audit retention: redacted SQL text", "rows", n, "olderThan", AuditSQLRetention)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
