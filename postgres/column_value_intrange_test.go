package postgres_test

import (
	"database/sql/driver"
	"strconv"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	intRangeColumn = "seats"
	// intRangeLeak appears only in rejected text, so an error that quoted its
	// input would contain it.
	intRangeLeak = "7319"
	// The empty range in other letter cases, and both bounds omitted with
	// inclusive brackets: PostgreSQL accepts these but never prints them.
	intRangeUpperEmptyText = "EMPTY"
	intRangeTitleEmptyText = "Empty"
	intRangeInclusiveText  = "[,]"
)

func TestColumnValueIntRangeScanAccepts(t *testing.T) {
	runIntRangeKinds(t, testColumnValueIntRangeScanAccepts, testColumnValueIntRangeScanAccepts)
}

func testColumnValueIntRangeScanAccepts[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	for _, p := range k.probes {
		want := k.probeRange(t, p)
		for name, src := range map[string]any{"from range": want, "from string": p.text, "from []byte": []byte(p.text)} {
			t.Run(p.name+" "+name, func(t *testing.T) {
				value := sqlext.NewColumnValue(k.mustRange(t, nil, nil))
				require.NoError(t, value.Scan(src))
				assert.False(t, value.IsNull())
				assert.Equal(t, sqlext.NewColumnValue(want), value)

				var direct R
				require.NoError(t, k.scan(&direct, src))
				assert.Equal(t, want, direct)
			})
		}
	}
}

// intRangeRejectedText is text PostgreSQL accepts as input, or never accepts,
// but never prints for either integer range type. Every entry contains
// intRangeLeak.
func intRangeRejectedText() map[string]string {
	const n = intRangeLeak
	return map[string]string{
		"inclusive upper integer":             "[" + n + ",7320]",
		"exclusive lower integer":             "(" + n + ",7320)",
		"exclusive lower and inclusive upper": "(" + n + ",7320]",
		"inclusive omitted upper":             "[" + n + ",]",
		"inclusive omitted lower":             "[," + n + ")",
		"inclusive omitted upper, no lower":   "(," + n + "]",
		"equal integers":                      "[" + n + "," + n + ")",
		"reversed integers":                   "[7320," + n + ")",
		"plus-signed integer":                 "[+" + n + ",7320)",
		"leading zero":                        "[0" + n + ",7320)",
		"negative zero integer":               "[-0," + n + ")",
		"double minus":                        "[--" + n + ",7320)",
		"quoted bound":                        `["` + n + `",7320)`,
		"quoted upper bound":                  "[1,\"" + n + "\")",
		"space before the upper integer":      "[" + n + ", 7320)",
		"space inside the bracket":            "[ " + n + ",7320)",
		"space before the bracket":            " [" + n + ",7320)",
		"space after the parenthesis":         "[" + n + ",7320) ",
		"one integer, no comma":               "[" + n + ")",
		"three integers":                      "[" + n + ",7320,7321)",
		"no closing parenthesis":              "[" + n + ",7320",
		"no opening bracket":                  n + ",7320)",
		"fraction":                            "[" + n + ".5,7320)",
		"integer with exponent":               "[" + n + "e0,7320)",
		"hexadecimal":                         "[0x" + n + ",7320)",
		"underscore":                          "[7_" + n + ",7320)",
		"infinity upper":                      "[" + n + ",infinity)",
		"minus infinity lower":                "[-infinity," + n + ")",
		"multirange":                          "{[" + n + ",7320)}",
		"date range":                          "[" + n + "-01-01," + n + "-02-01)",
		"bare integer":                        n,
	}
}

// Only a nil source is SQL NULL. Text PostgreSQL accepts as input but never
// prints is rejected, not canonicalized. Every rejected source clears the
// earlier value, and no error quotes the rejected text.
func TestColumnValueIntRangeScanRejects(t *testing.T) {
	runIntRangeKinds(t, testColumnValueIntRangeScanRejects, testColumnValueIntRangeScanRejects)
}

