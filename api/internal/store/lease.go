package store

import (
	"context"
	"time"
)

// WithWorkerLock holds a session advisory lock on a dedicated connection.
// PostgreSQL releases ownership if this process/connection dies. The callback
// is cancelled on loss of the lease, rather than continuing AWS operations.
func (s *Store) WithWorkerLock(ctx context.Context, key string, fn func(context.Context) error) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`, key).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrConflict
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, key); err != nil {
			_ = conn.Conn().Close(cleanup)
		}
	}()
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	// The connection belongs to the heartbeat alone until it stops.
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-ticker.C:
				check, stop := context.WithTimeout(work, time.Second)
				err := conn.Conn().Ping(check)
				stop()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	err = fn(work)
	cancel()
	<-done
	return err
}
