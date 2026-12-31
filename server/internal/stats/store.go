package stats

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgStore saves daily totals in Postgres (tables site_stats and site_stats_restart_days).
type PgStore struct{ Pool *pgxpool.Pool }

// Save adds the rows in one transaction. A day in restartDays that already has a visitors row
// is marked as a restart day (the in-memory set was emptied after counting).
func (s PgStore) Save(ctx context.Context, rows []Row, restartDays []string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	for _, d := range restartDays {
		if _, err := tx.Exec(ctx, `INSERT INTO site_stats_restart_days (day)
			SELECT $1::date WHERE EXISTS (SELECT 1 FROM site_stats WHERE day = $1::date AND event = 'visitors')
			ON CONFLICT DO NOTHING`, d); err != nil {
			return err
		}
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(`INSERT INTO site_stats (day, event, dim, n) VALUES ($1::date, $2, $3, $4)
			ON CONFLICT (day, event, dim) DO UPDATE SET n = site_stats.n + EXCLUDED.n`, r.Day, r.Event, r.Dim, r.N)
	}
	br := tx.SendBatch(ctx, b)
	for range rows {
		if _, err := br.Exec(); err != nil {
			br.Close()
			return err
		}
	}
	if err := br.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
