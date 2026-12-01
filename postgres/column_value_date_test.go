package postgres_test

import (
	"database/sql/driver"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	dateColumn = "day"
	// invalidDateText is what DriverValue sends for the zero Date; the ::date
	// cast rejects it.
	invalidDateText = "invalid Date"
	// dateLeakYear appears only in rejected text, so an error that quoted its
	// input would contain it.
	dateLeakYear = "7319"
	minDateText  = "4714-11-24 BC"
	maxDateText  = "5874897-12-31"
	// The infinite dates, which lib/pq returns as text.
	dateInfinityText         = "infinity"
	dateNegativeInfinityText = "-infinity"
)

// dateProbeValues pair each Date with the text PostgreSQL 16 prints for it in
// the ISO DateStyle, which is also the text DriverValue returns.
var dateProbeValues = []struct {
	name  string
	year  int
	month time.Month
	day   int
	text  string
}{
	{name: "leap day", year: 2024, month: time.February, day: 29, text: "2024-02-29"},
	{name: "bc leap day", year: -4, month: time.February, day: 29, text: "0005-02-29 BC"},
	{name: "last day of 1 bc", year: 0, month: time.December, day: 31, text: "0001-12-31 BC"},
	{name: "first day ad", year: 1, month: time.January, day: 1, text: "0001-01-01"},
	{name: "44 bc", year: -43, month: time.March, day: 15, text: "0044-03-15 BC"},
	{name: "five-digit year", year: 10000, month: time.January, day: 1, text: "10000-01-01"},
	{name: "minimum date", year: minDateYear, month: time.November, day: 24, text: minDateText},
	{name: "maximum date", year: maxDateYear, month: time.December, day: 31, text: maxDateText},
}

func TestColumnValueDateScanAccepts(t *testing.T) {
	type acceptCase struct {
		name string
		src  any
		want postgres.Date
	}
	var tests []acceptCase
	for _, v := range dateProbeValues {
		want := mustDate(t, v.year, v.month, v.day)
		tests = append(
			tests,
			acceptCase{v.name + " exact", want, want},
			acceptCase{v.name + " string", v.text, want},
			acceptCase{v.name + " bytes", []byte(v.text), want},
			acceptCase{v.name + " utc midnight", time.Date(v.year, v.month, v.day, 0, 0, 0, 0, time.UTC), want},
		)
	}
	// Midnight in a zone far from UTC is a different UTC day; Scan keeps the
	// calendar date of the time's own location.
	leap := mustDate(t, 2024, time.February, 29)
	tests = append(
		tests,
		acceptCase{"midnight at +14:00", time.Date(2024, time.February, 29, 0, 0, 0, 0, time.FixedZone("", 14*3600)), leap},
		acceptCase{"midnight at -12:00", time.Date(2024, time.February, 29, 0, 0, 0, 0, time.FixedZone("", -12*3600)), leap},
		acceptCase{"midnight in local time", time.Date(2024, time.February, 29, 0, 0, 0, 0, time.Local), leap},
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustDate(t, 1999, time.December, 31))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueDateScanRejects(t *testing.T) {
	plusFourteen := time.FixedZone("", 14*3600)
	tests := []struct {
		name string
		src  any
	}{
		{"exact zero Date", postgres.Date{}},
		{"exact Date pointer", new(postgres.Date)},
		{"one nanosecond after midnight", time.Date(2024, time.February, 29, 0, 0, 0, 1, time.UTC)},
		{"noon", time.Date(2024, time.February, 29, 12, 0, 0, 0, time.UTC)},
		{"last second of the day", time.Date(2024, time.February, 29, 23, 59, 59, 0, time.UTC)},
		// UTC midnight is 14:00 at +14:00; no conversion to UTC takes place.
		{"utc midnight seen at +14:00", time.Date(2024, time.February, 29, 0, 0, 0, 0, time.UTC).In(plusFourteen)},
		{"midnight before the minimum", time.Date(minDateYear, time.November, 23, 0, 0, 0, 0, time.UTC)},
		{"midnight after the maximum", time.Date(maxDateYear+1, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"infinity text", dateInfinityText},
		{"negative infinity bytes", []byte(dateNegativeInfinityText)},
		{"empty date string", ""},
		{"empty date bytes", []byte{}},
		{"typed nil date bytes", []byte(nil)},
		{"day before the minimum", "4714-11-23 BC"},
		{"year before the minimum", "4715-12-31 BC"},
		{"day after the maximum", "5874898-01-01"},
		{"eight-digit year", "10000000-01-01"},
		{"year zero", "0000-01-01"},
		{"year zero bc", "0000-12-31 BC"},
		{"february 29 of a common year", dateLeakYear + "-02-29"},
		{"february 30", "2024-02-30"},
		{"month thirteen", dateLeakYear + "-13-01"},
		{"month zero", dateLeakYear + "-00-01"},
		{"day zero", dateLeakYear + "-01-00"},
		{"three-digit year", "999-01-01"},
		{"leading zero beyond four digits", "0" + dateLeakYear + "-01-01"},
		{"one-digit month", dateLeakYear + "-1-01"},
		{"three-digit day", dateLeakYear + "-01-001"},
		{"plus sign", "+" + dateLeakYear + "-01-01"},
		{"minus sign", "-" + dateLeakYear + "-01-01"},
		{"signed month", dateLeakYear + "-+1-01"},
		{"lower-case bc", dateLeakYear + "-01-01 bc"},
		{"ad suffix", dateLeakYear + "-01-01 AD"},
		{"bc without space", dateLeakYear + "-01-01BC"},
		{"double bc", dateLeakYear + "-01-01 BC BC"},
		{"leading space before the year", " " + dateLeakYear + "-01-01"},
		{"trailing space after the day", dateLeakYear + "-01-01 "},
		{"timestamp text", dateLeakYear + "-01-01 00:00:00"},
		{"sql style", "01/02/" + dateLeakYear},
		{"german style", "01.02." + dateLeakYear},
		{"postgres style", "01-02-" + dateLeakYear},
		{"slash separators", dateLeakYear + "/01/02"},
		{"non-ascii digit", dateLeakYear + "-0١-01"},
		{"int64 date source", int64(20240229)},
		{"bool source", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.Date]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), dateLeakYear, "errors must not quote the value")
		})
	}
}