func testColumnValueIntRangeScanRejects[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	// PostgreSQL cannot canonicalize these: the bound after the maximum is
	// out of range.
	maximum := strconv.FormatInt(int64(k.maximum), 10)
	sources := map[string]any{
		"empty in upper case":         intRangeUpperEmptyText,
		"empty in title case":         intRangeTitleEmptyText,
		"zero-length string":          "",
		"zero-length bytes":           []byte{},
		"nil byte slice":              []byte(nil),
		"lone closing parenthesis":    ")",
		"parentheses only":            "()",
		"inclusive brackets, no ends": intRangeInclusiveText,
		"inclusive maximum upper":     "[" + intRangeLeak + "," + maximum + "]",
		"exclusive maximum lower":     "(" + maximum + ",)",
		"empty array text":            emptyArrayText,
		"int64 bound value":           int64(7319),
		"int32 source":                int32(7319),
		"bool value":                  true,
		"time.Time value":             time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC),
		"daterange source":            mustDateRange(t, nil, nil),
		"tsrange source":              mustTimestampRange(t, nil, nil),
	}
	for name, text := range intRangeRejectedText() {
		sources[name] = text
		sources[name+" as []byte"] = []byte(text)
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			value := sqlext.NewColumnValue(k.mustRange(t, nil, nil))
			err := value.Scan(src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[R]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), intRangeLeak, "errors must not quote the value")

			direct := k.mustRange(t, nil, nil)
			require.ErrorIs(t, k.scan(&direct, src), sqlext.ErrColumnType)
			assert.Equal(t, k.mustRange(t, nil, nil), direct, "a failed scan leaves the destination unchanged")
		})
	}
}

// Bounds outside int32 are rejected by Int4Range, and bounds outside int64 by
// both types; strconv's range errors are not wrapped because they quote the
// input.
func TestColumnValueIntRangeScanRejectsOutOfRangeBounds(t *testing.T) {
	for name, text := range map[string]string{
		"int4 upper above the maximum": "[7319,2147483648)",
		"int4 lower below the minimum": "[-2147483649,7319)",
		"int4 maximum + 1 unbounded":   "[2147483648,)",
		"int4 minimum - 1 unbounded":   "(,-2147483649)",
	} {
		t.Run(name, func(t *testing.T) {
			var value sqlext.ColumnValue[postgres.Int4Range]
			err := value.Scan([]byte(text))
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
			assert.NotContains(t, err.Error(), "2147483", "errors must not quote the value")

			var wide sqlext.ColumnValue[postgres.Int8Range]
			require.NoError(t, wide.Scan([]byte(text)), "int8range holds the int4 overflow")
		})
	}
	for name, text := range map[string]string{
		"int8 upper above the maximum": "[7319,9223372036854775808)",
		"int8 lower below the minimum": "[-9223372036854775809,7319)",
		"int8 maximum + 1 unbounded":   "[9223372036854775808,)",
		"far beyond int8":              "[7319,99999999999999999999999)",
	} {
		t.Run(name, func(t *testing.T) {
			for _, value := range []interface{ Scan(any) error }{
				new(sqlext.ColumnValue[postgres.Int4Range]), new(sqlext.ColumnValue[postgres.Int8Range]),
			} {
				err := value.Scan(text)
				require.ErrorIs(t, err, sqlext.ErrColumnType)
				assert.NotContains(t, err.Error(), "922337", "errors must not quote the value")
			}
		})
	}
}

// int4range prints its bounds as int8range does, so Int8Range reads
// int4range text as the same range.
func TestColumnValueInt8RangeReadsInt4RangeText(t *testing.T) {
	for _, p := range int4RangeKind.probes {
		t.Run(p.name, func(t *testing.T) {
			var want postgres.Int8Range
			if !p.empty {
				var lower, upper *int64
				if p.lower != nil {
					lower = elem(int64(*p.lower))
				}
				if p.upper != nil {
					upper = elem(int64(*p.upper))
				}
				want = int8RangeKind.mustRange(t, lower, upper)
			}
			var value sqlext.ColumnValue[postgres.Int8Range]
			require.NoError(t, value.Scan([]byte(p.text)))
			assert.Equal(t, sqlext.NewColumnValue(want), value)
		})
	}
}

// The integer range types, the integer types and string are distinct members
// of ColumnType: none accepts a source of another.
func TestColumnValueOtherTypesRejectIntRange(t *testing.T) {
	r4 := int4RangeKind.mustRange(t, elem[int32](1), nil)
	r8 := int8RangeKind.mustRange(t, elem[int64](1), nil)
	var narrow sqlext.ColumnValue[postgres.Int4Range]
	require.ErrorIs(t, narrow.Scan(r8), sqlext.ErrColumnType)
	assert.True(t, narrow.IsNull())
	var wide sqlext.ColumnValue[postgres.Int8Range]
	require.ErrorIs(t, wide.Scan(r4), sqlext.ErrColumnType)
	assert.True(t, wide.IsNull())
	var period sqlext.ColumnValue[postgres.DateRange]
	require.ErrorIs(t, period.Scan(r4), sqlext.ErrColumnType)
	var text sqlext.ColumnValue[string]
	require.ErrorIs(t, text.Scan(r8), sqlext.ErrColumnType)
	var n sqlext.ColumnValue[int64]
	require.ErrorIs(t, n.Scan(r8), sqlext.ErrColumnType)
	var m sqlext.ColumnValue[int32]
	require.ErrorIs(t, m.Scan(r4), sqlext.ErrColumnType)
}

