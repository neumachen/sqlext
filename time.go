package sqlext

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
// the zero ColumnValue for NULL. Build a Time with NewTime; == compares times
// of day.
type Time struct {
	// microseconds counts from midnight, 0 through 86400000000 (24:00:00). It
	// is private so that NewTime and Scan are the only ways to set it, and every
	// Time therefore stays in range.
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
// largest time. Any other input returns an error wrapping ErrColumnType. The
// error does not quote the input.
func NewTime(hour, minute, second, microsecond int) (Time, error) {
	if !isTime(hour, minute, second, microsecond) {
		return Time{}, fmt.Errorf("%w: not a PostgreSQL time of day", ErrColumnType)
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
// truncated. scanTime checks isLibPQEndOfDay first, since timeFromClock would
// read that encoding as midnight, the start of a day; scanTimestamp does not,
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

// formatTime returns t as PostgreSQL prints a time: two digits each of hours,
// minutes and seconds, then, unless the fraction is zero, a decimal point and
// up to six digits of fractional seconds without trailing zeros, such as
// "00:00:00", "12:34:56.5", "23:59:59.999999" or "24:00:00".
func formatTime(t Time) string {
	hour, minute, second := t.Clock()
	text := fmt.Sprintf("%02d:%02d:%02d", hour, minute, second)
	if microsecond := t.Microsecond(); microsecond != 0 {
		text += strings.TrimRight(fmt.Sprintf(".%06d", microsecond), "0")
	}
	return text
}

// parseTime reads only the text formatTime returns, which is how PostgreSQL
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
