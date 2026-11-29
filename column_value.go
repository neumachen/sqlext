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
	"strings"
	"time"

	"github.com/google/uuid"
)

// ColumnType is the exact set of value types for typed column bindings:
//
//	int8 | int16 | int32 | int64
//	uint8 | uint16 | uint32 | uint64
//	float32 | float64 | bool | string | []byte | time.Time
//	json.RawMessage | uuid.UUID | Numeric | netip.Prefix | CIDR | Interval
//	Date | Time | Timestamp | TimestampTZ | DateRange
//
// The members are exact types, not approximations (~T): named types such as
// type CustomerID int64 require an explicit conversion in the caller's
// callback. int, uint and uintptr are excluded because their width depends on
// the platform, and complex types have no SQL counterpart.
//
// int64, float64, bool, string, []byte and time.Time are database/sql driver
// types, which Scan accepts only as exactly that type. A time.Time binding
// therefore receives a time.Time unchanged, even for a date or time column;
// Scan converts to Date, Time, Timestamp or TimestampTZ only for those
// bindings.
//
// Scan also converts the driver values lib/pq returns into the other members:
//
//   - int8, int16, int32, uint8, uint16, uint32 and uint64: an int64 that
//     fits; uint64 also decimal text.
//   - float32: a float64, rounded.
//   - uuid.UUID, Numeric, netip.Prefix (inet), CIDR and Interval: text.
//   - Date, Time and Timestamp: a time.Time or text.
//   - TimestampTZ: a time.Time.
//   - DateRange: text.
//
// json.RawMessage is not converted: Scan accepts only exactly that type, and
// BindJSONColumn decodes the []byte that drivers return for JSON columns.
//
// ColumnValue.Scan and ColumnValue.DriverValue define the conversions for each
// member, and each type's own documentation its range and zero value.
type ColumnType interface {
	integerColumnType | floatColumnType | bool | string | []byte | time.Time | json.RawMessage | uuid.UUID | Numeric |
		netip.Prefix | CIDR | Interval | Date | Time | Timestamp | TimestampTZ | DateRange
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
	ErrColumnType = errors.New("sqlext: column value has an unexpected type")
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
// netip.Prefix.IsValid first. Likewise NewColumnValue(CIDR{}) is not NULL but
// holds the invalid zero CIDR; build a CIDR with NewCIDR or ParseCIDR. An
// Interval with all components at their minimum or all at their maximum is
// reserved for infinity, which Scan rejects and DriverValue does not send.
// NewColumnValue(Date{}) is not NULL but holds the invalid zero Date; build a
// Date with NewDate. The same holds for the zero Timestamp and NewTimestamp,
// and for the zero TimestampTZ and NewTimestampTZ.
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
// For netip.Prefix Scan accepts a valid source of exactly type netip.Prefix,
// or inet text as a string or []byte, the form in which lib/pq returns inet
// columns. Text with a slash, such as "192.168.1.5/24" or "2001:db8::1/64", is
// parsed with netip.ParsePrefix. PostgreSQL prints an inet value whose prefix
// length is the full address length without one, so text without a slash,
// such as "192.168.1.5" or "2001:db8::1", is parsed with netip.ParseAddr and
// becomes a prefix of the full length, /32 or /128. Host bits are kept, not
// masked, and an IPv4-mapped IPv6 address, such as "::ffff:192.0.2.1", stays
// IPv6. Rejected are an invalid netip.Prefix, such as the zero netip.Prefix;
// empty text; a prefix length out of range for the address; an IPv6 zone,
// such as "fe80::1%eth0", which inet cannot hold; and any other text or type.
//
// For CIDR Scan accepts a valid source of exactly type CIDR, or cidr text as
// a string or []byte, the form in which lib/pq returns cidr columns, parsed
// with ParseCIDR. The text needs a full address and an explicit prefix
// length, as PostgreSQL prints cidr values, such as "192.168.1.0/24" or
// "2001:db8::/32". Rejected are the zero CIDR; text with host bits set to the
// right of the prefix, such as the inet text "192.168.1.5/24", which is never
// masked; text without a prefix length or with an abbreviated address; an
// IPv6 zone; a netip.Prefix source, even a masked one, since CIDR is a
// distinct type; and any other text or type.
//
// For Interval Scan accepts a source of exactly type Interval, or interval
// text as a string or []byte in the postgres IntervalStyle, the PostgreSQL
// default and the form in which lib/pq returns interval columns, such as
// "-1 years -2 mons +3 days -04:05:06.000007" or "1 day 25:00:00". The text
// holds optional year, month and day fields, in that order, each an
// optionally signed integer and its unit, followed by an optional clock: an
// optional sign, at least two digits of hours, which may exceed 23, two digits
// each of minutes and seconds below 60, and optionally one to six digits of
// fractional seconds. Each field has its own sign, and the clock's sign
// applies to the whole clock. Fields are separated by single spaces. Years
// count twelve months. Arithmetic is checked: a component out of range for
// its Interval field is rejected, never wrapped around, while the extremes
// PostgreSQL prints, such as "-2562047788:00:54.775808" for math.MinInt64
// microseconds, are read exactly. Rejected are empty text; the other
// IntervalStyles, sql_standard, postgres_verbose and iso_8601, except where
// their text is identical to the postgres style, as for a clock of at least
// two hour digits alone; infinity and -infinity; more than six fractional
// digits; and any other text or type. Also rejected, as an exact source or as
// text, are the two values reserved for infinity, all components at their
// minimum or all at their maximum: PostgreSQL 17 and later store them as
// -infinity and infinity, while earlier versions store them as finite
// intervals, which therefore cannot be scanned. Any single component may
// still be at its minimum or maximum. Scan neither reads nor changes the
// session's IntervalStyle; keep it at postgres, the default, on sessions that
// read Interval columns. A zero-length interval, such as "00:00:00", is a
// valid value, not NULL.
//
// For Date Scan accepts a valid source of exactly type Date, a time.Time at
// midnight, or date text as a string or []byte. lib/pq parses date columns
// into a time.Time at midnight with a zero offset; Scan takes the calendar
// date of a time.Time in its own location, without converting it to UTC, and
// rejects any other time of day rather than truncating it. The text is what
// PostgreSQL prints in the ISO DateStyle, the default, and what a date::text
// projection returns: at least four year digits, with no leading zero beyond
// four, a two-digit month and day, and " BC" after years before 1 AD, such as
// "2024-02-29", "0044-03-15 BC" or "5874897-12-31". The other DateStyles are
// not parsed; keep DateStyle at ISO, which lib/pq also needs to parse date
// columns itself. Rejected are the zero Date; dates outside the finite range
// of PostgreSQL 16, from 4714-11-24 BC through 5874897-12-31; impossible days,
// such as February 29 of a common year; year 0 in text; infinity and
// -infinity, which lib/pq returns as text; malformed text; and any other type.
// A driver that turns infinity into a finite time.Time, as lib/pq does after
// pq.EnableInfinityTs, cannot be told apart from that date: Scan accepts the
// time.Time if it is midnight of a date in range.
//
// For Time Scan accepts a source of exactly type Time, a time.Time, or time
// text as a string or []byte. lib/pq parses time columns into a time.Time on
// January 1 of year 0; Scan reads the hour, minute, second and microsecond of
// a time.Time in its own location, without converting it to UTC or any other
// zone, and otherwise ignores its date. A time.Time with a fraction of a
// microsecond, which PostgreSQL cannot store, is rejected rather than
// truncated. lib/pq cannot represent 24:00:00 in a time.Time and returns
// midnight of the next day instead, January 2 of year 0 with a zero offset.
// Scan reserves that encoding: rather than read its clock as 00:00:00, the
// start of a day, it rejects a time.Time that is exactly midnight, with no
// fraction, on January 2 of year 0 in a location with a zero offset, so a
// native time column holding 24:00:00 cannot be scanned. Select time::text to
// read the full range without loss. A time.Time from another source that
// equals the reserved encoding, such as a timestamp column holding
// 0001-01-02 00:00:00 BC, cannot be told apart from it and is rejected too;
// project such a column to the SQL type time in the query, as in ts::time or
// ts::time::text. The same instant in a zone with a non-zero offset, any
// other time of day, and any other date are read by their clock as usual.
// The text is what PostgreSQL prints for a time and what a time::text
// projection returns: two digits each of hours, minutes and seconds, then,
// unless the fraction is zero, a decimal point and one to six digits of
// fractional seconds without trailing zeros, such as "00:00:00",
// "12:34:56.5", "23:59:59.999999" or "24:00:00". Rejected are times after
// 24:00:00, such as "24:00:00.000001"; fields out of range, such as
// "23:60:00"; more than six fractional digits, rather than rounding them; a
// fraction with trailing zeros, which PostgreSQL does not print; time zones,
// so timetz text is rejected; empty and other malformed text; and any other
// type. The zero Time, midnight, is a valid value, not
// NULL.
//
// For Timestamp Scan accepts a valid source of exactly type Timestamp, a
// time.Time, or timestamp text as a string or []byte. lib/pq parses timestamp
// columns into a time.Time with a zero offset; Scan takes the date and clock
// of a time.Time as delivered, in its own location, without converting it to
// UTC, and rejects a fraction of a microsecond rather than truncating it.
// A timestamptz column also arrives as a time.Time, which lib/pq delivers in
// the session's TimeZone, so Scan reads its wall clock there; select
// ts AT TIME ZONE 'UTC', or another zone, to choose it in the query. The text
// is what PostgreSQL prints in the ISO DateStyle and what a timestamp::text
// projection returns: the date as for Date, a space, the clock as for Time,
// then " BC" for years before 1 AD, such as "2024-02-29 12:34:56.5" or
// "4714-11-24 00:00:00 BC". Rejected are the zero Timestamp; timestamps
// outside the finite range of PostgreSQL 16, from 4714-11-24 00:00:00 BC
// through 294276-12-31 23:59:59.999999; the clock 24:00:00; infinity and
// -infinity, which lib/pq returns as text; text with a time zone or offset,
// so timestamptz text is rejected; malformed text; and any other type. As for
// Date, a driver that turns infinity into a finite time.Time, as lib/pq does
// after pq.EnableInfinityTs, cannot be told apart from that timestamp.
//
// For TimestampTZ Scan accepts a valid source of exactly type TimestampTZ or
// a time.Time, and nothing else. lib/pq parses timestamptz columns into a
// time.Time in the session's TimeZone, or at the offset the server printed
// where Go's zone data disagrees; Scan keeps the instant and normalizes it to
// UTC, as NewTimestampTZ does, so the session's TimeZone never changes the
// value and the offset is not kept. A fraction of a microsecond is rejected
// rather than truncated, and so is an instant outside the finite range of
// PostgreSQL 16, judged in UTC. Text is not parsed: infinity and -infinity,
// which lib/pq returns as text, a timestamptz::text projection, whose form
// depends on the session's TimeZone and DateStyle, and the text DriverValue
// sends are all rejected, as is any other type. A time.Time does not record
// the SQL type it came from, so Scan cannot tell a timestamptz column from a
// timestamp, date or time column, which lib/pq also returns as a time.Time
// with a zero offset: Scan reads that wall clock as UTC. Convert such a column
// in the query, as in ts AT TIME ZONE 'Europe/Berlin', to choose its zone. As
// for Date, a driver that turns infinity into a finite time.Time, as lib/pq
// does after pq.EnableInfinityTs, cannot be told apart from that instant.
//
// For DateRange Scan accepts a source of exactly type DateRange, or daterange
// text as a string or []byte, the form in which lib/pq returns daterange
// columns, and what a daterange::text projection returns. The text is what
// PostgreSQL prints for a daterange in the ISO DateStyle, the default, which
// is always canonical: "empty"; or "[" and an inclusive lower bound, or "("
// where there is none, then a comma, an exclusive upper bound, if any, and
// ")". A bound is a date as for Date, enclosed in double quotes exactly when
// it has the " BC" suffix, as PostgreSQL quotes it, such as
// "[2024-01-01,2024-02-01)", "(,2024-02-01)", "[2024-01-01,)", "(,)" or
// `["0044-03-15 BC",0001-01-01)`. Text PostgreSQL accepts as input but never
// prints is rejected rather than canonicalized: an inclusive upper bound,
// such as "[2024-01-01,2024-01-31]"; an exclusive lower bound; equal or
// reversed bounds; white space; other quoting; and "empty" in another letter
// case. PostgreSQL never prints such text for a daterange column, so Scan
// does not guess at its meaning, and canonicalizing an inclusive upper bound
// of 5874897-12-31 would need a day after it, which is not a Date; DateRange
// explains why such a range has no finite upper bound. Also rejected are the bounds infinity and -infinity, which PostgreSQL
// keeps apart from an omitted bound and which DateRange cannot hold; bounds
// outside the range of Date; other DateStyles; any other text; and any other
// type, including Date and time.Time. Keep DateStyle at ISO on sessions that
// read DateRange columns. The empty range, the zero DateRange, is a valid
// value, not NULL.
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
	// do netip.Prefix, CIDR, Interval, Date, Timestamp and TimestampTZ, which
	// it validates.
	if value, ok := src.(T); ok {
		switch src.(type) {
		case []byte, json.RawMessage, netip.Prefix, CIDR, Interval, Date, Timestamp, TimestampTZ:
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
	case *netip.Prefix:
		err = scanPrefix(dst, src)
	case *CIDR:
		err = scanCIDR(dst, src)
	case *Interval:
		err = scanInterval(dst, src)
	case *Date, *DateRange:
		err = scanDateKind(dst, src)
	case *Time:
		err = scanTime(dst, src)
	case *Timestamp, *TimestampTZ:
		err = scanTimestampKind(dst, src)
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

// scanPrefix reads inet text, not the binary form of inet, because lib/pq
// returns inet columns as text. An exact netip.Prefix must be valid: the zero
// netip.Prefix, or one built by netip.PrefixFrom with a length out of range,
// holds no address and prefix length that PostgreSQL could store.
func scanPrefix(dst *netip.Prefix, src any) error {
	var text string
	switch s := src.(type) {
	case netip.Prefix:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", ErrColumnType, src)
		}
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	prefix, ok := parseInet(text)
	if !ok {
		return fmt.Errorf("%w: %T is not inet text", ErrColumnType, src)
	}
	*dst = prefix
	return nil
}

// parseInet reports whether text is an inet value. netip errors are not
// returned because they quote the input. netip.ParsePrefix rejects zones
// itself, but netip.PrefixFrom silently drops one, so a bare address is
// checked for a zone here.
func parseInet(text string) (netip.Prefix, bool) {
	if strings.Contains(text, "/") {
		prefix, err := netip.ParsePrefix(text)
		return prefix, err == nil
	}
	addr, err := netip.ParseAddr(text)
	if err != nil || addr.Zone() != "" {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(addr, addr.BitLen()), true
}

// scanCIDR reads cidr text, not the binary form of cidr, because lib/pq
// returns cidr columns as text. An exact CIDR must be valid: the zero CIDR
// holds no network that PostgreSQL could store. A netip.Prefix source is
// rejected by type, so that an inet value never becomes a CIDR implicitly.
func scanCIDR(dst *CIDR, src any) error {
	var text string
	switch s := src.(type) {
	case CIDR:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", ErrColumnType, src)
		}
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	cidr, err := ParseCIDR(text)
	if err != nil {
		return fmt.Errorf("%w: %T is not cidr text", ErrColumnType, src)
	}
	*dst = cidr
	return nil
}

// scanInterval reads interval text, not the binary form of interval, because
// lib/pq returns interval columns as text. Integer and float sources are
// rejected by type: none holds the months and days of an interval, and a
// number of seconds would be an implicit conversion between kinds of value.
func scanInterval(dst *Interval, src any) error {
	var text string
	switch s := src.(type) {
	case Interval:
		if isReservedInterval(s) {
			return fmt.Errorf("%w: %T is reserved for an infinite interval", ErrColumnType, src)
		}
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	interval, ok := parseInterval(text)
	if !ok {
		return fmt.Errorf("%w: %T is not postgres-style interval text in range", ErrColumnType, src)
	}
	*dst = interval
	return nil
}

// scanDate reads a time.Time as well as text because lib/pq returns date
// columns as a time.Time, while a date::text projection, or a driver that
// returns text, yields ISO date text.
func scanDate(dst *Date, src any) error {
	switch s := src.(type) {
	case Date:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", ErrColumnType, src)
		}
		*dst = s
		return nil
	case time.Time:
		d, ok := dateFromTime(s)
		if !ok {
			return fmt.Errorf("%w: %T is not midnight of a finite date", ErrColumnType, src)
		}
		*dst = d
		return nil
	case string:
		return parseDateText(dst, src, s)
	case []byte:
		return parseDateText(dst, src, string(s))
	}
	return columnTypeError(src, *dst)
}

func parseDateText(dst *Date, src any, text string) error {
	d, ok := parseDate(text)
	if !ok {
		return fmt.Errorf("%w: %T is not finite ISO date text", ErrColumnType, src)
	}
	*dst = d
	return nil
}

// scanDateKind converts into Date and DateRange. It is separate from
// convertColumnValue only to keep that switch small; dst is a pointer to one
// of those types.
func scanDateKind(dst, src any) error {
	switch d := dst.(type) {
	case *Date:
		return scanDate(d, src)
	case *DateRange:
		return scanDateRange(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// scanDateRange reads daterange text, the form in which lib/pq returns
// daterange columns. Every DateRange is canonical, so an exact source needs
// no check. A Date or time.Time source is rejected by type: a single day is
// not a range.
func scanDateRange(dst *DateRange, src any) error {
	var text string
	switch s := src.(type) {
	case DateRange:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	r, ok := parseDateRange(text)
	if !ok {
		return fmt.Errorf("%w: %T is not canonical ISO daterange text with finite bounds", ErrColumnType, src)
	}
	*dst = r
	return nil
}

// scanTime reads a time.Time as well as text because lib/pq returns time
// columns as a time.Time, while a time::text projection, the only form that
// carries 24:00:00 through lib/pq, yields text. The time.Time lib/pq decodes
// 24:00:00 into is rejected, not read as midnight, so that the end of a day
// never silently becomes its start. Every Time is valid, so an exact source
// needs no check.
func scanTime(dst *Time, src any) error {
	switch s := src.(type) {
	case Time:
		*dst = s
		return nil
	case time.Time:
		if isLibPQEndOfDay(s) {
			return fmt.Errorf("%w: %T at midnight of January 2, year 0, with a zero offset is how lib/pq decodes time 24:00:00; "+
				"select the column as time::text to read it", ErrColumnType, src)
		}
		value, ok := timeFromClock(s)
		if !ok {
			return fmt.Errorf("%w: %T has a fraction of a microsecond", ErrColumnType, src)
		}
		*dst = value
		return nil
	case string:
		return parseTimeText(dst, src, s)
	case []byte:
		return parseTimeText(dst, src, string(s))
	}
	return columnTypeError(src, *dst)
}

func parseTimeText(dst *Time, src any, text string) error {
	value, ok := parseTime(text)
	if !ok {
		return fmt.Errorf("%w: %T is not PostgreSQL time text", ErrColumnType, src)
	}
	*dst = value
	return nil
}

// scanTimestamp reads a time.Time as well as text because lib/pq returns
// timestamp columns as a time.Time, while a timestamp::text projection, or a
// driver that returns text, yields ISO timestamp text. Unlike scanTime it
// reserves no time.Time: a timestamp never holds 24:00:00.
func scanTimestamp(dst *Timestamp, src any) error {
	switch s := src.(type) {
	case Timestamp:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", ErrColumnType, src)
		}
		*dst = s
		return nil
	case time.Time:
		ts, ok := timestampFromTime(s)
		if !ok {
			return fmt.Errorf("%w: %T is not a finite timestamp in whole microseconds", ErrColumnType, src)
		}
		*dst = ts
		return nil
	case string:
		return parseTimestampText(dst, src, s)
	case []byte:
		return parseTimestampText(dst, src, string(s))
	}
	return columnTypeError(src, *dst)
}

func parseTimestampText(dst *Timestamp, src any, text string) error {
	ts, ok := parseTimestamp(text)
	if !ok {
		return fmt.Errorf("%w: %T is not finite ISO timestamp text", ErrColumnType, src)
	}
	*dst = ts
	return nil
}

// scanTimestampKind converts into Timestamp and TimestampTZ. It is separate
// from convertColumnValue only to keep that switch small; dst is a pointer to
// one of those types.
func scanTimestampKind(dst, src any) error {
	switch d := dst.(type) {
	case *Timestamp:
		return scanTimestamp(d, src)
	case *TimestampTZ:
		return scanTimestampTZ(d, src)
	}
	return fmt.Errorf("%w: unsupported destination %T", ErrColumnMapping, dst)
}

// scanTimestampTZ reads a time.Time only, the form in which lib/pq returns
// every finite timestamptz. Text is rejected by type rather than parsed: the
// text PostgreSQL prints for timestamptz follows the session's TimeZone and
// DateStyle, and the only text lib/pq returns for a timestamptz column is
// infinity or -infinity.
func scanTimestampTZ(dst *TimestampTZ, src any) error {
	switch s := src.(type) {
	case TimestampTZ:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", ErrColumnType, src)
		}
		*dst = s
		return nil
	case time.Time:
		ts, err := NewTimestampTZ(s)
		if err != nil {
			return fmt.Errorf("%w: %T is not a finite instant in whole microseconds", ErrColumnType, src)
		}
		*dst = ts
		return nil
	}
	return columnTypeError(src, *dst)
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
//   - netip.Prefix: its text form, as returned by netip.Prefix.String, such
//     as "192.168.1.5/24", with host bits kept and an explicit prefix length,
//     /32 or /128 for a host. Cast the parameter explicitly in the statement,
//     as in @addr::inet; without a cast PostgreSQL infers the parameter type
//     from its context, which may be text. An invalid netip.Prefix, such as
//     the zero netip.Prefix, is not NULL: it becomes "invalid Prefix", which
//     the ::inet cast rejects, but which a text parameter would store. Check
//     netip.Prefix.IsValid before calling NewColumnValue.
//   - CIDR: its text form, as returned by CIDR.String, such as
//     "192.168.1.0/24", always with an explicit prefix length. Cast the
//     parameter explicitly in the statement, as in @net::cidr; without a cast
//     PostgreSQL infers the parameter type from its context, which may be
//     text. The zero CIDR is not NULL: it becomes "invalid Prefix", which the
//     ::cidr cast rejects, but which a text parameter would store. Build a
//     CIDR with NewCIDR or ParseCIDR.
//   - Interval: text naming every component in whole units, each with an
//     explicit sign, such as "-14 months +3 days -14706000007 microseconds";
//     the zero Interval becomes "+0 months +0 days +0 microseconds", not
//     NULL. PostgreSQL reads this text as exact integers, without a float
//     conversion, for the full range of every component. The clock form
//     PostgreSQL prints is not used because the server rejects it as input
//     for math.MinInt64 microseconds. Cast the parameter explicitly in the
//     statement, as in @delay::interval; without a cast PostgreSQL infers the
//     parameter type from its context, which may be text. A column or cast
//     with fields or a precision, such as interval day or interval(3),
//     truncates or rounds the value on the server. The two Interval values
//     reserved for infinity, all components at their minimum or all at their
//     maximum, are not NULL: they become "invalid Interval", which the
//     ::interval cast rejects, but which a text parameter would store.
//     PostgreSQL 17 and later would otherwise store them silently as
//     -infinity and infinity; earlier versions would store them as finite
//     intervals, which this package does not send.
//   - Date: its text as PostgreSQL prints it in the ISO DateStyle, such as
//     "2024-02-29", with the year padded to four digits and " BC" after years
//     before 1 AD, such as "4714-11-24 BC". PostgreSQL reads this text as the
//     same date in every DateStyle. Cast the parameter explicitly in the
//     statement, as in @day::date; without a cast PostgreSQL infers the
//     parameter type from its context, which may be text. The zero Date is
//     not NULL: it becomes "invalid Date", which the ::date cast rejects, but
//     which a text parameter would store. Build a Date with NewDate.
//   - Time: its text as PostgreSQL prints it, such as "00:00:00",
//     "12:34:56.5", "23:59:59.999999" or "24:00:00", with fractional seconds
//     only when they are not zero and without trailing zeros. The zero Time
//     is midnight and becomes "00:00:00", not NULL. Cast the parameter
//     explicitly in the statement, as in @clock::time; without a cast
//     PostgreSQL infers the parameter type from its context, which may be
//     text. A column or cast with a precision, such as time(3), rounds the
//     value on the server.
//   - Timestamp: its text as PostgreSQL prints it in the ISO DateStyle, such
//     as "2024-02-29 12:34:56.5" or "4714-11-24 00:00:00 BC", which
//     PostgreSQL reads as the same timestamp in every DateStyle. Cast the
//     parameter explicitly in the statement, as in @scheduled_at::timestamp;
//     without a cast PostgreSQL infers the parameter type from its context,
//     which may be text or timestamptz, and timestamptz would read the text
//     in the session's TimeZone. The zero Timestamp is not NULL: it becomes
//     "invalid Timestamp", which the ::timestamp cast rejects, but which a
//     text parameter would store. A column or cast with a precision, such as
//     timestamp(3), rounds the value on the server.
//   - TimestampTZ: its instant in UTC as text with an explicit offset: the
//     date and clock as for Timestamp, then "+00:00", then " BC" for years
//     before 1 AD, such as "2024-02-29 12:34:56.5+00:00",
//     "294276-12-31 23:59:59.999999+00:00" or "4714-11-24 00:00:00+00:00 BC".
//     The offset makes PostgreSQL read the same instant whatever the
//     session's TimeZone, and the ISO form whatever its DateStyle. Cast the
//     parameter explicitly in the statement, as in @received_at::timestamptz;
//     without a cast PostgreSQL infers the parameter type from its context,
//     which may be text, or timestamp, which ignores the offset. The zero
//     TimestampTZ is not NULL: it becomes "invalid TimestampTZ", which the
//     ::timestamptz cast rejects, but which a text parameter would store. A
//     column or cast with a precision, such as timestamptz(3), rounds the
//     value on the server.
//   - DateRange: its canonical text as PostgreSQL prints it in the ISO
//     DateStyle, the same text Scan reads, such as "[2024-01-01,2024-02-01)",
//     "(,2024-02-01)", "[2024-01-01,)", "(,)" or
//     `["0044-03-15 BC",0001-01-01)`. PostgreSQL reads its bounds as the same
//     dates in every DateStyle. Cast the parameter explicitly in the
//     statement, as in @period::daterange; without a cast PostgreSQL infers
//     the parameter type from its context, which may be text. The zero
//     DateRange is the empty range and becomes "empty", not NULL.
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
		return v.String(), true
	case *CIDR:
		return v.String(), true
	case *Interval:
		return formatInterval(*v), true
	case *Date:
		return formatDate(*v), true
	case *Time:
		return formatTime(*v), true
	case *Timestamp:
		return formatTimestamp(*v), true
	case *TimestampTZ:
		return formatTimestampTZ(*v), true
	case *DateRange:
		return formatDateRange(*v), true
	}
	return "", false
}
