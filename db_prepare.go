package sqlext

import (
	"context"
	"errors"
	"fmt"
)

var (
	errNilExecutor  = errors.New("db connection is nil")
	errNilStatement = errors.New("prepared statement is nil")
	errNilRow       = errors.New("executor returned a nil *sql.Row")
	// errUnpreparedStatement rejects the zero value of PreparedStatement,
	// which has no SQL; sending its empty text would reach the database with
	// a statement the caller never wrote.
	errUnpreparedStatement = errors.New("prepared statement was not created by PrepareStatement")
)

// checkExecutionInputs rejects the inputs that would otherwise cause a panic
// or send SQL the caller never wrote. The executor is checked first.
//
// executor is whichever single-method executor interface the caller accepts;
// it is only checked for nil here, including a typed nil pointer inside the
// interface, so it is taken as any.
func checkExecutionInputs(executor any, statement *PreparedStatement) error {
	if isNil(executor) {
		return errNilExecutor
	}
	if statement == nil {
		return errNilStatement
	}
	if !statement.prepared {
		return errUnpreparedStatement
	}
	return nil
}

// prepareExecution checks that the rewritten SQL is a single statement and
// applies the binders, all before any database call, and returns the SQL and
// arguments to send. It does not create a server-side prepared statement: the
// helpers execute through the executor's context methods, so database/sql and
// the driver own any statement they need and release it with the result or
// rows.
//
// The binders run on a private copy of the defaults taken after the statement
// check, so a call never changes the defaults. The returned arguments never
// share storage with the statement or with the binder the binders received.
func prepareExecution(
	statement *PreparedStatement,
	binderFuncs ...BindParameterValueFunc,
) (
	query string,
	args []any,
	err error,
) {
	query = statement.Revised()
	if err := checkSingleStatement(query); err != nil {
		return "", nil, err
	}

	binder := statement.newCallBinder()
	if err := binder.apply(binderFuncs); err != nil {
		return "", nil, fmt.Errorf("bind parameter values: %w", err)
	}
	return query, binder.arguments(), nil
}

// contextOrBackground keeps a nil or typed nil context from reaching the
// executor, where calling its methods would panic.
func contextOrBackground(ctx context.Context) context.Context {
	if isNil(ctx) {
		return context.Background()
	}
	return ctx
}
