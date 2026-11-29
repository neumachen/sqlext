package sqlext

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext/internal/columnerr"
	"github.com/neumachen/sqlext/postgres"
)

// ColumnType is the exact set of value types for typed column bindings:
//
//	int8 | int16 | int32 | int64
//	uint8 | uint16 | uint32 | uint64
//	float32 | float64 | bool | string | []byte | time.Time
//	json.RawMessage | uuid.UUID | Numeric | netip.Prefix
//	postgres.CIDR | postgres.Interval | postgres.Date | postgres.Time
//	postgres.Timestamp | postgres.TimestampTZ | postgres.DateRange
//	postgres.TimestampRange | postgres.TimestampTZRange
//	postgres.Int4Range | postgres.Int8Range | postgres.NumericRange
//	postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray
//
// The members are exact types, not approximations (~T): named types such as
// type CustomerID int64 require an explicit conversion in the caller's
// callback. int, uint and uintptr are excluded because their width depends on
// the platform, and complex types have no SQL counterpart.
//
// int64, float64, bool, string, []byte and time.Time are database/sql driver
// types, which Scan accepts only as exactly that type. A time.Time binding
// therefore receives a time.Time unchanged, even for a date or time column;
// Scan converts to postgres.Date, postgres.Time, postgres.Timestamp or
// postgres.TimestampTZ only for those bindings.
//
// Scan also converts the driver values lib/pq returns into the other members:
//
//   - int8, int16, int32, uint8, uint16, uint32 and uint64: an int64 that
//     fits; uint64 also decimal text.
//   - float32: a float64, rounded.
//   - uuid.UUID, Numeric, netip.Prefix (inet), postgres.CIDR and
//     postgres.Interval: text.
//   - postgres.Date, postgres.Time and postgres.Timestamp: a time.Time or
//     text.
//   - postgres.TimestampTZ: a time.Time.
//   - postgres.DateRange, postgres.TimestampRange,
//     postgres.TimestampTZRange, postgres.Int4Range, postgres.Int8Range and
//     postgres.NumericRange: text.
//   - postgres.TextArray, postgres.BigIntArray and postgres.UUIDArray: text.
//
// json.RawMessage is not converted: Scan accepts only exactly that type, and
// BindJSONColumn decodes the []byte that drivers return for JSON columns.
//
// ColumnValue.Scan and ColumnValue.DriverValue define the conversions for each
// member, and each type's own documentation its range and zero value. The
// members from package postgres, which hold PostgreSQL types with no exact Go
// counterpart, are listed here one by one like the others; package postgres
// defines their conversions, and netip.Prefix's inet text, in its Scan and
// Format functions.
type ColumnType interface {
	integerColumnType | floatColumnType | bool | string | []byte | time.Time | json.RawMessage | uuid.UUID | Numeric |
		netip.Prefix | postgres.CIDR | postgres.Interval | postgres.Date | postgres.Time | postgres.Timestamp |
		postgres.TimestampTZ | postgres.DateRange | postgres.TimestampRange | postgres.TimestampTZRange |
		postgres.Int4Range | postgres.Int8Range | postgres.NumericRange | postgres.TextArray | postgres.BigIntArray |
		postgres.UUIDArray
}

// integerColumnType and floatColumnType keep the numeric members of ColumnType
// in one place. They are unexported so that callers constrain on ColumnType
// only, and they list exact types for the same reason ColumnType does.
type (
	integerColumnType interface {
		int8 | int16 | int32 | int64 | uint8 | uint16 | uint32 | uint64
	}
	floatColumnType interface {
		float32 | float64
	}
)

var (
	// ErrColumnType is wrapped by the errors for a column value that a
	// binding does not accept, whether because of its type or its value.
	// Package postgres wraps the same error, not a copy, for values its
	// constructors and Scan functions reject.
	ErrColumnType = columnerr.ErrColumnType
	// ErrColumnMapping is wrapped by the errors for an invalid binding, such
	// as one with a nil setter or an empty column name, and for bindings that
	// do not match the result columns one-to-one.
	ErrColumnMapping = errors.New("sqlext: invalid column mapping")
)

// ColumnValue preserves SQL NULL separately from valid zero values.
// Its zero value represents NULL. Scan fills it from a query result and
// NewColumnValue builds a valid value; IsNull and Value read it back.
type ColumnValue[T ColumnType] struct {
	value    T
	hasValue bool
}

