package sqlext

import (
	"context"
	"database/sql"
)

// DBExecerContext is the executor accepted by Exec and ExecContext, which call
// only ExecContext. *sql.DB, *sql.Tx and *sql.Conn implement it.
type DBExecerContext interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// DBQueryerContext is the executor accepted by Query and QueryContext, which
// call only QueryContext. *sql.DB, *sql.Tx and *sql.Conn implement it.
type DBQueryerContext interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// DBQueryRowerContext is the executor accepted by QueryRow and
// QueryRowContext, which call only QueryRowContext. *sql.DB, *sql.Tx and
// *sql.Conn implement it.
type DBQueryRowerContext interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
