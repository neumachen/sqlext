package sqlext

import (
	"context"
	"database/sql"
)

// Exec calls ExecContext with context.Background().
func Exec(
	executor DBExecerContext,
	preparedStatement PreparedStatement,
	binderFuncs ...BindParameterValueFunc,
) (
	sql.Result,
	error,
) {
	return ExecContext(
		context.Background(),
		executor,
		preparedStatement,
		binderFuncs...,
	)
}

// ExecContext binds the parameter values and executes the rewritten statement
// with executor.ExecContext, the only executor method it calls. executor may
// be a *sql.DB, a *sql.Tx or a *sql.Conn; the caller owns any transaction or
// connection and commits, rolls back or closes it.
//
// The statement is executed directly rather than through an explicit Prepare,
// so no server-side prepared statement is left behind per call; database/sql
// and the driver manage whatever statement they use for the execution.
//
// The SQL must be a single statement. Trailing semicolons, whitespace and
// comments are allowed, as are semicolons inside string constants, quoted
// identifiers, comments and dollar-quoted strings. Anything else after a
// statement-ending semicolon is rejected with ErrMultipleStatements before the
// database is contacted. The check holds whatever the server's
// standard_conforming_strings setting is: SQL that would be one statement under
// one setting and several under the other is rejected. SQL-standard routine
// bodies (BEGIN ATOMIC ... END) are single statements but are rejected, because
// their inner semicolons cannot be told apart from separators lexically.
//
// The helper calls preparedStatement.Revised once, checks the result, then
// calls preparedStatement.ExecutionArgs once with binderFuncs, as given, and
// sends that SQL with the returned arguments. It calls no other method of the
// statement and never resets or changes it; see PreparedStatement for what an
// implementation other than *Statement must provide.
//
// An error is returned without contacting the database when executor is nil,
// including a typed nil pointer, when preparedStatement is nil, including a
// typed nil pointer, when the statement check fails, or when ExecutionArgs
// returns an error. The statement check runs before ExecutionArgs, so no
// binder runs for SQL that fails it. Errors from ExecutionArgs and database
// errors are returned unchanged.
//
// For a *Statement, ExecutionArgs rejects the zero value, which did not come
// from PrepareStatement, and a binder error fails the call, wrapped and
// matchable with errors.Is and errors.As, including an error wrapping
// ErrUnknownParameter for a name that does not occur in the statement. Values
// bound directly on the statement are defaults that every call sends until
// ResetParametersValues clears them; a call never resets them, whether it
// succeeds or fails. binderFuncs override the defaults for this call only:
// the call copies the defaults after the statement check and applies its
// binders, in order and skipping nil ones, to that copy without holding the
// statement's lock, so overlapping calls on a shared statement never see each
// other's values. The binders therefore receive a ParameterBinder private to
// this call, not the statement, and the first binder error fails the call. The
// copy of the defaults and the arguments given to the executor are shallow
// copies: the slice is copied, the values in it are not. A bound pointer, map,
// slice or []byte is shared with the caller and with other calls, so do not
// modify it while a call that uses it may be running.
//
// For a *Statement, parameter names that are not bound are sent as NULL, and a
// parameter bound to nil is sent as NULL even when a default is set. Binding a
// name that does not occur in the statement, or any name when it has no named
// parameters, is an error wrapping ErrUnknownParameter; names match exactly. A
// per-call binder with such a name fails the call before the database is
// contacted and leaves the defaults unchanged.
func ExecContext(
	ctx context.Context,
	executor DBExecerContext,
	preparedStatement PreparedStatement,
	binderFuncs ...BindParameterValueFunc,
) (
	sql.Result,
	error,
) {
	if err := checkExecutionInputs(executor, preparedStatement); err != nil {
		return nil, err
	}

	query, args, err := prepareExecution(preparedStatement, binderFuncs...)
	if err != nil {
		return nil, err
	}

	return executor.ExecContext(contextOrBackground(ctx), query, args...)
}
