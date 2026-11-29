package sqlext

import (
	"database/sql"
	"reflect"
)

// NewBindOnceScanner exposes the internal scanner, with bindings matched once,
// to the external benchmarks as the baseline for TypedRowScanner, which binds
// every row. The returned func scans the current row.
func NewBindOnceScanner(rows *sql.Rows, bindings ColumnBinders) (func() error, error) {
	scanner, err := newRowScanner(rows, bindings)
	if err != nil {
		return nil, err
	}
	return scanner.scan, nil
}

// FieldSlotsClear reports whether every column slot of a scanner from
// NewTypedRowScannerWithFields is back at its zero value, so tests can check
// that no row data is retained between calls.
func FieldSlotsClear[T any](s *TypedRowScanner[T]) bool {
	for _, slot := range s.slots {
		if !reflect.ValueOf(slot.dest).Elem().FieldByName("value").IsZero() {
			return false
		}
	}
	return len(s.slots) > 0
}
