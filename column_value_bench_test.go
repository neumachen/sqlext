package sqlext_test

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
// cannot drop the work, and b.Loop keeps the calls in the loop alive.
var (
	benchInt64Sink   int64
	benchInt16Sink   int16
	benchUint64Sink  uint64
	benchFloat32Sink float32
	benchBytesSink   []byte
	benchDriverSink  driver.Value

	benchInt8RangeSink   postgres.Int8Range
	benchBigIntArraySink postgres.BigIntArray
)

func BenchmarkColumnValueScanInt64(b *testing.B) {
	var src any = int64(1) << 40
	var value sqlext.ColumnValue[int64]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchInt64Sink = value.Value()
}

// BenchmarkColumnValueScanBytes measures the []byte path, which copies the
// driver's bytes on every scan.
func BenchmarkColumnValueScanBytes(b *testing.B) {
	var src any = []byte("0123456789abcdef0123456789abcdef")
	var value sqlext.ColumnValue[[]byte]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchBytesSink = value.Value()
}

func BenchmarkColumnValueScanInt64ToInt16(b *testing.B) {
	var src any = int64(math.MinInt16)
	var value sqlext.ColumnValue[int16]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchInt16Sink = value.Value()
}

func BenchmarkColumnValueScanFloat64ToFloat32(b *testing.B) {
	var src any = 0.1
	var value sqlext.ColumnValue[float32]
	b.ReportAllocs()
	for b.Loop() {
		if err := value.Scan(src); err != nil {
			b.Fatal(err)
		}
	}
	benchFloat32Sink = value.Value()
}

// BenchmarkColumnValueScanDecimalToUint64 parses the longest valid input,
// math.MaxUint64, as lib/pq returns numeric ([]byte) and as a string.
func BenchmarkColumnValueScanDecimalToUint64(b *testing.B) {
	for _, bench := range []struct {
		name string
		src  any
	}{
		{"bytes", []byte("18446744073709551615")},
		{"text", "18446744073709551615"},
	} {
		b.Run(bench.name, func(b *testing.B) {
			var value sqlext.ColumnValue[uint64]
			b.ReportAllocs()
			for b.Loop() {
				if err := value.Scan(bench.src); err != nil {
					b.Fatal(err)
				}
			}
			benchUint64Sink = value.Value()
		})
	}
}

// BenchmarkColumnValueDriverValueUint64 keeps every result in a package-level
// driver.Value, as a query argument escapes into database/sql, so the string
// and its boxing are counted.
func BenchmarkColumnValueDriverValueUint64(b *testing.B) {
	for _, bench := range []struct {
		name  string
		value uint64
	}{
		{"max", math.MaxUint64},
		{"one digit", 7},
	} {
		b.Run(bench.name, func(b *testing.B) {
			value := sqlext.NewColumnValue(bench.value)
			b.ReportAllocs()
			for b.Loop() {
				benchDriverSink = value.DriverValue()
			}
		})
	}
}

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
