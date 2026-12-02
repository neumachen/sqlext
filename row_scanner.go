package sqlext

import (
	"database/sql"
	"fmt"
)

// RowScanner maps the rows of one result set to values of type T through
// FieldBindings matched to the columns once, by NewRowScanner. Every Scan
// builds the row in a new zero T, so a field whose column is SQL NULL in the
// current row, or whose setter did not run because of an error, never keeps a
// value from a previous row. The scanner keeps no T, and no pointer to one,
// between calls.
//
// Call rows.Next before Scan. The caller owns iteration, rows.Err and
// rows.Close. Construct another scanner after NextResultSet. A scanner must
// not be used concurrently.
type RowScanner[T any] struct {
	rows *sql.Rows
	// slots, in result-column order, and destinations, the same slots as
	// rows.Scan arguments, are built once so that Scan allocates no
	// per-row binding state.
	slots        []fieldSlot[T]
	destinations []any
}

// NewRowScanner reads the result columns of rows and matches fields to them,
// one-to-one by exact name, before any row is read. Every mapping error,
// including nil rows and a zero FieldBinding or one with a nil setter, wraps
// ErrColumnMapping and is returned here. Scan itself uses ErrColumnMapping
// only for a nil destination or a scanner not built by NewRowScanner; a setter
// error that wraps ErrColumnMapping is returned wrapped and still matches it
// through errors.Is. T is inferred from fields.
//
// The scanner creates its own typed slot for every column, so fields may be
// shared with other scanners.
func NewRowScanner[T any](rows *sql.Rows, fields ...FieldBinding[T]) (*RowScanner[T], error) {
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
	return &RowScanner[T]{rows: rows, slots: slots, destinations: destinations}, nil
}

// Scan assigns the current row to a new record and, only if that succeeds,
// copies the record to *dst. It does not advance or close rows.
//
// Scan first rejects a nil dst with ErrColumnMapping, without reading the
// row. It then reads every column into the scanner's typed slots. Only if the
// whole row is read without error does it call the setters, in result-column
// order, each with a pointer to the same new zero T. A column type or driver
// error therefore runs no setter. If a setter fails, later setters do not run
// and the writes of earlier ones are discarded with the record. The slots are
// cleared before Scan returns, whatever the outcome.
//
// The copy is a shallow Go value copy that replaces all of *dst: pointers,
// slices and maps in T are shared with whatever the setters stored, although
// []byte values are already copies of the driver's data. On any error Scan
// leaves *dst unchanged and discards the record; side effects the setters
// have beyond the record are not undone.
func (r *RowScanner[T]) Scan(dst *T) error {
	if r == nil || r.rows == nil || r.slots == nil {
		return fmt.Errorf("uninitialized row scanner: %w", ErrColumnMapping)
	}
	if dst == nil {
		return fmt.Errorf("nil scan destination: %w", ErrColumnMapping)
	}
	// Deferred so that the slots are cleared after a failed row, and after a
	// panicking setter, as well as after a successful one.
	defer func() {
		for _, slot := range r.slots {
			slot.clear()
		}
	}()
	if err := r.rows.Scan(r.destinations...); err != nil {
		return fmt.Errorf("scan row: %w", err)
	}
	var record T
	for _, slot := range r.slots {
		if err := slot.apply(&record); err != nil {
			return err
		}
	}
	*dst = record
	return nil
}
