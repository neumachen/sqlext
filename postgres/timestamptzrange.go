package postgres

import (
	"fmt"
	"strings"
	"time"
)

// TimestampTZRange is a PostgreSQL tstzrange with finite bounds: the instants
// between a lower and an upper bound, each of which is either inclusive or
// exclusive, as RangeBound records. Either bound may be omitted, independently
// of the other, to leave that side unbounded. Each bound is a TimestampTZ, an
// instant held in UTC, so the zone or offset a bound was built or read in is
// not kept, as PostgreSQL does not keep it: the same stored range read in any
// session TimeZone is the same TimestampTZRange.
//
// timestamptz is a continuous type to PostgreSQL, so it keeps the bounds and
// inclusive flags of a tstzrange as given, and so does TimestampTZRange, with
// the same two rules as TimestampRange: equal bounds hold the single instant
// [t,t] when both are inclusive, and are the empty range otherwise; and an
// omitted bound has no inclusive flag. So a TimestampTZRange holds each range
// in exactly one way, and == compares ranges as PostgreSQL's = does.
//
// The zero TimestampTZRange is the empty range, which contains no instants.
// It is a valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL.
// The empty range is also distinct from the fully unbounded range, which has
// neither bound and contains every instant. Build any other range with
// NewTimestampTZRange.
//
// TimestampTZRange holds finite bounds only. PostgreSQL also accepts the
// timestamps infinity and -infinity as bounds, which differ from an omitted
// bound: lower_inf and upper_inf report false for them, and they keep their
// inclusive flag. Such ranges are rejected rather than read as unbounded.
// TimestampTZRange has no range operators; compute them in SQL.
type TimestampTZRange struct {
	// The bounds are stored flat, as in TimestampRange.
	lower    TimestampTZ
	upper    TimestampTZ
	lowerInc bool
	upperInc bool
	hasLower bool
	hasUpper bool
	// nonEmpty is false for the empty range, so that the zero
	// TimestampTZRange is empty. The bound fields are zero whenever it is
	// false.
	nonEmpty bool
}

const (
	// isoZeroOffsetText is how PostgreSQL prints a zero UTC offset in the ISO
	// DateStyle, and the explicit offset FormatTimestampTZRange writes, so
	// that its text is what the server prints in a UTC session.
	isoZeroOffsetText = "+00"
	// maxUTCOffsetHours bounds the UTC offsets PostgreSQL 16 prints, in
	// either direction. timestamptz input accepts at most 15:59:59
	// (MAX_TZDISP_HOUR in src/include/datatype/timestamp.h), but a session
	// TimeZone may be a POSIX-style zone, whose offsets getsecs in
	// src/timezone/localtime.c reads up to 167:59:60, which is 168 hours, as
	// in 'FOO-167:59:60'; and a daylight saving rule without its own offset
	// adds one hour to that, as in 'FOO-167:59:60BAR,M3.2.0,M11.1.0', which
	// prints "+169" in summer. Larger zones are rejected by SET TimeZone.
	maxUTCOffsetHours = 169
	maxUTCOffset      = maxUTCOffsetHours * secondsPerHour
	// minUTCOffsetHourDigits is the width EncodeTimezone in
	// src/backend/utils/adt/datetime.c pads offset hours to; larger hours
	// print in full, up to maxUTCOffsetHourDigits.
	minUTCOffsetHourDigits = 2
	maxUTCOffsetHourDigits = 3
	secondsPerMinute       = 60
	secondsPerHour         = 60 * secondsPerMinute
)

