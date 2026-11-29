package sqlext

import (
	"database/sql"
	"fmt"
	"slices"
)

// TypedRowScanner maps the rows of one result set to values of type T. Every
// Scan builds a new zero T and new bindings for it, so a field whose column is
// SQL NULL in the current row, or whose callback did not run because an
// earlier column failed, never keeps a value from a previous row.
//
// Call rows.Next before Scan. The caller owns iteration, rows.Err and
// rows.Close. Construct another scanner after NextResultSet. A scanner must
// not be used concurrently.
type TypedRowScanner[T any] struct {
	rows *sql.Rows
	bind func(*T) ColumnBinders
	// columns is the result set's column names, read once by the constructor.
	columns []string
}

// NewTypedRowScanner checks rows and bind and reads the result columns. It
// does not call bind: bindings are built and matched to the columns by every
// Scan, so a mapping error is reported by Scan, not here, and a result set
// with no rows is never checked against bind.
//
// bind receives a pointer to the record of one Scan and must return bindings
// for exactly the result columns, matched one-to-one by name, whose callbacks
// write to fields of that record, typically a method expression such as
// (*Customer).ColumnBinders. Writes elsewhere are not part of the result and
// are not undone when Scan fails. bind must not retain the pointer.
func NewTypedRowScanner[T any](rows *sql.Rows, bind func(*T) ColumnBinders) (*TypedRowScanner[T], error) {
	if rows == nil {
		return nil, fmt.Errorf("nil rows: %w", ErrColumnMapping)
	}
	if bind == nil {
		return nil, fmt.Errorf("nil bind func: %w", ErrColumnMapping)
	}
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read result columns: %w", err)
	}
	return &TypedRowScanner[T]{rows: rows, bind: bind, columns: slices.Clone(columns)}, nil
}

// Scan assigns the current row to a new record and, only if that succeeds,
// copies the record to *dst. It does not advance or close rows.
//
// Scan first rejects a nil dst with ErrColumnMapping, without calling bind or
// reading the row. It then calls bind with a pointer to a zero T and matches
// the returned bindings to the result columns; a mapping error wraps
// ErrColumnMapping and is returned before the row is read. The record is
// zeroed again after bind returns, so values bind itself writes into it are
// not part of the result. Callbacks run in result-column order.
//
// The copy is a shallow Go value copy that replaces all of *dst: pointers,
// slices and maps in T are shared with whatever the callbacks stored, although
// []byte values from BindColumn and BindNullableColumn are already copies of
// the driver's data. On any error Scan leaves *dst unchanged and discards the
// record; side effects the callbacks have beyond the record are not undone.
func (s *TypedRowScanner[T]) Scan(dst *T) error {
	if s == nil || s.rows == nil || s.bind == nil {
		return fmt.Errorf("uninitialized typed row scanner: %w", ErrColumnMapping)
	}
	if dst == nil {
		return fmt.Errorf("nil scan destination: %w", ErrColumnMapping)
	}
	record := new(T)
	scanner, err := matchColumns(s.rows, s.columns, s.bind(record))
	if err != nil {
		return err
	}
	var zero T
	*record = zero
	if err := scanner.scan(); err != nil {
		return err
	}
	*dst = *record
	return nil
}