// NewColumnValue returns a valid, non-NULL ColumnValue holding value. Zero
// values are valid data, and so is a typed nil []byte: NewColumnValue([]byte(nil))
// is not NULL. Use the zero ColumnValue for NULL.
//
// Bytes are not copied: the result shares its backing array with value, and so
// do Value and DriverValue. The caller keeps ownership of value; do not modify
// it while the ColumnValue, or a call that uses its DriverValue, may still read
// it. Scan, by contrast, always copies the bytes it retains.
//
// NewColumnValue does not validate value: NewColumnValue(netip.Prefix{}) is
// not NULL but holds an invalid prefix, which Scan would reject. Check
// netip.Prefix.IsValid first. Likewise NewColumnValue(postgres.CIDR{}) is not
// NULL but holds the invalid zero CIDR; build a CIDR with postgres.NewCIDR or
// postgres.ParseCIDR. A postgres.Interval with all components at their
// minimum or all at their maximum is reserved for infinity, which Scan
// rejects and DriverValue does not send. NewColumnValue(postgres.Date{}) is
// not NULL but holds the invalid zero Date; build a Date with
// postgres.NewDate. The same holds for the zero postgres.Timestamp and
// postgres.NewTimestamp, and for the zero postgres.TimestampTZ and
// postgres.NewTimestampTZ.
func NewColumnValue[T ColumnType](value T) ColumnValue[T] {
	return ColumnValue[T]{value: value, hasValue: true}
}

// IsNull reports whether v represents SQL NULL.
func (v ColumnValue[T]) IsNull() bool {
	return !v.hasValue
}

// Value returns the held value, or the zero value of T when v is NULL; use
// IsNull to tell NULL apart from a valid zero value. Bytes are not copied.
func (v ColumnValue[T]) Value() T {
	return v.value
}

