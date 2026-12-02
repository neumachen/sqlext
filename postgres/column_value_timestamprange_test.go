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
	timestampRangeColumn = "span"
	// emptyTimestampRangeText is how PostgreSQL prints the empty range.
	emptyTimestampRangeText = "empty"
	// timestampRangeLeakYear appears only in rejected text, so an error that
	// quoted its input would contain it.
	timestampRangeLeakYear = "7319"
	// tsJan and tsFeb are quoted ISO bounds for rejected text.
	tsJan = `"` + timestampRangeLeakYear + `-01-01 00:00:00"`
	tsFeb = `"` + timestampRangeLeakYear + `-02-01 00:00:00"`
	// unboundedRangeText is how PostgreSQL prints a range with no bounds.
	unboundedRangeText = "(,)"
	// infiniteTimestampRangeText and inclusiveInfiniteTimestampRangeText are
	// how PostgreSQL prints ranges with the bounds -infinity and infinity,
	// which Scan rejects.
	infiniteTimestampRangeText          = "[-infinity,infinity)"
	inclusiveInfiniteTimestampRangeText = "[-infinity,infinity]"
)

// timestampRangeProbe is a range and the text PostgreSQL 16 prints for it in
// the ISO DateStyle, which is also the text DriverValue returns. A nil bound
// is omitted; empty marks the empty range.
type timestampRangeProbe struct {
	name         string
	empty        bool
	lower, upper *timestampRangeEndpoint
	text         string
}

func (t timestampRangeProbe) timestampRange(test *testing.T) postgres.TimestampRange {
	test.Helper()
	if t.empty {
		return postgres.TimestampRange{}
	}
	return mustTimestampRange(test, t.lower.bound(test), t.upper.bound(test))
}

// timestampRangeProbeByName returns the probe called name.
func timestampRangeProbeByName(name string) timestampRangeProbe {
	for _, v := range timestampRangeProbeValues {
		if v.name == name {
			return v
		}
	}
	panic("no timestamp range probe " + name)
}

