package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// namedArgsStatement is a PreparedStatement implemented outside sqlext. It
// keeps its own defaults by name and gives every ExecutionArgs call a private
// snapshot, as the interface requires, so the tests can check that the
// helpers rely on nothing but Revised and ExecutionArgs.
type namedArgsStatement struct {
	sql   string
	names []string

	mu       sync.Mutex
	defaults map[string]any
	calls    int
	argsErr  error
}

func newNamedArgsStatement(query string, names ...string) *namedArgsStatement {
	// defaults must be non-nil so that maps.Clone gives every call a map its
	// binder can write to.
	return &namedArgsStatement{sql: query, names: names, defaults: map[string]any{}}
}

func (s *namedArgsStatement) Revised() string { return s.sql }

func (s *namedArgsStatement) ExecutionArgs(binderFuncs ...sqlext.BindParameterValueFunc) ([]any, error) {
	s.mu.Lock()
	s.calls++
	argsErr := s.argsErr
	snapshot := maps.Clone(s.defaults)
	s.mu.Unlock()

	if argsErr != nil {
		return nil, fmt.Errorf("named args: %w", argsErr)
	}

	binder := &snapshotBinder{names: s.names, values: snapshot}
	for _, binderFunc := range binderFuncs {
		if binderFunc == nil {
			continue
		}
		if err := binderFunc(binder); err != nil {
			return nil, fmt.Errorf("named args bind: %w", err)
		}
	}

	args := make([]any, len(s.names))
	for i, name := range s.names {
		args[i] = snapshot[name]
	}
	return args, nil
}

func (s *namedArgsStatement) setDefault(name string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaults[name] = value
}

func (s *namedArgsStatement) defaultsCopy() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.defaults)
}

func (s *namedArgsStatement) executionArgsCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type snapshotBinder struct {
	names  []string
	values map[string]any
}

func (b *snapshotBinder) BindParameterValue(name string, value any) error {
	if !slices.Contains(b.names, name) {
		return fmt.Errorf("%w %q", sqlext.ErrUnknownParameter, name)
	}
	b.values[name] = value
	return nil
}

var _ sqlext.PreparedStatement = (*namedArgsStatement)(nil)

// publicHelper calls one public execution helper through database/sql and
// releases what it returns, reporting only the error.
type publicHelper struct {
	name string
	run  func(context.Context, *sql.DB, sqlext.PreparedStatement, ...sqlext.BindParameterValueFunc) error
}

func publicHelpers() []publicHelper {
	closeRows := func(rows *sql.Rows, err error) error {
		if err != nil {
			return err
		}
		return rows.Close()
	}
	scanRow := func(row *sql.Row, err error) error {
		if err != nil {
			return err
		}
		var v int64
		return row.Scan(&v)
	}
	return []publicHelper{
		{"Exec", func(_ context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			_, err := sqlext.Exec(db, ps, b...)
			return err
		}},
		{"ExecContext", func(ctx context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			_, err := sqlext.ExecContext(ctx, db, ps, b...)
			return err
		}},
		{"Query", func(_ context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			return closeRows(sqlext.Query(db, ps, b...))
		}},
		{"QueryContext", func(ctx context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			return closeRows(sqlext.QueryContext(ctx, db, ps, b...))
		}},
		{"QueryRow", func(_ context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			return scanRow(sqlext.QueryRow(db, ps, b...))
		}},
		{"QueryRowContext", func(ctx context.Context, db *sql.DB, ps sqlext.PreparedStatement, b ...sqlext.BindParameterValueFunc) error {
			return scanRow(sqlext.QueryRowContext(ctx, db, ps, b...))
		}},
	}
}

func TestCustomPreparedStatementThroughPublicHelpers(t *testing.T) {
	ctx := context.Background()
	for _, h := range publicHelpers() {
		t.Run(h.name, func(t *testing.T) {
			db, d := openExecDB(t)
			ps := newNamedArgsStatement("SELECT n FROM numbers WHERE a = $1 AND b = $2", "a", "b")
			ps.setDefault("a", int64(1))

			require.NoError(t, h.run(ctx, db, ps, nil, sqlext.BindParameterValue("b", "override")))
			require.NoError(t, h.run(ctx, db, ps))
			require.NoError(t, h.run(ctx, db, ps, sqlext.BindParameterValue("a", int64(2))))

			assert.Equal(t, []string{ps.Revised(), ps.Revised(), ps.Revised()}, d.executedQueries(), "the revised SQL is sent as given")
			assert.Equal(t, []driver.Value{int64(1), "override"}, d.argsAt(0), "default and per-call override")
			assert.Equal(t, []driver.Value{int64(1), nil}, d.argsAt(1), "the override is not kept")
			assert.Equal(t, []driver.Value{int64(2), nil}, d.argsAt(2), "a default can be overridden per call")
			assert.Equal(t, map[string]any{"a": int64(1)}, ps.defaultsCopy(), "the helpers never change the statement")
			assert.Equal(t, 3, ps.executionArgsCalls(), "ExecutionArgs is called once per helper call")
			assertNothingOpen(t, d)
		})
	}
}

