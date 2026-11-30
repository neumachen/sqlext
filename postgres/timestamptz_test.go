package postgres_test

import (
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustTimestampTZ(t *testing.T, at time.Time) postgres.TimestampTZ {
	t.Helper()
	ts, err := postgres.NewTimestampTZ(at)
	require.NoError(t, err)
	return ts
}

// minTimestampTZTime and maxTimestampTZTime are the finite UTC endpoints of
// PostgreSQL 16 timestamptz.
func minTimestampTZTime() time.Time {
	return time.Date(minDateYear, time.November, 24, 0, 0, 0, 0, time.UTC)
}

func maxTimestampTZTime() time.Time {
	return time.Date(maxTimestampYear, time.December, 31, 23, 59, 59, 999999000, time.UTC)
}

func minTimestampTZ(t *testing.T) postgres.TimestampTZ {
	t.Helper()
	return mustTimestampTZ(t, minTimestampTZTime())
}

func maxTimestampTZ(t *testing.T) postgres.TimestampTZ {
	t.Helper()
	return mustTimestampTZ(t, maxTimestampTZTime())
}

// The same instant in any zone is the same TimestampTZ, and Time returns it
// in UTC with the microsecond kept.
func TestNewTimestampTZNormalizesToUTC(t *testing.T) {
	utc := time.Date(2024, time.February, 28, 11, 2, 3, 4000, time.UTC)
	want := mustTimestampTZ(t, utc)
	for name, zone := range map[string]*time.Location{
		"+14:00":        time.FixedZone("", 14*3600),
		"-12:00":        time.FixedZone("", -12*3600),
		"+05:45":        time.FixedZone("", 5*3600+45*60),
		"-03:30":        time.FixedZone("", -(3*3600 + 30*60)),
		"lmt +00:19:32": time.FixedZone("LMT", 19*60+32),
		"local":         time.Local,
	} {
		t.Run(name, func(t *testing.T) {
			ts, err := postgres.NewTimestampTZ(utc.In(zone))
			require.NoError(t, err)
			assert.True(t, ts.IsValid())
			assert.Equal(t, want, ts)
			assert.Equal(t, utc, ts.Time())
			assert.Same(t, time.UTC, ts.Time().Location())
		})
	}
}

// NewTimestampTZ drops the monotonic clock reading, as time.Time.UTC does, so
// the result compares equal to the same instant read from anywhere else.
func TestNewTimestampTZDropsMonotonicClock(t *testing.T) {
	now := time.Now()
	now = now.Add(-time.Duration(now.Nanosecond() % 1000))
	require.Contains(t, now.String(), "m=", "time.Now carries a monotonic clock reading")
	ts, err := postgres.NewTimestampTZ(now)
	require.NoError(t, err)
	assert.NotContains(t, ts.Time().String(), "m=")
	assert.Equal(t, now.Round(0).UTC(), ts.Time())
	assert.Equal(t, mustTimestampTZ(t, now.Round(0).In(time.FixedZone("", 14*3600))), ts)
}

// The range is judged in UTC, not in the zone of the time.Time: a wall clock
// outside the range may be an instant inside it, and the reverse, at both
// ends. A fraction of a microsecond is rejected rather than truncated.
func TestNewTimestampTZRangeInUTC(t *testing.T) {
	east, west := time.FixedZone("", 3600), time.FixedZone("", -3600)
	accepts := map[string]struct {
		at   time.Time
		want time.Time
	}{
		"utc minimum":                    {minTimestampTZTime(), minTimestampTZTime()},
		"utc maximum":                    {maxTimestampTZTime(), maxTimestampTZTime()},
		"minimum seen west of utc":       {minTimestampTZTime().In(west), minTimestampTZTime()},
		"maximum seen east of utc":       {maxTimestampTZTime().In(east), maxTimestampTZTime()},
		"wall clock before the minimum":  {time.Date(minDateYear, time.November, 23, 23, 0, 0, 0, west), minTimestampTZTime()},
		"wall clock after the maximum":   {time.Date(maxTimestampYear+1, time.January, 1, 0, 59, 59, 999999000, east), maxTimestampTZTime()},
		"go zero time":                   {time.Time{}, time.Time{}},
		"last microsecond of 1 bc at +1": {time.Date(1, time.January, 1, 0, 59, 59, 999999000, east), time.Date(0, time.December, 31, 23, 59, 59, 999999000, time.UTC)},
	}
	for name, tt := range accepts {
		t.Run(name, func(t *testing.T) {
			ts, err := postgres.NewTimestampTZ(tt.at)
			require.NoError(t, err)
			assert.Equal(t, tt.want, ts.Time())
		})
	}
	rejects := map[string]time.Time{
		"microsecond before the minimum": minTimestampTZTime().Add(-time.Microsecond),
		"microsecond after the maximum":  maxTimestampTZTime().Add(time.Microsecond),
		"minimum wall clock east of utc": time.Date(minDateYear, time.November, 24, 0, 0, 0, 0, east),
		"maximum wall clock west of utc": time.Date(maxTimestampYear, time.December, 31, 23, 59, 59, 999999000, west),
		"minimum one second east of utc": time.Date(minDateYear, time.November, 24, 0, 0, 0, 0, time.FixedZone("", 1)),
		"far before the range":           time.Date(-5000, time.January, 1, 0, 0, 0, 0, time.UTC),
		"far after the range":            time.Date(300000, time.January, 1, 0, 0, 0, 0, time.UTC),
		"one nanosecond":                 time.Date(2024, time.February, 29, 0, 0, 0, 1, time.UTC),
		"999 nanoseconds":                time.Date(2024, time.February, 29, 0, 0, 0, 999, time.UTC),
		"sub-microsecond at the maximum": maxTimestampTZTime().Add(999),
		"sub-microsecond at the minimum": minTimestampTZTime().Add(1),
		"sub-microsecond west of utc":    time.Date(2024, time.February, 29, 12, 0, 0, 123456789, west),
	}
	for name, at := range rejects {
		t.Run(name, func(t *testing.T) {
			ts, err := postgres.NewTimestampTZ(at)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.TimestampTZ{}, ts)
			assert.False(t, ts.IsValid())
		})
	}
}

