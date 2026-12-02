// Package scantest is an in-memory database/sql driver whose queries return
// fixed rows and whose executions record their arguments. It is for tests
// only: the typed scanning tests of package sqlext and the column type tests
// of package postgres share it, so both go through database/sql exactly as
// with a real driver, without a database. internal/ keeps it out of reach of
// other modules.
package scantest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// Fixture holds the rows every query returns and counts the calls the driver
// receives, so tests can check how rows are advanced and closed.
type Fixture struct {
	Columns []string
	Values  [][]driver.Value
	// IterationErr is returned by Next after the last row instead of io.EOF.
	IterationErr error
	NextCalls    int
	CloseCalls   int
	// ExecArgs holds the arguments of each execution, as database/sql
	// converted them for the driver.
	ExecArgs [][]driver.Value
}

type (
	connector  struct{ fixture *Fixture }
	scanDriver struct{ fixture *Fixture }
	connection struct{ fixture *Fixture }
	rows       struct {
		fixture *Fixture
		index   int
		buffers map[int][]byte
	}
)

var errUnsupported = errors.New("fixture supports QueryContext and ExecContext only")

// Connector returns a connector for sql.OpenDB whose queries return the rows
// of fixture.
func Connector(fixture *Fixture) driver.Connector { return connector{fixture: fixture} }

func (c connector) Connect(context.Context) (driver.Conn, error) { return connection(c), nil }
func (c connector) Driver() driver.Driver                        { return scanDriver(c) }
func (s scanDriver) Open(string) (driver.Conn, error)            { return connection(s), nil }

func (connection) Prepare(string) (driver.Stmt, error) { return nil, errUnsupported }

func (connection) Begin() (driver.Tx, error) { return nil, errUnsupported }
func (connection) Close() error              { return nil }

func (c connection) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &rows{fixture: c.fixture, buffers: make(map[int][]byte)}, nil
}

func (c connection) ExecContext(ctx context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values := make([]driver.Value, len(args))
	for i, arg := range args {
		values[i] = arg.Value
	}
	c.fixture.ExecArgs = append(c.fixture.ExecArgs, values)
	return driver.RowsAffected(1), nil
}

func (r *rows) Columns() []string { return r.fixture.Columns }
func (r *rows) Close() error      { r.fixture.CloseCalls++; return nil }

// Next hands out []byte values in buffers that it reuses for the next row, as
// real drivers may, so tests notice a scanner that keeps driver memory.
func (r *rows) Next(dest []driver.Value) error {
	r.fixture.NextCalls++
	if r.index == len(r.fixture.Values) {
		if r.fixture.IterationErr != nil {
			return r.fixture.IterationErr
		}
		return io.EOF
	}
	copy(dest, r.fixture.Values[r.index])
	for i, value := range dest {
		if raw, ok := value.([]byte); ok && raw != nil {
			r.buffers[i] = append(r.buffers[i][:0], raw...)
			if r.buffers[i] == nil {
				r.buffers[i] = []byte{}
			}
			dest[i] = r.buffers[i]
		}
	}
	r.index++
	return nil
}

// OpenDB returns a database backed by fixture, closed when the test ends.
func OpenDB(t *testing.T, fixture *Fixture) *sql.DB {
	t.Helper()
	db := sql.OpenDB(Connector(fixture))
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// OpenRows queries a database backed by fixture and returns its rows. The rows
// and the database are closed when the test ends.
func OpenRows(t *testing.T, fixture *Fixture) *sql.Rows {
	t.Helper()
	db := OpenDB(t, fixture)
	rows, err := db.QueryContext(context.Background(), "fixture")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rows.Close()) })
	return rows
}
