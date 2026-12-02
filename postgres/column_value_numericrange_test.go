package postgres_test

import (
	"database/sql/driver"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	numericRangeColumn = "amounts"
	// numericRangeLeakDigits appears only in rejected text, so an error that
	// quoted its input would contain it.
	numericRangeLeakDigits = "73190"
	// infiniteNumericRangeText, infiniteUpperNumericRangeText and
	// nanNumericRangeText are how PostgreSQL prints numranges with the
	// non-finite bounds it accepts, which Scan rejects.
	infiniteNumericRangeText      = "[-Infinity,Infinity)"
	infiniteUpperNumericRangeText = "(,Infinity]"
	nanNumericRangeText           = "[NaN,NaN]"
)

// numericRangeProbe is a range and the text PostgreSQL 16 prints for it,
// which is also the text DriverValue returns. Every bound is spelled as
// PostgreSQL prints it, so the server returns the text unchanged. A nil bound
// is omitted; empty marks the empty range.
type numericRangeProbe struct {
	name         string
	empty        bool
	lower, upper *numericRangeEndpoint
	text         string
}

func (n numericRangeProbe) numericRange(t *testing.T) postgres.NumericRange {
	t.Helper()
	if n.empty {
		return postgres.NumericRange{}
	}
	return mustNumericRange(t, n.lower.bound(t), n.upper.bound(t))
}

// numericRangeProbeByName returns the probe called name.
func numericRangeProbeByName(name string) numericRangeProbe {
	for _, v := range numericRangeProbeValues {
		if v.name == name {
			return v
		}
	}
	panic("no numeric range probe " + name)
}

var numericRangeProbeValues = []numericRangeProbe{
	{
		name: "adjacent, inclusive lower, exclusive upper", lower: nincl(adjacentLowText), upper: nexcl(adjacentHighText),
		text: "[" + adjacentLowText + "," + adjacentHighText + ")",
	},
	{
		name: "adjacent, inclusive bounds", lower: nincl(adjacentLowText), upper: nincl(adjacentHighText),
		text: "[" + adjacentLowText + "," + adjacentHighText + "]",
	},
	{
		name: "adjacent, exclusive lower, inclusive upper", lower: nexcl(adjacentLowText), upper: nincl(adjacentHighText),
		text: "(" + adjacentLowText + "," + adjacentHighText + "]",
	},
	{
		name: "adjacent, exclusive bounds", lower: nexcl(adjacentLowText), upper: nexcl(adjacentHighText),
		text: "(" + adjacentLowText + "," + adjacentHighText + ")",
	},
	{
		name: "adjacent at 60 significant digits", lower: nexcl(wideLowText), upper: nexcl(wideHighText),
		text: "(" + wideLowText + "," + wideHighText + ")",
	},
	{
		name: "negative to positive", lower: nincl("-" + wideHighText), upper: nexcl(adjacentLowText),
		text: "[-" + wideHighText + "," + adjacentLowText + ")",
	},
	{name: "single number at different scales", lower: nincl(oneScale1Text), upper: nincl(oneScale2Text), text: "[1.0,1.00]"},
	{name: "single zero at different scales", lower: nincl("0"), upper: nincl("0.000"), text: "[0,0.000]"},
	{
		name: "single precise number", lower: nincl("-" + adjacentHighText), upper: nincl("-" + adjacentHighText),
		text: "[-" + adjacentHighText + ",-" + adjacentHighText + "]",
	},
	{name: "trailing zeros", lower: nincl("2.50"), upper: nexcl("10.000"), text: "[2.50,10.000)"},
	{name: "no lower bound, inclusive upper", upper: nincl(adjacentHighText), text: "(," + adjacentHighText + "]"},
	{name: "no lower bound, exclusive upper", upper: nexcl("-7"), text: "(,-7)"},
	{name: "inclusive lower, no upper bound", lower: nincl(adjacentLowText), text: "[" + adjacentLowText + ",)"},
	{name: "exclusive lower, no upper bound", lower: nexcl("0"), text: "(0,)"},
	{name: "neither bound", text: unboundedRangeText},
	{name: "the empty range", empty: true, text: emptyTimestampRangeText},
}

func TestColumnValueNumericRangeScanAccepts(t *testing.T) {
	for _, v := range numericRangeProbeValues {
		want := v.numericRange(t)
		for name, src := range map[string]any{"as range": want, "as text": v.text, "as bytes": []byte(v.text)} {
			t.Run(v.name+" "+name, func(t *testing.T) {
				value := sqlext.NewColumnValue(mustNumericRange(t, nil, nil))
				require.NoError(t, value.Scan(src))
				assert.False(t, value.IsNull())
				assert.Equal(t, sqlext.NewColumnValue(want), value)
			})
		}
	}
}

