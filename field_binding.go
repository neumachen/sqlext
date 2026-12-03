package sqlext

import (
	"database/sql"
	"errors"
	"fmt"
)

// FieldBinding binds one result column to a field of a record of type R. It
// holds neither a record nor row state, so a set of bindings can be defined
// once, for example as a package-level variable, and shared by any number of
// scanners, including scanners used concurrently. Each scanner built by
// NewRowScanner gets its own column slots.
//
// The zero value is an invalid binding: NewRowScanner rejects it with
// ErrColumnMapping.
type FieldBinding[R any] struct {
	column  Column
	newSlot func() fieldSlot[R]
}

// Column returns the result column name the binding matches.
func (f FieldBinding[R]) Column() Column { return f.column }

// BindField binds column to a field of R. For a non-NULL value that
// ColumnValue.Scan accepts, set receives the record being built and the value;
// SQL NULL skips set, so the field keeps the zero value it has in the new
// record. R and V are usually inferred from set, for example from a method
// expression such as (*Customer).SetID or a func literal with typed
// parameters.
//
// A nil set is an invalid binding.
func BindField[R any, V ColumnType](column Column, set func(*R, V) error) FieldBinding[R] {
	if set == nil {
		return FieldBinding[R]{column: column}
	}
	return BindNullableField(column, func(record *R, value ColumnValue[V]) error {
		if value.IsNull() {
			return nil
		}
		return set(record, value.Value())
	})
}

// BindNullableField binds column to a field of R and calls set for every
// value, including SQL NULL (IsNull reports true).
//
// A nil set is an invalid binding.
func BindNullableField[R any, V ColumnType](column Column, set func(*R, ColumnValue[V]) error) FieldBinding[R] {
	if set == nil {
		return FieldBinding[R]{column: column}
	}
	return FieldBinding[R]{
		column: column,
		newSlot: func() fieldSlot[R] {
			slot := &typedFieldSlot[R, V]{column: column, set: set}
			return fieldSlot[R]{dest: slot, apply: slot.apply, clear: slot.clear}
		},
	}
}

// ErrUnexpectedNull is returned, wrapped with the column name, by Scan for a
// column bound with BindNotNullable whose value is SQL NULL.
var ErrUnexpectedNull = errors.New("sqlext: unexpected SQL NULL")

// BindNotNullable binds column to a field of R whose value must not be SQL
// NULL. For a non-NULL value that ColumnValue.Scan accepts, set receives the
// record being built and the value, including valid zero values such as 0,
// "", false or an empty []byte. SQL NULL skips set and fails the row with
// ErrUnexpectedNull, so Scan leaves its destination unchanged. Unlike
// BindField, this tells a NULL column apart from a field left at its zero
// value.
//
// A nil set is an invalid binding.
func BindNotNullable[R any, V ColumnType](column Column, set func(*R, V) error) FieldBinding[R] {
	if set == nil {
		return FieldBinding[R]{column: column}
	}
	return BindNullableField(column, func(record *R, value ColumnValue[V]) error {
		if value.IsNull() {
			return ErrUnexpectedNull
		}
		return set(record, value.Value())
	})
}

// fieldSlot is one scanner's reusable destination for one result column. The
// row is scanned into dest first; apply runs the setter afterwards, so a column
// type error never reaches a setter. clear drops the scanned value.
type fieldSlot[R any] struct {
	dest  sql.Scanner
	apply func(record *R) error
	clear func()
}

type typedFieldSlot[R any, V ColumnType] struct {
	column Column
	set    func(*R, ColumnValue[V]) error
	// value holds the current row's column only while Scan runs; Scan clears
	// it before returning so the scanner retains no row data, including the
	// bytes ColumnValue copied from the driver.
	value ColumnValue[V]
}

func (t *typedFieldSlot[R, V]) Scan(src any) error {
	if err := t.value.Scan(src); err != nil {
		return fmt.Errorf("column %q: %w", t.column, err)
	}
	return nil
}

func (t *typedFieldSlot[R, V]) apply(record *R) error {
	if err := t.set(record, t.value); err != nil {
		return fmt.Errorf("column %q setter: %w", t.column, err)
	}
	return nil
}

func (t *typedFieldSlot[R, V]) clear() { t.value = ColumnValue[V]{} }

// matchFields matches every result column to exactly one binding by name and
// returns a new slot per column in result-column order. Duplicate, missing and
// unbound columns are errors.
func matchFields[R any](columns []string, fields []FieldBinding[R]) ([]fieldSlot[R], error) {
	byName := make(map[Column]FieldBinding[R], len(fields))
	for _, field := range fields {
		if field.column == "" {
			return nil, fmt.Errorf("empty column name: %w", ErrColumnMapping)
		}
		if field.newSlot == nil {
			return nil, fmt.Errorf("column %q: nil field setter: %w", field.column, ErrColumnMapping)
		}
		if _, exists := byName[field.column]; exists {
			return nil, fmt.Errorf("duplicate binding %q: %w", field.column, ErrColumnMapping)
		}
		byName[field.column] = field
	}
	if len(columns) != len(byName) {
		return nil, fmt.Errorf("%d result columns, %d bindings: %w", len(columns), len(byName), ErrColumnMapping)
	}
	slots := make([]fieldSlot[R], len(columns))
	for i, name := range columns {
		field, exists := byName[Column(name)]
		if !exists {
			return nil, fmt.Errorf("unbound or duplicate result column %q: %w", name, ErrColumnMapping)
		}
		slots[i] = field.newSlot()
		delete(byName, Column(name))
	}
	return slots, nil
}
