package sqlext_test

import (
	"database/sql/driver"
	"math"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const smallColumn = "small"

// numericRecord binds every column with a numeric type that drivers do not
// return, from the driver values lib/pq produces for them: int64 for smallint
// and integer, float64 for real and text in a []byte for numeric.
type numericRecord struct {
	Small  int16
	Port   uint16
	Count  uint32
	ID     uint64
	Ratio  float32
	Signed sqlext.ColumnValue[int32]
}

func (r *numericRecord) bindings() sqlext.ColumnBinders {
	return sqlext.DefineColumnBinders(
		sqlext.BindColumn(smallColumn, func(v int16) error { r.Small = v; return nil }),
		sqlext.BindColumn("port", func(v uint16) error { r.Port = v; return nil }),
		sqlext.BindColumn("count", func(v uint32) error { r.Count = v; return nil }),
		sqlext.BindColumn("id", func(v uint64) error { r.ID = v; return nil }),
		sqlext.BindColumn("ratio", func(v float32) error { r.Ratio = v; return nil }),
		sqlext.BindNullableColumn("signed", func(v sqlext.ColumnValue[int32]) error { r.Signed = v; return nil }),
	)
}

func TestTypedRowNumericColumns(t *testing.T) {
	fixture := &scanFixture{
		columns: []string{smallColumn, "port", "count", "id", "ratio", "signed"},
		values: [][]driver.Value{
			{int64(math.MinInt16), int64(math.MaxUint16), int64(math.MaxUint32), []byte("18446744073709551615"), 0.1, int64(math.MinInt32)},
			{int64(0), int64(0), int64(0), []byte("0"), float64(0), int64(0)},
			{nil, nil, nil, nil, nil, nil},
		},
	}
	rows := openScanRows(t, fixture)
	var record numericRecord
	scanner, err := sqlext.NewRowScanner(rows, record.bindings())
	require.NoError(t, err)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, numericRecord{
		Small:  math.MinInt16,
		Port:   math.MaxUint16,
		Count:  math.MaxUint32,
		ID:     math.MaxUint64,
		Ratio:  float32(0.1),
		Signed: sqlext.NewColumnValue(int32(math.MinInt32)),
	}, record)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, numericRecord{Signed: sqlext.NewColumnValue(int32(0))}, record, "zeros are valid values")

	record = numericRecord{Small: 1, Port: 2, Count: 3, ID: 4, Ratio: 5, Signed: sqlext.NewColumnValue(int32(6))}
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, numericRecord{Small: 1, Port: 2, Count: 3, ID: 4, Ratio: 5}, record,
		"NULL leaves ordinary destinations unchanged and is observed by the nullable binding")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowNumericRangeErrorSkipsSetter(t *testing.T) {
	tests := []struct {
		name    string
		src     driver.Value
		binding func(calls *int) sqlext.ColumnScanner
	}{
		{"int16 overflow", int64(math.MaxInt16 + 1), func(calls *int) sqlext.ColumnScanner {
			return sqlext.BindColumn("v", func(int16) error { *calls++; return nil })
		}},
		{"uint16 negative", int64(-1), func(calls *int) sqlext.ColumnScanner {
			return sqlext.BindColumn("v", func(uint16) error { *calls++; return nil })
		}},
		{"uint64 overflow text", []byte("18446744073709551616"), func(calls *int) sqlext.ColumnScanner {
			return sqlext.BindColumn("v", func(uint64) error { *calls++; return nil })
		}},
		{"uint64 fraction text", []byte("1.5"), func(calls *int) sqlext.ColumnScanner {
			return sqlext.BindColumn("v", func(uint64) error { *calls++; return nil })
		}},
		{"float32 overflow", math.MaxFloat64, func(calls *int) sqlext.ColumnScanner {
			return sqlext.BindNullableColumn("v", func(sqlext.ColumnValue[float32]) error { *calls++; return nil })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := openScanRows(t, &scanFixture{columns: []string{"v"}, values: [][]driver.Value{{tt.src}}})
			calls := 0
			scanner, err := sqlext.NewRowScanner(rows, sqlext.DefineColumnBinders(tt.binding(&calls)))
			require.NoError(t, err)
			require.True(t, rows.Next())
			err = scanner.Scan()
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "v"`)
			assert.Zero(t, calls)
		})
	}
}

func TestTypedColumnNumericLegacyMappedRow(t *testing.T) {
	var id uint64
	var small int8
	columns := sqlext.DefineColumnBinders(
		sqlext.BindColumn(idColumn, func(v uint64) error { id = v; return nil }),
		sqlext.BindColumn(smallColumn, func(v int8) error { small = v; return nil }),
	)
	row := sqlext.MappedRow{idColumn: []byte("18446744073709551615"), smallColumn: int64(math.MinInt8)}
	for _, column := range columns {
		require.NoError(t, column.BindColumn(row), "bind column %q", column.Column())
	}
	assert.Equal(t, uint64(math.MaxUint64), id)
	assert.Equal(t, int8(math.MinInt8), small)
}
