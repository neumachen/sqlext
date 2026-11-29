package postgres

import (
	"fmt"
	"strings"
	"time"
)

// TimestampTZ is a finite PostgreSQL timestamp with time zone: an instant,
// held as its UTC date and clock with microsecond precision. Like PostgreSQL,
// it does not keep the offset or zone it was built or read in, so the same
// instant seen in any zone is the same TimestampTZ and == compares instants.
//
// A valid TimestampTZ lies in the range PostgreSQL 16 accepts for
// timestamptz, measured in UTC: from 4714-11-24 00:00:00 BC UTC through
// 294276-12-31 23:59:59.999999 UTC, both inclusive, the range of Timestamp.
// Build one with NewTimestampTZ.
//
// The zero TimestampTZ is not a valid instant and is not SQL NULL either; use
// the zero sqlext.ColumnValue for NULL. The zero time.Time,
// 0001-01-01 00:00:00 UTC, is a valid instant and is not the zero
// TimestampTZ. TimestampTZ holds finite instants only: the PostgreSQL values
// infinity and -infinity are rejected.
type TimestampTZ struct {
	// utc is the wall clock of the instant in UTC. It is private so that
	// NewTimestampTZ is the only way to set it, and the zero Timestamp, which
	// is invalid, marks the zero TimestampTZ.
	utc Timestamp
}

const (
	// utcOffsetText is the explicit offset FormatTimestampTZ writes, so the
	// server reads the text as UTC whatever the session's TimeZone.
	utcOffsetText = "+00:00"
	// invalidTimestampTZText is what FormatTimestampTZ returns for an invalid
	// TimestampTZ, in the manner of invalidTimestampText.
	invalidTimestampTZText = "invalid TimestampTZ"
)

// NewTimestampTZ returns the TimestampTZ for the instant t. It converts t to
// UTC first, which keeps the instant and drops t's location and any monotonic
// clock reading, and then checks the UTC date and clock as NewTimestamp does.
// An instant outside the range PostgreSQL 16 accepts, judged in UTC rather
// than in t's own zone, or with a fraction of a microsecond, which PostgreSQL
// cannot store, returns an error wrapping sqlext.ErrColumnType rather than
// being truncated. The error does not quote the input.
func NewTimestampTZ(t time.Time) (TimestampTZ, error) {
	utc, ok := timestampFromTime(t.UTC())
	if !ok {
		return TimestampTZ{}, fmt.Errorf("%w: not a finite PostgreSQL timestamptz in whole microseconds", errColumnType)
	}
	return TimestampTZ{utc: utc}, nil
}

// Time returns the instant of ts as a time.Time in UTC, or the zero time.Time
// for the zero TimestampTZ. The valid instant 0001-01-01 00:00:00 UTC also
// returns the zero time.Time; IsValid tells the two apart.
func (ts TimestampTZ) Time() time.Time {
	if !ts.IsValid() {
		return time.Time{}
	}
	year, month, day := ts.utc.Date().Date()
	hour, minute, second := ts.utc.Time().Clock()
	nanosecond := ts.utc.Time().Microsecond() * nanosecondsPerMicrosecond
	return time.Date(year, month, day, hour, minute, second, nanosecond, time.UTC)
}

// IsValid reports whether ts holds an instant, which is false only for the
// zero TimestampTZ.
func (ts TimestampTZ) IsValid() bool {
	return ts.utc.IsValid()
}

// ScanTimestampTZ sets *dst from src, a value a driver returns for a
// timestamptz column. It accepts a valid TimestampTZ or a time.Time, and
// nothing else. lib/pq parses timestamptz columns into a time.Time in the
// session's TimeZone, or at the offset the server printed where Go's zone
// data disagrees; ScanTimestampTZ keeps the instant and normalizes it to UTC,
// as NewTimestampTZ does, so the session's TimeZone never changes the value
// and the offset is not kept. A fraction of a microsecond is rejected rather
// than truncated, and so is an instant outside the finite range of PostgreSQL
// 16, judged in UTC. Text is not parsed: infinity and -infinity, which lib/pq
// returns as text, a timestamptz::text projection, whose form depends on the
// session's TimeZone and DateStyle, and the text FormatTimestampTZ returns are
// all rejected, as is any other type. A time.Time does not record the SQL type
// it came from, so ScanTimestampTZ cannot tell a timestamptz column from a
// timestamp, date or time column, which lib/pq also returns as a time.Time
// with a zero offset: ScanTimestampTZ reads that wall clock as UTC. Convert
// such a column in the query, as in ts AT TIME ZONE 'Europe/Berlin', to choose
// its zone. As for ScanDate, a driver that turns infinity into a finite
// time.Time, as lib/pq does after pq.EnableInfinityTs, cannot be told apart
// from that instant.
//
// Text is rejected by type rather than parsed because the text PostgreSQL
// prints for timestamptz follows the session's TimeZone and DateStyle, and
// the only text lib/pq returns for a timestamptz column is infinity or
// -infinity.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanTimestampTZ(dst *TimestampTZ, src any) error {
	switch s := src.(type) {
	case TimestampTZ:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", errColumnType, src)
		}
		*dst = s
		return nil
	case time.Time:
		ts, err := NewTimestampTZ(s)
		if err != nil {
			return fmt.Errorf("%w: %T is not a finite instant in whole microseconds", errColumnType, src)
		}
		*dst = ts
		return nil
	}
	return columnTypeError(src, *dst)
}

// FormatTimestampTZ returns the instant of ts in UTC as text with an explicit
// offset, the text sqlext.ColumnValue.DriverValue sends for a TimestampTZ: the
// date and clock as FormatTimestamp prints them, then "+00:00", then " BC"
// for years before 1 AD, where PostgreSQL reads it, such as
// "2024-02-29 12:34:56.5+00:00", "294276-12-31 23:59:59.999999+00:00" or
// "4714-11-24 00:00:00+00:00 BC". The offset makes PostgreSQL read the same
// instant whatever the session's TimeZone, and the ISO form whatever its
// DateStyle. Cast the parameter explicitly in the statement, as in
// @received_at::timestamptz; without a cast PostgreSQL infers the parameter
// type from its context, which may be text, or timestamp, which ignores the
// offset. The zero TimestampTZ returns "invalid TimestampTZ", which the
// ::timestamptz cast rejects, but which a text parameter would store. A
// column or cast with a precision, such as timestamptz(3), rounds the value
// on the server.
func FormatTimestampTZ(ts TimestampTZ) string {
	if !ts.IsValid() {
		return invalidTimestampTZText
	}
	return formatTimestampTZAt(ts, utcOffsetText)
}

// formatTimestampTZAt returns the UTC date and clock of the valid ts as
// FormatTimestamp prints them, then offset, which must be text for a zero
// offset, then " BC" for years before 1 AD, where PostgreSQL reads and prints
// it.
func formatTimestampTZAt(ts TimestampTZ, offset string) string {
	text, bc := strings.CutSuffix(FormatTimestamp(ts.utc), bcSuffix)
	text += offset
	if bc {
		text += bcSuffix
	}
	return text
}
