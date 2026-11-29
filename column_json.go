package sqlext

import (
	"encoding/json"
	"fmt"
)

// jsonColumnPointer limits BindJSONColumn to the members of ColumnType whose
// pointer decodes JSON itself, currently json.RawMessage and time.Time, so
// that the binder never falls back to reflection-based decoding of arbitrary
// caller types.
type jsonColumnPointer[T ColumnType] interface {
	*T
	json.Unmarshaler
}

// BindJSONColumn decodes a JSON column, such as PostgreSQL json or jsonb,
// into *dst. The column must hold the []byte that drivers return for JSON
// columns. T is inferred from dst; its pointer must implement
// json.Unmarshaler, as *json.RawMessage and *time.Time do, so other ColumnType
// members and caller-defined types do not compile.
//
// Each value is decoded with json.Unmarshal, which checks the syntax and
// strips surrounding whitespace before calling UnmarshalJSON, into a fresh
// zero T. *dst is assigned only when decoding succeeds; malformed or
// incompatible JSON returns the decoding error, reachable through errors.As,
// and leaves *dst unchanged. A json.RawMessage never shares memory with the
// driver's buffers or with earlier rows.
//
// SQL NULL leaves *dst unchanged without decoding. The JSON literal null is
// decoded like any other value: a json.RawMessage holds the bytes null, and a
// time.Time, whose UnmarshalJSON ignores null, becomes its zero value. When
// the same dst is bound for every row, a NULL row therefore keeps the previous
// row's value; reset dst before each row, bind a field of the new record
// TypedRowScanner passes to bind for every row, or use BindNullableColumn with
// a []byte callback to observe NULL.
//
// A nil dst is an invalid binding: it fails like BindColumn with a nil setter.
func BindJSONColumn[T ColumnType, P jsonColumnPointer[T]](column Column, dst P) ColumnScanner {
	if dst == nil {
		return BindColumn[[]byte](column, nil)
	}
	return BindColumn(column, func(raw []byte) error {
		var next T
		if err := json.Unmarshal(raw, P(&next)); err != nil {
			return fmt.Errorf("decode JSON: %w", err)
		}
		*dst = next
		return nil
	})
}
