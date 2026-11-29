package sqlext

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
// the zero ColumnValue for NULL. The zero time.Time, 0001-01-01 00:00:00 UTC,
// is a valid instant and is not the zero TimestampTZ. TimestampTZ holds finite
// instants only: the PostgreSQL values infinity and -infinity are rejected.
type TimestampTZ struct {
	// utc is the wall clock of the instant in UTC. It is private so that
	// NewTimestampTZ is the only way to set it, and the zero Timestamp, which
	// is invalid, marks the zero TimestampTZ.
	utc Timestamp
}

const (
	// utcOffsetText is the explicit offset DriverValue sends, so the server
	// reads the text as UTC whatever the session's TimeZone.
	utcOffsetText = "+00:00"
	// invalidTimestampTZText is what DriverValue sends for an invalid
	// TimestampTZ, in the manner of invalidTimestampText.
	invalidTimestampTZText = "invalid TimestampTZ"
)

// NewTimestampTZ returns the TimestampTZ for the instant t. It converts t to
// UTC first, which keeps the instant and drops t's location and any monotonic
// clock reading, and then checks the UTC date and clock as NewTimestamp does.
// An instant outside the range PostgreSQL 16 accepts, judged in UTC rather
// than in t's own zone, or with a fraction of a microsecond, which PostgreSQL
// cannot store, returns an error wrapping ErrColumnType rather than being
// truncated. The error does not quote the input.
func NewTimestampTZ(t time.Time) (TimestampTZ, error) {
	utc, ok := timestampFromTime(t.UTC())
	if !ok {
		return TimestampTZ{}, fmt.Errorf("%w: not a finite PostgreSQL timestamptz in whole microseconds", ErrColumnType)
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

// formatTimestampTZ returns ts in UTC as formatTimestamp prints a timestamp,
// with the explicit offset "+00:00" after the clock and before " BC", where
// PostgreSQL reads it, such as "2024-02-29 12:34:56.5+00:00" or
// "4714-11-24 00:00:00+00:00 BC".
func formatTimestampTZ(ts TimestampTZ) string {
	if !ts.IsValid() {
		return invalidTimestampTZText
	}
	text, bc := strings.CutSuffix(formatTimestamp(ts.utc), bcSuffix)
	text += utcOffsetText
	if bc {
		text += bcSuffix
	}
	return text
}
