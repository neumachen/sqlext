package sqlext

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const maxUint64Text = "18446744073709551615"

func TestColumnValueNumericExactSources(t *testing.T) {
	assertColumnValue(t, int8(math.MinInt8))
	assertColumnValue(t, int16(math.MaxInt16))
	assertColumnValue(t, int32(math.MinInt32))
	assertColumnValue(t, uint8(math.MaxUint8))
	assertColumnValue(t, uint16(math.MaxUint16))
	assertColumnValue(t, uint32(math.MaxUint32))
	assertColumnValue(t, uint64(math.MaxUint64))
	assertColumnValue(t, float32(1.5))
}

func TestColumnValueNumericZeroValuesAreValid(t *testing.T) {
	assertNumericNullAndZero(t, int8(1), int64(0))
	assertNumericNullAndZero(t, int16(1), int64(0))
	assertNumericNullAndZero(t, int32(1), int64(0))
	assertNumericNullAndZero(t, uint8(1), int64(0))
	assertNumericNullAndZero(t, uint16(1), int64(0))
	assertNumericNullAndZero(t, uint32(1), int64(0))
	assertNumericNullAndZero(t, uint64(1), int64(0))
	assertNumericNullAndZero(t, uint64(1), "0")
	assertNumericNullAndZero(t, uint64(1), []byte("0"))
	assertNumericNullAndZero(t, float32(1), float64(0))
}

// assertNumericNullAndZero checks that NULL clears an earlier value and that a
// driver zero is valid data, not NULL.
func assertNumericNullAndZero[T ColumnType](t *testing.T, earlier T, zero any) {
	t.Helper()
	value := NewColumnValue(earlier)
	require.NoError(t, value.Scan(nil))
	assert.Equal(t, ColumnValue[T]{}, value, "%T: NULL must clear the earlier value", earlier)
	assert.True(t, value.IsNull())

	value = NewColumnValue(earlier)
	require.NoError(t, value.Scan(zero), "%T from %T", earlier, zero)
	assert.False(t, value.IsNull(), "%T from %T zero must not be NULL", earlier, zero)
	assert.Zero(t, value.Value())
}

func TestColumnValueNarrowIntegerBounds(t *testing.T) {
	t.Run("int8", func(t *testing.T) { assertIntegerRange[int8](t, math.MinInt8, math.MaxInt8) })
	t.Run("int16", func(t *testing.T) { assertIntegerRange[int16](t, math.MinInt16, math.MaxInt16) })
	t.Run("int32", func(t *testing.T) { assertIntegerRange[int32](t, math.MinInt32, math.MaxInt32) })
	t.Run("uint8", func(t *testing.T) { assertIntegerRange[uint8](t, 0, math.MaxUint8) })
	t.Run("uint16", func(t *testing.T) { assertIntegerRange[uint16](t, 0, math.MaxUint16) })
	t.Run("uint32", func(t *testing.T) { assertIntegerRange[uint32](t, 0, math.MaxUint32) })
}

func assertIntegerRange[T int8 | int16 | int32 | uint8 | uint16 | uint32](t *testing.T, minValue, maxValue int64) {
	t.Helper()
	for _, n := range []int64{minValue, minValue + 1, 0, 1, maxValue - 1, maxValue} {
		var value ColumnValue[T]
		require.NoError(t, value.Scan(n), "scan int64 %d", n)
		assert.False(t, value.IsNull())
		assert.Equal(t, T(n), value.Value(), "scan int64 %d", n)
		assert.Equal(t, n, value.DriverValue(), "DriverValue widens %d back to int64", n)
	}
	for _, n := range []int64{minValue - 1, maxValue + 1, -1 << 32, 1 << 32, math.MinInt64, math.MaxInt64} {
		value := NewColumnValue(T(1))
		err := value.Scan(n)
		require.ErrorIs(t, err, ErrColumnType, "scan int64 %d", n)
		assert.Contains(t, err.Error(), "out of range")
		assert.NotContains(t, err.Error(), fmt.Sprint(n), "errors must not quote the value")
		assert.Equal(t, ColumnValue[T]{}, value, "a rejected value clears the earlier one")
	}
}