// Scan implements sql.Scanner. A nil source represents SQL NULL. NULL and
// errors clear any previously scanned value: v is reset before src is
// examined, so a failed Scan never leaves an earlier value behind.
//
// Scan does not coerce between kinds of value. For int64, float64, bool,
// string, []byte, time.Time and json.RawMessage it accepts only a source of
// exactly type T, so json.RawMessage rejects a []byte source and []byte rejects
// a json.RawMessage source. A typed nil []byte or json.RawMessage is a valid,
// non-NULL value. Retained bytes are copied, so v never shares memory with the
// driver's buffers.
//
// For the other numeric types Scan accepts a source of exactly type T, or
// converts these driver values:
//
//   - int8, int16, int32, uint8, uint16 and uint32: an int64 within the range
//     of T, checked before converting, so a value is never truncated or
//     wrapped around.
//   - uint64: a non-negative int64, or base-10 digits up to math.MaxUint64 as
//     a string or []byte, the form in which lib/pq returns numeric columns.
//     Signs, fractions, exponents, spaces and empty text are rejected.
//   - float32: a float64 rounded to the nearest float32, which may lose
//     precision and turns values too small for float32 into a subnormal or
//     zero. NaN and ±Inf are kept. A finite value that rounds to an infinity
//     is rejected.
//
// For uuid.UUID Scan accepts a source of exactly type uuid.UUID, or UUID text
// as a string or []byte, the form in which lib/pq returns uuid columns. The
// text is parsed with uuid.Parse, which accepts the canonical form, such as
// "6ba7b810-9dad-11d1-80b4-00c04fd430c8", the same with a "urn:uuid:" prefix
// or in braces, and 32 hex digits without hyphens. The braced form must start
// with { and end with }. Empty and malformed text are rejected, and so is a
// []byte holding the 16 raw bytes of a UUID: a []byte is always read as text.
// The all-zero UUID, uuid.Nil, is a valid value, not NULL.
//
// For Numeric Scan accepts a source of exactly type Numeric, or decimal text
// as a string or []byte, the form in which lib/pq returns numeric columns,
// parsed with ParseNumeric. The text is kept as the server reports it,
// including its scale, so a numeric(10,4) value of 2.5 scans as "2.5000".
// Integer and float sources are rejected rather than converted, even when
// they hold a whole number, and so are NaN and the infinities. A Numeric
// scanned from a []byte does not share memory with the driver's buffer. Zero,
// in any scale, is a valid value, not NULL.
//
// For netip.Prefix and the types of package postgres, Scan applies the
// function of that package for the type: postgres.ScanInet for netip.Prefix,
// which holds an inet value, and postgres.ScanCIDR, postgres.ScanInterval,
// postgres.ScanDate, postgres.ScanTime, postgres.ScanTimestamp,
// postgres.ScanTimestampTZ, postgres.ScanDateRange,
// postgres.ScanTimestampRange, postgres.ScanTimestampTZRange,
// postgres.ScanInt4Range, postgres.ScanInt8Range, postgres.ScanNumericRange,
// postgres.ScanTextArray, postgres.ScanBigIntArray and postgres.ScanUUIDArray
// for the type each is named after. Their documentation lists the sources
// each accepts and rejects, such as text in the form lib/pq returns, a
// time.Time for the date and time types, and an exact source of the type
// itself, and the session settings, such as DateStyle, that the text depends
// on. The zero postgres.Time, the zero postgres.Interval, the zero
// postgres.DateRange, the zero postgres.TimestampRange, the zero
// postgres.TimestampTZRange, the zero postgres.Int4Range, the zero
// postgres.Int8Range and the zero postgres.NumericRange are valid values, not
// NULL, the empty range for each range type, and so are the zero
// postgres.TextArray, postgres.BigIntArray and postgres.UUIDArray, each the
// empty array. NULL elements of an array are part of its value, not SQL NULL.
// An array or a postgres.NumericRange scanned from a []byte does not share
// memory with the driver's buffer.
//
// Every rejected source, whether by type or by value, returns an error wrapping
// ErrColumnType. Errors name types, never the rejected value.
func (v *ColumnValue[T]) Scan(src any) error {
	if v == nil {
		return fmt.Errorf("nil column value destination: %w", ErrColumnMapping)
	}
	*v = ColumnValue[T]{}
	if src == nil {
		return nil
	}
	// A source of exactly type T, the common case, needs no conversion. Keeping
	// this check here keeps Scan small enough to inline. []byte and
	// json.RawMessage go on to convertColumnValue, which copies them, and so
	// do netip.Prefix and postgres.CIDR, postgres.Interval, postgres.Date,
	// postgres.Timestamp and postgres.TimestampTZ, which it validates.
	if value, ok := src.(T); ok {
		switch src.(type) {
		case []byte, json.RawMessage, netip.Prefix, postgres.CIDR, postgres.Interval, postgres.Date, postgres.Timestamp,
			postgres.TimestampTZ:
		default:
			v.value = value
			v.hasValue = true
			return nil
		}
	}
	value, err := convertColumnValue[T](src)
	if err != nil {
		return err
	}
	v.value = value
	v.hasValue = true
	return nil
}

