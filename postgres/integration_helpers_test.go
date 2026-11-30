//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/neumachen/sqlext/internal/pgtest"
)

// These helpers repeat the ones the integration tests of package sqlext use;
// the checks that decide whether a server may be used live in
// internal/pgtest, shared by both packages.

// openDisposablePostgres opens the disposable instance through
// pgtest.OpenDisposablePostgres, which refuses servers that are not
// explicitly configured as disposable; .dev/test-postgres.sh starts one.
func openDisposablePostgres(t *testing.T) *sql.DB {
	t.Helper()
	db := pgtest.OpenDisposablePostgres(t)
	// One connection, so session-level checks see the session the helpers use.
	db.SetMaxOpenConns(1)
	return db
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}
