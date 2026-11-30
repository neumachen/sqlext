package postgres_test

import (
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxTimestampYear is the last year of the finite range of PostgreSQL 16
// timestamp, which ends with 294276-12-31 23:59:59.999999.
const maxTimestampYear = 294276

func mustTimestamp(t *testing.T, date postgres.Date, clock postgres.Time) postgres.Timestamp {
	t.Helper()
	ts, err := postgres.NewTimestamp(date, clock)
	require.NoError(t, err)
	return ts
}

func minTimestamp(t *testing.T) postgres.Timestamp {
	t.Helper()
	return mustTimestamp(t, mustDate(t, minDateYear, time.November, 24), postgres.Time{})
}

func maxTimestamp(t *testing.T) postgres.Timestamp {
	t.Helper()
	return mustTimestamp(t, mustDate(t, maxTimestampYear, time.December, 31), mustTime(t, 23, 59, 59, 999999))
}

func TestNewTimestampAccepts(t *testing.T) {
	tests := []struct {
		name  string
		date  postgres.Date
		clock postgres.Time
	}{
		{"first timestamp", mustDate(t, minDateYear, time.November, 24), postgres.Time{}},
		{"last microsecond of the minimum date", mustDate(t, minDateYear, time.November, 24), mustTime(t, 23, 59, 59, 999999)},
		{"last timestamp", mustDate(t, maxTimestampYear, time.December, 31), mustTime(t, 23, 59, 59, 999999)},
		{"start of the last year", mustDate(t, maxTimestampYear, time.January, 1), postgres.Time{}},
		{"leap day with microseconds", mustDate(t, 2024, time.February, 29), mustTime(t, 12, 34, 56, 123456)},
		{"last microsecond of 1 bc", mustDate(t, 0, time.December, 31), mustTime(t, 23, 59, 59, 999999)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, err := postgres.NewTimestamp(tt.date, tt.clock)
			require.NoError(t, err)
			assert.True(t, ts.IsValid())
			assert.Equal(t, tt.date, ts.Date())
			assert.Equal(t, tt.clock, ts.Time())
		})
	}
}

// The minimum date of Timestamp is the minimum Date, so only an invalid Date
// lies before it; the maximum is checked at the first day after it and at
// 24:00:00, which PostgreSQL would read as the next day.
func TestNewTimestampRejects(t *testing.T) {
	endOfDay := mustTime(t, endOfDayHour, 0, 0, 0)
	tests := []struct {
		name  string
		date  postgres.Date
		clock postgres.Time
	}{
		{"zero Date", postgres.Date{}, postgres.Time{}},
		{"zero Date with a clock", postgres.Date{}, mustTime(t, 12, 0, 0, 0)},
		{"first day after the last timestamp", mustDate(t, maxTimestampYear+1, time.January, 1), postgres.Time{}},
		{"last Date", mustDate(t, maxDateYear, time.December, 31), postgres.Time{}},
		{"end of the maximum day", mustDate(t, maxTimestampYear, time.December, 31), endOfDay},
		{"end of the minimum day", mustDate(t, minDateYear, time.November, 24), endOfDay},
		{"end of an ordinary day", mustDate(t, 2024, time.February, 29), endOfDay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, err := postgres.NewTimestamp(tt.date, tt.clock)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.Timestamp{}, ts)
			assert.False(t, ts.IsValid())
		})
	}
}

func TestTimestampZeroIsInvalid(t *testing.T) {
	var ts postgres.Timestamp
	assert.False(t, ts.IsValid())
	assert.Equal(t, postgres.Date{}, ts.Date())
	assert.Equal(t, postgres.Time{}, ts.Time())
}

// Timestamp is comparable, so == and map keys compare timestamps to the
// microsecond.
func TestTimestampComparable(t *testing.T) {
	leap := mustDate(t, 2024, time.February, 29)
	last := mustTimestamp(t, leap, mustTime(t, 23, 59, 59, 999999))
	assert.Equal(t, last, mustTimestamp(t, leap, mustTime(t, 23, 59, 59, 999999)))
	assert.NotEqual(t, last, mustTimestamp(t, leap, mustTime(t, 23, 59, 59, 999998)))
	assert.NotEqual(t, last, mustTimestamp(t, mustDate(t, 2024, time.March, 1), mustTime(t, 23, 59, 59, 999999)))
	assert.NotEqual(t, postgres.Timestamp{}, last)
	seen := map[postgres.Timestamp]bool{last: true}
	assert.True(t, seen[mustTimestamp(t, leap, mustTime(t, 23, 59, 59, 999999))])
	assert.False(t, seen[mustTimestamp(t, leap, postgres.Time{})])
}
