package stats

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgStore saves daily totals in Postgres (tables site_stats and site_stats_restart_days).
type PgStore struct{ Pool *pgxpool.Pool }

// Save adds the rows in one transaction. A day in restartDays that already has a visitors row
// is marked as a restart day (the in-memory set was emptied after counting).
// A row the database refuses (a check or type error, SQLSTATE class 22 or 23) is skipped and
// returned, so it cannot block the others; each row runs in its own savepoint. Any other error
// (a lost connection, a timeout) fails the whole save and the caller keeps everything.
func (s PgStore) Save(ctx context.Context, rows []Row, restartDays []string) ([]Row, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	for _, d := range restartDays {
		if _, err := tx.Exec(ctx, `INSERT INTO site_stats_restart_days (day)
			SELECT $1::date WHERE EXISTS (SELECT 1 FROM site_stats WHERE day = $1::date AND event = 'visitors')
			ON CONFLICT DO NOTHING`, d); err != nil {
			return nil, err
		}
	}
	var skipped []Row
	for _, r := range rows {
		sp, err := tx.Begin(ctx) // savepoint
		if err != nil {
			return nil, err
		}
		_, err = sp.Exec(ctx, `INSERT INTO site_stats (day, event, dim, n) VALUES ($1::date, $2, $3, $4)
			ON CONFLICT (day, event, dim) DO UPDATE SET n = site_stats.n + EXCLUDED.n`, r.Day, r.Event, r.Dim, r.N)
		if err != nil {
			if !refusedRow(err) {
				return nil, err
			}
			if rbErr := sp.Rollback(ctx); rbErr != nil {
				return nil, rbErr
			}
			skipped = append(skipped, r)
			continue
		}
		if err := sp.Commit(ctx); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return skipped, nil
}

// refusedRow reports whether the database rejected this one row's data (class 22 data exception
// or class 23 constraint violation), as opposed to a connection or server problem.
func refusedRow(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (strings.HasPrefix(pe.Code, "22") || strings.HasPrefix(pe.Code, "23"))
}
