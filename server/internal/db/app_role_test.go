package db

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Audit A4-M1: the server connects as macker_app, which must not be able to run a program,
// create or drop tables. Needs the dev Postgres built from the migration; skipped when no database is reachable, like the other integration tests.
func TestAppRoleCannotEscapeTheApp(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL not set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set (use make test)")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// This test sets a public dev password on a cluster-wide role, so it never runs against anything
	// that is not clearly a local dev/test database.
	name := strings.TrimPrefix(u.Path, "/")
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		t.Skipf("refusing to run: host %q is not local", u.Hostname())
	}
	// CI runs against a throwaway local service container whose database is called "postgres".
	ciDB := name == "postgres" && os.Getenv("CI") == "true"
	if os.Getenv("ENV") == "production" || (!ciDB && name != "macker" && !strings.HasPrefix(name, "macker_wt_") && !strings.HasPrefix(name, "macker_test")) {
		t.Skipf("refusing to run: ENV or database name %q is not a dev/test setup", name)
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

	var privileged int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_roles WHERE rolname IN ('pg_read_server_files', 'pg_write_server_files', 'pg_execute_server_program') AND pg_has_role(current_user, oid, 'MEMBER')").
		Scan(&privileged); err != nil || privileged != 0 {
		t.Fatalf("macker_app is a member of %d server-file/program roles (%v)", privileged, err)
	}
	var temp bool
	if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_user, current_database(), 'TEMPORARY')").Scan(&temp); err != nil || temp {
		t.Errorf("macker_app can create temporary tables (%v)", err)
	}

	// Story 062: CONNECT on the maintenance databases is not granted through PUBLIC. (When the app
	// database is "postgres", as on CI, that one is the app database and is skipped.)
	for _, other := range []string{"postgres", "template1"} {
		if other == name {
			continue
		}
		var can bool
		if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_user, $1, 'CONNECT')", other).Scan(&can); err != nil || can {
			t.Errorf("macker_app can connect to %s (%v)", other, err)
		}
		ou := *u
		ou.Path = "/" + other
		if c, err := pgx.Connect(ctx, ou.String()); err == nil {
			c.Close(ctx)
			t.Errorf("macker_app connected to %s", other)
		}
	}
	var own bool
	if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_user, current_database(), 'CONNECT')").Scan(&own); err != nil || !own {
		t.Errorf("macker_app cannot connect to the app database (%v)", err)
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
