package sqlext_test

import (
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rawColumn = "raw"

// typedRecord binds with BindColumn throughout, so SQL NULL leaves a field
// unchanged: without a reset a NULL column would keep the previous row's value.
type typedRecord struct {
	ID   int64
	Name string
	Raw  []byte
}

func (r *typedRecord) columnBinders() sqlext.ColumnBinders {
	return sqlext.DefineColumnBinders(
		sqlext.BindColumn(idColumn, func(v int64) error { r.ID = v; return nil }),
		sqlext.BindColumn(nameColumn, func(v string) error { r.Name = v; return nil }),
		sqlext.BindColumn(rawColumn, func(v []byte) error { r.Raw = v; return nil }),
	)
}

// probeTypedRecord wraps typedRecord.columnBinders, checks that bind receives
// a zero record and keeps every record pointer so tests can check when and how
// often Scan binds. Real bind funcs must not retain the pointer.
func probeTypedRecord(t *testing.T, records *[]*typedRecord) func(*typedRecord) sqlext.ColumnBinders {
	t.Helper()
	return func(r *typedRecord) sqlext.ColumnBinders {
		assert.Equal(t, typedRecord{}, *r, "bind must receive a zero record")
		*records = append(*records, r)
		return r.columnBinders()
	}
}

// staleRecord is a prepopulated destination: a Scan that fails must leave it
// exactly as it is, and one that succeeds must replace all of it.
func staleRecord() typedRecord {
	return typedRecord{ID: 99, Name: "stale", Raw: []byte("stale")}
}

func TestTypedRowScannerNullDoesNotLeak(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{rawColumn, nameColumn, idColumn},
		values: [][]driver.Value{
			{[]byte("first"), adaName, int64(1)},
			{nil, nil, int64(2)},
		},
	}
	rows := openScanRows(t, fixture)
	var records []*typedRecord
	scanner, err := sqlext.NewTypedRowScanner(rows, probeTypedRecord(t, &records))
	require.NoError(t, err)
	require.Zero(t, fixture.nextCalls)
	assert.Empty(t, records, "the constructor must not call bind")

	require.True(t, rows.Next())
	var first typedRecord
	require.NoError(t, scanner.Scan(&first))
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, first)

	require.True(t, rows.Next())
	var second typedRecord
	require.NoError(t, scanner.Scan(&second))
	assert.Equal(t, typedRecord{ID: 2}, second, "NULL columns must not keep the previous row's values")
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, first, "scanning into another destination must not change this one")

	require.Len(t, records, 2, "every Scan must call bind")
	assert.NotSame(t, records[0], records[1], "every Scan must bind a new record")
	assert.NotSame(t, &first, records[0], "bindings must not write to the destination")
	assert.NotSame(t, &second, records[1], "bindings must not write to the destination")
	assert.Equal(t, 2, fixture.nextCalls, "Scan must not advance rows")
	assert.Zero(t, fixture.closeCalls, "Scan must not close rows")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// A successful Scan replaces the whole destination, so reusing one destination
