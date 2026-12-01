package sqlext

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The zero value is not a statement from PrepareStatement. Its methods must
// not panic, and the helpers must reject it rather than send its empty SQL.
func TestZeroValuePreparedStatement(t *testing.T) {
	var ps Statement
	require.NotPanics(t, func() {
		assert.Empty(t, ps.Revised())
		assert.Nil(t, ps.BoundParameterValues())
		require.ErrorIs(t, ps.BindParameterValue("a", 1), ErrUnknownParameter)
		ps.ResetParametersValues()
	})

	for _, r := range runners() {
		t.Run(r.name, func(t *testing.T) {
			db := newExecutor()
			binderCalled := false

			var err error
			require.NotPanics(t, func() {
				err = r.run(context.Background(), db, &ps, func(ParameterBinder) error {
					binderCalled = true
					return nil
				})
			})
			require.ErrorIs(t, err, errUnpreparedStatement)
			assert.Empty(t, db.calls, "nothing sent to the executor")
			assert.False(t, binderCalled, "binders do not run for a zero-value statement")

			require.ErrorIs(t, r.run(context.Background(), nil, &ps), errNilExecutor, "the executor is checked first")
		})
	}
}

// Per-call binders receive a binder private to the call that can only bind:
// it is not the shared statement and offers no SQL, defaults or reset.
func TestExecutionHelpersGiveBindersOnlyBinding(t *testing.T) {
	for _, r := range runners() {
		t.Run(r.name, func(t *testing.T) {
			ps := mustPrepare(t, "SELECT @a")
			var seen ParameterBinder
			require.NoError(t, r.run(context.Background(), newExecutor(), ps, func(b ParameterBinder) error {
				seen = b
				return nil
			}))
			require.NotNil(t, seen)

			_, isStatement := seen.(*Statement)
			assert.False(t, isStatement, "binders do not receive the shared statement")
			_, hasSQL := seen.(interface{ Revised() string })
			assert.False(t, hasSQL, "no SQL accessor")
			_, hasValues := seen.(interface{ BoundParameterValues() []any })
			assert.False(t, hasValues, "no access to the defaults")
			_, hasReset := seen.(interface{ ResetParametersValues() })
			assert.False(t, hasReset, "no reset of the defaults")
		})
	}
}

func TestExecutionHelpersSkipNilBinders(t *testing.T) {
	for _, r := range runners() {
		t.Run(r.name, func(t *testing.T) {
			db := newExecutor()
			ps := mustPrepare(t, "SELECT @a, @b")
			require.NoError(t, ps.BindParameterValue("a", 1))

			binders := []BindParameterValueFunc{nil, BindParameterValue("b", 2), nil}
			var err error
			require.NotPanics(t, func() {
				err = r.run(context.Background(), db, ps, binders...)
			})
			require.NoError(t, err)
			require.Len(t, db.calls, 1)
			assert.Equal(t, []any{1, 2}, db.calls[0].args)
		})
	}
}

func TestExecutionHelpersBindRepeatedNamesPerCall(t *testing.T) {
	for _, r := range runners() {
		t.Run(r.name, func(t *testing.T) {
			db := newExecutor()
			ps := mustPrepare(t, "SELECT @a, @b, @a, @a")
			require.NoError(t, ps.BindParameterValue("a", 1))

			require.NoError(t, r.run(
				context.Background(), db, ps,
				BindParameterValue("a", 2),
				BindParameterValue("b", 3),
				BindParameterValue("a", 4),
			))
			require.Len(t, db.calls, 1)
			assert.Equal(t, []any{4, 3, 4, 4}, db.calls[0].args, "the last bind of a name wins at every position")
			assert.Equal(t, []any{1, nil, 1, 1}, ps.BoundParameterValues())
		})
	}
}

// ExecutionArgs gives every call a private copy of the defaults: overrides and
// writes to the returned slice reach neither the defaults nor later calls.
func TestStatementExecutionArgsIsolatesCalls(t *testing.T) {
	ps := mustPrepare(t, "SELECT @a, @b, @a")
	require.NoError(t, ps.BindParameterValue("a", 1))

	args, err := ps.ExecutionArgs(nil, BindParameterValue("b", 2))
	require.NoError(t, err)
	assert.Equal(t, []any{1, 2, 1}, args, "default and override, nil binders skipped")

	args[0] = "changed"
	again, err := ps.ExecutionArgs()
	require.NoError(t, err)
	assert.Equal(t, []any{1, nil, 1}, again, "neither the override nor the write is kept")
	assert.Equal(t, []any{1, nil, 1}, ps.BoundParameterValues())

	none, err := mustPrepare(t, "SELECT 1").ExecutionArgs()
	require.NoError(t, err)
	assert.Nil(t, none, "no arguments without named parameters")
}

func TestStatementExecutionArgsErrors(t *testing.T) {
	t.Run("binder error", func(t *testing.T) {
		ps := mustPrepare(t, "SELECT @a")
		require.NoError(t, ps.BindParameterValue("a", 1))
		errBinder := errors.New("binder failed")
		laterCalled := false

		args, err := ps.ExecutionArgs(
			BindParameterValue("a", 2),
			func(ParameterBinder) error { return errBinder },
			func(ParameterBinder) error { laterCalled = true; return nil },
		)
		require.ErrorIs(t, err, errBinder)
		assert.Nil(t, args)
		assert.False(t, laterCalled, "the first error stops the binders")
		assert.Equal(t, []any{1}, ps.BoundParameterValues(), "defaults unchanged")
	})

	t.Run("unknown parameter", func(t *testing.T) {
		args, err := mustPrepare(t, "SELECT @a").ExecutionArgs(BindParameterValue("b", 1))
		require.ErrorIs(t, err, ErrUnknownParameter)
		assert.Nil(t, args)
	})

	t.Run("zero value", func(t *testing.T) {
		var ps Statement
		binderCalled := false
		args, err := ps.ExecutionArgs(func(ParameterBinder) error {
			binderCalled = true
			return nil
		})
		require.ErrorIs(t, err, errUnpreparedStatement)
		assert.Nil(t, args)
		assert.False(t, binderCalled, "binders do not run for a zero-value statement")
	})
}

// Concurrent ExecutionArgs calls on a shared statement each see their own
// override. Run with -race to check the synchronization with direct binds.
func TestStatementExecutionArgsConcurrent(t *testing.T) {
	ps := mustPrepare(t, "SELECT @a, @b")
	require.NoError(t, ps.BindParameterValue("a", 0))

	const calls = 32
	got := make([][]any, calls)
	errs := make([]error, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = ps.ExecutionArgs(BindParameterValue("b", i))
		}()
	}
	for i := range calls {
		require.NoError(t, ps.BindParameterValue("a", i))
	}
	wg.Wait()

	for i := range calls {
		require.NoError(t, errs[i])
		require.Len(t, got[i], 2)
		assert.Equal(t, i, got[i][1], "call %d sees only its own override", i)
	}
	assert.Equal(t, []any{calls - 1, nil}, ps.BoundParameterValues())
}