func TestColumnValueNarrowIntegersRejectOtherTypes(t *testing.T) {
	for _, src := range []any{int(1), int32(1), int8(1), uint64(1), uint16(1), float64(1), "1", []byte("1"), []byte(nil), true} {
		t.Run(fmt.Sprintf("%T", src), func(t *testing.T) {
			value := NewColumnValue(int16(7))
			err := value.Scan(src)
			require.ErrorIs(t, err, ErrColumnType)
			assert.Equal(t, ColumnValue[int16]{}, value)
		})
	}
	for _, src := range []any{[]byte{1}, int8(1), uint16(1)} {
		t.Run(fmt.Sprintf("uint8 from %T", src), func(t *testing.T) {
			var value ColumnValue[uint8]
			require.ErrorIs(t, value.Scan(src), ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}

func TestColumnValueUint64Accepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want uint64
	}{
		{"int64 zero", int64(0), 0},
		{"int64 max", int64(math.MaxInt64), math.MaxInt64},
		{"uint64 max", uint64(math.MaxUint64), math.MaxUint64},
		{"text max", maxUint64Text, math.MaxUint64},
		{"bytes max", []byte(maxUint64Text), math.MaxUint64},
		{"text above int64", "9223372036854775808", 1 << 63},
		{"bytes above int64", []byte("9223372036854775808"), 1 << 63},
		{"text zero", "0", 0},
		{"bytes one", []byte("1"), 1},
		{"leading zeros", "007", 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := NewColumnValue(uint64(42))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, tt.want, value.Value())
		})
	}
}

func TestColumnValueUint64Rejects(t *testing.T) {
	texts := []string{
		"", "-1", "-0", "+1", "1.0", "1.5", "0.5", "1e3", "1E3", " 1", "1 ", "\t1", "0x10", "0b1", "0o7", "1_000",
		"abc", "NaN", "Inf", "١", "18446744073709551616", "99999999999999999999999",
	}
	for _, text := range texts {
		for _, src := range []any{text, []byte(text)} {
			t.Run(fmt.Sprintf("%T %q", src, text), func(t *testing.T) {
				value := NewColumnValue(uint64(42))
				err := value.Scan(src)
				require.ErrorIs(t, err, ErrColumnType)
				assert.Equal(t, ColumnValue[uint64]{}, value)
				// Shorter texts such as "-1" occur in the message itself ("base-10").
				if len(text) >= 3 {
					assert.NotContains(t, err.Error(), text, "errors must not quote the value")
				}
			})
		}
	}
	for _, src := range []any{int64(-1), int64(math.MinInt64), []byte(nil), float64(1), float32(1), int(1), uint32(1), true} {
		t.Run(fmt.Sprintf("%T %v", src, src), func(t *testing.T) {
			value := NewColumnValue(uint64(42))
			require.ErrorIs(t, value.Scan(src), ErrColumnType)
			assert.Equal(t, ColumnValue[uint64]{}, value)
		})
	}
}

func TestColumnValueUint64OverflowIsRangeError(t *testing.T) {
	var value ColumnValue[uint64]
	err := value.Scan([]byte("18446744073709551616"))
	require.ErrorIs(t, err, ErrColumnType)
	assert.Contains(t, err.Error(), "out of range")
}

func TestColumnValueFloat32Accepts(t *testing.T) {
	const (
		maxFloat32 = float64(math.MaxFloat32)
		// The float32 spacing at MaxFloat32 is 2^104; values less than half of
		// it above MaxFloat32 round down to MaxFloat32.
		belowOverflow = maxFloat32 + 0x1p102
	)
	tests := []struct {
		name string
		src  float64
		want float32
	}{
		{"exact", 1.5, 1.5},
		{"rounds to nearest", 0.1, float32(0.1)},
		{"tie rounds to even", 1<<24 + 1, 1 << 24},
		{"max", maxFloat32, math.MaxFloat32},
		{"lowest", -maxFloat32, -math.MaxFloat32},
		{"rounds down to max", belowOverflow, math.MaxFloat32},
		{"rounds up to lowest", -belowOverflow, -math.MaxFloat32},
		{"smallest subnormal", math.SmallestNonzeroFloat32, math.SmallestNonzeroFloat32},
		{"subnormal", 1e-40, float32(1e-40)},
		{"underflow to zero", 1e-50, 0},
		{"float64 subnormal to zero", math.SmallestNonzeroFloat64, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := NewColumnValue(float32(42))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, tt.want, value.Value()) //nolint:testifylint // exact float32 results are the point
		})
	}
}

func TestColumnValueFloat32SpecialValues(t *testing.T) {
	scan := func(t *testing.T, src any) float32 {
		t.Helper()
		var value ColumnValue[float32]
		require.NoError(t, value.Scan(src))
		require.False(t, value.IsNull())
		return value.Value()
	}
	for _, src := range []any{math.NaN(), float32(math.NaN())} {
		got := scan(t, src)
		assert.True(t, math.IsNaN(float64(got)), "%T NaN", src)
	}
	assert.True(t, math.IsInf(float64(scan(t, math.Inf(1))), 1))
	assert.True(t, math.IsInf(float64(scan(t, math.Inf(-1))), -1))
	assert.True(t, math.IsInf(float64(scan(t, float32(math.Inf(1)))), 1))

	negZero := scan(t, math.Copysign(0, -1))
	assert.Zero(t, negZero)
	assert.True(t, math.Signbit(float64(negZero)), "negative zero keeps its sign")
	underflow := scan(t, -1e-50)
	assert.Zero(t, underflow)
	assert.True(t, math.Signbit(float64(underflow)), "negative underflow becomes negative zero")
}

