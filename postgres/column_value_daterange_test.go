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
	dateRangeColumn = "period"
	// emptyDateRangeText is how PostgreSQL prints the empty range.
	emptyDateRangeText = "empty"
	// dateRangeLeakYear appears only in rejected text, so an error that quoted
	// its input would contain it.
	dateRangeLeakYear = "7319"
)

// dateRangeDay is a date by its fields, so that probe values can be declared
// without a *testing.T.
type dateRangeDay struct {
	year  int
	month time.Month
	day   int
}

// dateRangeProbe is a range and the text PostgreSQL 16 prints for it in the
// ISO DateStyle, which is also the text DriverValue returns. A nil bound is
// omitted; empty marks the empty range.
type dateRangeProbe struct {
	name         string
	empty        bool
	lower, upper *dateRangeDay
	text         string
}

func (d dateRangeProbe) dateRange(t *testing.T) postgres.DateRange {
	t.Helper()
	if d.empty {
		return postgres.DateRange{}
	}
	return mustDateRange(t, d.lower.date(t), d.upper.date(t))
}

func (d *dateRangeDay) date(t *testing.T) *postgres.Date {
	t.Helper()
	if d == nil {
		return nil
	}
	return datePtr(t, d.year, d.month, d.day)
}

// emptyDateRangeProbe is the probe for the empty range.
func emptyDateRangeProbe() dateRangeProbe {
	for _, v := range dateRangeProbeValues {
		if v.empty {
			return v
		}
	}
	panic("dateRangeProbeValues has no empty range")
}

var dateRangeProbeValues = []dateRangeProbe{
	{
		name: "bounded", lower: &dateRangeDay{2024, time.January, 1}, upper: &dateRangeDay{2024, time.February, 1},
		text: "[2024-01-01,2024-02-01)",
	},
	{
		name: "single leap day", lower: &dateRangeDay{2024, time.February, 29}, upper: &dateRangeDay{2024, time.March, 1},
		text: "[2024-02-29,2024-03-01)",
	},
	{name: "unbounded below", upper: &dateRangeDay{2024, time.February, 1}, text: "(,2024-02-01)"},
	{name: "unbounded above", lower: &dateRangeDay{2024, time.January, 1}, text: "[2024-01-01,)"},
	{name: "fully unbounded", text: "(,)"},
	{name: "empty range", empty: true, text: emptyDateRangeText},
	{
		name: "bc", lower: &dateRangeDay{-43, time.March, 15}, upper: &dateRangeDay{-43, time.March, 16},
		text: `["0044-03-15 BC","0044-03-16 BC")`,
	},
	{
		name: "bc to ad", lower: &dateRangeDay{0, time.December, 31}, upper: &dateRangeDay{1, time.January, 2},
		text: `["0001-12-31 BC",0001-01-02)`,
	},
	{name: "from the minimum date", lower: &dateRangeDay{minDateYear, time.November, 24}, text: `["4714-11-24 BC",)`},
	{name: "below the minimum date", upper: &dateRangeDay{minDateYear, time.November, 24}, text: `(,"4714-11-24 BC")`},
	{
		name: "up to the maximum date", lower: &dateRangeDay{maxDateYear, time.December, 30},
		upper: &dateRangeDay{maxDateYear, time.December, 31}, text: "[5874897-12-30,5874897-12-31)",
	},
	{name: "maximum date unbounded above", lower: &dateRangeDay{maxDateYear, time.December, 31}, text: "[5874897-12-31,)"},
	{
		name: "five-digit year upper bound", lower: &dateRangeDay{9999, time.December, 31}, upper: &dateRangeDay{10000, time.January, 1},
		text: "[9999-12-31,10000-01-01)",
	},
}

func TestColumnValueDateRangeScanAccepts(t *testing.T) {
	for _, v := range dateRangeProbeValues {
		want := v.dateRange(t)
		for name, src := range map[string]any{"as DateRange": want, "as string": v.text, "as []byte": []byte(v.text)} {
			t.Run(v.name+" "+name, func(t *testing.T) {
				value := sqlext.NewColumnValue(mustDateRange(t, nil, nil))
				require.NoError(t, value.Scan(src))
				assert.False(t, value.IsNull())
				assert.Equal(t, sqlext.NewColumnValue(want), value)
			})
		}
	}
}

