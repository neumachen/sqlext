package sqlext_test

import (
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rawColumn = "raw"

// typedRecord binds with BindField throughout, so SQL NULL skips the setter:
// a NULL column leaves its field at the zero value of the new record, never
// at a previous row's value.
type typedRecord struct {
	ID   int64
	Name string
	Raw  []byte
}

// typedRecordFields are defined once and shared by every scanner below. R and
// V are inferred from the func literals.
var typedRecordFields = []sqlext.FieldBinding[typedRecord]{
	sqlext.BindField(idColumn, func(r *typedRecord, v int64) error { r.ID = v; return nil }),
	sqlext.BindField(nameColumn, func(r *typedRecord, v string) error { r.Name = v; return nil }),
	sqlext.BindField(rawColumn, func(r *typedRecord, v []byte) error { r.Raw = v; return nil }),
}

// staleRecord is a prepopulated destination: a Scan that fails must leave it
// exactly as it is, and one that succeeds must replace all of it.
func staleRecord() typedRecord {
	return typedRecord{ID: 99, Name: "stale", Raw: []byte("stale")}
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
func TestRowScannerNullAndStale(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{rawColumn, nameColumn, idColumn},
		Values: [][]driver.Value{
			{[]byte("first"), adaName, int64(1)},
			{nil, nil, int64(2)},
			{[]byte("third"), adaName, int64(3)},
		},
	}
	rows := scantest.OpenRows(t, fixture)
	scanner, err := sqlext.NewRowScanner(rows, typedRecordFields...)
	require.NoError(t, err)
	require.Zero(t, fixture.NextCalls)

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

	assert.Equal(t, 3, fixture.NextCalls, "Scan must not advance rows")
	assert.Zero(t, fixture.CloseCalls, "Scan must not close rows")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// A column type error is reported while the row is read into the slots, before
// any setter runs; the next row does not see the failed row's values.
func TestRowScannerScanError(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, rawColumn},
		Values: [][]driver.Value{
			{int64(1), adaName, true},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(rows, countingFields(&calls, nil)...)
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
func TestRowScannerLateSetterError(t *testing.T) {
	want := errors.New("raw rejected")
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, rawColumn},
		Values: [][]driver.Value{
			{int64(1), adaName, []byte("bad")},
			{int64(2), nil, []byte("good")},
		},
	}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(rows, countingFields(&calls, want)...)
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

// Scan before Next and after Close fails and leaves the destination
// unchanged; Scan may repeat on the current row and never advances or closes
// rows.
func TestRowScannerLifecycle(t *testing.T) {
	fixture := &scantest.Fixture{Columns: []string{idColumn, nameColumn, rawColumn}, Values: [][]driver.Value{{int64(7), adaName, nil}}}
	rows := scantest.OpenRows(t, fixture)
	scanner, err := sqlext.NewRowScanner(rows, typedRecordFields...)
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
	assert.Equal(t, 1, fixture.NextCalls)
	assert.Zero(t, fixture.CloseCalls)

	require.NoError(t, rows.Close())
	require.Error(t, scanner.Scan(&dst), "scan after Close")
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
}

// A scanner over a result set without rows is valid; the caller sees the end
// of the rows, or the iteration error, through rows.Next and rows.Err.
func TestRowScannerEmptyAndIterationError(t *testing.T) {
	want := errors.New("iteration failed")
	for name, iterationErr := range map[string]error{"empty": nil, "iteration error": want} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{idColumn, nameColumn, rawColumn}, IterationErr: iterationErr})
			scanner, err := sqlext.NewRowScanner(rows, typedRecordFields...)
			require.NoError(t, err)
			require.NotNil(t, scanner)
			require.False(t, rows.Next())
			require.ErrorIs(t, rows.Err(), iterationErr)
		})
	}
}

// A nil destination is rejected before the row is read; the row stays
// readable.
func TestRowScannerNilDestination(t *testing.T) {
	fixture := &scantest.Fixture{Columns: []string{idColumn, nameColumn, rawColumn}, Values: [][]driver.Value{{int64(7), adaName, nil}}}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(rows, countingFields(&calls, nil)...)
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
	assert.Equal(t, 1, fixture.NextCalls)
}