var timestampRangeProbeValues = []timestampRangeProbe{
	{
		name: "inclusive lower, exclusive upper", lower: incl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.February, 1, 0, 0, 0, 0),
		text: `["2024-01-01 00:00:00","2024-02-01 00:00:00")`,
	},
	{
		name: "inclusive bounds", lower: incl(2024, time.January, 1, 0, 0, 0, 0), upper: incl(2024, time.February, 1, 0, 0, 0, 0),
		text: `["2024-01-01 00:00:00","2024-02-01 00:00:00"]`,
	},
	{
		name: "exclusive lower, inclusive upper", lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: incl(2024, time.February, 1, 0, 0, 0, 0),
		text: `("2024-01-01 00:00:00","2024-02-01 00:00:00"]`,
	},
	{
		name: "exclusive bounds", lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.February, 1, 0, 0, 0, 0),
		text: `("2024-01-01 00:00:00","2024-02-01 00:00:00")`,
	},
	{
		name: "single timestamp", lower: incl(2024, time.February, 29, 12, 34, 56, 123456), upper: incl(2024, time.February, 29, 12, 34, 56, 123456),
		text: `["2024-02-29 12:34:56.123456","2024-02-29 12:34:56.123456"]`,
	},
	{
		name: "exclusive bounds a microsecond apart", lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.January, 1, 0, 0, 0, 1),
		text: `("2024-01-01 00:00:00","2024-01-01 00:00:00.000001")`,
	},
	{
		name: "half a second bounds", lower: incl(2024, time.February, 29, 12, 34, 56, 500000), upper: excl(2024, time.February, 29, 12, 34, 56, 500001),
		text: `["2024-02-29 12:34:56.5","2024-02-29 12:34:56.500001")`,
	},
	{name: "unbounded below, inclusive upper", upper: incl(2024, time.February, 1, 0, 0, 0, 0), text: `(,"2024-02-01 00:00:00"]`},
	{name: "unbounded below, exclusive upper", upper: excl(2024, time.February, 1, 0, 0, 0, 0), text: `(,"2024-02-01 00:00:00")`},
	{name: "inclusive lower, unbounded above", lower: incl(2024, time.January, 1, 0, 0, 0, 0), text: `["2024-01-01 00:00:00",)`},
	{name: "exclusive lower, unbounded above", lower: excl(2024, time.January, 1, 0, 0, 0, 0), text: `("2024-01-01 00:00:00",)`},
	{name: "no bounds", text: unboundedRangeText},
	{name: "empty range", empty: true, text: emptyTimestampRangeText},
	{
		name: "bc", lower: incl(-43, time.March, 15, 12, 0, 0, 0), upper: excl(-43, time.March, 15, 13, 0, 0, 0),
		text: `["0044-03-15 12:00:00 BC","0044-03-15 13:00:00 BC")`,
	},
	{
		name: "across eras", lower: excl(0, time.December, 31, 23, 59, 59, 999999), upper: incl(1, time.January, 1, 0, 0, 0, 0),
		text: `("0001-12-31 23:59:59.999999 BC","0001-01-01 00:00:00"]`,
	},
	{
		name: "whole range of timestamp", lower: incl(minDateYear, time.November, 24, 0, 0, 0, 0),
		upper: incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999), text: `["` + minTimestampText + `","` + maxTimestampText + `"]`,
	},
	{name: "exclusive minimum, unbounded above", lower: excl(minDateYear, time.November, 24, 0, 0, 0, 0), text: `("` + minTimestampText + `",)`},
	{
		name: "unbounded below, exclusive maximum", upper: excl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		text: `(,"` + maxTimestampText + `")`,
	},
	{
		name: "five-digit year upper bound", lower: incl(9999, time.December, 31, 23, 59, 59, 999999), upper: excl(10000, time.January, 1, 0, 0, 0, 0),
		text: `["9999-12-31 23:59:59.999999","10000-01-01 00:00:00")`,
	},
}

func TestColumnValueTimestampRangeScanAccepts(t *testing.T) {
	for _, v := range timestampRangeProbeValues {
		want := v.timestampRange(t)
		for name, src := range map[string]any{"as TimestampRange": want, "as string": v.text, "as []byte": []byte(v.text)} {
			t.Run(v.name+" "+name, func(t *testing.T) {
				value := sqlext.NewColumnValue(mustTimestampRange(t, nil, nil))
				require.NoError(t, value.Scan(src))
				assert.False(t, value.IsNull())
				assert.Equal(t, sqlext.NewColumnValue(want), value)
			})
		}
	}
}

