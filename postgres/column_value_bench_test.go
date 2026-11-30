package postgres_test

import (
	"database/sql/driver"
	"math"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
)

// The scan benchmarks box the driver value once, outside the loop: drivers hand
// database/sql values that are already boxed, so the allocations reported are
// the ones Scan itself makes. Results go to package-level sinks so the compiler
// cannot drop the work, and b.Loop keeps the calls in the loop alive. The
// benchmarks for the other column types are in package sqlext.
var (
	benchDriverSink      driver.Value
	benchInt8RangeSink   postgres.Int8Range
	benchBigIntArraySink postgres.BigIntArray
)

// The range and array benchmarks scan the text lib/pq returns for int8range
// and bigint[] columns, and encode the same values, so they measure the
// dispatch to package postgres together with its parsing and formatting.
const (
	benchInt8RangeText   = "[-9223372036854775808,9223372036854775807)"
	benchBigIntArrayText = "{1,-2,NULL,9223372036854775807}"
)

func BenchmarkColumnValueScanInt8Range(b *testing.B) {
	var src any = []byte(benchInt8RangeText)
	var value sqlext.ColumnValue[postgres.Int8Range]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchInt8RangeSink = value.Value()
}

func BenchmarkColumnValueScanBigIntArray(b *testing.B) {
	var src any = []byte(benchBigIntArrayText)
	var value sqlext.ColumnValue[postgres.BigIntArray]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchBigIntArraySink = value.Value()
}

func BenchmarkColumnValueDriverValueInt8Range(b *testing.B) {
	r, err := postgres.NewInt8Range(elem(int64(math.MinInt64)), elem(int64(math.MaxInt64)))
	if err != nil {
		b.Fatal(err)
	}
	value := sqlext.NewColumnValue(r)
	b.ReportAllocs()
	for b.Loop() {
		benchDriverSink = value.DriverValue()
	}
}

func BenchmarkColumnValueDriverValueBigIntArray(b *testing.B) {
	value := sqlext.NewColumnValue(postgres.NewBigIntArrayWithNulls([]*int64{
		elem(int64(1)), elem(int64(-2)), nil, elem(int64(math.MaxInt64)),
	}))
	b.ReportAllocs()
	for b.Loop() {
		benchDriverSink = value.DriverValue()
	}
}
