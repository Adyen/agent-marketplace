package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func execWithBusyRetry(ctx context.Context, db execer, query string, args ...any) (sql.Result, error) {
	for attempt := 0; ; attempt++ {
		result, err := db.ExecContext(ctx, query, args...)
		if err == nil || !isBusy(err) || attempt >= 100 {
			return result, err
		}
		delay := min(time.Duration(attempt+1)*10*time.Millisecond, 100*time.Millisecond)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func beginMigrationTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	for attempt := 0; ; attempt++ {
		tx, err := db.BeginTx(ctx, nil)
		if err == nil || !isBusy(err) || attempt >= 20 {
			return tx, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 25 * time.Millisecond):
		}
	}
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "busy") || strings.Contains(message, "locked")
}