// Only a nil source is SQL NULL. Text PostgreSQL accepts as input but never
// prints is rejected, not normalized. Every rejected source clears the
// earlier value, and no error quotes the rejected text.
func TestColumnValueTimestampRangeScanRejects(t *testing.T) {
	const y = timestampRangeLeakYear
	tests := []struct {
		name string
		src  any
	}{
		{"inclusive bracket on omitted upper", "[" + tsJan + ",]"},
		{"inclusive bracket on omitted lower", "[," + tsFeb + ")"},
		{"inclusive fully unbounded", "[,]"},
		{"inclusive omitted lower, open upper", "[,)"},
		{"open lower, inclusive omitted upper", "(,]"},
		{"equal bounds, exclusive upper", "[" + tsJan + "," + tsJan + ")"},
		{"equal bounds, exclusive lower", "(" + tsJan + "," + tsJan + "]"},
		{"equal exclusive bounds", "(" + tsJan + "," + tsJan + ")"},
		{"reversed bounds", "[" + tsFeb + "," + tsJan + ")"},
		{"reversed by a microsecond", `["` + y + `-01-01 00:00:00.000001","` + y + `-01-01 00:00:00"]`},
		{"upper after the maximum", "[" + tsJan + `,"294277-01-01 00:00:00")`},
		{"lower before the minimum", `["` + beforeMinTimestampText + `",` + tsFeb + ")"},
		{"infinite bounds", infiniteTimestampRangeText},
		{"inclusive infinite bounds", inclusiveInfiniteTimestampRangeText},
		{"infinite lower", "[-infinity," + tsFeb + ")"},
		{"infinite upper", "[" + tsJan + ",infinity)"},
		{"omitted lower, inclusive infinite upper", "(,infinity]"},
		{"quoted infinity", `["-infinity",` + tsFeb + ")"},
		{"unquoted bounds", "[" + y + "-01-01 00:00:00," + y + "-02-01 00:00:00)"},
		{"unquoted lower", "[" + y + "-01-01 00:00:00," + tsFeb + ")"},
		{"unterminated quote", `["` + y + "-01-01 00:00:00," + tsFeb + ")"},
		{"quote only", `["` + "," + tsFeb + ")"},
		{"empty quoted bound", `[""` + "," + tsFeb + ")"},
		{"escaped quote", `["\"` + y + `-01-01 00:00:00",` + tsFeb + ")"},
		{"backslash escape", `["` + y + `-01-01\ 00:00:00",` + tsFeb + ")"},
		{"date bound", `["` + y + `-01-01",` + tsFeb + ")"},
		{"fraction with a trailing zero", `["` + y + `-01-01 00:00:00.50",` + tsFeb + ")"},
		{"nanoseconds", `["` + y + `-01-01 00:00:00.123456789",` + tsFeb + ")"},
		{"clock at 24:00:00", `["` + y + `-01-01 24:00:00",` + tsFeb + ")"},
		{"time zone offset", `["` + y + `-01-01 00:00:00+00",` + tsFeb + ")"},
		{"t separator", `["` + y + `-01-01T00:00:00",` + tsFeb + ")"},
		{"space after the comma", "[" + tsJan + ", " + tsFeb + ")"},
		{"space inside the quotes", `[" ` + y + `-01-01 00:00:00",` + tsFeb + ")"},
		{"leading white space", " [" + tsJan + "," + tsFeb + ")"},
		{"trailing white space", "[" + tsJan + "," + tsFeb + ") "},
		{"upper-case empty", "EMPTY"},
		{"title-case empty", "Empty"},
		{"blank string", ""},
		{"blank bytes", []byte{}},
		{"typed nil []byte", []byte(nil)},
		{"missing comma", "[" + tsJan + ")"},
		{"extra bound", "[" + tsJan + "," + tsFeb + "," + tsFeb + ")"},
		{"missing closing bracket", "[" + tsJan + "," + tsFeb},
		{"missing opening bracket", tsJan + "," + tsFeb + ")"},
		{"closing bracket only", ")"},
		{"brackets only", "[]"},
		{"curly braces", "{" + tsJan + "," + tsFeb + "}"},
		{"german style bounds", `["01.01.` + y + ` 00:00:00","01.02.` + y + ` 00:00:00")`},
		{"daterange text", "[" + y + "-01-01," + y + "-02-01)"},
		{"tstzrange text", `["` + y + `-01-01 00:00:00+00","` + y + `-02-01 00:00:00+00")`},
		{"timestamp multirange", "{[" + tsJan + "," + tsFeb + ")}"},
		{"bare timestamp", y + "-01-01 00:00:00"},
		{"Timestamp source", mustTimestamp(t, mustDate(t, 2024, time.January, 1), postgres.Time{})},
		{"DateRange source", mustDateRange(t, nil, nil)},
		{"time.Time source", time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"int64 date-like value", int64(20240101)},
		{"bool flag", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTimestampRange(t, nil, nil))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.TimestampRange]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), timestampRangeLeakYear, "errors must not quote the value")
		})
	}
}