func TestColumnValueFloat32RejectsOverflow(t *testing.T) {
	overflow := []float64{
		float64(math.MaxFloat32) + 0x1p103, // halfway to the next power of two rounds to +Inf
		-(float64(math.MaxFloat32) + 0x1p103),
		1e39,
		math.MaxFloat64,
		-math.MaxFloat64,
	}
	for _, src := range overflow {
		t.Run(fmt.Sprint(src), func(t *testing.T) {
			value := NewColumnValue(float32(42))
			err := value.Scan(src)
			require.ErrorIs(t, err, ErrColumnType)
			assert.Contains(t, err.Error(), "out of range")
			assert.Equal(t, ColumnValue[float32]{}, value)
		})
	}
}

func TestColumnValueFloat32RejectsOtherTypes(t *testing.T) {
	for _, src := range []any{int64(1), int(1), "1.5", []byte("1.5"), true} {
		t.Run(fmt.Sprintf("%T", src), func(t *testing.T) {
			value := NewColumnValue(float32(42))
			require.ErrorIs(t, value.Scan(src), ErrColumnType)
			assert.Equal(t, ColumnValue[float32]{}, value)
		})
	}
}

// The existing driver types still accept only their exact type, also from the
// sources the new numeric types convert.
func TestColumnValueDriverTypesStayExact(t *testing.T) {
	var f ColumnValue[float64]
	require.ErrorIs(t, f.Scan(float32(1)), ErrColumnType)
	var i ColumnValue[int64]
	require.ErrorIs(t, i.Scan(int16(1)), ErrColumnType)
	require.ErrorIs(t, i.Scan(uint64(1)), ErrColumnType)
	var s ColumnValue[string]
	require.ErrorIs(t, s.Scan([]byte("text")), ErrColumnType)
	var b ColumnValue[[]byte]
	require.ErrorIs(t, b.Scan("text"), ErrColumnType)
}

func TestColumnValueNumericNilDestination(t *testing.T) {
	var value *ColumnValue[uint64]
	require.ErrorIs(t, value.Scan(maxUint64Text), ErrColumnMapping)
}

// DriverValue output scans back to the same value: the round trip a value takes
// through a database that returns the widened type or, for uint64, the text.
func TestColumnValueNumericDriverValueRoundTrip(t *testing.T) {
	assertDriverRoundTrip(t, int8(math.MinInt8), int64(math.MinInt8))
	assertDriverRoundTrip(t, int16(math.MaxInt16), int64(math.MaxInt16))
	assertDriverRoundTrip(t, int32(math.MinInt32), int64(math.MinInt32))
	assertDriverRoundTrip(t, uint8(math.MaxUint8), int64(math.MaxUint8))
	assertDriverRoundTrip(t, uint16(math.MaxUint16), int64(math.MaxUint16))
	assertDriverRoundTrip(t, uint32(math.MaxUint32), int64(math.MaxUint32))
	assertDriverRoundTrip(t, uint64(math.MaxUint64), maxUint64Text)
	assertDriverRoundTrip(t, uint64(0), "0")
	assertDriverRoundTrip(t, float32(0.1), float64(float32(0.1)))
	assertDriverRoundTrip(t, float32(-math.MaxFloat32), float64(-math.MaxFloat32))
	assertDriverRoundTrip(t, float32(math.SmallestNonzeroFloat32), float64(math.SmallestNonzeroFloat32))
}

func assertDriverRoundTrip[T ColumnType](t *testing.T, value T, wantDriver any) {
	t.Helper()
	got := NewColumnValue(value).DriverValue()
	require.Equal(t, wantDriver, got, "%T DriverValue", value)
	var back ColumnValue[T]
	require.NoError(t, back.Scan(got), "%T scans its DriverValue", value)
	assert.Equal(t, NewColumnValue(value), back)
}

func TestColumnValueFloat32DriverValueSpecialValues(t *testing.T) {
	driverFloat := func(t *testing.T, value float32) float64 {
		t.Helper()
		got, ok := NewColumnValue(value).DriverValue().(float64)
		require.True(t, ok, "float32 DriverValue is a float64")
		return got
	}
	assert.True(t, math.IsNaN(driverFloat(t, float32(math.NaN()))))
	assert.True(t, math.IsInf(driverFloat(t, float32(math.Inf(1))), 1))
	assert.True(t, math.IsInf(driverFloat(t, float32(math.Inf(-1))), -1))
	assert.True(t, math.Signbit(driverFloat(t, float32(math.Copysign(0, -1)))), "negative zero keeps its sign")
}
