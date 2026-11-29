package sqlext

import (
	"database/sql"
	"fmt"

	"github.com/neumachen/sqlext/internal"
)

// rowScanner holds bindings matched to the columns of one result set.
// TypedRowScanner builds one for every row from that row's bindings; the
// benchmarks also use one built once as the bind-once baseline.
type rowScanner struct {
	rows         *sql.Rows
	destinations []any
}

// newRowScanner reads the result columns and matches bindings to them as
// matchColumns does.
func newRowScanner(rows *sql.Rows, bindings ColumnBinders) (*rowScanner, error) {
	if rows == nil {
		return nil, fmt.Errorf("nil rows: %w", ErrColumnMapping)
	}
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read result columns: %w", err)
	}
	scanner, err := matchColumns(rows, columns, bindings)
	if err != nil {
		return nil, err
	}
	return &scanner, nil
}

// matchColumns matches every result column to exactly one binding by name.
// Duplicate, missing, and unbound columns are errors. Bindings must satisfy
// ColumnScanner. It neither reads rows nor runs callbacks.
func matchColumns(rows *sql.Rows, columns []string, bindings ColumnBinders) (rowScanner, error) {
	byName := make(map[Column]ColumnScanner, len(bindings))
	for _, binding := range bindings {
		if internal.IsNil(binding) {
			return rowScanner{}, fmt.Errorf("nil binding: %w", ErrColumnMapping)
		}
		scanner, ok := binding.(ColumnScanner)
		if !ok {
			return rowScanner{}, fmt.Errorf("column %q lacks sql.Scanner: %w", binding.Column(), ErrColumnMapping)
		}
		if validator, ok := scanner.(interface{ validate() error }); ok {
			if err := validator.validate(); err != nil {
				return rowScanner{}, err
			}
		}
		name := binding.Column()
		if name == "" {
			return rowScanner{}, fmt.Errorf("empty column name: %w", ErrColumnMapping)
		}
		if _, exists := byName[name]; exists {
			return rowScanner{}, fmt.Errorf("duplicate binding %q: %w", name, ErrColumnMapping)
		}
		byName[name] = scanner
	}
	if len(columns) != len(byName) {
		return rowScanner{}, fmt.Errorf("%d result columns, %d bindings: %w", len(columns), len(byName), ErrColumnMapping)
	}
	destinations := make([]any, len(columns))
	for i, name := range columns {
		scanner, exists := byName[Column(name)]
		if !exists {
			return rowScanner{}, fmt.Errorf("unbound or duplicate result column %q: %w", name, ErrColumnMapping)
		}
		destinations[i] = scanner
		delete(byName, Column(name))
	}
	return rowScanner{rows: rows, destinations: destinations}, nil
}

// scan assigns the current row in result-column order. It does not advance or
// close rows. On error, earlier callbacks may already have run.
func (s *rowScanner) scan() error {
	if s == nil || s.rows == nil {
		return fmt.Errorf("uninitialized row scanner: %w", ErrColumnMapping)
	}
	if err := s.rows.Scan(s.destinations...); err != nil {
		return fmt.Errorf("scan row: %w", err)
	}
	return nil
}