// Timestamp, DateRange, string and TimestampRange are distinct members of
// ColumnType: none of the others accepts a TimestampRange.
func TestColumnValueOtherTypesRejectTimestampRange(t *testing.T) {
	r := mustTimestampRange(t, incl(2024, time.January, 1, 0, 0, 0, 0).bound(t), nil)
	var ts sqlext.ColumnValue[postgres.Timestamp]
	require.ErrorIs(t, ts.Scan(r), sqlext.ErrColumnType)
	assert.True(t, ts.IsNull())
	var period sqlext.ColumnValue[postgres.DateRange]
	require.ErrorIs(t, period.Scan(r), sqlext.ErrColumnType)
	assert.True(t, period.IsNull())
	var text sqlext.ColumnValue[string]
	require.ErrorIs(t, text.Scan(r), sqlext.ErrColumnType)
	assert.True(t, text.IsNull())
}

// SQL NULL and the empty range are different values: NULL is the zero
// ColumnValue and sends nil, while the empty range is a present value and
// sends "empty".
func TestColumnValueTimestampRangeNullIsNotEmpty(t *testing.T) {
	value := sqlext.NewColumnValue(mustTimestampRange(t, nil, nil))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.TimestampRange]{}, value, "SQL NULL clears the earlier value")
	assert.Nil(t, value.DriverValue())

	emptyText := sqlext.NewColumnValue(postgres.TimestampRange{}).DriverValue()
	var empty sqlext.ColumnValue[postgres.TimestampRange]
	require.NoError(t, empty.Scan(emptyText))
	assert.False(t, empty.IsNull())
	assert.True(t, empty.Value().IsEmpty())
	assert.Equal(t, sqlext.NewColumnValue(postgres.TimestampRange{}), empty)
	assert.Equal(t, emptyTimestampRangeText, emptyText)
	assert.NotEqual(t, value, empty)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same TimestampRange.
func TestColumnValueTimestampRangeDriverValueRoundTrip(t *testing.T) {
	for _, v := range timestampRangeProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(v.timestampRange(t))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.TimestampRange]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a tsrange column, text in a []byte,
// or nil for NULL; the text of a tsrange::text projection in a string; and an
// exact TimestampRange.
func TestTypedRowTimestampRangeColumns(t *testing.T) {
	bounded := timestampRangeProbeByName("inclusive lower, exclusive upper")
	single := timestampRangeProbeByName("single timestamp")
	bc := timestampRangeProbeByName("bc")
	unboundedBelow := timestampRangeProbeByName("unbounded below, inclusive upper")
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, timestampRangeColumn},
		Values: [][]driver.Value{
			{[]byte(bounded.text), []byte(emptyTimestampRangeText)},
			{bc.text, []byte(single.text)},
			{unboundedBelow.timestampRange(t), nil},
		},
	})
	var id postgres.TimestampRange
	var span sqlext.ColumnValue[postgres.TimestampRange]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.TimestampRange) error { id = v; return nil }),
		sqlext.BindNullableColumn(timestampRangeColumn, func(v sqlext.ColumnValue[postgres.TimestampRange]) error { span = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bounded.timestampRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(postgres.TimestampRange{}), span, "the empty range is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bc.timestampRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(single.timestampRange(t)), span)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, unboundedBelow.timestampRange(t), id)
	assert.True(t, span.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowTimestampRangeErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"inclusive omitted bound bytes": []byte(`["2024-01-01 00:00:00",]`),
		"infinite bounds bytes":         []byte("[-infinity,infinity)"),
		"equal exclusive bounds":        []byte(`("2024-01-01 00:00:00","2024-01-01 00:00:00")`),
		"blank text":                    "",
		"timestamp value":               time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC),
		"int64 row value":               int64(7),
		"upper after maximum":           []byte(`["2024-01-01 00:00:00","294277-01-01 00:00:00")`),
		"daterange text":                []byte("[2024-01-01,2024-02-01)"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{timestampRangeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(timestampRangeColumn, func(sqlext.ColumnValue[postgres.TimestampRange]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "span"`)
			assert.Zero(t, calls)
		})
	}
}