// Date and time.Time are distinct members of ColumnType: a time.Time binding
// does not accept a Date.
func TestColumnValueTimeRejectsDate(t *testing.T) {
	var value sqlext.ColumnValue[time.Time]
	require.ErrorIs(t, value.Scan(mustDate(t, 2024, time.February, 29)), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())
}

func TestColumnValueDateNull(t *testing.T) {
	value := sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.Date]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.Date{}, value.Value(), "Value of NULL is the zero Date; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// The zero Date held by NewColumnValue is present, not NULL: DriverValue
// turns it into text that a ::date cast rejects, never into SQL NULL.
func TestColumnValueDateInvalidZero(t *testing.T) {
	value := sqlext.NewColumnValue(postgres.Date{})
	assert.False(t, value.IsNull())
	assert.False(t, value.Value().IsValid())
	assert.Equal(t, invalidDateText, value.DriverValue())
	assert.NotEqual(t, sqlext.ColumnValue[postgres.Date]{}, value)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same Date.
func TestColumnValueDateDriverValueRoundTrip(t *testing.T) {
	for _, v := range dateProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustDate(t, v.year, v.month, v.day))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.Date]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a date column, a time.Time at
// midnight with a zero offset, or nil for NULL; and the text of a date::text
// projection, in a []byte or a string.
func TestTypedRowDateColumns(t *testing.T) {
	pqZone := time.FixedZone("", 0)
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, dateColumn},
		Values: [][]driver.Value{
			{time.Date(2024, time.February, 29, 0, 0, 0, 0, pqZone), []byte(minDateText)},
			{maxDateText, time.Date(-43, time.March, 15, 0, 0, 0, 0, pqZone)},
			{mustDate(t, 10000, time.January, 1), nil},
		},
	})
	var id postgres.Date
	var day sqlext.ColumnValue[postgres.Date]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.Date) error { id = v; return nil }),
		sqlext.BindNullableColumn(dateColumn, func(v sqlext.ColumnValue[postgres.Date]) error { day = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustDate(t, 2024, time.February, 29), id)
	assert.Equal(t, sqlext.NewColumnValue(mustDate(t, minDateYear, time.November, 24)), day)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustDate(t, maxDateYear, time.December, 31), id)
	assert.Equal(t, sqlext.NewColumnValue(mustDate(t, -43, time.March, 15)), day)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustDate(t, 10000, time.January, 1), id)
	assert.True(t, day.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowDateErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"zero Date":         postgres.Date{},
		"noon":              time.Date(2024, time.February, 29, 12, 0, 0, 0, time.UTC),
		"infinity bytes":    []byte(dateInfinityText),
		"-infinity bytes":   []byte(dateNegativeInfinityText),
		"empty date text":   "",
		"year zero":         []byte("0000-01-01"),
		"int64 date value":  int64(7),
		"date out of range": []byte("5874898-01-01"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{dateColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(dateColumn, func(sqlext.ColumnValue[postgres.Date]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "day"`)
			assert.Zero(t, calls)
		})
	}
}
