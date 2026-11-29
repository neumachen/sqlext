package postgres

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
// the zero sqlext.ColumnValue for NULL. Timestamp holds finite timestamps
// only: the PostgreSQL values infinity and -infinity are rejected.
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
	// invalidTimestampText is what FormatTimestamp returns for an invalid
	// Timestamp, in the manner of invalidDateText.
	invalidTimestampText = "invalid Timestamp"
)

// NewTimestamp returns the Timestamp for date at clock. An invalid date, such
// as the zero Date, the clock 24:00:00, or a timestamp outside the range
// PostgreSQL 16 accepts returns an error wrapping sqlext.ErrColumnType. The
// error does not quote the input.
func NewTimestamp(date Date, clock Time) (Timestamp, error) {
	if !isTimestamp(date, clock) {
		return Timestamp{}, fmt.Errorf("%w: not a finite PostgreSQL timestamp", errColumnType)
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

// ScanTimestamp sets *dst from src, a value a driver returns for a timestamp
// column. It accepts a valid Timestamp, a time.Time, or timestamp text as a
// string or []byte. lib/pq parses timestamp columns into a time.Time with a
// zero offset; ScanTimestamp takes the date and clock of a time.Time as
// delivered, in its own location, without converting it to UTC, and rejects a
// fraction of a microsecond rather than truncating it. A timestamptz column
// also arrives as a time.Time, which lib/pq delivers in the session's
// TimeZone, so ScanTimestamp reads its wall clock there; select
// ts AT TIME ZONE 'UTC', or another zone, to choose it in the query. The text
// is what PostgreSQL prints in the ISO DateStyle and what a timestamp::text
// projection returns: the date as for ScanDate, a space, the clock as for
// ScanTime, then " BC" for years before 1 AD, such as "2024-02-29 12:34:56.5"
// or "4714-11-24 00:00:00 BC". Rejected are the zero Timestamp; timestamps
// outside the finite range of PostgreSQL 16, from 4714-11-24 00:00:00 BC
// through 294276-12-31 23:59:59.999999; the clock 24:00:00; infinity and
// -infinity, which lib/pq returns as text; text with a time zone or offset,
// so timestamptz text is rejected; malformed text; and any other type. As for
// ScanDate, a driver that turns infinity into a finite time.Time, as lib/pq
// does after pq.EnableInfinityTs, cannot be told apart from that timestamp.
//
// ScanTimestamp reads a time.Time as well as text because lib/pq returns
// timestamp columns as a time.Time, while a timestamp::text projection, or a
// driver that returns text, yields ISO timestamp text. Unlike ScanTime it
// reserves no time.Time: a timestamp never holds 24:00:00.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanTimestamp(dst *Timestamp, src any) error {
	switch s := src.(type) {
	case Timestamp:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", errColumnType, src)
		}
		*dst = s
		return nil
	case time.Time:
		ts, ok := timestampFromTime(s)
		if !ok {
			return fmt.Errorf("%w: %T is not a finite timestamp in whole microseconds", errColumnType, src)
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
		return fmt.Errorf("%w: %T is not finite ISO timestamp text", errColumnType, src)
	}
	*dst = ts
	return nil
}

// FormatTimestamp returns ts as PostgreSQL prints a timestamp in the ISO
// DateStyle, the text sqlext.ColumnValue.DriverValue sends for a Timestamp:
// the date as FormatDate prints it, a space and the clock as FormatTime
// prints it, with " BC" moved after the clock, where PostgreSQL puts it, such
// as "2024-02-29 12:34:56.5" or "4714-11-24 00:00:00 BC". PostgreSQL reads
// this text as the same timestamp in every DateStyle. Cast the parameter
// explicitly in the statement, as in @scheduled_at::timestamp; without a cast
// PostgreSQL infers the parameter type from its context, which may be text or
// timestamptz, and timestamptz would read the text in the session's TimeZone.
// The zero Timestamp returns "invalid Timestamp", which the ::timestamp cast
// rejects, but which a text parameter would store. A column or cast with a
// precision, such as timestamp(3), rounds the value on the server.
func FormatTimestamp(ts Timestamp) string {
	if !ts.IsValid() {
		return invalidTimestampText
	}
	date, bc := strings.CutSuffix(FormatDate(ts.date), bcSuffix)
	text := date + " " + FormatTime(ts.clock)
	if bc {
		text += bcSuffix
	}
	return text
}

// parseTimestamp reads only the text FormatTimestamp returns, which is how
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