// NewTimestampTZRange returns the range between lower and upper, each
// inclusive or exclusive as its Inclusive field says. A nil lower or upper
// omits that bound, leaving the range unbounded on that side, so
// NewTimestampTZRange(nil, nil) is the fully unbounded range. The bounds are
// copied, and compared as instants.
//
// Equal bounds return the single instant when both are inclusive, and the
// empty range, the zero TimestampTZRange, otherwise, as PostgreSQL does for
// [t,t), (t,t] and (t,t). No other range is made empty: TimestampRange
// explains why. A lower bound after the upper bound, which PostgreSQL rejects
// too, or an invalid TimestampTZ, such as the zero TimestampTZ, as a bound
// returns an error wrapping sqlext.ErrColumnType. The error does not quote
// the input.
func NewTimestampTZRange(lower, upper *RangeBound[TimestampTZ]) (TimestampTZRange, error) {
	r := TimestampTZRange{nonEmpty: true}
	if lower != nil {
		if !lower.Value.IsValid() {
			return TimestampTZRange{}, fmt.Errorf("%w: invalid lower bound for a TimestampTZRange", errColumnType)
		}
		r.lower, r.lowerInc, r.hasLower = lower.Value, lower.Inclusive, true
	}
	if upper != nil {
		if !upper.Value.IsValid() {
			return TimestampTZRange{}, fmt.Errorf("%w: invalid upper bound for a TimestampTZRange", errColumnType)
		}
		r.upper, r.upperInc, r.hasUpper = upper.Value, upper.Inclusive, true
	}
	if r.hasLower && r.hasUpper {
		switch compareTimestamps(r.lower.utc, r.upper.utc) {
		case 0:
			if !r.lowerInc || !r.upperInc {
				return TimestampTZRange{}, nil
			}
		case 1:
			return TimestampTZRange{}, fmt.Errorf("%w: TimestampTZRange lower bound is after its upper bound", errColumnType)
		}
	}
	return r, nil
}

// IsEmpty reports whether t is the empty range, which contains no instants.
func (t TimestampTZRange) IsEmpty() bool {
	return !t.nonEmpty
}

// Lower returns the lower bound of t and true, or the zero RangeBound and
// false when t has none: when t is unbounded below or empty.
func (t TimestampTZRange) Lower() (RangeBound[TimestampTZ], bool) {
	if !t.hasLower {
		return RangeBound[TimestampTZ]{}, false
	}
	return RangeBound[TimestampTZ]{Value: t.lower, Inclusive: t.lowerInc}, true
}

// Upper returns the upper bound of t and true, or the zero RangeBound and
// false when t has none: when t is unbounded above or empty.
func (t TimestampTZRange) Upper() (RangeBound[TimestampTZ], bool) {
	if !t.hasUpper {
		return RangeBound[TimestampTZ]{}, false
	}
	return RangeBound[TimestampTZ]{Value: t.upper, Inclusive: t.upperInc}, true
}

