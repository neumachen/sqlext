package sqlext

import (
	"context"
	"database/sql"
)

// DBPreparer is the server-side statement preparation of *sql.DB and *sql.Tx.
// The helpers in this package never call it: PrepareStatement only rewrites
// named parameters, and Exec, Query and QueryRow execute the rewritten SQL
// directly.
type DBPreparer interface {
	// Prepare creates a prepared statement for later queries or executions.
	Prepare(query string) (*sql.Stmt, error)

	// PrepareContext is Prepare with a context for cancellation and
	// deadlines.
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// DBExecutor is the execution method set of *sql.DB and *sql.Tx, with and
// without a context. The helpers in this package each accept a single-method
// interface instead, which every DBExecutor and also *sql.Conn satisfy.
type DBExecutor interface {
	// Exec executes a query without returning any rows.
	// The args are for any placeholder parameters in the query.
	// It returns a sql.Result summarizing the effect of the statement.
	Exec(query string, args ...any) (sql.Result, error)

	// ExecContext is Exec with a context for cancellation and deadlines.
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)

	// Query executes a query that returns rows, typically a SELECT.
	// The args are for any placeholder parameters in the query.
	Query(query string, args ...any) (*sql.Rows, error)

	// QueryContext is Query with a context for cancellation and deadlines.
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)

	// QueryRow executes a query that is expected to return at most one row.
	// QueryRow always returns a non-nil value. Errors are deferred until
	// Row's Scan method is called.
	QueryRow(query string, args ...any) *sql.Row

	// QueryRowContext is QueryRow with a context for cancellation and
	// deadlines.
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DBExecerContext is the executor accepted by Exec and ExecContext, which call
// only ExecContext. *sql.DB, *sql.Tx and *sql.Conn implement it, as does every
// DBExecutor.
type DBExecerContext interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// DBQueryerContext is the executor accepted by Query and QueryContext, which
// call only QueryContext. *sql.DB, *sql.Tx and *sql.Conn implement it, as does
// every DBExecutor.
type DBQueryerContext interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// DBQueryRowerContext is the executor accepted by QueryRow and
// QueryRowContext, which call only QueryRowContext. *sql.DB, *sql.Tx and
// *sql.Conn implement it, as does every DBExecutor.
type DBQueryRowerContext interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DBPreparerExecutor combines DBPreparer and DBExecutor.
type DBPreparerExecutor interface {
	DBPreparer
	DBExecutor
}

// DBCloser is the Close method of *sql.DB.
type DBCloser interface {
	// Close closes the database, releasing any open resources.
	Close() error
}

// DBPinger is the Ping method of *sql.DB.
type DBPinger interface {
	// Ping verifies a connection to the database is still alive,
	// establishing a connection if necessary.
	Ping() error
}

// DB combines execution, preparation, Close and Ping, as provided by *sql.DB.
// The helpers in this package need only the single-method executor
// interfaces.
type DB interface {
	DBExecutor
	DBPreparer
	DBCloser
	DBPinger
}
