package sqlext

import (
	"database/sql"
	"fmt"
)

// TypedRowScanner maps one result set to values of type T. It is an opt-in
// alternative to resetting a record by hand before each RowScanner.Scan: a
// field whose column is SQL NULL in the current row, or whose callback did not
// run because an earlier column failed, never keeps a value from a previous
// row.
//
// Call rows.Next before Scan. The caller owns iteration, rows.Err and
// rows.Close, as with RowScanner. Construct another scanner after
// NextResultSet. A scanner must not be used concurrently.
type TypedRowScanner[T any] struct {
	scanner *RowScanner
	// record is the private scratch value the bindings write to. It is
	// zeroed before and after every Scan so that it neither leaks one row's
	// fields into the next nor keeps a returned row's references alive.
	record *T
}

// NewTypedRowScanner calls bind once with a pointer to a private scratch
// record and matches the returned bindings to the result columns as
// NewRowScanner does. Scan reuses these validated bindings for every row.
//
// bind must return bindings whose callbacks write only to fields of the record
// it is given, typically a method expression such as
// (*Customer).ColumnBinders. It must not retain that pointer or have other
// side effects: Scan copies the record into the caller's destination, so writes
// elsewhere are not part of the result. bind is not called when rows or bind is
// nil.
func NewTypedRowScanner[T any](rows *sql.Rows, bind func(*T) ColumnBinders) (*TypedRowScanner[T], error) {
	if rows == nil {
		return nil, fmt.Errorf("nil rows: %w", ErrColumnMapping)
	}
	if bind == nil {
		return nil, fmt.Errorf("nil bind func: %w", ErrColumnMapping)
	}
	record := new(T)
	scanner, err := NewRowScanner(rows, bind(record))
	if err != nil {
		return nil, err
	}
	return &TypedRowScanner[T]{scanner: scanner, record: record}, nil
}

// Scan assigns the current row to a zeroed record and, only if that succeeds,
// copies the record to *dst. It does not advance or close rows.
//
// The copy is a shallow Go value copy that replaces all of *dst: pointers,
// slices and maps in T are shared with whatever the callbacks stored, although
// []byte values from BindColumn and BindNullableColumn are already copies of the
// driver's data. On any error Scan leaves *dst unchanged; values assigned by
// earlier callbacks are discarded with the scratch record. Callbacks still run
// in result-column order, so any side effects they have beyond the record are
// not undone. A nil dst is rejected with ErrColumnMapping before the row is
// read.
func (s *TypedRowScanner[T]) Scan(dst *T) error {
	if s == nil || s.scanner == nil || s.record == nil {
		return fmt.Errorf("uninitialized typed row scanner: %w", ErrColumnMapping)
	}
	if dst == nil {
		return fmt.Errorf("nil scan destination: %w", ErrColumnMapping)
	}
	var zero T
	*s.record = zero
	// Deferred so that a panicking callback does not leave references behind.
	defer func() { *s.record = zero }()
	if err := s.scanner.Scan(); err != nil {
		return err
	}
	*dst = *s.record
	return nil
}