// convertColumnValue applies all of the per-type rules documented on Scan,
// including exact sources, so it is correct without Scan's fast path. It
// switches on a pointer to T rather than on a boxed T, so that the switch
// itself does not allocate.
func convertColumnValue[T ColumnType](src any) (T, error) {
	var value T
	var err error
	switch dst := any(&value).(type) {
	case *[]byte:
		err = scanBytes(dst, src)
	case *json.RawMessage:
		err = scanBytes(dst, src)
	case *int8, *int16, *int32, *uint8, *uint16, *uint32:
		err = scanSmallInteger(dst, src)
	case *uint64:
		err = scanUint64(dst, src)
	case *float32:
		err = scanFloat32(dst, src)
	case *uuid.UUID:
		err = scanUUID(dst, src)
	case *Numeric:
		err = scanNumeric(dst, src)
	case *netip.Prefix, *postgres.CIDR:
		err = scanNetworkKind(dst, src)
	case *postgres.Interval:
		err = postgres.ScanInterval(dst, src)
	case *postgres.Date, *postgres.DateRange:
		err = scanDateKind(dst, src)
	case *postgres.Time:
		err = postgres.ScanTime(dst, src)
	case *postgres.Timestamp, *postgres.TimestampTZ, *postgres.TimestampRange, *postgres.TimestampTZRange:
		err = scanTimestampKind(dst, src)
	case *postgres.TextArray, *postgres.BigIntArray, *postgres.UUIDArray, *postgres.Int4Range, *postgres.Int8Range,
		*postgres.NumericRange:
		err = scanArrayKind(dst, src)
	default:
		value, err = scanExact[T](src)
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}

// scanExact accepts a source of exactly type T only, for the driver types
// that convertColumnValue does not convert.
func scanExact[T ColumnType](src any) (T, error) {
	exact, ok := src.(T)
	if !ok {
		return exact, columnTypeError(src, exact)
	}
	return exact, nil
}

func columnTypeError(src, want any) error {
	return fmt.Errorf("%w: got %T, want %T", ErrColumnType, src, want)
}

func columnRangeError(src, want any) error {
	return fmt.Errorf("%w: %T value out of range for %T", ErrColumnType, src, want)
}

// scanBytes accepts a source of exactly type B only: []byte and
// json.RawMessage share an underlying type but are not converted into each
// other.
func scanBytes[B []byte | json.RawMessage](dst *B, src any) error {
	raw, ok := src.(B)
	if !ok {
		return columnTypeError(src, *dst)
	}
	// bytes.Clone keeps a typed nil slice nil, so it stays valid data.
	*dst = bytes.Clone(raw)
	return nil
}

// scanSmallInteger converts int64 sources into the integer types narrower than
// int64, whose range it checks. It is separate from convertColumnValue only to
// keep that switch small; dst is a pointer to one of those types.
func scanSmallInteger(dst, src any) error {
	switch d := dst.(type) {
	case *int8:
		return scanSigned(d, src, math.MinInt8, math.MaxInt8)
	case *int16:
		return scanSigned(d, src, math.MinInt16, math.MaxInt16)
	case *int32:
		return scanSigned(d, src, math.MinInt32, math.MaxInt32)
	case *uint8:
		return scanUnsigned(d, src, math.MaxUint8)
	case *uint16:
		return scanUnsigned(d, src, math.MaxUint16)
	case *uint32:
		return scanUnsigned(d, src, math.MaxUint32)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

func scanSigned[N int8 | int16 | int32](dst *N, src any, minValue, maxValue int64) error {
	switch s := src.(type) {
	case N:
		*dst = s
	case int64:
		if s < minValue || s > maxValue {
			return columnRangeError(src, *dst)
		}
		*dst = N(s)
	default:
		return columnTypeError(src, *dst)
	}
	return nil
}

func scanUnsigned[N uint8 | uint16 | uint32](dst *N, src any, maxValue int64) error {
	switch s := src.(type) {
	case N:
		*dst = s
	case int64:
		if s < 0 || s > maxValue {
			return columnRangeError(src, *dst)
		}
		*dst = N(s)
	default:
		return columnTypeError(src, *dst)
	}
	return nil
}

// scanUint64 accepts decimal text in addition to int64 because no driver type
// holds the upper half of the uint64 range: PostgreSQL stores such values as
// numeric, which lib/pq returns as text in a []byte.
func scanUint64(dst *uint64, src any) error {
	switch s := src.(type) {
	case uint64:
		*dst = s
	case int64:
		if s < 0 {
			return columnRangeError(src, *dst)
		}
		*dst = uint64(s)
	case string:
		return parseUint64(dst, src, s)
	case []byte:
		// The string conversion does not escape, so short digit strings are
		// converted without allocating, and the driver's buffer is not retained.
		return parseUint64(dst, src, string(s))
	default:
		return columnTypeError(src, *dst)
	}
	return nil
}

// parseUint64 parses base-10 digits only: strconv.ParseUint with base 10
// rejects signs, underscores, fractions, exponents and spaces. strconv's
// errors are not wrapped because they quote the input.
func parseUint64(dst *uint64, src any, text string) error {
	n, err := strconv.ParseUint(text, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return columnRangeError(src, *dst)
	}
	if err != nil {
		return fmt.Errorf("%w: %T is not a base-10 unsigned integer", ErrColumnType, src)
	}
	*dst = n
	return nil
}

func scanFloat32(dst *float32, src any) error {
	switch s := src.(type) {
	case float32:
		*dst = s
	case float64:
		// The conversion rounds to nearest. A finite input that rounds to an
		// infinity is out of range; infinite and NaN inputs keep their meaning.
		f := float32(s)
		if math.IsInf(float64(f), 0) && !math.IsInf(s, 0) {
			return columnRangeError(src, *dst)
		}
		*dst = f
	default:
		return columnTypeError(src, *dst)
	}
	return nil
}

// bracedUUIDLength is the length of "{xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx}".
const bracedUUIDLength = 36 + 2

// scanUUID reads text only. uuid.UUID.Scan would also take a 16-byte []byte
// as the raw UUID, but lib/pq returns uuid columns as text, so 16 bytes are
// more likely a bytea column than a UUID, and reading them as one would
// silently accept the wrong column.
func scanUUID(dst *uuid.UUID, src any) error {
	var text string
	switch s := src.(type) {
	case uuid.UUID:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	// uuid.Parse (google/uuid v1.3.0) treats any 38-byte text as braced: it
	// skips the first byte and ignores the last without checking either, so
	// the braces are checked here.
	if len(text) == bracedUUIDLength && (text[0] != '{' || text[len(text)-1] != '}') {
		return uuidTextError(src)
	}
	// uuid.Parse rejects empty text. Its errors are not wrapped because some
	// quote the input.
	id, err := uuid.Parse(text)
	if err != nil {
		return uuidTextError(src)
	}
	*dst = id
	return nil
}

func uuidTextError(src any) error {
	return fmt.Errorf("%w: %T is not UUID text", ErrColumnType, src)
}

// scanNumeric accepts decimal text only, not int64 or float64 sources, so
// that a Numeric never holds an approximation, as a float64 may be, and never
// comes from an implicit conversion between kinds of value.
func scanNumeric(dst *Numeric, src any) error {
	var text string
	switch s := src.(type) {
	case Numeric:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		// The Numeric retains the text, so the conversion copies the bytes
		// and the driver's buffer may be reused afterwards.
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	n, err := ParseNumeric(text)
	if err != nil {
		return fmt.Errorf("%w: %T is not finite decimal text", ErrColumnType, src)
	}
	*dst = n
	return nil
}

// scanNetworkKind converts into netip.Prefix, which holds an inet value, and
// postgres.CIDR. It is separate from convertColumnValue only to keep that
// switch small; dst is a pointer to one of those types.
func scanNetworkKind(dst, src any) error {
	switch d := dst.(type) {
	case *netip.Prefix:
		return postgres.ScanInet(d, src)
	case *postgres.CIDR:
		return postgres.ScanCIDR(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// scanDateKind converts into postgres.Date and postgres.DateRange. It is
// separate from convertColumnValue only to keep that switch small; dst is a
// pointer to one of those types.
func scanDateKind(dst, src any) error {
	switch d := dst.(type) {
	case *postgres.Date:
		return postgres.ScanDate(d, src)
	case *postgres.DateRange:
		return postgres.ScanDateRange(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// scanTimestampKind converts into postgres.Timestamp, postgres.TimestampTZ,
// postgres.TimestampRange and postgres.TimestampTZRange. It is separate from
// convertColumnValue only to keep that switch small; dst is a pointer to one
// of those types.
func scanTimestampKind(dst, src any) error {
	switch d := dst.(type) {
	case *postgres.Timestamp:
		return postgres.ScanTimestamp(d, src)
	case *postgres.TimestampTZ:
		return postgres.ScanTimestampTZ(d, src)
	case *postgres.TimestampRange:
		return postgres.ScanTimestampRange(d, src)
	case *postgres.TimestampTZRange:
		return postgres.ScanTimestampTZRange(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// scanArrayKind converts into postgres.TextArray, postgres.BigIntArray and
// postgres.UUIDArray, and leaves any other type to scanNumberRangeKind. It is
// separate from convertColumnValue only to keep that switch small, which is
// also why convertColumnValue reaches scanNumberRangeKind through it; dst is
// a pointer to one of those types or to postgres.Int4Range,
// postgres.Int8Range or postgres.NumericRange.
func scanArrayKind(dst, src any) error {
	switch d := dst.(type) {
	case *postgres.TextArray:
		return postgres.ScanTextArray(d, src)
	case *postgres.BigIntArray:
		return postgres.ScanBigIntArray(d, src)
	case *postgres.UUIDArray:
		return postgres.ScanUUIDArray(d, src)
	}
	return scanNumberRangeKind(dst, src)
}

// scanNumberRangeKind converts into postgres.Int4Range, postgres.Int8Range
// and postgres.NumericRange. It is separate from convertColumnValue only to
// keep that switch small; dst is a pointer to one of those types.
func scanNumberRangeKind(dst, src any) error {
	switch d := dst.(type) {
	case *postgres.Int4Range:
		return postgres.ScanInt4Range(d, src)
	case *postgres.Int8Range:
		return postgres.ScanInt8Range(d, src)
	case *postgres.NumericRange:
		return postgres.ScanNumericRange(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// DriverValue converts v explicitly for use as a query argument. ColumnValue
// does not implement driver.Valuer: its Value method returns T rather than
// (driver.Value, error), so pass the result as the argument instead of v itself.
//
// NULL returns nil, which database/sql sends as SQL NULL. A valid value,
// including a zero value, returns one of the driver.Value types, chosen so
// that every value of T reaches the database without loss:
//
//   - int64, float64, bool, string, []byte and time.Time: Value unchanged,
//     with its exact type.
//   - json.RawMessage: converted to a string holding the same bytes, which
//     drivers send as text, the form PostgreSQL parses as json or jsonb. A
//     []byte argument may be sent in a binary format instead, as lib/pq does
//     with binary_parameters=yes, and the binary format of jsonb is not JSON
//     text. Cast the parameter explicitly, as in @doc::jsonb or @doc::json. A
//     valid empty or typed nil json.RawMessage becomes "", which is not a JSON
//     document.
//   - int8, int16, int32, uint8, uint16 and uint32: widened to int64.
//   - float32: widened to float64. Widening is exact, including for NaN, ±Inf
//     and negative zero.
//   - uint64: always its base-10 string, such as "18446744073709551615", for
//     small values too, so the argument type does not depend on the value.
//     PostgreSQL has no unsigned 64-bit type (bigint ends at math.MaxInt64)
//     and the default argument conversion of database/sql rejects uint64
//     values of 1<<63 and above. Cast the parameter explicitly in the
//     statement, as in @id::numeric(20,0), which holds the full uint64 range;
//     without a cast PostgreSQL infers the parameter type from its context,
//     which may be text or bigint. Scan reads numeric(20,0) back from its
//     base-10 text.
//   - uuid.UUID: its canonical text form, as returned by uuid.UUID.String,
//     such as "6ba7b810-9dad-11d1-80b4-00c04fd430c8". uuid.Nil is a valid
//     value and becomes "00000000-0000-0000-0000-000000000000", not NULL.
//     DriverValue returns text, not bytes: lib/pq sends a string argument
//     as text, while with binary_parameters=yes it sends a []byte argument
//     in a binary format. Cast the parameter explicitly in the statement, as
//     in @id::uuid; without a cast PostgreSQL infers the parameter type from
//     its context, which may be text.
//   - Numeric: its decimal text, as returned by Numeric.String, with the
//     scale it was parsed or scanned with. The zero Numeric becomes "0", not
//     NULL. Cast the parameter explicitly in the statement, as in
//     @amount::numeric; without a cast PostgreSQL infers the parameter type
//     from its context, which may be text. A cast or column with a scale,
//     such as numeric(10,2), rounds the value on the server.
//   - netip.Prefix and the types of package postgres: the PostgreSQL text the
//     function of that package for the type returns, postgres.FormatInet for
//     netip.Prefix, postgres.CIDR.String for postgres.CIDR, and
//     postgres.FormatInterval, postgres.FormatDate, postgres.FormatTime,
//     postgres.FormatTimestamp, postgres.FormatTimestampTZ,
//     postgres.FormatDateRange, postgres.FormatTimestampRange,
//     postgres.FormatTimestampTZRange, postgres.FormatInt4Range,
//     postgres.FormatInt8Range, postgres.FormatNumericRange,
//     postgres.FormatTextArray, postgres.FormatBigIntArray and
//     postgres.FormatUUIDArray for the type each is named after. Their
//     documentation gives the text, the cast the statement needs, such as
//     @day::date or @tags::text[], and what a value that is not valid sends:
//     the zero netip.Prefix, postgres.CIDR, postgres.Date, postgres.Timestamp
//     and postgres.TimestampTZ, and the two postgres.Interval values reserved
//     for infinity, are not NULL but text that the cast rejects, such as
//     "invalid Date", while a text parameter would store it. The zero
//     postgres.Time and postgres.Interval are valid values and become
//     "00:00:00" and "+0 months +0 days +0 microseconds", and the zero
//     postgres.DateRange, postgres.TimestampRange, postgres.TimestampTZRange,
//     postgres.Int4Range, postgres.Int8Range and postgres.NumericRange are the
//     empty range, a valid value, and become "empty". Every array value is
//     valid: the zero postgres.TextArray, postgres.BigIntArray and
//     postgres.UUIDArray are the empty array and become "{}", and a NULL
//     element is sent as the unquoted element NULL.
//
// A valid typed nil []byte, which Scan and NewColumnValue treat as valid data,
// is returned as a non-nil driver.Value holding []byte(nil). The default
// argument conversion of database/sql passes it on unchanged; whether it is
// encoded as empty bytes or as SQL NULL depends on the driver. Use the zero
// ColumnValue to send NULL.
//
// A []byte is not copied: the result shares its backing array with v, so do
// not modify it while a call that uses it may be running.
func (v ColumnValue[T]) DriverValue() driver.Value {
	if !v.hasValue {
		return nil
	}
	switch value := any(&v.value).(type) {
	case *int8:
		return int64(*value)
	case *int16:
		return int64(*value)
	case *int32:
		return int64(*value)
	case *uint8:
		return int64(*value)
	case *uint16:
		return int64(*value)
	case *uint32:
		return int64(*value)
	case *float32:
		return float64(*value)
	}
	if text, ok := textDriverValue(any(&v.value)); ok {
		return text
	}
	return v.value
}

// textDriverValue returns the text DriverValue sends for the types that reach
// the database as text, and reports false for any other type. It is separate
// from DriverValue only to keep that switch small; value is a pointer to a
// ColumnType member.
func textDriverValue(value any) (string, bool) {
	switch v := value.(type) {
	case *uint64:
		return strconv.FormatUint(*v, 10), true
	case *json.RawMessage:
		return string(*v), true
	case *uuid.UUID:
		return v.String(), true
	case *Numeric:
		return v.String(), true
	case *netip.Prefix:
		return postgres.FormatInet(*v), true
	case *postgres.CIDR:
		return v.String(), true
	case *postgres.Interval:
		return postgres.FormatInterval(*v), true
	case *postgres.Date:
		return postgres.FormatDate(*v), true
	case *postgres.Time:
		return postgres.FormatTime(*v), true
	case *postgres.Timestamp:
		return postgres.FormatTimestamp(*v), true
	case *postgres.TimestampTZ:
		return postgres.FormatTimestampTZ(*v), true
	case *postgres.DateRange:
		return postgres.FormatDateRange(*v), true
	case *postgres.TimestampRange:
		return postgres.FormatTimestampRange(*v), true
	case *postgres.TimestampTZRange:
		return postgres.FormatTimestampTZRange(*v), true
	}
	return arrayDriverValue(value)
}

// arrayDriverValue returns the array text DriverValue sends for
// postgres.TextArray, postgres.BigIntArray and postgres.UUIDArray, and leaves
// any other type to numberRangeDriverValue. It is separate from
// textDriverValue only to keep that switch small; value is a pointer to a
// ColumnType member.
func arrayDriverValue(value any) (string, bool) {
	switch v := value.(type) {
	case *postgres.TextArray:
		return postgres.FormatTextArray(*v), true
	case *postgres.BigIntArray:
		return postgres.FormatBigIntArray(*v), true
	case *postgres.UUIDArray:
		return postgres.FormatUUIDArray(*v), true
	}
	return numberRangeDriverValue(value)
}

// numberRangeDriverValue returns the range text DriverValue sends for
// postgres.Int4Range, postgres.Int8Range and postgres.NumericRange, and
// reports false for any other type. It is separate from textDriverValue only
// to keep that switch small; value is a pointer to a ColumnType member.
func numberRangeDriverValue(value any) (string, bool) {
	switch v := value.(type) {
	case *postgres.Int4Range:
		return postgres.FormatInt4Range(*v), true
	case *postgres.Int8Range:
		return postgres.FormatInt8Range(*v), true
	case *postgres.NumericRange:
		return postgres.FormatNumericRange(*v), true
	}
	return "", false
}
