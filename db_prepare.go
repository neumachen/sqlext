package sqlext

import (
	"context"
	"errors"
)

var (
	errNilExecutor  = errors.New("db connection is nil")
	errNilStatement = errors.New("prepared statement is nil")
	errNilRow       = errors.New("executor returned a nil *sql.Row")
	// errUnpreparedStatement rejects the zero value of Statement, which has no
	// SQL; sending its empty text would reach the database with a statement
	// the caller never wrote.
	errUnpreparedStatement = errors.New("prepared statement was not created by PrepareStatement")
)

// checkExecutionInputs rejects the inputs that would otherwise cause a panic.
// The executor is checked first.
//
// executor is whichever single-method executor interface the caller accepts;
// it is only checked for nil here, including a typed nil pointer inside the
// interface, so it is taken as any. statement is checked the same way, so a
// typed nil *Statement or nil custom implementation is rejected before any of
// its methods is called.
func checkExecutionInputs(executor any, statement PreparedStatement) error {
	if isNil(executor) {
		return errNilExecutor
	}
	if isNil(statement) {
		return errNilStatement
	}
	return nil
}

// prepareExecution checks that the SQL is a single statement before any
// binder runs, then asks the statement for the arguments of this call, all
// before any database call, and returns the SQL and arguments to send. It does
// not create a server-side prepared statement: the helpers execute through the
// executor's context methods, so database/sql and the driver own any statement
// they need and release it with the result or rows.
//
// Revised and ExecutionArgs are each called once, and errors from
// ExecutionArgs are returned unchanged. The zero Statement is rejected by its
// ExecutionArgs; its SQL is empty and always passes the statement check, so
// that rejection still precedes any binder and any database call.
func prepareExecution(
	statement PreparedStatement,
	binderFuncs ...BindParameterValueFunc,
) (
	query string,
	args []any,
	err error,
) {
	query = statement.Revised()
	err = checkSingleStatement(query)
	if err != nil {
		return "", nil, err
	}

	args, err = statement.ExecutionArgs(binderFuncs...)
	if err != nil {
		return "", nil, err
	}
	return query, args, nil
}

// contextOrBackground keeps a nil or typed nil context from reaching the
// executor, where calling its methods would panic.
func contextOrBackground(ctx context.Context) context.Context {
	if isNil(ctx) {
		return context.Background()
	}
	return ctx
}