// Bound text is read as ParseNumeric reads it and kept exactly, even where
// PostgreSQL would print it differently, as for a scalar Numeric.
func TestColumnValueNumericRangeScanKeepsBoundText(t *testing.T) {
	var value sqlext.ColumnValue[postgres.NumericRange]
	require.NoError(t, value.Scan("[-0.0,007.50)"))
	lower, ok := value.Value().Lower()
	require.True(t, ok)
	upper, ok := value.Value().Upper()
	require.True(t, ok)
	assert.Equal(t, "-0.0", lower.Value.String())
	assert.Equal(t, "007.50", upper.Value.String())
	assert.Equal(t, "[-0.0,007.50)", value.DriverValue())
}

// A range scanned from a []byte keeps no reference to the driver's buffer.
func TestColumnValueNumericRangeScanCopiesBytes(t *testing.T) {
	buffer := []byte("[1.5,2.5)")
	var value sqlext.ColumnValue[postgres.NumericRange]
	require.NoError(t, value.Scan(buffer))
	copy(buffer, "[9.9,9.9]")
	assert.Equal(t, "[1.5,2.5)", value.DriverValue())
}

// Only a nil source is SQL NULL. Text PostgreSQL accepts as input but never
// prints is rejected, not normalized, and so are the non-finite bounds
// PostgreSQL accepts. Every rejected source clears the earlier value, and no
// error quotes the rejected text.
func TestColumnValueNumericRangeScanRejects(t *testing.T) {
	const d = numericRangeLeakDigits
	tests := []struct {
		name string
		src  any
	}{
		{"omitted upper bound in ]", "[" + d + ",]"},
		{"omitted lower bound in [", "[," + d + ")"},
		{"both bounds omitted in [ ]", intRangeInclusiveText},
		{"inclusive omitted lower, open upper", "[,)"},
		{"open lower, inclusive omitted upper", "(,]"},
		{"equal values, exclusive upper", "[" + d + "," + d + ")"},
		{"equal bounds at different scales, exclusive lower", "(" + d + ".0," + d + ".00]"},
		{"equal values, both exclusive", "(" + d + "," + d + ")"},
		{"lower above upper", "[" + d + ".2," + d + ".1)"},
		{"reversed by 1e-40", "[" + d + adjacentHighText[1:] + "," + d + adjacentLowText[1:] + "]"},
		{"Infinity bounds", infiniteNumericRangeText},
		{"inclusive Infinity bounds", "[-Infinity,Infinity]"},
		{"-Infinity lower", "[-Infinity," + d + ")"},
		{"Infinity upper", "[" + d + ",Infinity)"},
		{"omitted lower, inclusive Infinity upper", infiniteUpperNumericRangeText},
		{"lower-case infinity", "[" + d + ",infinity)"},
		{"NaN upper", "[" + d + ",NaN)"},
		{"NaN bounds", nanNumericRangeText},
		{"quoted bounds", `["` + d + `","` + d + `1")`},
		{"quoted lower", `["` + d + `",` + d + `1)`},
		{"exponent bounds", "[" + d + "e2," + d + "e3)"},
		{"plus-signed lower", "[+" + d + "," + d + "1)"},
		{"missing integer part", "[." + d + ",1)"},
		{"missing fraction digits", "[" + d + ".," + d + "1)"},
		{"digit separator", "[" + d + "_0," + d + "1)"},
		{"blank after the comma", "[" + d + ", " + d + "1)"},
		{"blank before the bracket", " [" + d + "," + d + "1)"},
		{"blank after the bracket", "[" + d + "," + d + "1) "},
		{"EMPTY in capitals", intRangeUpperEmptyText},
		{"Empty capitalized", intRangeTitleEmptyText},
		{"no text", ""},
		{"no bytes", []byte{}},
		{"nil byte slice", []byte(nil)},
		{"no comma", "[" + d + ")"},
		{"three bounds", "[" + d + "," + d + "1," + d + "2)"},
		{"no closing bracket", "[" + d + "," + d + "1"},
		{"no opening bracket", d + "," + d + "1)"},
		{"lone closing bracket", ")"},
		{"brackets only", "[]"},
		{"curly braces", "{" + d + "," + d + "1}"},
		{"numeric multirange", "{[" + d + "," + d + "1)}"},
		{"bare number", d},
		{"Numeric source", mustParseNumeric(t, d)},
		{"Int8Range source", int8RangeKind.mustRange(t, nil, nil)},
		{"float64 source", float64(73190)},
		{"int64 value source", int64(73190)},
		{"boolean source", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustNumericRange(t, nincl("1").bound(t), nil))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.NumericRange]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), numericRangeLeakDigits, "errors must not quote the value")
		})
	}
}

