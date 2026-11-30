package sqlext_test

import (
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/stretchr/testify/require"
)

// BindColumn and BindNullableColumn work as plain rows.Scan destinations:
// SQL NULL leaves an ordinary destination unchanged, a nullable binding
// observes it, and retained bytes survive the driver reusing its buffer.
func TestColumnScannerRowsScan(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{"raw", nameColumn, idColumn},
		Values:  [][]driver.Value{{[]byte("first"), adaName, int64(1)}, {[]byte("later"), nil, int64(0)}},
	}
	rows := scantest.OpenRows(t, fixture)
	var id int64
	var name sqlext.ColumnValue[string]
	var raw []byte
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn("raw", func(v []byte) error { raw = v; return nil }),
		sqlext.BindNullableColumn(nameColumn, func(v sqlext.ColumnValue[string]) error { name = v; return nil }),
		sqlext.BindColumn(idColumn, func(v int64) error { id = v; return nil }),
	}
	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	require.Equal(t, int64(1), id)
	require.Equal(t, sqlext.NewColumnValue(adaName), name)
	first := raw

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	require.Zero(t, id)
	require.Equal(t, sqlext.ColumnValue[string]{}, name)
	require.Equal(t, []byte("first"), first)
	require.Equal(t, []byte("later"), raw)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// database/sql calls the destinations in column order and stops at the first
// error, so callbacks for earlier columns have run and are not rolled back.
func TestColumnScannerRowsScanPartialAssignment(t *testing.T) {
	want := errors.New("second setter failed")
	fixture := &scantest.Fixture{Columns: []string{"first", "second", "third"}, Values: [][]driver.Value{{int64(1), int64(2), int64(3)}}}
	rows := scantest.OpenRows(t, fixture)
	var assigned []int64
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn("first", func(v int64) error { assigned = append(assigned, v); return nil }),
		sqlext.BindColumn("second", func(int64) error { return want }),
		sqlext.BindColumn("third", func(v int64) error { assigned = append(assigned, v); return nil }),
	}
	require.True(t, rows.Next())
	err := scanBindings(rows, bindings)
	require.ErrorIs(t, err, want)
	require.Equal(t, []int64{1}, assigned)
}