// Calls overlapping on one shared custom statement each send their own
// override. Run with -race to check that the helpers add no shared state.
func TestCustomPreparedStatementConcurrentCalls(t *testing.T) {
	ctx := context.Background()
	db, d := openExecDB(t)
	ps := newNamedArgsStatement("UPDATE numbers SET n = $1 WHERE tag = $2", "n", "tag")
	ps.setDefault("tag", "shared")

	const calls = 16
	errs := make([]error, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = sqlext.ExecContext(ctx, db, ps, sqlext.BindParameterValue("n", int64(i)))
		}()
	}
	wg.Wait()

	sent := map[int64]bool{}
	for i := range calls {
		require.NoError(t, errs[i])
		args := d.argsAt(i)
		require.Len(t, args, 2)
		assert.Equal(t, "shared", args[1])
		n, ok := args[0].(int64)
		require.True(t, ok, "argument %d is %T", i, args[0])
		sent[n] = true
	}
	assert.Len(t, sent, calls, "every call sent its own value")
	assert.Equal(t, map[string]any{"tag": "shared"}, ps.defaultsCopy())
	assertNothingOpen(t, d)
}

// Nothing from a custom statement reaches the database when its SQL is not a
// single statement or ExecutionArgs fails, and the helpers check the SQL
// before ExecutionArgs runs any binder.
func TestCustomPreparedStatementErrorsBeforeTheDatabase(t *testing.T) {
	ctx := context.Background()
	errArgs := errors.New("arguments unavailable")
	errBinder := errors.New("binder failed")

	for _, h := range publicHelpers() {
		t.Run(h.name+"/multiple statements", func(t *testing.T) {
			db, d := openExecDB(t)
			ps := newNamedArgsStatement("DELETE FROM numbers WHERE n = $1; DROP TABLE numbers", "n")
			binderCalled := false

			err := h.run(ctx, db, ps, func(sqlext.ParameterBinder) error {
				binderCalled = true
				return nil
			})
			require.ErrorIs(t, err, sqlext.ErrMultipleStatements)
			assert.Zero(t, ps.executionArgsCalls(), "ExecutionArgs is not called")
			assert.False(t, binderCalled, "binders do not run")
			assertNoDatabaseContact(t, d)
		})

		t.Run(h.name+"/ExecutionArgs error", func(t *testing.T) {
			db, d := openExecDB(t)
			ps := newNamedArgsStatement("SELECT $1", "a")
			ps.argsErr = errArgs

			err := h.run(ctx, db, ps)
			require.ErrorIs(t, err, errArgs)
			require.EqualError(t, err, "named args: "+errArgs.Error(), "returned unchanged")
			assertNoDatabaseContact(t, d)
		})

		t.Run(h.name+"/binder errors", func(t *testing.T) {
			db, d := openExecDB(t)
			ps := newNamedArgsStatement("SELECT $1", "a")

			err := h.run(ctx, db, ps, func(sqlext.ParameterBinder) error { return errBinder })
			require.ErrorIs(t, err, errBinder)
			err = h.run(ctx, db, ps, sqlext.BindParameterValue("missing", 1))
			require.ErrorIs(t, err, sqlext.ErrUnknownParameter)
			assert.Empty(t, ps.defaultsCopy(), "failed calls leave the statement unchanged")
			assertNoDatabaseContact(t, d)
		})

		t.Run(h.name+"/typed nil", func(t *testing.T) {
			db, d := openExecDB(t)
			var ps *namedArgsStatement

			var err error
			require.NotPanics(t, func() {
				err = h.run(ctx, db, ps, sqlext.BindParameterValue("a", 1))
			})
			require.ErrorContains(t, err, "prepared statement is nil")
			assertNoDatabaseContact(t, d)
		})
	}
}

// QueryRow reports failures found before the database is contacted through its
// error result, with no row, for custom statements too.
func TestCustomPreparedStatementQueryRowError(t *testing.T) {
	db, d := openExecDB(t)
	ps := newNamedArgsStatement("SELECT $1", "a")
	ps.argsErr = errors.New("arguments unavailable")

	row, err := sqlext.QueryRowContext(context.Background(), db, ps)
	require.ErrorIs(t, err, ps.argsErr)
	assert.Nil(t, row)
	assertNoDatabaseContact(t, d)
}

func assertNoDatabaseContact(t *testing.T, d *execDriver) {
	t.Helper()
	assert.Empty(t, d.executedQueries(), "nothing executed")
	stmts, rows, _, events := d.snapshot()
	assert.Zero(t, stmts, "no driver statement open")
	assert.Zero(t, rows, "no driver rows open")
	assert.Empty(t, events, "no driver statement prepared")
}
