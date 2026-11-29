package postgres

import (
	"fmt"
	"strings"
	"time"
)

// Time is a PostgreSQL time without time zone: a time of day with microsecond
// precision, from 00:00:00 through 24:00:00, both inclusive, as PostgreSQL 16
// accepts for time. It has no date and no time zone, so a value never shifts
// when it crosses a zone boundary. 24:00:00 is the end of a day and is a
// different value from 00:00:00, its start, as it is in PostgreSQL.
//
// Every Time is valid. The zero Time is midnight, 00:00:00, not SQL NULL; use
// the zero sqlext.ColumnValue for NULL. Build a Time with NewTime; == compares
// times of day.
type Time struct {
	// microseconds counts from midnight, 0 through 86400000000 (24:00:00). It
	// is private so that NewTime and ScanTime are the only ways to set it, and
	// every Time therefore stays in range.
	microseconds int64
}

const (
	// maxTimeHour is the hour of 24:00:00, the largest time PostgreSQL
	// accepts and the only time of day in that hour.
	maxTimeHour        = 24
	maxTimeMicrosecond = microsecondsPerSecond - 1
	// nanosecondsPerMicrosecond converts the clock of a time.Time, which has
	// nanosecond precision, to the microseconds PostgreSQL stores.
	nanosecondsPerMicrosecond = 1000
	// timeClockText shows the layout of the whole-second part of time text.
	timeClockText = "00:00:00"
)

// NewTime returns the Time for hour, minute, second and microsecond. Unlike
// time.Date it does not normalize: hour must lie in 0 through 24, minute and
// second in 0 through 59 and microsecond in 0 through 999999, and at hour 24
// minute, second and microsecond must all be zero, since 24:00:00 is the
// largest time. Any other input returns an error wrapping
// sqlext.ErrColumnType. The error does not quote the input.
func NewTime(hour, minute, second, microsecond int) (Time, error) {
	if !isTime(hour, minute, second, microsecond) {
		return Time{}, fmt.Errorf("%w: not a PostgreSQL time of day", errColumnType)
	}
	us := int64(hour)*microsecondsPerHour + int64(minute)*microsecondsPerMinute +
		int64(second)*microsecondsPerSecond + int64(microsecond)
	return Time{microseconds: us}, nil
}

// isTime checks every field on its own before NewTime combines them, so that
// no input, however large, overflows or wraps into a valid time.
func isTime(hour, minute, second, microsecond int) bool {
	if hour < 0 || hour > maxTimeHour || minute < 0 || minute > maxMinutesOrSeconds ||
		second < 0 || second > maxMinutesOrSeconds || microsecond < 0 || microsecond > maxTimeMicrosecond {
		return false
	}
	return hour < maxTimeHour || minute == 0 && second == 0 && microsecond == 0
}

// Clock returns the hour, minute and second of t, as time.Time.Clock does,
// except that the hour of 24:00:00 is 24. Microsecond returns the rest.
func (t Time) Clock() (hour, minute, second int) {
	us := t.microseconds
	hour = int(us / microsecondsPerHour)
	minute = int(us % microsecondsPerHour / microsecondsPerMinute)
	second = int(us % microsecondsPerMinute / microsecondsPerSecond)
	return hour, minute, second
}

// Microsecond returns the fraction of the second of t in microseconds, in the
// range 0 through 999999.
func (t Time) Microsecond() int {
	return int(t.microseconds % microsecondsPerSecond)
}

// isLibPQEndOfDay reports whether t is the encoding lib/pq decodes a native
// 24:00:00 into, since time.Time has no hour 24: midnight with no fraction
// on January 2 of year 0 in a location with a zero offset. The calendar and
// offset are read in t's own location, so the same instant seen in another
// zone is an ordinary clock. A time.Time from any other source that equals
// this encoding cannot be told apart from it.
func isLibPQEndOfDay(t time.Time) bool {
	year, month, day := t.Date()
	hour, minute, second := t.Clock()
	_, offset := t.Zone()
	return year == 0 && month == time.January && day == 2 && offset == 0 &&
		hour == 0 && minute == 0 && second == 0 && t.Nanosecond() == 0
}

// timeFromClock reads the clock of t in t's own location, without converting
// it to UTC or any other zone, and ignores its date. A fraction of a
// microsecond, which PostgreSQL cannot store, is rejected rather than
// truncated. ScanTime checks isLibPQEndOfDay first, since timeFromClock would
// read that encoding as midnight, the start of a day; ScanTimestamp does not,
// as a timestamp has no 24:00:00.
func timeFromClock(t time.Time) (Time, bool) {
	nanosecond := t.Nanosecond()
	if nanosecond%nanosecondsPerMicrosecond != 0 {
		return Time{}, false
	}
	hour, minute, second := t.Clock()
	value, err := NewTime(hour, minute, second, nanosecond/nanosecondsPerMicrosecond)
	return value, err == nil
}

