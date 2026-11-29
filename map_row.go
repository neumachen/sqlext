package sqlext

import (
	"database/sql"
)

// MappedRow holds one result row as column name to value. Values are the
// driver values database/sql scans into *any, without conversion, and SQL NULL
// is nil. Indexing returns nil both for a column holding NULL and for a column
// the row does not have; use Get or HasColumn to tell them apart.
type MappedRow map[Column]any

// Columns returns the row's column names, or nil for an empty row. The order
// is unspecified and may differ between calls.
func (m MappedRow) Columns() Columns {
	if len(m) < 1 {
		return nil
	}
	columns := make(Columns, 0, len(m))
	for column := range m {
		columns = append(columns, column)
	}

	return columns
}

// HasColumn reports whether the row has column, including a column holding
// NULL.
func (m MappedRow) HasColumn(column Column) bool {
	_, ok := m[column]
	return ok
}

// Get returns the value of column and whether the row has that column: a
// column holding NULL returns (nil, true), a missing column (nil, false).
func (m MappedRow) Get(column Column) (any, bool) {
	v, ok := m[column]
	return v, ok
}

// MapRow scans row into a MappedRow keyed by columns, which must name the
// row's result columns in order, one name per column. Errors from row.Scan,
// including sql.ErrNoRows and a column count mismatch, are returned unchanged.
// A []byte value is owned by the MappedRow: database/sql copies the bytes it
// scans into *any.
func MapRow(row *sql.Row, columns Columns) (MappedRow, error) {
	values := make([]any, len(columns))
	for i := range values {
		values[i] = new(any)
	}

	err := row.Scan(values...)
	if err != nil {
		return nil, err
	}

	rowData := make(MappedRow)
	for i, column := range columns {
		rowData[column] = *(values[i].(*any))
	}

	return rowData, nil
}
