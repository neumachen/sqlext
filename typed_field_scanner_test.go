package sqlext_test

import (
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// typedRecordFields are the record-independent counterpart of
// typedRecord.columnBinders: defined once and shared by every scanner below.
// R and V are inferred from the func literals.
var typedRecordFields = []sqlext.FieldBinding[typedRecord]{
	sqlext.BindField(idColumn, func(r *typedRecord, v int64) error { r.ID = v; return nil }),
	sqlext.BindField(nameColumn, func(r *typedRecord, v string) error { r.Name = v; return nil }),
	sqlext.BindField(rawColumn, func(r *typedRecord, v []byte) error { r.Raw = v; return nil }),
}

// countingFields records the order in which setters run and fails the raw
// setter for the value "bad".
func countingFields(calls *[]sqlext.Column, rawErr error) []sqlext.FieldBinding[typedRecord] {
	return []sqlext.FieldBinding[typedRecord]{
		sqlext.BindField(idColumn, func(r *typedRecord, v int64) error {
			*calls = append(*calls, idColumn)
			r.ID = v
			return nil
		}),
		sqlext.BindField(nameColumn, func(r *typedRecord, v string) error {
			*calls = append(*calls, nameColumn)
			r.Name = v
			return nil
		}),
		sqlext.BindField(rawColumn, func(r *typedRecord, v []byte) error {
			*calls = append(*calls, rawColumn)
			if string(v) == "bad" {
				return rawErr
			}
			r.Raw = v
			return nil
		}),
	}
}

// NULL columns of a later row and a reused, prepopulated destination keep
// neither the previous row's values nor the destination's; distinct
// destinations stay distinct and share no bytes, although the fixture reuses
// one driver buffer per column.
func TestTypedFieldScannerNullAndStale(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{rawColumn, nameColumn, idColumn},
		values: [][]driver.Value{
			{[]byte("first"), adaName, int64(1)},
			{nil, nil, int64(2)},
			{[]byte("third"), adaName, int64(3)},
		},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, typedRecordFields...)
	require.NoError(t, err)
	require.Zero(t, fixture.nextCalls)

	require.True(t, rows.Next())
	var first typedRecord
	require.NoError(t, scanner.Scan(&first))
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("first")}, first)

	require.True(t, rows.Next())
	second := staleRecord()
	require.NoError(t, scanner.Scan(&second))
	assert.Equal(t, typedRecord{ID: 2}, second, "NULL columns must keep neither the previous row nor the stale destination")

	require.True(t, rows.Next())
	var third typedRecord
	require.NoError(t, scanner.Scan(&third))
	assert.Equal(t, typedRecord{ID: 3, Name: adaName, Raw: []byte("third")}, third)
	assert.Equal(t, []byte("first"), first.Raw, "later rows must not overwrite earlier results")
	first.Raw[0] = 'F'
	assert.Equal(t, []byte("third"), third.Raw, "results must not share byte storage")

	assert.Equal(t, 3, fixture.nextCalls, "Scan must not advance rows")
	assert.Zero(t, fixture.closeCalls, "Scan must not close rows")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// A column type error is reported while the row is read into the slots, before
// any setter runs; the next row does not see the failed row's values.
func TestTypedFieldScannerScanError(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, true},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := openScanRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, countingFields(&calls, nil)...)
	require.NoError(t, err)

	require.True(t, rows.Next())
	dst := staleRecord()
	require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnType)
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
	assert.Empty(t, calls, "a column type error must run no setter")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2, Raw: []byte("good")}, dst, "the failed row's name must not leak")
	assert.Equal(t, []sqlext.Column{idColumn, rawColumn}, calls, "setters run in column order; NULL skips name")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// A setter error for the last column comes after earlier setters wrote to the
// record; the record is discarded, so the destination is unchanged and the
// next row does not see those writes.
func TestTypedFieldScannerLateSetterError(t *testing.T) {
	want := errors.New("raw rejected")
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, []byte("bad")},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := openScanRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, countingFields(&calls, want)...)
	require.NoError(t, err)

	require.True(t, rows.Next())
	dst := staleRecord()
	err = scanner.Scan(&dst)
	require.ErrorIs(t, err, want)
	require.ErrorContains(t, err, `column "raw" setter`)
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
	assert.Equal(t, []sqlext.Column{idColumn, nameColumn, rawColumn}, calls, "earlier setters ran before the failing one")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2, Raw: []byte("good")}, dst, "the failed row's name must not leak")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// A nil destination is rejected before the row is read; the row stays
// readable.
func TestTypedFieldScannerNilDestination(t *testing.T) {
	fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(7), adaName, nil}}}
	rows := openScanRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, countingFields(&calls, nil)...)
	require.NoError(t, err)

	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "before Next")
	require.True(t, rows.Next())
	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "on the current row")
	assert.Empty(t, calls, "a nil destination must not read the row")

	got := staleRecord()
	require.NoError(t, scanner.Scan(&got))
	assert.Equal(t, typedRecord{ID: 7, Name: adaName}, got)
	require.NoError(t, rows.Close())
	require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping, "after Close")
	assert.Equal(t, 1, fixture.nextCalls)
}