// ScanTimestampTZRange sets *dst from src, a value a driver returns for a
// tstzrange column. It accepts a TimestampTZRange, or tstzrange text as a
// string or []byte, the form in which lib/pq returns tstzrange columns, and
// what a tstzrange::text projection returns. Unlike ScanTimestampTZ, which
// reads the time.Time lib/pq parses a timestamptz column into, it parses
// text, because lib/pq returns every range as text.
//
// The text is what PostgreSQL prints for a tstzrange in the ISO DateStyle,
// the default, framed as for ScanTimestampRange: "empty", "(,)", or the
// bounds in their brackets, each always enclosed in double quotes. A bound is
// the instant as a wall clock in the session's TimeZone: the date and clock as
// for ScanTimestamp, in exact microseconds, then the UTC offset of that zone
// at that instant, then " BC" for years before 1 AD. The offset is a sign and
// the hours, two digits, or three from 100 hours, then ":" and two-digit
// minutes unless minutes and seconds are both zero, then ":" and two-digit
// seconds unless they are zero, as PostgreSQL prints it: "+00" for UTC,
// "+05:45", "-03:30", "-00:25:21" for a historical local mean time, or
// "+168" and "+169" for POSIX-style zones such as 'FOO-167:59:60' and its
// daylight saving time, whose offsets may reach 169 hours, such as
// `["2024-01-01 05:45:00+05:45","2024-02-01 18:19:56.5+05:45")` or
// `["4714-11-23 12:00:00-12 BC",)`. ScanTimestampTZRange converts each wall
// clock to UTC before it checks the range, as NewTimestampTZ does, because at
// the endpoints of PostgreSQL 16 the wall clock in a session's zone can lie a
// week, and a year, outside the finite range while the instant lies inside
// it, such as "294277-01-01 13:59:59.999999+14" or
// "294277-01-07 23:59:59.999999+168" for the last instant. So the
// session's TimeZone never changes the value: the same stored range read in
// any zone is the same TimestampTZRange.
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// normalized, as for ScanTimestampRange: an omitted bound with an inclusive
// bracket; equal bounds that are not both inclusive; reversed bounds;
// unquoted bounds; white space outside the quotes; "empty" in another letter
// case; a bound without an offset, so tsrange text is rejected; offsets in a
// form PostgreSQL does not print, such as "+00:00", "-00", "+05:30:00", "Z"
// or a zone name or abbreviation; offsets beyond 169 hours, which no session
// TimeZone PostgreSQL 16 accepts can print; and the clock 24:00:00. Also rejected are the bounds
// infinity and -infinity, which TimestampTZRange cannot hold; instants
// outside the finite range of TimestampTZ, judged in UTC; and any other text
// or type, including TimestampTZ, time.Time and TimestampRange. The SQL,
// Postgres and German DateStyles print zone abbreviations and other date
// orders, and are not parsed: keep DateStyle at ISO, with any date order, on
// sessions that read TimestampTZRange columns. TimeZone may be any zone. The
// empty range, the zero TimestampTZRange, is a valid value.
//
// Every TimestampTZRange is built by NewTimestampTZRange or is the zero
// value, so an exact source needs no check.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanTimestampTZRange(dst *TimestampTZRange, src any) error {
	var text string
	switch s := src.(type) {
	case TimestampTZRange:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	r, ok := parseTimestampTZRange(text)
	if !ok {
		return fmt.Errorf("%w: %T is not ISO tstzrange text with finite bounds", errColumnType, src)
	}
	*dst = r
	return nil
}

// FormatTimestampTZRange returns r as PostgreSQL prints a tstzrange in the
// ISO DateStyle in a session whose TimeZone is UTC, the text
// sqlext.ColumnValue.DriverValue sends for a TimestampTZRange and text
// ScanTimestampTZRange reads: "empty", or the bounds in their brackets, each
// quoted and written as its UTC date and clock, as FormatTimestamp prints
// them, then the explicit offset "+00", then " BC" for years before 1 AD, such
// as `["2024-01-01 00:00:00+00","2024-02-01 12:34:56.5+00")`,
// `(,"4714-11-24 00:00:00+00 BC"]` or "(,)". The explicit offset makes
// PostgreSQL read the same instants whatever the session's TimeZone, and the
// ISO form whatever its DateStyle. Cast the parameter explicitly in the
// statement, as in @period::tstzrange; without a cast PostgreSQL infers the
// parameter type from its context, which may be text, or tsrange, which
// ignores the offsets. The zero TimestampTZRange is the empty range and
// returns "empty".
func FormatTimestampTZRange(r TimestampTZRange) string {
	if r.IsEmpty() {
		return emptyRangeText
	}
	var lower, upper *RangeBound[TimestampTZ]
	if bound, ok := r.Lower(); ok {
		lower = &bound
	}
	if bound, ok := r.Upper(); ok {
		upper = &bound
	}
	return formatQuotedRange(lower, upper, formatTimestampTZRangeBound)
}

func formatTimestampTZRangeBound(ts TimestampTZ) string {
	return formatTimestampTZAt(ts, isoZeroOffsetText)
}

// parseTimestampTZRange reads only the text PostgreSQL prints for a tstzrange
// in the ISO DateStyle, in any session TimeZone. parseQuotedRange rejects the
// brackets and quoting PostgreSQL never prints, parseTimestampTZ infinite and
// malformed bounds, and NewTimestampTZRange reversed bounds. A range
// NewTimestampTZRange makes empty is rejected as well, because PostgreSQL
// prints it as "empty".
func parseTimestampTZRange(text string) (TimestampTZRange, bool) {
	if text == emptyRangeText {
		return TimestampTZRange{}, true
	}
	lower, upper, ok := parseQuotedRange(text, parseTimestampTZ)
	if !ok {
		return TimestampTZRange{}, false
	}
	r, err := NewTimestampTZRange(lower, upper)
	if err != nil || r.IsEmpty() {
		return TimestampTZRange{}, false
	}
	return r, true
}

