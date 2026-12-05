package db

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Audit A4-M1: the server connects as macker_app, which must not be able to run a program,
// create or drop tables. Needs the dev Postgres built from the migration; skipped when no database is reachable, like the other integration tests.
func TestAppRoleCannotEscapeTheApp(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable"
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("macker_app", "macker_app")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	owner, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("no test database: %v", err)
	}
	defer owner.Close(ctx)
	// The migration creates the role without a password (production sets one in deploy/migrate.sh,
	// `make db-migrate` sets the dev one). Set the dev one here too, so CI and fresh databases work.
	// This is a throwaway test cluster; the role is cluster-wide, and the value is the public dev one.
	var exists bool
	if err := owner.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'macker_app')").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("role macker_app does not exist: the database was not created from migrations/0001_init.sql (run make db-reset)")
	}
	if _, err := owner.Exec(ctx, "ALTER ROLE macker_app PASSWORD 'macker_app'"); err != nil {
		t.Skipf("cannot set the dev password (not a superuser?): %v", err)
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatalf("cannot connect as macker_app: %v", err)
	}
	defer conn.Close(ctx)

	var super, createdb, createrole bool
	if err := conn.QueryRow(ctx, "SELECT rolsuper, rolcreatedb, rolcreaterole FROM pg_roles WHERE rolname = current_user").
		Scan(&super, &createdb, &createrole); err != nil {
		t.Fatal(err)
	}
	if super || createdb || createrole {
		t.Fatalf("macker_app is too powerful: super=%v createdb=%v createrole=%v", super, createdb, createrole)
	}

	// Normal work still works.
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM posts").Scan(&n); err != nil {
		t.Fatalf("macker_app cannot read posts: %v", err)
	}
	for _, tbl := range []string{"posts", "post_photos", "reports", "moderation_log", "push_subscriptions", "chip_match_notified",
		"alert_sends", "reunion_distances", "post_outcomes", "sightings", "post_messages", "post_owner_push"} {
		for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			var ok bool
			if err := conn.QueryRow(ctx, "SELECT has_table_privilege(current_user, $1, $2)", tbl, priv).Scan(&ok); err != nil || !ok {
				t.Errorf("macker_app lacks %s on %s (%v)", priv, tbl, err)
			}
		}
	}

	// Everything dangerous must fail. Run inside a transaction that is rolled back, so that a
	// regression cannot actually drop the table.
	for _, stmt := range []string{
		"COPY (SELECT 1) TO PROGRAM 'true'",
		"CREATE TABLE macker_app_escape (id int)",
		"DROP TABLE posts",
		"ALTER TABLE posts ADD COLUMN macker_app_escape int",
		"CREATE ROLE macker_app_escape",
		"CREATE EXTENSION IF NOT EXISTS file_fdw",
	} {
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, stmt); err == nil {
			t.Errorf("macker_app was allowed to run: %s", stmt)
		}
		_ = tx.Rollback(ctx)
	}
}