// SQL NULL and the empty range are different values: NULL is the zero
// ColumnValue and sends nil, while the empty range is a present value and
// sends "empty".
func TestColumnValueIntRangeNullIsNotEmpty(t *testing.T) {
	runIntRangeKinds(t, testColumnValueIntRangeNullIsNotEmpty, testColumnValueIntRangeNullIsNotEmpty)
}

func testColumnValueIntRangeNullIsNotEmpty[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	value := sqlext.NewColumnValue(k.mustRange(t, nil, nil))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[R]{}, value, "SQL NULL clears the earlier value")
	assert.Nil(t, value.DriverValue())

	var zero R
	emptyText := sqlext.NewColumnValue(zero).DriverValue()
	assert.Equal(t, k.probe(intRangeProbeEmpty).text, emptyText)
	var empty sqlext.ColumnValue[R]
	require.NoError(t, empty.Scan(emptyText))
	assert.False(t, empty.IsNull())
	assert.True(t, empty.Value().IsEmpty())
	assert.Equal(t, sqlext.NewColumnValue(zero), empty)
	assert.NotEqual(t, value, empty)
}

// DriverValue returns the text PostgreSQL prints, the same as the Format
// function, and Scan reads it back to the same range.
func TestColumnValueIntRangeDriverValueRoundTrip(t *testing.T) {
	runIntRangeKinds(t, testColumnValueIntRangeDriverValueRoundTrip, testColumnValueIntRangeDriverValueRoundTrip)
}

func testColumnValueIntRangeDriverValueRoundTrip[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	for _, p := range k.probes {
		t.Run(p.name, func(t *testing.T) {
			r := k.probeRange(t, p)
			value := sqlext.NewColumnValue(r)
			text := value.DriverValue()
			assert.Equal(t, p.text, text)
			assert.Equal(t, p.text, k.format(r))
			var scanned sqlext.ColumnValue[R]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for an integer range column, text in a
// []byte, or nil for NULL; the text of a ::text projection in a string; and
// an exact range.
func TestTypedRowIntRangeColumns(t *testing.T) {
	runIntRangeKinds(t, testTypedRowIntRangeColumns, testTypedRowIntRangeColumns)
}

func testTypedRowIntRangeColumns[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	bounded := k.probe(intRangeProbeBounded)
	maximum := k.probe(intRangeProbeMaximum)
	exact := k.mustRange(t, nil, elem[B](10))
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, intRangeColumn},
		Values: [][]driver.Value{
			{[]byte(bounded.text), []byte(k.probe(intRangeProbeEmpty).text)},
			{maximum.text, []byte(unboundedRangeText)},
			{exact, nil},
		},
	})
	var id R
	var seats sqlext.ColumnValue[R]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v R) error { id = v; return nil }),
		sqlext.BindNullableColumn(intRangeColumn, func(v sqlext.ColumnValue[R]) error { seats = v; return nil }),
	}
	var empty R

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, k.probeRange(t, bounded), id)
	assert.Equal(t, sqlext.NewColumnValue(empty), seats, "the empty range is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, k.probeRange(t, maximum), id)
	assert.Equal(t, sqlext.NewColumnValue(k.mustRange(t, nil, nil)), seats)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, exact, id)
	assert.True(t, seats.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowIntRangeErrorSkipsSetter(t *testing.T) {
	runIntRangeKinds(t, testTypedRowIntRangeErrorSkipsSetter, testTypedRowIntRangeErrorSkipsSetter)
}

func testTypedRowIntRangeErrorSkipsSetter[B int32 | int64, R intRange[B]](t *testing.T, _ intRangeKind[B, R]) {
	for name, src := range map[string]driver.Value{
		"inclusive upper bytes": []byte("[1,9]"),
		"exclusive lower bytes": []byte("(0,10)"),
		"zero-length text":      "",
		"int64 seven":           int64(7),
		"upper beyond int8":     []byte("[1,9223372036854775808)"),
		"daterange bytes":       []byte("[2024-01-01,2024-02-01)"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{intRangeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(intRangeColumn, func(sqlext.ColumnValue[R]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "seats"`)
			assert.Zero(t, calls)
		})
	}
}
