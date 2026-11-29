package sqlext

import (
	"fmt"
	"strings"
	"time"
)

// Timestamp is a finite PostgreSQL timestamp without time zone: a Date and a
// Time of day, with no time zone, so that a value never shifts when it
// crosses a zone boundary or a daylight saving change.
//
// A valid Timestamp lies in the range PostgreSQL 16 accepts for timestamp,
// from 4714-11-24 00:00:00 BC through 294276-12-31 23:59:59.999999, both
// inclusive. Its clock is never 24:00:00: PostgreSQL reads that input as
// midnight of the next day. Build one with NewTimestamp; == compares
// timestamps.
//
// The zero Timestamp is not a valid timestamp and is not SQL NULL either; use
// the zero ColumnValue for NULL. Timestamp holds finite timestamps only: the
// PostgreSQL values infinity and -infinity are rejected.
type Timestamp struct {
	date  Date
	clock Time
}

const (
	// maxTimestampYear is the last year of the finite range of PostgreSQL 16
	// timestamp. END_TIMESTAMP in src/include/datatype/timestamp.h is
	// 294277-01-01 00:00:00, exclusive, so every date and clock of the year
	// before is in range. The first timestamp is midnight of the first Date.
	maxTimestampYear = 294276
	// invalidTimestampText is what DriverValue sends for an invalid
	// Timestamp, in the manner of invalidDateText.
	invalidTimestampText = "invalid Timestamp"
)

// NewTimestamp returns the Timestamp for date at clock. An invalid date, such
// as the zero Date, the clock 24:00:00, or a timestamp outside the range
// PostgreSQL 16 accepts returns an error wrapping ErrColumnType. The error
// does not quote the input.
func NewTimestamp(date Date, clock Time) (Timestamp, error) {
	if !isTimestamp(date, clock) {
		return Timestamp{}, fmt.Errorf("%w: not a finite PostgreSQL timestamp", ErrColumnType)
	}
	return Timestamp{date: date, clock: clock}, nil
}

// Date returns the date of ts, or the zero Date for the zero Timestamp.
func (ts Timestamp) Date() Date {
	return ts.date
}

// Time returns the time of day of ts, which is never 24:00:00.
func (ts Timestamp) Time() Time {
	return ts.clock
}

// IsValid reports whether ts holds a timestamp, which is false only for the
// zero Timestamp.
func (ts Timestamp) IsValid() bool {
	return isTimestamp(ts.date, ts.clock)
}

func isTimestamp(date Date, clock Time) bool {
	year, _, _ := date.Date()
	hour, _, _ := clock.Clock()
	return date.IsValid() && year <= maxTimestampYear && hour < maxTimeHour
}

// timestampFromTime reads the calendar date and clock of t in t's own
// location, without converting it to UTC, so the wall clock the driver
// delivers is the timestamp. A fraction of a microsecond is rejected rather
// than truncated.
func timestampFromTime(t time.Time) (Timestamp, bool) {
	date, err := NewDate(t.Date())
	if err != nil {
		return Timestamp{}, false
	}
	clock, ok := timeFromClock(t)
	if !ok {
		return Timestamp{}, false
	}
	ts, err := NewTimestamp(date, clock)
	return ts, err == nil
}

// formatTimestamp returns ts as PostgreSQL prints a timestamp in the ISO
// DateStyle: the date as formatDate prints it, a space and the clock as
// formatTime prints it, with " BC" moved after the clock, where PostgreSQL
// puts it, such as "2024-02-29 12:34:56.5" or "4714-11-24 00:00:00 BC".
func formatTimestamp(ts Timestamp) string {
	if !ts.IsValid() {
		return invalidTimestampText
	}
	date, bc := strings.CutSuffix(formatDate(ts.date), bcSuffix)
	text := date + " " + formatTime(ts.clock)
	if bc {
		text += bcSuffix
	}
	return text
}

// parseTimestamp reads only the text formatTimestamp returns, which is how
// PostgreSQL prints a timestamp in the ISO DateStyle and what a
// timestamp::text projection returns. parseDate and parseTime check each
// part, so infinity, -infinity, time zones and offsets, the T separator and
// every other DateStyle are rejected.
func parseTimestamp(text string) (Timestamp, bool) {
	dateText, clockText, ok := strings.Cut(text, " ")
	if !ok {
		return Timestamp{}, false
	}
	clockText, bc := strings.CutSuffix(clockText, bcSuffix)
	if bc {
		dateText += bcSuffix
	}
	date, okDate := parseDate(dateText)
	clock, okClock := parseTime(clockText)
	if !okDate || !okClock {
		return Timestamp{}, false
	}
	ts, err := NewTimestamp(date, clock)
	return ts, err == nil
}
