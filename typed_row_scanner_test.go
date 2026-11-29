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

// probeTypedRecord wraps typedRecord.columnBinders and keeps the scratch
// pointer so tests can check that Scan clears it. Real factories must not
// retain the pointer.
func probeTypedRecord(calls *int, scratch **typedRecord) func(*typedRecord) sqlext.ColumnBinders {
	return func(r *typedRecord) sqlext.ColumnBinders {
		*calls++
		*scratch = r
		return r.columnBinders()
	}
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
	calls := 0
	var scratch *typedRecord
	scanner, err := sqlext.NewTypedRowScanner(rows, probeTypedRecord(&calls, &scratch))
	require.NoError(t, err)
	require.Zero(t, fixture.nextCalls)

	require.True(t, rows.Next())
	first, err := scanner.Scan()
	require.NoError(t, err)
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, first)
	assert.Equal(t, typedRecord{}, *scratch, "scratch must be cleared after a successful scan")

	require.True(t, rows.Next())
	second, err := scanner.Scan()
	require.NoError(t, err)
	assert.Equal(t, typedRecord{ID: 2}, second, "NULL columns must not keep the previous row's values")
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, first)
	assert.Equal(t, typedRecord{}, *scratch)

	assert.Equal(t, 1, calls, "bindings must be built once and reused")
	assert.Equal(t, 2, fixture.nextCalls, "Scan must not advance rows")
	assert.Zero(t, fixture.closeCalls, "Scan must not close rows")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// Every scan starts from the zero record, including the first, so values the
// factory wrote into the record while binding never reach a result.
func TestTypedRowScannerFirstScanStartsZeroed(t *testing.T) {
	fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(1), nil, nil}}}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		r.Name = "set while binding"
		return r.columnBinders()
	})
	require.NoError(t, err)
	require.True(t, rows.Next())
	got, err := scanner.Scan()
	require.NoError(t, err)
	assert.Equal(t, typedRecord{ID: 1}, got)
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
	var scratch *typedRecord
	var assigned []int64
	scanner, err := sqlext.NewTypedRowScanner(rows, func(r *typedRecord) sqlext.ColumnBinders {
		scratch = r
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
	failed, err := scanner.Scan()
	require.ErrorIs(t, err, want)
	assert.Zero(t, failed, "a failed scan must return the zero record")
	assert.Equal(t, []int64{1}, assigned, "earlier callbacks ran before the failing column")
	assert.Equal(t, typedRecord{}, *scratch, "scratch must be cleared after a failed scan")

	require.True(t, rows.Next())
	next, err := scanner.Scan()
	require.NoError(t, err)
	assert.Equal(t, typedRecord{ID: 2, Raw: []byte("good")}, next, "the failed row's name must not leak")
	assert.Equal(t, typedRecord{}, *scratch)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowScannerColumnTypeError(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values:  [][]driver.Value{{int64(1), adaName, "not bytes"}},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	require.NoError(t, err)
	require.True(t, rows.Next())
	got, err := scanner.Scan()
	require.ErrorIs(t, err, sqlext.ErrColumnType)
	assert.Zero(t, got)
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
	first, err := scanner.Scan()
	require.NoError(t, err)
	require.True(t, rows.Next())
	second, err := scanner.Scan()
	require.NoError(t, err)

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

	got, err := scanner.Scan()
	require.Error(t, err, "scan before Next")
	assert.Zero(t, got)

	require.True(t, rows.Next())
	for range 2 {
		got, err = scanner.Scan()
		require.NoError(t, err)
		assert.Equal(t, typedRecord{ID: 7, Name: adaName}, got)
	}
	assert.Equal(t, 1, fixture.nextCalls)
	assert.Zero(t, fixture.closeCalls)

	require.NoError(t, rows.Close())
	got, err = scanner.Scan()
	require.Error(t, err, "scan after Close")
	assert.Zero(t, got)
}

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
			got, gotErr := sqlext.NewTypedRowScanner(openScanRows(t, fixture), tc.bind)
			require.ErrorIs(t, gotErr, sqlext.ErrColumnMapping)
			require.Nil(t, got)
			assert.Zero(t, fixture.nextCalls)
			assert.Zero(t, fixture.closeCalls)
		})
	}

	closed := openScanRows(t, &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}})
	require.NoError(t, closed.Close())
	scanner, err = sqlext.NewTypedRowScanner(closed, (*typedRecord).columnBinders)
	require.Error(t, err)
	require.Nil(t, scanner)
}

func TestTypedRowScannerUninitialized(t *testing.T) {
	var nilScanner *sqlext.TypedRowScanner[typedRecord]
	got, err := nilScanner.Scan()
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)
	assert.Zero(t, got)

	var zero sqlext.TypedRowScanner[typedRecord]
	got, err = zero.Scan()
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)
	assert.Zero(t, got)
}