// Only a nil source is SQL NULL. Text PostgreSQL accepts as input but never
// prints is rejected, not canonicalized. Every rejected source clears the
// earlier value, and no error quotes the rejected text.
func TestColumnValueDateRangeScanRejects(t *testing.T) {
	const y = dateRangeLeakYear
	tests := []struct {
		name string
		src  any
	}{
		{"inclusive upper bound", "[" + y + "-01-01," + y + "-01-31]"},
		{"exclusive lower bound", "(" + y + "-01-01," + y + "-02-01)"},
		{"exclusive lower and inclusive upper", "(" + y + "-01-01," + y + "-02-01]"},
		{"inclusive omitted upper", "[" + y + "-01-01,]"},
		{"inclusive omitted lower", "[," + y + "-02-01)"},
		{"inclusive fully unbounded", "[,]"},
		{"equal bounds", "[" + y + "-01-01," + y + "-01-01)"},
		{"reversed bounds", "[" + y + "-02-01," + y + "-01-01)"},
		{"inclusive maximum upper", "[5874897-12-30,5874897-12-31]"},
		{"exclusive maximum lower", "(5874897-12-31,)"},
		{"upper after the maximum", "[" + y + "-01-01,5874898-01-01)"},
		{"lower before the minimum", `["4714-11-23 BC",` + y + "-01-01)"},
		{"infinite bounds", "[-infinity,infinity)"},
		{"inclusive infinite bounds", "[-infinity,infinity]"},
		{"infinite lower", "[-infinity," + y + "-01-01)"},
		{"infinite upper", "[" + y + "-01-01,infinity)"},
		{"quoted ad bound", `["` + y + `-01-01",` + y + "-02-01)"},
		{"unquoted bc bound", "[" + y + "-01-01 BC," + y + "-02-01)"},
		{"unterminated quote", `["` + y + "-01-01 BC," + y + "-02-01)"},
		{"quote only", `["` + "," + y + "-02-01)"},
		{"empty quoted bound", `[""` + "," + y + "-02-01)"},
		{"escaped quote", `["\"` + y + `-01-01 BC",` + y + "-02-01)"},
		{"space after the comma", "[" + y + "-01-01, " + y + "-02-01)"},
		{"leading white space", " [" + y + "-01-01," + y + "-02-01)"},
		{"trailing white space", "[" + y + "-01-01," + y + "-02-01) "},
		{"upper-case empty", "EMPTY"},
		{"title-case empty", "Empty"},
		{"blank string", ""},
		{"blank bytes", []byte{}},
		{"typed nil []byte", []byte(nil)},
		{"missing comma", "[" + y + "-01-01)"},
		{"extra bound", "[" + y + "-01-01," + y + "-02-01," + y + "-03-01)"},
		{"missing closing bracket", "[" + y + "-01-01," + y + "-02-01"},
		{"missing opening bracket", y + "-01-01," + y + "-02-01)"},
		{"closing bracket only", ")"},
		{"parentheses only", "()"},
		{"german style bounds", `["01.01.` + y + `","01.02.` + y + `")`},
		{"sql style bounds", "[01/01/" + y + ",02/01/" + y + ")"},
		{"timestamp range", `["` + y + `-01-01 00:00:00","` + y + `-02-01 00:00:00")`},
		{"integer range", "[1," + y + ")"},
		{"date multirange", "{[" + y + "-01-01," + y + "-02-01)}"},
		{"bare date", y + "-01-01"},
		{"Date source", mustDate(t, 2024, time.January, 1)},
		{"time.Time source", time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"int64 number", int64(20240101)},
		{"bool flag", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustDateRange(t, nil, nil))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.DateRange]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), dateRangeLeakYear, "errors must not quote the value")
		})
	}
}

// Date, string and DateRange are distinct members of ColumnType: neither a
// Date nor a string binding accepts a DateRange.
func TestColumnValueOtherTypesRejectDateRange(t *testing.T) {
	r := mustDateRange(t, datePtr(t, 2024, time.January, 1), nil)
	var day sqlext.ColumnValue[postgres.Date]
	require.ErrorIs(t, day.Scan(r), sqlext.ErrColumnType)
	assert.True(t, day.IsNull())
	var text sqlext.ColumnValue[string]
	require.ErrorIs(t, text.Scan(r), sqlext.ErrColumnType)
	assert.True(t, text.IsNull())
}

// SQL NULL and the empty range are different values: NULL is the zero
// ColumnValue and sends nil, while the empty range is a present value and
// sends "empty".
func TestColumnValueDateRangeNullIsNotEmpty(t *testing.T) {
	value := sqlext.NewColumnValue(mustDateRange(t, nil, nil))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.DateRange]{}, value, "SQL NULL clears the earlier value")
	assert.Nil(t, value.DriverValue())

	emptyText := sqlext.NewColumnValue(postgres.DateRange{}).DriverValue()
	var empty sqlext.ColumnValue[postgres.DateRange]
	require.NoError(t, empty.Scan(emptyText))
	assert.False(t, empty.IsNull())
	assert.True(t, empty.Value().IsEmpty())
	assert.Equal(t, sqlext.NewColumnValue(postgres.DateRange{}), empty)
	assert.Equal(t, emptyDateRangeProbe().text, emptyText)
	assert.NotEqual(t, value, empty)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same DateRange.
func TestColumnValueDateRangeDriverValueRoundTrip(t *testing.T) {
	for _, v := range dateRangeProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(v.dateRange(t))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.DateRange]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a daterange column, text in a []byte,
// or nil for NULL; the text of a daterange::text projection in a string; and
// an exact DateRange.
func TestTypedRowDateRangeColumns(t *testing.T) {
	bounded := dateRangeProbeValues[0]
	bc := dateRangeProbeValues[6]
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, dateRangeColumn},
		Values: [][]driver.Value{
			{[]byte(bounded.text), []byte(emptyDateRangeProbe().text)},
			{bc.text, []byte("(,)")},
			{mustDateRange(t, nil, datePtr(t, 2024, time.February, 1)), nil},
		},
	})
	var id postgres.DateRange
	var period sqlext.ColumnValue[postgres.DateRange]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.DateRange) error { id = v; return nil }),
		sqlext.BindNullableColumn(dateRangeColumn, func(v sqlext.ColumnValue[postgres.DateRange]) error { period = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bounded.dateRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(postgres.DateRange{}), period, "the empty range is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bc.dateRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(mustDateRange(t, nil, nil)), period)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustDateRange(t, nil, datePtr(t, 2024, time.February, 1)), id)
	assert.True(t, period.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowDateRangeErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"inclusive upper bytes":  []byte("[2024-01-01,2024-01-31]"),
		"infinite bounds bytes":  []byte("[-infinity,infinity)"),
		"blank text":             "",
		"date value":             time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC),
		"int64 number":           int64(7),
		"upper after maximum":    []byte("[2024-01-01,5874898-01-01)"),
		"german style daterange": []byte(`["15.03.0044 BC",01.02.2024)`),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{dateRangeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(dateRangeColumn, func(sqlext.ColumnValue[postgres.DateRange]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "period"`)
			assert.Zero(t, calls)
		})
	}
}