// The same bindings serve two scanners at once: each scanner has its own
// slots, so interleaved scans over distinct result sets do not mix rows.
func TestRowScannerSharedBindings(t *testing.T) {
	newRows := func(raw string, id int64) *scantest.Fixture {
		return &scantest.Fixture{
			Columns: []string{idColumn, nameColumn, rawColumn},
			Values:  [][]driver.Value{{id, raw, []byte(raw)}, {id + 1, nil, nil}},
		}
	}
	rowsA := scantest.OpenRows(t, newRows("a", 10))
	rowsB := scantest.OpenRows(t, newRows("b", 20))
	scannerA, err := sqlext.NewRowScanner(rowsA, typedRecordFields...)
	require.NoError(t, err)
	scannerB, err := sqlext.NewRowScanner(rowsB, typedRecordFields...)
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

func (i *inferredRecord) setID(v int64) error { i.ID = v; return nil }

func TestRowScannerInference(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{nameColumn, idColumn},
		Values:  [][]driver.Value{{adaName, int64(1)}, {nil, int64(2)}},
	}
	rows := scantest.OpenRows(t, fixture)
	scanner, err := sqlext.NewRowScanner(
		rows,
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
func TestRowScannerInvalidMapping(t *testing.T) {
	var nilSetter func(*typedRecord, []byte) error
	columns := []string{idColumn, nameColumn, rawColumn}
	for _, tc := range []struct {
		name    string
		columns []string
		fields  []sqlext.FieldBinding[typedRecord]
	}{
		{"no fields", columns, nil},
		{"missing field", columns, typedRecordFields[:2]},
		{"duplicate field", columns, append(typedRecordFields[:2:2], typedRecordFields[0])},
		{"extra field", columns, append(typedRecordFields[:3:3], sqlext.BindField(otherColumn, func(*typedRecord, int64) error { return nil }))},
		{"zero field", columns, append(typedRecordFields[:2:2], sqlext.FieldBinding[typedRecord]{})},
		{"nil setter", columns, append(typedRecordFields[:2:2], sqlext.BindField(rawColumn, nilSetter))},
		{"nil nullable setter", columns, append(typedRecordFields[:2:2], sqlext.BindNullableField[typedRecord, []byte](rawColumn, nil))},
		{"nil not-nullable setter", columns, append(typedRecordFields[:2:2], sqlext.BindNotNullable(rawColumn, nilSetter))},
		{"empty column", columns, append(typedRecordFields[:2:2], sqlext.BindField("", func(*typedRecord, []byte) error { return nil }))},
		{"duplicate results", []string{idColumn, nameColumn, idColumn}, typedRecordFields},
		{"unbound result", []string{idColumn, nameColumn, otherColumn}, typedRecordFields},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &scantest.Fixture{Columns: tc.columns}
			scanner, err := sqlext.NewRowScanner(scantest.OpenRows(t, fixture), tc.fields...)
			require.ErrorIs(t, err, sqlext.ErrColumnMapping)
			assert.Nil(t, scanner)
			assert.Zero(t, fixture.NextCalls)
			assert.Zero(t, fixture.CloseCalls)
		})
	}

	_, err := sqlext.NewRowScanner(nil, typedRecordFields...)
	require.ErrorIs(t, err, sqlext.ErrColumnMapping)

	closed := scantest.OpenRows(t, &scantest.Fixture{Columns: columns})
	require.NoError(t, closed.Close())
	scanner, err := sqlext.NewRowScanner(closed, typedRecordFields...)
	require.Error(t, err)
	assert.Nil(t, scanner)
}

func TestRowScannerUninitialized(t *testing.T) {
	var nilScanner *sqlext.RowScanner[typedRecord]
	var zero sqlext.RowScanner[typedRecord]
	for name, scanner := range map[string]*sqlext.RowScanner[typedRecord]{"nil": nilScanner, "zero": &zero} {
		t.Run(name, func(t *testing.T) {
			dst := staleRecord()
			require.ErrorIs(t, scanner.Scan(&dst), sqlext.ErrColumnMapping)
			assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
			require.ErrorIs(t, scanner.Scan(nil), sqlext.ErrColumnMapping)
		})
	}
}

// The slots hold a row only while Scan runs: they are clear after a successful
// scan, after a column type error and after a setter error.
func TestRowScannerClearsSlots(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, rawColumn},
		Values: [][]driver.Value{
			{int64(1), adaName, []byte("good")},
			{int64(2), adaName, true},
			{int64(3), adaName, []byte("bad")},
		},
	}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(rows, countingFields(&calls, errors.New("rejected"))...)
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
