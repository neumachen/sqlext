package sqlext

import (
	"database/sql"
	"fmt"
	"slices"
)

// TypedRowScanner maps the rows of one result set to values of type T. Every
// Scan builds the row in a new zero T, so a field whose column is SQL NULL in
// the current row, or whose callback did not run because of an error, never
// keeps a value from a previous row. The scanner keeps no T, and no pointer to
// one, between calls.
//
// NewTypedRowScannerWithFields matches record-independent FieldBindings to the
// columns once. NewTypedRowScanner instead builds and matches ColumnBinders for
// every row.
//
// Call rows.Next before Scan. The caller owns iteration, rows.Err and
// rows.Close. Construct another scanner after NextResultSet. A scanner must
// not be used concurrently.
type TypedRowScanner[T any] struct {
	rows *sql.Rows
	bind func(*T) ColumnBinders
	// columns is the result set's column names, read once by
	// NewTypedRowScanner.
	columns []string
	// slots, in result-column order, and destinations, the same slots as
	// rows.Scan arguments, are set only by NewTypedRowScannerWithFields.
	slots        []fieldSlot[T]
	destinations []any
}

// NewTypedRowScannerWithFields reads the result columns and matches fields to
// them, one-to-one by exact name, before any row is read. A mapping error,
// including a zero FieldBinding or one with a nil setter, wraps
// ErrColumnMapping and is returned here, so Scan never reports one. T is
// inferred from fields.
//
// The scanner creates its own typed slot for every column, so fields may be
// shared with other scanners.
func NewTypedRowScannerWithFields[T any](rows *sql.Rows, fields ...FieldBinding[T]) (*TypedRowScanner[T], error) {
	if rows == nil {
		return nil, fmt.Errorf("nil rows: %w", ErrColumnMapping)
	}
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read result columns: %w", err)
	}
	slots, err := matchFields(columns, fields)
	if err != nil {
		return nil, err
	}
	destinations := make([]any, len(slots))
	for i, slot := range slots {
		destinations[i] = slot.dest
	}
	return &TypedRowScanner[T]{rows: rows, slots: slots, destinations: destinations}, nil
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
// reading the row.
//
// For a scanner from NewTypedRowScannerWithFields, Scan then reads every
// column into the scanner's typed slots. Only if the whole row is read without
// error does it call the setters, in result-column order, each with a pointer
// to the same new zero T. A column type or driver error therefore runs no
// setter. If a setter fails, later setters do not run and the writes of
// earlier ones are discarded with the record. The slots are cleared before
// Scan returns, whatever the outcome.
//
// For a scanner from NewTypedRowScanner, Scan calls bind with a pointer to a
// zero T and matches the returned bindings to the result columns; a mapping
// error wraps ErrColumnMapping and is returned before the row is read. The
// record is zeroed again after bind returns, so values bind itself writes into
// it are not part of the result. Callbacks run in result-column order while
// the row is read, so callbacks for earlier columns have run when a later
// column fails.
//
// The copy is a shallow Go value copy that replaces all of *dst: pointers,
// slices and maps in T are shared with whatever the callbacks stored, although
// []byte values from the Bind functions are already copies of the driver's
// data. On any error Scan leaves *dst unchanged and discards the
// record; side effects the callbacks have beyond the record are not undone.
func (s *TypedRowScanner[T]) Scan(dst *T) error {
	if s == nil || s.rows == nil || (s.bind == nil && s.slots == nil) {
		return fmt.Errorf("uninitialized typed row scanner: %w", ErrColumnMapping)
	}
	if dst == nil {
		return fmt.Errorf("nil scan destination: %w", ErrColumnMapping)
	}
	if s.slots != nil {
		return s.scanFields(dst)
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

func (s *TypedRowScanner[T]) scanFields(dst *T) error {
	// Deferred so that the slots are cleared after a failed row, and after a
	// panicking setter, as well as after a successful one.
	defer func() {
		for _, slot := range s.slots {
			slot.clear()
		}
	}()
	if err := s.rows.Scan(s.destinations...); err != nil {
		return fmt.Errorf("scan row: %w", err)
	}
	var record T
	for _, slot := range s.slots {
		if err := slot.apply(&record); err != nil {
			return err
		}
	}
	*dst = record
	return nil
}
