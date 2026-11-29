package sqlext

import (
	"errors"
	"fmt"
	"reflect"
)

// ColumnBinder binds one column of a MappedRow to a caller's destination.
type ColumnBinder interface {
	// Column returns the name of the column the binder reads.
	Column() Column

	// BindColumn reads the binder's column from mappedRow and passes the
	// value on, returning any error from the lookup, the conversion or the
	// caller's callback.
	BindColumn(mappedRow MappedRow) error
}

// ColumnBindersFilterFunc decides whether FilterUsingFunc keeps
// columnBinders[i]. columnBinders is a snapshot of the collection being
// filtered; see FilterUsingFunc for what the callback may do with it.
type ColumnBindersFilterFunc func(i int, columnBinders ColumnBinders) (bool, error)

// ColumnBinders is a list of column binders, typically the bindings of one
// record type.
type ColumnBinders []ColumnBinder

// DefineColumnBinders returns the given binders as a ColumnBinders that does
// not share storage with the argument slice. With no binders it returns an
// empty, non-nil ColumnBinders.
//
// Example:
//
//	binder1 := DefineColumnBinding(column1, binderFunc1)
//	binder2 := DefineColumnBinding(column2, binderFunc2)
//	binders := DefineColumnBinders(binder1, binder2)
func DefineColumnBinders(columnBinder ...ColumnBinder) ColumnBinders {
	columnBinders := make(ColumnBinders, len(columnBinder))
	copy(columnBinders, columnBinder)
	return columnBinders
}

// FilterUsingFunc returns a new ColumnBinders holding, in their original order,
// the binders for which filterFunc returns true. It is typically used to narrow
// a record's full set of bindings to the columns a query selects.
//
// filterFunc is called once per index, in order, with a snapshot of the
// receiver taken before filtering starts. Filtering never changes the
// snapshot, so as long as callbacks treat it as read-only, every call sees the
// original collection rather than a partially filtered one. Writes a callback
// makes to the snapshot are visible to later calls but change neither the
// receiver nor which binders are returned.
//
// The result never shares storage with the receiver, and it is empty, not nil
// and not the receiver, when nothing matches. Filtering is shallow: the
// returned binders are the receiver's binders, so they share their columns,
// setters and destinations. A nil filterFunc is an error. If filterFunc
// returns an error, filtering stops and FilterUsingFunc returns nil and that
// error unchanged.
//
// Example:
//
//	binders := DefineColumnBinders(binder1, binder2, binder3)
//	filteredBinders, err := binders.FilterUsingFunc(func(i int, cb ColumnBinders) (bool, error) {
//		return cb[i].Column() == "id", nil
//	})
//	if err != nil {
//		// Handle error
//	}
//	// filteredBinders now contains only the binders for columns named "id"
func (c ColumnBinders) FilterUsingFunc(
	filterFunc ColumnBindersFilterFunc,
) (
	ColumnBinders,
	error,
) {
	if filterFunc == nil {
		return nil, errors.New("filter column binders: nil filter func")
	}

	// original is never handed to the callback, so the binders retained below
	// are the ones the receiver held when filtering started.
	original := make(ColumnBinders, len(c))
	copy(original, c)
	snapshot := make(ColumnBinders, len(c))
	copy(snapshot, c)

	filtered := make(ColumnBinders, 0, len(c))
	for i := range original {
		keep, err := filterFunc(i, snapshot)
		if err != nil {
			return nil, err
		}
		if keep {
			filtered = append(filtered, original[i])
		}
	}

	return filtered, nil
}

// Replace returns a new ColumnBinders in which the one binder whose Column
// equals replacement.Column() is replaced by replacement. Order is preserved
// and the receiver is not modified. Use it to swap a binding, for example to
// apply a different conversion for one query, without rebuilding the
// collection. It works with both legacy and typed binders.
//
// Replace is shallow: the other binders in the result are the receiver's
// binders and share their setters and destinations.
//
// The error wraps ErrColumnMapping when replacement is nil (including a typed
// nil), has an empty column name, matches no binder or matches more than one,
// or when the receiver holds a nil binder.
func (c ColumnBinders) Replace(replacement ColumnBinder) (ColumnBinders, error) {
	if isNil(replacement) {
		return nil, fmt.Errorf("replace column binder: nil replacement: %w", ErrColumnMapping)
	}
	name := replacement.Column()
	if name == "" {
		return nil, fmt.Errorf("replace column binder: empty column name: %w", ErrColumnMapping)
	}

	index := -1
	for i, binder := range c {
		if isNil(binder) {
			return nil, fmt.Errorf("replace column binder %q: nil binder at index %d: %w", name, i, ErrColumnMapping)
		}
		if binder.Column() != name {
			continue
		}
		if index >= 0 {
			return nil, fmt.Errorf("replace column binder %q: duplicate binders: %w", name, ErrColumnMapping)
		}
		index = i
	}
	if index < 0 {
		return nil, fmt.Errorf("replace column binder %q: no binder for column: %w", name, ErrColumnMapping)
	}

	replaced := make(ColumnBinders, len(c))
	copy(replaced, c)
	replaced[index] = replacement
	return replaced, nil
}

// ColumnBinderFunc reads columnBinder's column from mappedRow. A binding built
// by DefineColumnBinding calls it with the binding itself; BindColumnToField
// builds one.
type ColumnBinderFunc func(mappedRow MappedRow, columnBinder ColumnBinder) error

// BindColumnToField returns the legacy ColumnBinderFunc, which passes the
// column's value in a MappedRow to bindFunc. Nothing is converted: the value
// is checked with a type assertion to T, so for a concrete T its dynamic type
// must be exactly T, and an int64 from the driver does not bind to an int,
// while for an interface T any value implementing T is accepted. The column
// must be present in the row, and bindFunc's error is returned unchanged.
//
// For compatibility, a present column holding NULL, a typed nil or a zero
// value of int kind skips bindFunc without an error or a type check, while
// other zero values, such as int64(0), "" and empty slices, are delivered.
// BindColumn is the typed alternative, which converts by explicit rules and
// reports NULL through BindNullableColumn.
func BindColumnToField[T any](bindFunc func(value T) error) ColumnBinderFunc {
	return func(mappedRow MappedRow, columnBinder ColumnBinder) error {
		if isNil(columnBinder) {
			return errors.New("column binder is nil")
		}

		// Every bound column must be present in the mapped row. A present
		// column holding NULL or a zero value is not an error; it is skipped
		// below.
		value, found := mappedRow.Get(columnBinder.Column())
		if !found {
			return fmt.Errorf("required column %s not found", columnBinder.Column().String())
		}

		if skipMappedValue(value) {
			return nil
		}

		typedValue, ok := value.(T)
		if !ok {
			return fmt.Errorf(
				"column %s has a type of %T and does not match asserted type: %T",
				columnBinder.Column().String(),
				value,
				*new(T),
			)
		}

		return bindFunc(typedValue)
	}
}

// skipMappedValue reports whether BindColumnToField skips the callback for a
// present column. The rule is kept for compatibility: NULL, a typed nil and an
// int-kind zero (including named types) are skipped before the type check,
// while other zero values such as int64(0), "" and empty slices are delivered.
func skipMappedValue(value any) bool {
	if isNil(value) {
		return true
	}
	v := reflect.ValueOf(value)
	return v.Kind() == reflect.Int && v.Int() == 0
}