// across rows keeps neither its earlier contents nor the previous row's values
// for NULL columns.
func TestTypedRowScannerReusedDestination(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, []byte("first")},
			{int64(2), nil, nil},
		},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	require.NoError(t, err)

	dst := staleRecord()
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, dst)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2}, dst, "NULL columns must not keep the previous row's values")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// The record is zeroed again after bind returns, so values bind itself wrote
// into it never reach a result, on the first row or any later one.
func TestTypedRowScannerBindWritesDiscarded(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values:  [][]driver.Value{{int64(1), nil, nil}, {int64(2), nil, nil}},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		r.Name = "set while binding"
		return r.columnBinders()
	})
	require.NoError(t, err)
	for _, id := range []int64{1, 2} {
		require.True(t, rows.Next())
		got := staleRecord()
		require.NoError(t, scanner.Scan(&got))
		assert.Equal(t, typedRecord{ID: id}, got)
	}
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// Every Scan calls bind and matches its bindings again, so a binding set that
// changes between rows is checked for each row: a mapping error fails only
// that Scan and leaves the destination unchanged.
func TestTypedRowScannerMatchesEveryScan(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values:  [][]driver.Value{{int64(1), adaName, nil}, {int64(2), nil, nil}},
	}
	rows := openScanRows(t, fixture)
	calls := 0
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		calls++
		if calls == 2 {
			return r.columnBinders()[:2]
		}
		return r.columnBinders()
	})
	require.NoError(t, err)

	require.True(t, rows.Next())
	var dst typedRecord
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 1, Name: adaName}, dst)

	require.True(t, rows.Next())
	require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnMapping)
	assert.Equal(t, typedRecord{ID: 1, Name: adaName}, dst, "a mapping error must leave the destination unchanged")
	require.NoError(t, scanner.Scan(&dst), "the row must still be readable")
	assert.Equal(t, typedRecord{ID: 2}, dst)
	assert.Equal(t, 3, calls)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowScannerFailedRowDiscarded(t *testing.T) {
	want := errors.New("raw rejected")
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, []byte("bad")},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := openScanRows(t, fixture)
	var assigned []int64
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		return sqlext.DefineColumnBinders(
			sqlext.BindColumn(idColumn, func(v int64) error { r.ID = v; assigned = append(assigned, v); return nil }),
			sqlext.BindColumn(nameColumn, func(v string) error { r.Name = v; return nil }),
			sqlext.BindColumn(rawColumn, func(v []byte) error {
				if string(v) == "bad" {
					return want
				}
				r.Raw = v
				return nil
			}),
		)
	})
	require.NoError(t, err)

	require.True(t, rows.Next())
	dst := staleRecord()
	require.ErrorIs(t, scanner.Scan(&dst), want)
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
	assert.Equal(t, []int64{1}, assigned, "earlier callbacks ran before the failing column")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2, Raw: []byte("good")}, dst, "the failed row's name must not leak")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowScannerColumnTypeError(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, "not bytes"},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	require.NoError(t, err)

	dst := staleRecord()
	require.True(t, rows.Next())
	require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnType)
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2, Raw: []byte("good")}, dst, "the failed row's values must not leak")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// The fixture driver reuses one buffer per column, so the second row overwrites
// the bytes it handed out for the first.
func TestTypedRowScannerDetachedBytes(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, []byte("first")},
			{int64(2), adaName, []byte("later")},
		},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	require.NoError(t, err)

	require.True(t, rows.Next())
	var first typedRecord
	require.NoError(t, scanner.Scan(&first))
	require.True(t, rows.Next())
	var second typedRecord
	require.NoError(t, scanner.Scan(&second))

	assert.Equal(t, []byte("first"), first.Raw)
	assert.Equal(t, []byte("later"), second.Raw)
	first.Raw[0] = 'F'
	assert.Equal(t, []byte("later"), second.Raw, "results must not share byte storage")
}

func TestTypedRowScannerLifecycle(t *testing.T) {
	fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(7), adaName, nil}}}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	require.NoError(t, err)

	dst := staleRecord()
	require.Error(t, scanner.Scan(&dst), "scan before Next")
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")

	require.True(t, rows.Next())
	for range 2 {
		got := staleRecord()
		require.NoError(t, scanner.Scan(&got))
		assert.Equal(t, typedRecord{ID: 7, Name: adaName}, got)
	}
	assert.Equal(t, 1, fixture.nextCalls)
	assert.Zero(t, fixture.closeCalls)

	require.NoError(t, rows.Close())
	require.Error(t, scanner.Scan(&dst), "scan after Close")
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
}