// Numeric, Int8Range, string and NumericRange are distinct members of
// ColumnType: none of the others accepts a NumericRange.
func TestColumnValueOtherTypesRejectNumericRange(t *testing.T) {
	r := mustNumericRange(t, nincl("1.5").bound(t), nil)
	var n sqlext.ColumnValue[sqlext.Numeric]
	require.ErrorIs(t, n.Scan(r), sqlext.ErrColumnType)
	assert.True(t, n.IsNull())
	var ints sqlext.ColumnValue[postgres.Int8Range]
	require.ErrorIs(t, ints.Scan(r), sqlext.ErrColumnType)
	assert.True(t, ints.IsNull())
	var text sqlext.ColumnValue[string]
	require.ErrorIs(t, text.Scan(r), sqlext.ErrColumnType)
	assert.True(t, text.IsNull())
}

// SQL NULL and the empty range are different values: NULL is the zero
// ColumnValue and sends nil, while the empty range is a present value and
// sends "empty".
func TestColumnValueNumericRangeNullIsNotEmpty(t *testing.T) {
	value := sqlext.NewColumnValue(mustNumericRange(t, nil, nil))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.NumericRange]{}, value, "SQL NULL clears the earlier value")
	assert.Nil(t, value.DriverValue())

	emptyText := sqlext.NewColumnValue(postgres.NumericRange{}).DriverValue()
	var empty sqlext.ColumnValue[postgres.NumericRange]
	require.NoError(t, empty.Scan(emptyText))
	assert.False(t, empty.IsNull())
	assert.True(t, empty.Value().IsEmpty())
	assert.Equal(t, sqlext.NewColumnValue(postgres.NumericRange{}), empty)
	assert.Equal(t, emptyTimestampRangeText, emptyText)
	assert.NotEqual(t, value, empty)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same NumericRange.
func TestColumnValueNumericRangeDriverValueRoundTrip(t *testing.T) {
	for _, v := range numericRangeProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(v.numericRange(t))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.NumericRange]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a numrange column, text in a []byte,
// or nil for NULL; the text of a numrange::text projection in a string; and
// an exact NumericRange.
func TestTypedRowNumrangeColumns(t *testing.T) {
	bounded := numericRangeProbeByName("adjacent, inclusive lower, exclusive upper")
	single := numericRangeProbeByName("single number at different scales")
	wide := numericRangeProbeByName("adjacent at 60 significant digits")
	unboundedBelow := numericRangeProbeByName("no lower bound, inclusive upper")
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, numericRangeColumn},
		Values: [][]driver.Value{
			{[]byte(bounded.text), []byte(emptyTimestampRangeText)},
			{wide.text, []byte(single.text)},
			{unboundedBelow.numericRange(t), nil},
		},
	})
	var id postgres.NumericRange
	var amounts sqlext.ColumnValue[postgres.NumericRange]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.NumericRange) error { id = v; return nil }),
		sqlext.BindNullableColumn(numericRangeColumn, func(v sqlext.ColumnValue[postgres.NumericRange]) error { amounts = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bounded.numericRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(postgres.NumericRange{}), amounts, "the empty range is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, wide.numericRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(single.numericRange(t)), amounts)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, unboundedBelow.numericRange(t), id)
	assert.True(t, amounts.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowNumrangeErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"omitted upper in ] bytes":     []byte("[1.5,]"),
		"Infinity bounds bytes":        []byte(infiniteNumericRangeText),
		"NaN bound bytes":              []byte("[1,NaN)"),
		"equal values, both exclusive": []byte("(1.0,1.00)"),
		"lower above upper":            []byte("[2,1]"),
		"no row text":                  "",
		"float64 row value":            float64(1.5),
		"int64 cell":                   int64(7),
		"tsrange text":                 []byte(`["2024-01-01 00:00:00","2024-02-01 00:00:00")`),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{numericRangeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(numericRangeColumn, func(sqlext.ColumnValue[postgres.NumericRange]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "amounts"`)
			assert.Zero(t, calls)
		})
	}
}
