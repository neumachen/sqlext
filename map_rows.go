package sqlext

import (
	"database/sql"
	"fmt"
)

// MappedRows holds the rows of a result set in the order they were read.
type MappedRows []MappedRow

// Columns returns the column names of the first row, in unspecified order, or
// nil when there are no rows. Every row from MapRows has the same columns.
func (m MappedRows) Columns() Columns {
	if len(m) < 1 {
		return nil
	}

	return m[0].Columns()
}

// MapRows reads every remaining row of rows into a MappedRows, keyed by the
// result column names. MapRows does not call rows.Close: the caller keeps
// ownership and closes rows as usual. database/sql may close rows itself, as
// it does after Next has read the last row, but not when MapRows stops at a
// scan error.
// With no rows it returns an empty, non-nil MappedRows.
//
// On any error MapRows returns nil and no partial result: errors from
// rows.Columns and rows.Scan are returned unchanged, and an iteration error
// reported by rows.Err is wrapped.
func MapRows(rows *sql.Rows) (MappedRows, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	count := len(columns)
	values := make([]any, count)
	valuePtrs := make([]any, count)

	result := make(MappedRows, 0)

	for rows.Next() {
		for i := range columns {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, err
		}

		rowMap := make(MappedRow)
		for i, column := range columns {
			val := values[i]
			if b, ok := val.([]byte); ok {
				// The copy gives each mapped row its own bytes.
				rowMap[Column(column)] = append([]byte(nil), b...)
			} else {
				rowMap[Column(column)] = val
			}
		}

		result = append(result, rowMap)
	}

	// Next returns false both at the end of the rows and when the driver
	// fails mid-iteration; only Err tells them apart. Returning the rows read
	// so far would present a truncated result as complete.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rows: %w", err)
	}

	return result, nil
}
