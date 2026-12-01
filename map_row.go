package sqlext

import (
	"database/sql"
	"fmt"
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

// MapRow reads the next row of rows into a MappedRow keyed by the result
// column names. It reads the names once, with rows.Columns, and rejects a name
// that labels more than one result column before it reads any row, even when
// the result is empty; give such columns distinct aliases in the query. The
// error wraps ErrColumnMapping and names the duplicate and its 1-based column
// positions.
//
// MapRow calls rows.Next at most once. Without a next row it returns
// sql.ErrNoRows, or, when iteration failed, the error reported by rows.Err,
// wrapped. It neither checks for further rows nor calls rows.Close: the caller
// keeps ownership, as with MapRows, and closes rows as usual, also after an
// error. Rows after the mapped one stay unread.
//
// On any error MapRow returns nil: nil rows is rejected with an error that
// wraps ErrColumnMapping, and errors from rows.Columns and rows.Scan are
// returned unchanged. A []byte value is owned by the MappedRow.
func MapRow(rows *sql.Rows) (MappedRow, error) {
	columns, err := resultColumns(rows)
	if err != nil {
		return nil, err
	}

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate rows: %w", err)
		}
		return nil, sql.ErrNoRows
	}

	values, valuePtrs := scanDestinations(len(columns))
	return scanMappedRow(rows, columns, values, valuePtrs)
}

// resultColumns returns the result column names of rows, rejecting nil rows
// and any name that labels more than one column. A MappedRow is keyed by name,
// so a repeated name, such as an id selected from two joined tables, would
// silently keep only one of the values.
func resultColumns(rows *sql.Rows) ([]string, error) {
	if rows == nil {
		return nil, fmt.Errorf("nil rows: %w", ErrColumnMapping)
	}
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	positions := make(map[string]int, len(columns))
	for i, column := range columns {
		if first, exists := positions[column]; exists {
			return nil, fmt.Errorf("duplicate result column %q at positions %d and %d: %w",
				column, first+1, i+1, ErrColumnMapping)
		}
		positions[column] = i
	}

	return columns, nil
}

// scanDestinations returns count value slots and the rows.Scan destinations
// pointing at them. Scan overwrites every slot, so one set serves every row
// of a result.
func scanDestinations(count int) (values, valuePtrs []any) {
	values = make([]any, count)
	valuePtrs = make([]any, count)
	for i := range values {
		valuePtrs[i] = &values[i]
	}
	return values, valuePtrs
}

// scanMappedRow scans the current row of rows into a new MappedRow keyed by
// columns, the result column names in order. values and valuePtrs come from
// scanDestinations and are reused between rows.
//
// The values need no copy: database/sql scans a driver []byte into *any as a
// copy that keeps nil as nil and empty as non-nil empty, and the next Scan
// replaces the slot rather than writing into that copy. Each MappedRow
// therefore owns its bytes and shares no driver memory.
func scanMappedRow(rows *sql.Rows, columns []string, values, valuePtrs []any) (MappedRow, error) {
	if err := rows.Scan(valuePtrs...); err != nil {
		return nil, err
	}

	rowMap := make(MappedRow, len(columns))
	for i, column := range columns {
		rowMap[Column(column)] = values[i]
	}

	return rowMap, nil
}
