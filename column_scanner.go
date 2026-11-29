package sqlext

import (
	"database/sql"
	"fmt"
)

// ColumnScanner is a typed column binding that works both as a ColumnBinder
// for a MappedRow and as a destination for rows.Scan.
type ColumnScanner interface {
	ColumnBinder
	sql.Scanner
}

// BindColumn returns a binding that calls set with each non-NULL value that
// ColumnValue.Scan accepts for T. SQL NULL does not call set, so whatever set
// writes to keeps its previous value. When binding a MappedRow the column must
// be present, even if it is nullable.
//
// A nil set or an empty column name is an invalid binding: its Scan and
// BindColumn methods return an error wrapping ErrColumnMapping.
func BindColumn[T ColumnType](column Column, set func(T) error) ColumnScanner {
	if set == nil {
		return &typedColumn[T]{column: column}
	}
	return BindNullableColumn(column, func(value ColumnValue[T]) error {
		if value.IsNull() {
			return nil
		}
		return set(value.Value())
	})
}

// BindNullableColumn is like BindColumn but calls set for every value,
// including SQL NULL, for which IsNull reports true.
func BindNullableColumn[T ColumnType](column Column, set func(ColumnValue[T]) error) ColumnScanner {
	return &typedColumn[T]{column: column, set: set}
}

type typedColumn[T ColumnType] struct {
	column Column
	set    func(ColumnValue[T]) error
}

func (c *typedColumn[T]) Column() Column { return c.column }

func (c *typedColumn[T]) validate() error {
	if c == nil || c.set == nil {
		return fmt.Errorf("nil typed column or setter: %w", ErrColumnMapping)
	}
	if c.column == "" {
		return fmt.Errorf("empty column name: %w", ErrColumnMapping)
	}
	return nil
}

func (c *typedColumn[T]) Scan(src any) error {
	if err := c.validate(); err != nil {
		return err
	}
	var value ColumnValue[T]
	if err := value.Scan(src); err != nil {
		return fmt.Errorf("column %q: %w", c.column, err)
	}
	if err := c.set(value); err != nil {
		return fmt.Errorf("column %q setter: %w", c.column, err)
	}
	return nil
}

func (c *typedColumn[T]) BindColumn(row MappedRow) error {
	if err := c.validate(); err != nil {
		return err
	}
	value, found := row.Get(c.column)
	if !found {
		return fmt.Errorf("required column %q missing: %w", c.column, ErrColumnMapping)
	}
	return c.Scan(value)
}
