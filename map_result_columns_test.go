package sqlext_test

import (
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

// mappers runs the same checks against MapRow and MapRows, which share the
// result column validation. Each returns the mapped rows as a MappedRows.
var mappers = []struct {
	name string
	run  func(*sql.Rows) (sqlext.MappedRows, error)
}{
	{
		name: "MapRow",
		run: func(rows *sql.Rows) (sqlext.MappedRows, error) {
			row, err := sqlext.MapRow(rows)
			if row == nil {
				return nil, err
			}
			return sqlext.MappedRows{row}, err
		},
	},
	{name: "MapRows", run: sqlext.MapRows},
}

// A mapped row is keyed by name, so a repeated result column label would keep
// only one of the values. Both mappers must reject it before reading a row,
// including from an empty result.
func TestMapRejectsDuplicateResultColumns(t *testing.T) {
	tests := []struct {
		name      string
		columns   []string
		values    [][]driver.Value
		duplicate string
	}{
		{
			name:      "with rows",
			columns:   []string{idColumn, nameColumn, idColumn},
			values:    [][]driver.Value{{int64(1), adaName, int64(2)}},
			duplicate: `"id" at positions 1 and 3`,
		},
		{
			name:      "empty result",
			columns:   []string{idColumn, nameColumn, idColumn},
			duplicate: `"id" at positions 1 and 3`,
		},
		{
			name:      "first repeat is reported",
			columns:   []string{idColumn, nameColumn, nameColumn, idColumn},
			values:    [][]driver.Value{{int64(1), adaName, adaName, int64(2)}},
			duplicate: `"name" at positions 2 and 3`,
		},
	}

	for _, mapper := range mappers {
		for _, tt := range tests {
			t.Run(mapper.name+"/"+tt.name, func(t *testing.T) {
				fixture := &scantest.Fixture{Columns: tt.columns, Values: tt.values}
				rows := scantest.OpenRows(t, fixture)

				mapped, err := mapper.run(rows)

				require.ErrorIs(t, err, sqlext.ErrColumnMapping)
				require.ErrorContains(t, err, tt.duplicate)
				assert.Nil(t, mapped)
				assert.Zero(t, fixture.NextCalls, "duplicates must be rejected before Next")
				assert.Zero(t, fixture.CloseCalls, "the caller owns rows.Close")
			})
		}
	}
}

// Like NewRowScanner, both mappers reject nil rows as a mapping error instead
// of dereferencing it.
func TestMapRejectsNilRows(t *testing.T) {
	for _, mapper := range mappers {
		t.Run(mapper.name, func(t *testing.T) {
			mapped, err := mapper.run(nil)

			require.ErrorIs(t, err, sqlext.ErrColumnMapping)
			require.ErrorContains(t, err, "nil rows")
			assert.Nil(t, mapped)
		})
	}
}

// Distinct aliases, including names that differ only in case, are distinct
// columns and keep their own values.
func TestMapKeepsDistinctResultColumns(t *testing.T) {
	const (
		customerID = "customer_id"
		orderID    = "order_id"
		upperID    = "ID"
	)
	fixture := func() *scantest.Fixture {
		return &scantest.Fixture{
			Columns: []string{customerID, orderID, idColumn, upperID},
			Values:  [][]driver.Value{{int64(1), int64(2), int64(3), int64(4)}},
		}
	}
	want := sqlext.MappedRows{
		{customerID: int64(1), orderID: int64(2), idColumn: int64(3), upperID: int64(4)},
	}

	for _, mapper := range mappers {
		t.Run(mapper.name, func(t *testing.T) {
			rows := scantest.OpenRows(t, fixture())

			mapped, err := mapper.run(rows)

			require.NoError(t, err)
			assert.Equal(t, want, mapped)
		})
	}
}