// parseTimestampTZ reads a timestamptz as PostgreSQL prints it in the ISO
// DateStyle: a wall clock in the session's TimeZone, as parseTimestamp reads
// a timestamp, then the offset of that zone, as parseUTCOffset reads it, then
// any " BC". The wall clock is only checked to be a day of the calendar and a
// clock before 24:00:00; it is converted to UTC first, and NewTimestampTZ then
// checks the range of the instant, since the wall clock at an endpoint of the
// range can lie outside it while the instant lies inside, and the reverse.
func parseTimestampTZ(text string) (TimestampTZ, bool) {
	dateText, rest, ok := strings.Cut(text, " ")
	if !ok {
		return TimestampTZ{}, false
	}
	rest, bc := strings.CutSuffix(rest, bcSuffix)
	if bc {
		dateText += bcSuffix
	}
	split := strings.IndexAny(rest, "+-")
	if split < 0 {
		return TimestampTZ{}, false
	}
	year, month, day, okDate := parseDateFields(dateText)
	clock, okClock := parseTime(rest[:split])
	offset, okOffset := parseUTCOffset(rest[split:])
	if !okDate || !okClock || !okOffset {
		return TimestampTZ{}, false
	}
	hour, minute, second := clock.Clock()
	if hour == maxTimeHour {
		return TimestampTZ{}, false
	}
	// The fields are checked above, so time.Date normalizes nothing, and the
	// wall clock and offset of every year PostgreSQL prints fit a time.Time.
	wall := time.Date(year, month, day, hour, minute, second, clock.Microsecond()*nanosecondsPerMicrosecond, time.UTC)
	ts, err := NewTimestampTZ(wall.Add(-time.Duration(offset) * time.Second))
	return ts, err == nil
}

// parseUTCOffset reads a UTC offset as PostgreSQL prints it after a
// timestamptz in the ISO DateStyle, and returns it in seconds east of UTC: a
// sign and the hours, zero-padded to two digits, or three digits from 100
// hours, then ":" and two-digit minutes unless minutes and seconds are both
// zero, then ":" and two-digit seconds unless they are zero. PostgreSQL prints
// the zero offset as "+00" only. Offsets beyond maxUTCOffsetHours are
// rejected.
func parseUTCOffset(text string) (int, bool) {
	if text == "" || text[0] != '+' && text[0] != '-' {
		return 0, false
	}
	fields := strings.Split(text[1:], ":")
	if len(fields) > 3 {
		return 0, false
	}
	total, ok := parseUTCOffsetHours(fields[0])
	if !ok {
		return 0, false
	}
	units := [...]int64{secondsPerMinute, 1}
	var last int64
	for i, field := range fields[1:] {
		if len(field) != len("00") {
			return 0, false
		}
		if last, ok = parseMagnitude(field, maxMinutesOrSeconds); !ok {
			return 0, false
		}
		total += last * units[i]
	}
	if len(fields) > 1 && last == 0 || total > maxUTCOffset {
		return 0, false
	}
	seconds := int(total)
	if text[0] == '-' {
		if seconds == 0 {
			return 0, false
		}
		seconds = -seconds
	}
	return seconds, true
}

// parseUTCOffsetHours returns the hours of an offset in seconds. PostgreSQL
// pads them to two digits and prints three digits only from 100 hours, so
// any other leading zero is rejected.
func parseUTCOffsetHours(text string) (int64, bool) {
	if len(text) < minUTCOffsetHourDigits || len(text) > maxUTCOffsetHourDigits ||
		len(text) > minUTCOffsetHourDigits && text[0] == '0' {
		return 0, false
	}
	hours, ok := parseMagnitude(text, maxUTCOffsetHours)
	return hours * secondsPerHour, ok
}
