package sqlext

import (
	"math"
	"strconv"
	"strings"
)

// Interval is a finite PostgreSQL interval held as the three components
// PostgreSQL stores: whole months, whole days and microseconds. The fields
// have the widths PostgreSQL uses, so every finite interval PostgreSQL can
// store fits without loss.
//
// The components are kept apart, not normalized, because their lengths vary:
// a month is not always 30 days and a day is not always 24 hours across a
// daylight saving change. Interval{Days: 1} and
// Interval{Microseconds: 24 * 3600 * 1000000} are different values, although
// PostgreSQL's = operator treats them as equal; == on Interval compares the
// components. Each component carries its own sign, so an interval such as
// "-1 mons +3 days -04:00:00" is held as it is.
//
// The zero Interval is a zero-length interval, not SQL NULL; use the zero
// ColumnValue for NULL. Interval has no arithmetic and no conversion to
// time.Duration, which cannot hold months or days; convert in the caller.
//
// Interval holds finite intervals only. PostgreSQL 17 and later store the
// infinite intervals as all three components at their minimum (-infinity) or
// all at their maximum (infinity), and silently turn interval input that
// produces either combination into an infinity. So that a value means the same
// on every server, those two combinations are reserved: Scan rejects them, as
// it rejects the text infinity and -infinity, and DriverValue sends text that
// the ::interval cast rejects instead of an infinity. Any component may still
// be at its minimum or maximum on its own. PostgreSQL 16 and earlier store
// both combinations as finite intervals, which Interval does not support: a
// column holding one cannot be scanned.
type Interval struct {
	Months       int32
	Days         int32
	Microseconds int64
}

// The clock PostgreSQL prints for an interval: hours of at least two digits,
// minutes and seconds of exactly two, and up to six digits of fractional
// seconds, which is microsecond precision.
const (
	microsecondsPerSecond = 1000000
	microsecondsPerMinute = 60 * microsecondsPerSecond
	microsecondsPerHour   = 60 * microsecondsPerMinute
	maxClockHours         = math.MaxInt64 / microsecondsPerHour
	maxMinutesOrSeconds   = 59
	clockFieldDigits      = 2
	fractionDigits        = 6
	decimalBase           = 10
	// maxIntervalTextLength is the length of the longest text formatInterval
	// returns.
	maxIntervalTextLength = len("-2147483648 months -2147483648 days -9223372036854775808 microseconds")
	// invalidIntervalText is what DriverValue sends for a reserved Interval,
	// in the manner of "invalid Prefix" for the zero netip.Prefix.
	invalidIntervalText = "invalid Interval"
)

// intervalUnits lists the unit fields of the postgres IntervalStyle in the
// order PostgreSQL prints them. A year is twelve months.
var intervalUnits = [...]struct {
	singular, plural string
	months, days     int64
}{
	{"year", "years", 12, 0},
	{"mon", "mons", 1, 0},
	{"day", "days", 0, 1},
}

// parseInterval parses interval text in the postgres IntervalStyle, the
// PostgreSQL default, such as "-1 years -2 mons +3 days -04:05:06.000007":
// optional year, month and day fields, in that order, each an optionally
// signed integer and a unit name, followed by an optional clock. The clock is
// an optional sign, at least two digits of hours, which may exceed 23, two
// digits each of minutes and seconds below 60, and optionally a decimal point
// and one to six digits of fractional seconds. Fields are separated by single
// spaces and at least one is required. Every field has its own sign, which
// applies to that field only; the clock's sign applies to the whole clock.
//
// It reports false for any other text, and when a component does not fit the
// range of its Interval field. All arithmetic is checked, so a value is never
// wrapped around.
func parseInterval(text string) (Interval, bool) {
	// Splitting on single spaces turns a leading, trailing or doubled space
	// into an empty field, which neither a value nor a unit accepts.
	fields := strings.Split(text, " ")
	var microseconds int64
	if last := fields[len(fields)-1]; strings.Contains(last, ":") {
		var ok bool
		if microseconds, ok = parseIntervalClock(last); !ok {
			return Interval{}, false
		}
		fields = fields[:len(fields)-1]
	} else if len(fields) < 2 {
		return Interval{}, false
	}
	if len(fields)%2 != 0 {
		return Interval{}, false
	}
	var months, days int64
	next := 0
	for i := 0; i < len(fields); i += 2 {
		// A unit field's magnitude is at most 1<<31, so multiplying it by
		// twelve and adding the other fields cannot overflow an int64; the
		// sums are range checked by finishInterval.
		value, ok := parseSigned(fields[i], math.MaxInt32+1)
		if !ok {
			return Interval{}, false
		}
		index, ok := intervalUnitIndex(fields[i+1], next)
		if !ok {
			return Interval{}, false
		}
		months += value * intervalUnits[index].months
		days += value * intervalUnits[index].days
		next = index + 1
	}
	return finishInterval(months, days, microseconds)
}

// intervalUnitIndex returns the index in intervalUnits of unit, which must
// come at or after index next so that each unit appears at most once and in
// order.
func intervalUnitIndex(unit string, next int) (int, bool) {
	for i := next; i < len(intervalUnits); i++ {
		if unit == intervalUnits[i].singular || unit == intervalUnits[i].plural {
			return i, true
		}
	}
	return 0, false
}

func finishInterval(months, days, microseconds int64) (Interval, bool) {
	if months < math.MinInt32 || months > math.MaxInt32 || days < math.MinInt32 || days > math.MaxInt32 {
		return Interval{}, false
	}
	iv := Interval{Months: int32(months), Days: int32(days), Microseconds: microseconds}
	if isReservedInterval(iv) {
		return Interval{}, false
	}
	return iv, true
}

