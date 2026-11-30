package sqlext

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The zero value is not a statement from PrepareStatement. Its methods must
// not panic, and the helpers must reject it rather than send its empty SQL.
func TestZeroValuePreparedStatement(t *testing.T) {
	var ps PreparedStatement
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

			_, isStatement := seen.(*PreparedStatement)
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

			require.NoError(t, r.run(context.Background(), db, ps,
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