// The same bindings serve two scanners at once: each scanner has its own
// slots, so interleaved scans over distinct result sets do not mix rows.
func TestTypedFieldScannerSharedBindings(t *testing.T) {
	newRows := func(raw string, id int64) *scanFixture {
		return &scanFixture{
			columns: []string{idColumn, nameColumn, rawColumn},
			values:  [][]driver.Value{{id, raw, []byte(raw)}, {id + 1, nil, nil}},
		}
	}
	rowsA := openScanRows(t, newRows("a", 10))
	rowsB := openScanRows(t, newRows("b", 20))
	scannerA, err := sqlext.NewTypedRowScannerWithFields(rowsA, typedRecordFields...)
	require.NoError(t, err)
	scannerB, err := sqlext.NewTypedRowScannerWithFields(rowsB, typedRecordFields...)
	require.NoError(t, err)

	var gotA, gotB []typedRecord
	for rowsA.Next() && rowsB.Next() {
		var a, b typedRecord
		require.NoError(t, scannerA.Scan(&a))
		require.NoError(t, scannerB.Scan(&b))
		gotA, gotB = append(gotA, a), append(gotB, b)
	}
	require.NoError(t, rowsA.Err())
	require.NoError(t, rowsB.Err())
	assert.Equal(t, []typedRecord{{ID: 10, Name: "a", Raw: []byte("a")}, {ID: 11}}, gotA)
	assert.Equal(t, []typedRecord{{ID: 20, Name: "b", Raw: []byte("b")}, {ID: 21}}, gotB)
}

// Setters may be method expressions, and BindNullableField observes SQL NULL;
// T, R and V are all inferred without explicit type arguments.
type inferredRecord struct {
	ID   int64
	Name sqlext.ColumnValue[string]
}

func (r *inferredRecord) setID(v int64) error { r.ID = v; return nil }

func TestTypedFieldScannerInference(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{nameColumn, idColumn},
		values:  [][]driver.Value{{adaName, int64(1)}, {nil, int64(2)}},
	}
	rows := openScanRows(t, fixture)
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows,
		sqlext.BindField(idColumn, (*inferredRecord).setID),
		sqlext.BindNullableField(nameColumn, func(r *inferredRecord, v sqlext.ColumnValue[string]) error {
			r.Name = v
			return nil
		}),
	)
	require.NoError(t, err)

	var got []inferredRecord
	for rows.Next() {
		var record inferredRecord
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	require.Len(t, got, 2)
	assert.Equal(t, int64(1), got[0].ID)
	assert.Equal(t, adaName, got[0].Name.Value())
	assert.False(t, got[0].Name.IsNull())
	assert.Equal(t, int64(2), got[1].ID)
	assert.True(t, got[1].Name.IsNull(), "BindNullableField must pass SQL NULL to the setter")
}

// Bindings are validated and matched once, by the constructor, without
// reading or advancing rows.
func TestTypedFieldScannerInvalidMapping(t *testing.T) {
	var nilSetter func(*typedRecord, []byte) error
	for _, tc := range []struct {
		name   string
		fields []sqlext.FieldBinding[typedRecord]
	}{
		{"no fields", nil},
		{"missing field", typedRecordFields[:2]},
		{"duplicate field", append(typedRecordFields[:2:2], typedRecordFields[0])},
		{"extra field", append(typedRecordFields[:3:3], sqlext.BindField(otherColumn, func(*typedRecord, int64) error { return nil }))},
		{"zero field", append(typedRecordFields[:2:2], sqlext.FieldBinding[typedRecord]{})},
		{"nil setter", append(typedRecordFields[:2:2], sqlext.BindField(rawColumn, nilSetter))},
		{"nil nullable setter", append(typedRecordFields[:2:2], sqlext.BindNullableField[typedRecord, []byte](rawColumn, nil))},
		{"empty column", append(typedRecordFields[:2:2], sqlext.BindField("", func(*typedRecord, []byte) error { return nil }))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}, values: [][]driver.Value{{int64(1), adaName, nil}}}
			scanner, err := sqlext.NewTypedRowScannerWithFields(openScanRows(t, fixture), tc.fields...)
			require.ErrorIs(t, err, sqlext.ErrColumnMapping)
			assert.Nil(t, scanner)
			assert.Zero(t, fixture.nextCalls)
		})
	}

	_, err := sqlext.NewTypedRowScannerWithFields(nil, typedRecordFields...)
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)

	closed := openScanRows(t, &scanFixture{columns: []string{idColumn, nameColumn, rawColumn}})
	require.NoError(t, closed.Close())
	scanner, err := sqlext.NewTypedRowScannerWithFields(closed, typedRecordFields...)
	require.Error(t, err)
	assert.Nil(t, scanner)
}

// The slots hold a row only while Scan runs: they are clear after a successful
// scan, after a column type error and after a setter error.
func TestTypedFieldScannerClearsSlots(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values: [][]driver.Value{
			{int64(1), adaName, []byte("good")},
			{int64(2), adaName, true},
			{int64(3), adaName, []byte("bad")},
		},
	}
	rows := openScanRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, countingFields(&calls, errors.New("rejected"))...)
	require.NoError(t, err)
	require.True(t, sqlext.FieldSlotsClear(scanner), "new slots")

	var dst typedRecord
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.True(t, sqlext.FieldSlotsClear(scanner), "after a successful scan")
	require.True(t, rows.Next())
	require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnType)
	assert.True(t, sqlext.FieldSlotsClear(scanner), "after a column type error")
	require.True(t, rows.Next())
	require.Error(t, scanner.Scan(&dst))
	assert.True(t, sqlext.FieldSlotsClear(scanner), "after a setter error")
	assert.Equal(t, typedRecord{ID: 1, Name: adaName, Raw: []byte("good")}, dst)
}
