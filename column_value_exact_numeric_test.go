package sqlext_test

import (
	"database/sql/driver"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const amountColumn = "amount"

func TestColumnValueNumericScanAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want string
	}{
		{"exact", mustParseNumeric(t, "-12.340"), "-12.340"},
		{"exact zero Numeric", sqlext.Numeric{}, "0"},
		{"text string", highPrecisionText, highPrecisionText},
		{"text bytes", []byte(highPrecisionText), highPrecisionText},
		{"negative bytes", []byte("-98765432109876543210.0001"), "-98765432109876543210.0001"},
		{"scale with trailing zeros", []byte("2.5000"), "2.5000"},
		{"zero with scale", []byte(zeroScale4Text), zeroScale4Text},
		{"negative zero", "-0", "-0"},
		{"leading zeros", "007", "007"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustParseNumeric(t, "99"))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull(), "zero in any scale is a value, not NULL")
			assert.Equal(t, tt.want, value.Value().String())
			assert.Equal(t, tt.want, value.DriverValue())
		})
	}
}

// Only decimal text is parsed: integer and float sources, and every other
// driver type, are rejected instead of converted, which keeps approximation
// and implicit conversion out of Numeric. Every rejection clears the earlier
// value and no error quotes the rejected text.
func TestColumnValueNumericScanRejects(t *testing.T) {
	n := mustParseNumeric(t, "1")
	tests := []struct {
		name string
		src  any
		text string
	}{
		{"empty string", "", ""},
		{"empty bytes", []byte{}, ""},
		{"typed nil bytes", []byte(nil), ""},
		{"exponent", "2.5E3", "2.5E3"},
		{"plus sign", []byte("+42.5"), "+42.5"},
		{"whitespace", []byte(" 42.5"), " 42.5"},
		{"missing integer part", ".5", ""},
		{"NaN bytes", []byte(nanText), nanText},
		{"Infinity bytes", []byte(infinityText), infinityText},
		{"negative infinity string", "-" + infinityText, infinityText},
		{"secret text", []byte("secret-12.5"), "secret"},
		{"integer", int64(42), ""},
		{"int64 zero", int64(0), ""},
		{"float64 whole", float64(42), ""},
		{"float64 fraction", 0.1, ""},
		{"float64 NaN", math.NaN(), ""},
		{"uint64", uint64(42), ""},
		{"bool", true, ""},
		{"time", time.Unix(0, 0), ""},
		{"raw message", json.RawMessage("42"), ""},
		{"pointer to Numeric", &n, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustParseNumeric(t, "99.5"))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[sqlext.Numeric]{}, value, "a failed scan clears the earlier value")
			if tt.text != "" {
				assert.NotContains(t, err.Error(), tt.text, "errors must not quote the value")
			}
		})
	}
}

func TestColumnValueNumericNullAndZero(t *testing.T) {
	value := sqlext.NewColumnValue(mustParseNumeric(t, "12.5"))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[sqlext.Numeric]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, sqlext.Numeric{}, value.Value(), "Value of NULL is the zero Numeric; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())

	zero := sqlext.NewColumnValue(sqlext.Numeric{})
	assert.False(t, zero.IsNull())
	assert.NotEqual(t, sqlext.ColumnValue[sqlext.Numeric]{}, zero)
	assert.Equal(t, "0", zero.DriverValue(), "the zero Numeric is sent as 0, not NULL")
}

// The Numeric keeps its own copy of the text: changing the driver's buffer
// after Scan does not change the scanned value or its DriverValue.
func TestColumnValueNumericCopiesBytes(t *testing.T) {
	src := []byte("123.4500")
	var value sqlext.ColumnValue[sqlext.Numeric]
	require.NoError(t, value.Scan(src))
	n, arg := value.Value(), value.DriverValue()
	copy(src, "999.9999")
	assert.Equal(t, "123.4500", n.String())
	assert.Equal(t, "123.4500", value.Value().String())
	assert.Equal(t, "123.4500", arg)
}

// The fixture reuses one buffer per column for every row, as drivers may, so
// a Numeric kept from the first row must not see the second row's bytes.
func TestTypedRowExactNumericColumns(t *testing.T) {
	rows := openScanRows(t, &scanFixture{
		columns: []string{idColumn, amountColumn},
		values: [][]driver.Value{
			{[]byte("1.50"), []byte(highPrecisionText)},
			{[]byte("2.25"), []byte(zeroScale4Text)},
			{"-3", nil},
		},
	})
	var ids []sqlext.Numeric
	var amounts []sqlext.ColumnValue[sqlext.Numeric]
	scanner, err := sqlext.NewRowScanner(rows, sqlext.DefineColumnBinders(
		sqlext.BindColumn(idColumn, func(v sqlext.Numeric) error { ids = append(ids, v); return nil }),
		sqlext.BindNullableColumn(amountColumn, func(v sqlext.ColumnValue[sqlext.Numeric]) error {
			amounts = append(amounts, v)
			return nil
		}),
	))
	require.NoError(t, err)
	for rows.Next() {
		require.NoError(t, scanner.Scan())
	}
	require.NoError(t, rows.Err())

	assert.Equal(t, []sqlext.Numeric{mustParseNumeric(t, "1.50"), mustParseNumeric(t, "2.25"), mustParseNumeric(t, "-3")}, ids)
	assert.Equal(t, []sqlext.ColumnValue[sqlext.Numeric]{
		sqlext.NewColumnValue(mustParseNumeric(t, highPrecisionText)),
		sqlext.NewColumnValue(mustParseNumeric(t, zeroScale4Text)),
		{},
	}, amounts, "earlier rows keep their text, zero is a value and NULL is observed")
}

func TestTypedRowExactNumericErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"float64":  float64(1.5),
		"int64":    int64(7),
		"exponent": []byte("1e3"),
		"NaN":      []byte(nanText),
	} {
		t.Run(name, func(t *testing.T) {
			rows := openScanRows(t, &scanFixture{columns: []string{amountColumn}, values: [][]driver.Value{{src}}})
			calls := 0
			scanner, err := sqlext.NewRowScanner(rows, sqlext.DefineColumnBinders(
				sqlext.BindNullableColumn(amountColumn, func(sqlext.ColumnValue[sqlext.Numeric]) error { calls++; return nil })))
			require.NoError(t, err)
			require.True(t, rows.Next())
			err = scanner.Scan()
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "amount"`)
			assert.Zero(t, calls)
		})
	}
}

// Numeric text is parsed only for Numeric: the other ColumnType members keep
// their own rules for the same driver values.
func TestNumericTextDoesNotBroadenOtherTypes(t *testing.T) {
	var f sqlext.ColumnValue[float64]
	require.ErrorIs(t, f.Scan([]byte("1.5")), sqlext.ErrColumnType)
	var i sqlext.ColumnValue[int64]
	require.ErrorIs(t, i.Scan([]byte("15")), sqlext.ErrColumnType)
	var u sqlext.ColumnValue[uint64]
	require.ErrorIs(t, u.Scan([]byte("1.5")), sqlext.ErrColumnType)
	var s sqlext.ColumnValue[string]
	require.ErrorIs(t, s.Scan(mustParseNumeric(t, "1.5")), sqlext.ErrColumnType)
	var b sqlext.ColumnValue[[]byte]
	require.ErrorIs(t, b.Scan(mustParseNumeric(t, "1.5")), sqlext.ErrColumnType)
}