// ScanTime sets *dst from src, a value a driver returns for a time column. It
// accepts a Time, a time.Time, or time text as a string or []byte. lib/pq
// parses time columns into a time.Time on January 1 of year 0; ScanTime reads
// the hour, minute, second and microsecond of a time.Time in its own location,
// without converting it to UTC or any other zone, and otherwise ignores its
// date. A time.Time with a fraction of a microsecond, which PostgreSQL cannot
// store, is rejected rather than truncated. lib/pq cannot represent 24:00:00
// in a time.Time and returns midnight of the next day instead, January 2 of
// year 0 with a zero offset. ScanTime reserves that encoding: rather than read
// its clock as 00:00:00, the start of a day, it rejects a time.Time that is
// exactly midnight, with no fraction, on January 2 of year 0 in a location
// with a zero offset, so a native time column holding 24:00:00 cannot be
// scanned. Select time::text to read the full range without loss. A time.Time
// from another source that equals the reserved encoding, such as a timestamp
// column holding 0001-01-02 00:00:00 BC, cannot be told apart from it and is
// rejected too; project such a column to the SQL type time in the query, as
// in ts::time or ts::time::text. The same instant in a zone with a non-zero
// offset, any other time of day, and any other date are read by their clock
// as usual. The text is what PostgreSQL prints for a time and what a
// time::text projection returns: two digits each of hours, minutes and
// seconds, then, unless the fraction is zero, a decimal point and one to six
// digits of fractional seconds without trailing zeros, such as "00:00:00",
// "12:34:56.5", "23:59:59.999999" or "24:00:00". Rejected are times after
// 24:00:00, such as "24:00:00.000001"; fields out of range, such as
// "23:60:00"; more than six fractional digits, rather than rounding them; a
// fraction with trailing zeros, which PostgreSQL does not print; time zones,
// so timetz text is rejected; empty and other malformed text; and any other
// type.
//
// ScanTime reads a time.Time as well as text because lib/pq returns time
// columns as a time.Time, while a time::text projection, the only form that
// carries 24:00:00 through lib/pq, yields text. The time.Time lib/pq decodes
// 24:00:00 into is rejected, not read as midnight, so that the end of a day
// never silently becomes its start. Every Time is valid, so an exact source
// needs no check.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanTime(dst *Time, src any) error {
	switch s := src.(type) {
	case Time:
		*dst = s
		return nil
	case time.Time:
		if isLibPQEndOfDay(s) {
			return fmt.Errorf("%w: %T at midnight of January 2, year 0, with a zero offset is how lib/pq decodes time 24:00:00; "+
				"select the column as time::text to read it", errColumnType, src)
		}
		value, ok := timeFromClock(s)
		if !ok {
			return fmt.Errorf("%w: %T has a fraction of a microsecond", errColumnType, src)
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
		return fmt.Errorf("%w: %T is not PostgreSQL time text", errColumnType, src)
	}
	*dst = value
	return nil
}

// FormatTime returns t as PostgreSQL prints a time, the text
// sqlext.ColumnValue.DriverValue sends for a Time: two digits each of hours,
// minutes and seconds, then, unless the fraction is zero, a decimal point and
// up to six digits of fractional seconds without trailing zeros, such as
// "00:00:00", "12:34:56.5", "23:59:59.999999" or "24:00:00". The zero Time is
// midnight and returns "00:00:00". Cast the parameter explicitly in the
// statement, as in @clock::time; without a cast PostgreSQL infers the
// parameter type from its context, which may be text. A column or cast with a
// precision, such as time(3), rounds the value on the server.
func FormatTime(t Time) string {
	hour, minute, second := t.Clock()
	text := fmt.Sprintf("%02d:%02d:%02d", hour, minute, second)
	if microsecond := t.Microsecond(); microsecond != 0 {
		text += strings.TrimRight(fmt.Sprintf(".%06d", microsecond), "0")
	}
	return text
}

// parseTime reads only the text FormatTime returns, which is how PostgreSQL
// prints a time and what a time::text projection returns. Rejected are a
// fraction that is empty, has trailing zeros or more than six digits, any
// field out of range, signs, spaces, time zones and every other form that
// PostgreSQL accepts as input but never prints.
func parseTime(text string) (Time, bool) {
	clock, fraction, hasFraction := strings.Cut(text, ".")
	if len(clock) != len(timeClockText) || clock[2] != ':' || clock[5] != ':' {
		return Time{}, false
	}
	if hasFraction && (fraction == "" || fraction[len(fraction)-1] == '0') {
		return Time{}, false
	}
	hour, okHour := parseMagnitude(clock[:2], maxTimeHour)
	minute, okMinute := parseMagnitude(clock[3:5], maxMinutesOrSeconds)
	second, okSecond := parseMagnitude(clock[6:], maxMinutesOrSeconds)
	microsecond, okFraction := parseFraction(fraction)
	if !okHour || !okMinute || !okSecond || !okFraction {
		return Time{}, false
	}
	value, err := NewTime(int(hour), int(minute), int(second), int(microsecond))
	return value, err == nil
}