// The zero TimestampTZ is invalid, while the zero time.Time is the valid
// instant 0001-01-01 00:00:00 UTC; both return the zero time.Time from Time.
func TestTimestampTZZeroIsInvalid(t *testing.T) {
	var zero postgres.TimestampTZ
	assert.False(t, zero.IsValid())
	assert.Equal(t, time.Time{}, zero.Time())

	goZero := mustTimestampTZ(t, time.Time{})
	assert.True(t, goZero.IsValid())
	assert.NotEqual(t, zero, goZero)
	assert.Equal(t, time.Time{}, goZero.Time())
	assert.Equal(t, mustTimestampTZ(t, time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC)), goZero)
}

// TimestampTZ is comparable, so == and map keys compare instants to the
// microsecond, whatever zone each was built in.
func TestTimestampTZComparable(t *testing.T) {
	at := time.Date(2024, time.February, 29, 23, 59, 59, 999999000, time.UTC)
	ts := mustTimestampTZ(t, at)
	assert.Equal(t, ts, mustTimestampTZ(t, at.In(time.FixedZone("", -12*3600))))
	assert.NotEqual(t, ts, mustTimestampTZ(t, at.Add(-time.Microsecond)))
	assert.NotEqual(t, postgres.TimestampTZ{}, ts)
	seen := map[postgres.TimestampTZ]bool{ts: true}
	assert.True(t, seen[mustTimestampTZ(t, at.In(time.FixedZone("", 14*3600)))])
	assert.False(t, seen[mustTimestampTZ(t, at.Truncate(time.Second))])
}
