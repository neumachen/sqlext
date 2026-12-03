package sqlext_test

import (
	"database/sql/driver"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const activeColumn = "active"

// SQL NULL in a not-nullable column fails the row after the earlier setters
// wrote to the scratch record, without calling the not-nullable setter, and
// leaves the prepopulated destination unchanged; the next row is not affected.
func TestRowScannerNotNullableNull(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, rawColumn},
		Values: [][]driver.Value{
			{int64(1), adaName, nil},
			{int64(2), adaName, []byte("good")},
		},
	}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField(idColumn, func(r *typedRecord, v int64) error {
			calls = append(calls, idColumn)
			r.ID = v
			return nil
		}),
		sqlext.BindField(nameColumn, func(r *typedRecord, v string) error {
			calls = append(calls, nameColumn)
			r.Name = v
			return nil
		}),
		sqlext.BindNotNullable(rawColumn, func(r *typedRecord, v []byte) error {
			calls = append(calls, rawColumn)
			r.Raw = v
			return nil
		}),
	)
	require.NoError(t, err)

	require.True(t, rows.Next())
	dst := staleRecord()
	err = scanner.Scan(&dst)
	require.ErrorIs(t, err, sqlext.ErrUnexpectedNull)
	require.ErrorContains(t, err, `column "raw"`)
	assert.Equal(t, staleRecord(), dst, "a failed scan must leave the destination unchanged")
	assert.Equal(t, []sqlext.Column{idColumn, nameColumn}, calls, "earlier setters ran; the not-nullable setter must not run for NULL")
	assert.True(t, sqlext.FieldSlotsClear(scanner), "after a NULL not-nullable column")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, typedRecord{ID: 2, Name: adaName, Raw: []byte("good")}, dst)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

// notNullableZeroRecord holds the valid zero values of several column types.
type notNullableZeroRecord struct {
	ID     int64
	Name   string
	Active bool
	Raw    []byte
}

// Valid zero values are data, not NULL: they reach the not-nullable setters.
func TestRowScannerNotNullableZeroValues(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, activeColumn, rawColumn},
		Values:  [][]driver.Value{{int64(0), "", false, []byte{}}},
	}
	rows := scantest.OpenRows(t, fixture)
	var calls []sqlext.Column
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindNotNullable(idColumn, func(r *notNullableZeroRecord, v int64) error {
			calls = append(calls, idColumn)
			r.ID = v
			return nil
		}),
		sqlext.BindNotNullable(nameColumn, func(r *notNullableZeroRecord, v string) error {
			calls = append(calls, nameColumn)
			r.Name = v
			return nil
		}),
		sqlext.BindNotNullable(activeColumn, func(r *notNullableZeroRecord, v bool) error {
			calls = append(calls, activeColumn)
			r.Active = v
			return nil
		}),
		sqlext.BindNotNullable(rawColumn, func(r *notNullableZeroRecord, v []byte) error {
			calls = append(calls, rawColumn)
			r.Raw = v
			return nil
		}),
	)
	require.NoError(t, err)

	require.True(t, rows.Next())
	dst := notNullableZeroRecord{ID: 99, Name: "stale", Active: true, Raw: []byte("stale")}
	require.NoError(t, scanner.Scan(&dst))
	assert.Equal(t, notNullableZeroRecord{Raw: []byte{}}, dst)
	assert.NotNil(t, dst.Raw, "an empty []byte is data, not NULL")
	assert.Equal(t, []sqlext.Column{idColumn, nameColumn, activeColumn, rawColumn}, calls, "every not-nullable setter must run for a valid zero value")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}
