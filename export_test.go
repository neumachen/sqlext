package sqlext

import "database/sql"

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