// A nil destination is rejected before bind is called or the row is read: the
// callbacks do not run, and before Next or after Close the error is
// ErrColumnMapping rather than the error reading the row would produce.
func TestTypedRowScannerNilDestination(t *testing.T) {
	fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(7), adaName, nil}}}
	rows := openScanRows(t, fixture)
	binds, callbacks := 0, 0
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		binds++
		return sqlext.DefineColumnBinders(
			sqlext.BindColumn(idColumn, func(v int64) error { callbacks++; r.ID = v; return nil }),
			sqlext.BindColumn(nameColumn, func(v string) error { callbacks++; r.Name = v; return nil }),
			sqlext.BindColumn(rawColumn, func(v []byte) error { callbacks++; r.Raw = v; return nil }),
		)
	})
	require.NoError(t, err)

	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "before Next")

	require.True(t, rows.Next())
	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "on the current row")
	assert.Zero(t, binds, "a nil destination must not call bind")
	assert.Zero(t, callbacks, "a nil destination must not read the row")

	got := staleRecord()
	require.NoError(t, scanner.Scan(&got), "the row must still be readable")
	assert.Equal(t, typedRecord{ID: 7, Name: adaName}, got)
	assert.Equal(t, 2, callbacks, "SQL NULL skips the raw callback")

	require.NoError(t, rows.Close())
	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "after Close")
	assert.Equal(t, 1, binds)
	assert.Equal(t, 2, callbacks)
	assert.Equal(t, 1, fixture.nextCalls, "Scan must not advance rows")
	assert.Equal(t, 1, fixture.closeCalls, "only the explicit Close")
}

// The constructor checks rows and bind and reads the result columns, but does
// not call bind.
func TestTypedRowScannerInvalidConstruction(t *testing.T) {
	never := func(*typedRecord) sqlext.ColumnBinders {
		t.Fatal("bind called")
		return nil
	}
	_, err := sqlext.NewTypedRowScanner(nil, never)
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)

	fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}}
	scanner, err := sqlext.NewTypedRowScanner[typedRecord](openScanRows(t, fixture), nil)
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)
	require.Nil(t, scanner)

	scanner, err = sqlext.NewTypedRowScanner(openScanRows(t, fixture), func(*typedRecord) sqlext.ColumnBinders {
		t.Fatal("bind called")
		return nil
	})
	require.NoError(t, err, "bindings are matched by Scan")
	require.NotNil(t, scanner)

	closed := openScanRows(t, &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}})
	require.NoError(t, closed.Close())
	scanner, err = sqlext.NewTypedRowScanner(closed, never)
	require.Error(t, err)
	require.Nil(t, scanner)
}

// Scan matches the bindings before reading the row, so a mapping error is
// ErrColumnMapping before Next and on the current row alike, and leaves the
// destination unchanged without advancing or closing rows.
func TestTypedRowScannerInvalidMapping(t *testing.T) {
	for _, tc := range []struct {
		name string
		bind func(*typedRecord) sqlext.ColumnBinders
	}{
		{"no bindings", func(*typedRecord) sqlext.ColumnBinders { return nil }},
		{"nil binding", func(r *typedRecord) sqlext.ColumnBinders { return append(r.columnBinders()[:2], nil) }},
		{"missing binding", func(r *typedRecord) sqlext.ColumnBinders { return r.columnBinders()[:2] }},
		{"duplicate binding", func(r *typedRecord) sqlext.ColumnBinders {
			binders := r.columnBinders()
			return append(binders[:2], binders[0])
		}},
		{"legacy binder", func(r *typedRecord) sqlext.ColumnBinders {
			return append(r.columnBinders()[:2], sqlext.DefineColumnBinding(rawColumn, sqlext.BindColumnToField(func([]byte) error { return nil })))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(1), adaName, nil}}}
			rows := openScanRows(t, fixture)
			scanner, err := sqlext.NewTypedRowScanner(rows, tc.bind)
			require.NoError(t, err, "bindings are matched by Scan")

			dst := staleRecord()
			require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnMapping, "before Next")
			assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
			require.True(t, rows.Next())
			require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnMapping, "on the current row")
			assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
			assert.Equal(t, 1, fixture.nextCalls)
			assert.Zero(t, fixture.closeCalls)
		})
	}
}

func TestTypedRowScannerUninitialized(t *testing.T) {
	var nilScanner *sqlext.TypedRowScanner[typedRecord]
	var zero sqlext.TypedRowScanner[typedRecord]
	for name, scanner := range map[string]*sqlext.TypedRowScanner[typedRecord]{"nil": nilScanner, "zero": &zero} {
		t.Run(name, func(t *testing.T) {
			dst := staleRecord()
			require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnMapping)
			assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
			require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping)
		})
	}
}
