package postgres_test

import (
	"math"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// endOfDayHour is the hour of 24:00:00, the largest PostgreSQL time.
const endOfDayHour = 24

func mustTime(t *testing.T, hour, minute, second, microsecond int) postgres.Time {
	t.Helper()
	value, err := postgres.NewTime(hour, minute, second, microsecond)
	require.NoError(t, err)
	return value
}

func TestNewTimeAccepts(t *testing.T) {
	tests := []struct {
		name                              string
		hour, minute, second, microsecond int
	}{
		{"start of the day", 0, 0, 0, 0},
		{"first microsecond", 0, 0, 0, 1},
		{"last microsecond before the end of the day", 23, 59, 59, 999999},
		{"end of the day", endOfDayHour, 0, 0, 0},
		{"every field", 7, 8, 9, 10203},
		{"half a second", 12, 34, 56, 500000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, err := postgres.NewTime(tt.hour, tt.minute, tt.second, tt.microsecond)
			require.NoError(t, err)
			hour, minute, second := value.Clock()
			assert.Equal(t, tt.hour, hour)
			assert.Equal(t, tt.minute, minute)
			assert.Equal(t, tt.second, second)
			assert.Equal(t, tt.microsecond, value.Microsecond())
		})
	}
}

// NewTime never normalizes the way time.Date does, and checks every field on
// its own, so no input, however large, wraps into a valid time.
func TestNewTimeRejects(t *testing.T) {
	tests := []struct {
		name                              string
		hour, minute, second, microsecond int
	}{
		{"negative hour", -1, 0, 0, 0},
		{"hour after the end of the day", endOfDayHour + 1, 0, 0, 0},
		{"minute after the end of the day", endOfDayHour, 1, 0, 0},
		{"second after the end of the day", endOfDayHour, 0, 1, 0},
		{"microsecond with hour 24", endOfDayHour, 0, 0, 1},
		{"negative minute", 12, -1, 0, 0},
		{"minute 60", 12, 60, 0, 0},
		{"negative second", 12, 0, -1, 0},
		{"second 60", 12, 0, 60, 0},
		{"negative microsecond", 12, 0, 0, -1},
		{"a whole second of microseconds", 12, 0, 0, 1000000},
		{"maximum int hour", math.MaxInt, 0, 0, 0},
		{"minimum int hour", math.MinInt, 0, 0, 0},
		{"maximum int minute", 12, math.MaxInt, 0, 0},
		{"maximum int second", 12, 0, math.MaxInt, 0},
		{"maximum int microsecond", 12, 0, 0, math.MaxInt},
		{"minimum int microsecond", 12, 0, 0, math.MinInt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, err := postgres.NewTime(tt.hour, tt.minute, tt.second, tt.microsecond)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.Time{}, value)
		})
	}
}

// The zero Time is a valid time, the start of the day, and differs from
// 24:00:00, the end of the day.
func TestTimeZeroIsMidnight(t *testing.T) {
	var value postgres.Time
	hour, minute, second := value.Clock()
	assert.Zero(t, hour)
	assert.Zero(t, minute)
	assert.Zero(t, second)
	assert.Zero(t, value.Microsecond())
	assert.Equal(t, mustTime(t, 0, 0, 0, 0), value)
	assert.NotEqual(t, mustTime(t, endOfDayHour, 0, 0, 0), value)
}

// Time is comparable, so == and map keys compare times of day to the
// microsecond.
func TestTimeComparable(t *testing.T) {
	last := mustTime(t, 23, 59, 59, 999999)
	assert.Equal(t, last, mustTime(t, 23, 59, 59, 999999))
	assert.NotEqual(t, last, mustTime(t, 23, 59, 59, 999998))
	seen := map[postgres.Time]bool{last: true}
	assert.True(t, seen[mustTime(t, 23, 59, 59, 999999)])
	assert.False(t, seen[mustTime(t, endOfDayHour, 0, 0, 0)])
}
