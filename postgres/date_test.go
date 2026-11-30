package postgres_test

import (
	"math"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The finite range of PostgreSQL 16 date, in astronomical years: -4713 is
// 4714 BC.
const (
	minDateYear = -4713
	maxDateYear = 5874897
)

func mustDate(t *testing.T, year int, month time.Month, day int) postgres.Date {
	t.Helper()
	d, err := postgres.NewDate(year, month, day)
	require.NoError(t, err)
	return d
}

func TestNewDateAccepts(t *testing.T) {
	tests := []struct {
		name  string
		year  int
		month time.Month
		day   int
	}{
		{"leap day", 2024, time.February, 29},
		{"leap day of a 400-year century", 2000, time.February, 29},
		{"leap day of 1 BC", 0, time.February, 29},
		{"leap day of 5 BC", -4, time.February, 29},
		{"first day AD", 1, time.January, 1},
		{"last day of 1 BC", 0, time.December, 31},
		{"44 BC", -43, time.March, 15},
		{"five-digit year", 10000, time.January, 1},
		{"minimum date", minDateYear, time.November, 24},
		{"later in the minimum year", minDateYear, time.December, 1},
		{"maximum date", maxDateYear, time.December, 31},
		{"thirty-day month", 2024, time.April, 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := postgres.NewDate(tt.year, tt.month, tt.day)
			require.NoError(t, err)
			assert.True(t, d.IsValid())
			year, month, day := d.Date()
			assert.Equal(t, tt.year, year)
			assert.Equal(t, tt.month, month)
			assert.Equal(t, tt.day, day)
		})
	}
}

// NewDate never normalizes the way time.Date does, and checks the month and
// day before the range, so no input, however large, wraps into a valid date.
func TestNewDateRejects(t *testing.T) {
	tests := []struct {
		name  string
		year  int
		month time.Month
		day   int
	}{
		{"month zero", 2024, 0, 1},
		{"month thirteen", 2024, 13, 1},
		{"negative month", 2024, -1, 1},
		{"day zero", 2024, time.January, 0},
		{"negative day", 2024, time.January, -1},
		{"day 32", 2024, time.January, 32},
		{"april 31", 2024, time.April, 31},
		{"february 30 of a leap year", 2024, time.February, 30},
		{"february 29 of a common year", 2023, time.February, 29},
		{"february 29 of a 100-year century", 1900, time.February, 29},
		{"february 29 of 2 BC", -1, time.February, 29},
		{"day before the minimum", minDateYear, time.November, 23},
		{"month before the minimum", minDateYear, time.October, 31},
		{"year before the minimum", minDateYear - 1, time.December, 31},
		{"day after the maximum", maxDateYear + 1, time.January, 1},
		{"maximum int year", math.MaxInt, time.January, 1},
		{"minimum int year", math.MinInt, time.January, 1},
		{"maximum int day", 2024, time.January, math.MaxInt},
		{"minimum int day", 2024, time.January, math.MinInt},
		{"day that wraps uint8 into range", 2024, time.January, 256 + 1},
		{"maximum int month", 2024, math.MaxInt, 1},
		{"minimum int month", 2024, math.MinInt, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := postgres.NewDate(tt.year, tt.month, tt.day)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.Date{}, d)
			assert.False(t, d.IsValid())
		})
	}
}

func TestDateZeroIsInvalid(t *testing.T) {
	var d postgres.Date
	assert.False(t, d.IsValid())
	year, month, day := d.Date()
	assert.Zero(t, year)
	assert.Zero(t, month)
	assert.Zero(t, day)
}

// Date is comparable, so == and map keys compare calendar dates.
func TestDateComparable(t *testing.T) {
	leap := mustDate(t, 2024, time.February, 29)
	assert.Equal(t, leap, mustDate(t, 2024, time.February, 29))
	assert.NotEqual(t, leap, mustDate(t, 2024, time.March, 1))
	assert.NotEqual(t, postgres.Date{}, leap)
	seen := map[postgres.Date]bool{leap: true}
	assert.True(t, seen[mustDate(t, 2024, time.February, 29)])
}