// isReservedInterval reports whether iv is one of the two combinations of
// components that PostgreSQL 17 and later use for -infinity and infinity
// (INTERVAL_NOBEGIN and INTERVAL_NOEND in src/include/datatype/timestamp.h).
func isReservedInterval(iv Interval) bool {
	return iv == Interval{Months: math.MinInt32, Days: math.MinInt32, Microseconds: math.MinInt64} ||
		iv == Interval{Months: math.MaxInt32, Days: math.MaxInt32, Microseconds: math.MaxInt64}
}

// parseIntervalClock parses [+-]HH:MM:SS[.ffffff] into microseconds. The
// hours are at most maxClockHours, so their part fits an int64; the rest of
// the clock is added only after checking that the sum stays in range. A
// negative clock may reach math.MinInt64, whose magnitude exceeds
// math.MaxInt64: PostgreSQL prints it as "-2562047788:00:54.775808".
func parseIntervalClock(clock string) (int64, bool) {
	negative, clock := cutSign(clock)
	hours, minutes, seconds, fraction, ok := splitIntervalClock(clock)
	if !ok {
		return 0, false
	}
	h, ok := parseMagnitude(hours, maxClockHours)
	if !ok {
		return 0, false
	}
	m, ok := parseMagnitude(minutes, maxMinutesOrSeconds)
	if !ok {
		return 0, false
	}
	s, ok := parseMagnitude(seconds, maxMinutesOrSeconds)
	if !ok {
		return 0, false
	}
	f, ok := parseFraction(fraction)
	if !ok {
		return 0, false
	}
	hourPart := h * microsecondsPerHour
	rest := m*microsecondsPerMinute + s*microsecondsPerSecond + f
	headroom := math.MaxInt64 - hourPart
	if negative {
		// A negative clock may be one larger in magnitude, reaching
		// math.MinInt64. headroom+1 would overflow when hourPart is zero,
		// while rest-1 cannot, since rest is less than one hour.
		if rest-1 > headroom {
			return 0, false
		}
		return -hourPart - rest, true
	}
	if rest > headroom {
		return 0, false
	}
	return hourPart + rest, true
}

// splitIntervalClock splits an unsigned clock into at least two digits of
// hours, two each of minutes and seconds, and an optional fraction, which is
// empty when absent. The fields are not yet checked for digits.
func splitIntervalClock(clock string) (hours, minutes, seconds, fraction string, ok bool) {
	hours, rest, found := strings.Cut(clock, ":")
	if !found || len(hours) < clockFieldDigits {
		return "", "", "", "", false
	}
	minutes, rest, found = strings.Cut(rest, ":")
	if !found || len(minutes) != clockFieldDigits {
		return "", "", "", "", false
	}
	seconds, fraction, found = strings.Cut(rest, ".")
	if len(seconds) != clockFieldDigits || (found && fraction == "") {
		return "", "", "", "", false
	}
	return hours, minutes, seconds, fraction, true
}

// parseFraction parses up to six digits of fractional seconds into
// microseconds; an empty fraction is zero.
func parseFraction(fraction string) (int64, bool) {
	if fraction == "" {
		return 0, true
	}
	if len(fraction) > fractionDigits {
		return 0, false
	}
	f, ok := parseMagnitude(fraction, microsecondsPerSecond-1)
	if !ok {
		return 0, false
	}
	for i := len(fraction); i < fractionDigits; i++ {
		f *= decimalBase
	}
	return f, true
}

// parseSigned parses an optionally signed base-10 integer whose magnitude is
// at most limit.
func parseSigned(text string, limit int64) (int64, bool) {
	negative, digits := cutSign(text)
	magnitude, ok := parseMagnitude(digits, limit)
	if !ok {
		return 0, false
	}
	if negative {
		return -magnitude, true
	}
	return magnitude, true
}

func cutSign(text string) (negative bool, rest string) {
	if text != "" && (text[0] == '-' || text[0] == '+') {
		return text[0] == '-', text[1:]
	}
	return false, text
}

// parseMagnitude parses one or more ASCII digits as a value of at most limit,
// checking before each step so the accumulator never overflows.
func parseMagnitude(digits string, limit int64) (int64, bool) {
	if digits == "" {
		return 0, false
	}
	var n int64
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int64(c - '0')
		if n > (limit-d)/decimalBase {
			return 0, false
		}
		n = n*decimalBase + d
	}
	return n, true
}

// formatInterval returns the text DriverValue sends, such as
// "-14 months +3 days -14706000007 microseconds": every component, each with
// an explicit sign so that no field relies on the sign of another, in whole
// units. PostgreSQL reads this form as exact integers for the full range of
// every component. The clock form PostgreSQL prints does not cover it: the
// server rejects its own output for math.MinInt64 microseconds.
//
// A reserved Interval returns invalidIntervalText, which PostgreSQL rejects as
// interval input, rather than text that PostgreSQL 17 and later would store
// as an infinity.
func formatInterval(iv Interval) string {
	if isReservedInterval(iv) {
		return invalidIntervalText
	}
	b := make([]byte, 0, maxIntervalTextLength)
	b = appendSignedInt(b, int64(iv.Months))
	b = append(b, " months "...)
	b = appendSignedInt(b, int64(iv.Days))
	b = append(b, " days "...)
	b = appendSignedInt(b, iv.Microseconds)
	b = append(b, " microseconds"...)
	return string(b)
}

func appendSignedInt(b []byte, n int64) []byte {
	if n >= 0 {
		b = append(b, '+')
	}
	return strconv.AppendInt(b, n, decimalBase)
}
