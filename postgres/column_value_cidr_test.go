package postgres_test

import (
	"database/sql/driver"
	"net/netip"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cidrColumn = "net"

func TestColumnValueCIDRScanAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want string
	}{
		{"exact ipv4 network", mustCIDR(t, ipv4NetworkText), ipv4NetworkText},
		{"exact ipv6 network", mustCIDR(t, ipv6NetworkText), ipv6NetworkText},
		{"ipv4 string", ipv4NetworkText, ipv4NetworkText},
		{"ipv4 bytes", []byte(ipv4NetworkText), ipv4NetworkText},
		{"ipv6 string", ipv6NetworkText, ipv6NetworkText},
		{"ipv6 bytes", []byte(ipv6NetworkText), ipv6NetworkText},
		{"ipv4 default route", ipv4DefaultRouteText, ipv4DefaultRouteText},
		{"ipv6 default route", []byte(ipv6DefaultRouteText), ipv6DefaultRouteText},
		{"ipv4 /32", []byte(ipv4HostText + "/32"), ipv4HostText + "/32"},
		{"ipv6 /128", ipv6HostText + "/128", ipv6HostText + "/128"},
		{"ipv4-mapped ipv6", ipv4MappedNetworkText, ipv4MappedNetworkText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustCIDR(t, "198.51.100.0/24"))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, sqlext.NewColumnValue(mustCIDR(t, tt.want)), value)
			assert.Equal(t, tt.want, value.Value().String())
		})
	}
}

// The inet text PostgreSQL returns for an address with host bits is valid for
// netip.Prefix and rejected for CIDR, never masked into a different network.
func TestColumnValueCIDRRejectsHostBitsThatInetAccepts(t *testing.T) {
	for _, src := range []any{ipv4HostBitsText, []byte(ipv6HostBitsText), ipv4HostZeroLenText} {
		var inet sqlext.ColumnValue[netip.Prefix]
		require.NoError(t, inet.Scan(src), "inet keeps host bits")
		assert.NotEqual(t, inet.Value().Masked(), inet.Value())

		cidr := sqlext.NewColumnValue(mustCIDR(t, ipv4NetworkText))
		err := cidr.Scan(src)
		require.ErrorIs(t, err, sqlext.ErrColumnType)
		assert.Equal(t, sqlext.ColumnValue[postgres.CIDR]{}, cidr, "a failed scan clears the earlier value")
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueCIDRScanRejects(t *testing.T) {
	tests := []struct {
		name string
		src  any
		text string
	}{
		{"exact zero CIDR", postgres.CIDR{}, ""},
		{"exact masked netip.Prefix", ipv4Network, ""},
		{"exact netip.Prefix with host bits", ipv4HostBits, ""},
		{"exact zero netip.Prefix", netip.Prefix{}, ""},
		{"exact CIDR pointer", new(postgres.CIDR), ""},
		{"exact address", netip.MustParseAddr(ipv4HostText), ""},
		{"empty cidr string", "", ""},
		{"empty cidr bytes", []byte{}, ""},
		{"typed nil cidr bytes", []byte(nil), ""},
		{"bare ipv4 address", ipv4HostText, ipv4HostText},
		{"bare ipv6 address bytes", []byte(ipv6HostText), ipv6HostText},
		{"abbreviated network", "192.168/16", "192.168"},
		{"ipv4 cidr length over 32", ipv4NetworkAddrText + "/33", ipv4NetworkAddrText},
		{"ipv6 cidr length over 128", []byte("2001:db8::/129"), "2001:db8::"},
		{"zoned cidr", "fe80::%" + cidrLeakZone + "/64", cidrLeakZone},
		{"malformed cidr bytes", []byte(cidrLeakHost + "/24"), cidrLeakHost},
		{"int64 cidr source", int64(1), ""},
		{"bool cidr source", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustCIDR(t, ipv4NetworkText))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.CIDR]{}, value, "a failed scan clears the earlier value")
			if tt.text != "" {
				assert.NotContains(t, err.Error(), tt.text, "errors must not quote the value")
			}
		})
	}
}

func TestColumnValueCIDRNull(t *testing.T) {
	value := sqlext.NewColumnValue(mustCIDR(t, ipv4NetworkText))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.CIDR]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.CIDR{}, value.Value(), "Value of NULL is the zero CIDR; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// The zero CIDR held by NewColumnValue is present, not NULL: DriverValue
// turns it into text that a ::cidr cast rejects, never into SQL NULL.
func TestColumnValueCIDRInvalidZero(t *testing.T) {
	value := sqlext.NewColumnValue(postgres.CIDR{})
	assert.False(t, value.IsNull())
	assert.False(t, value.Value().IsValid())
	assert.Equal(t, "invalid Prefix", value.DriverValue())
	assert.NotEqual(t, sqlext.ColumnValue[postgres.CIDR]{}, value)
}

// The rows hold what lib/pq returns for a cidr column: text in a []byte, or
// nil for NULL. The string row stands in for drivers that return text as a
// string.
func TestTypedRowCIDRColumns(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, cidrColumn},
		Values: [][]driver.Value{
			{[]byte(ipv4NetworkText), []byte(ipv4DefaultRouteText)},
			{ipv6NetworkText, ipv6DefaultRouteText},
			{mustCIDR(t, ipv4HostText+"/32"), nil},
		},
	})
	var id postgres.CIDR
	var network sqlext.ColumnValue[postgres.CIDR]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.CIDR) error { id = v; return nil }),
		sqlext.BindNullableColumn(cidrColumn, func(v sqlext.ColumnValue[postgres.CIDR]) error { network = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustCIDR(t, ipv4NetworkText), id)
	assert.Equal(t, sqlext.NewColumnValue(mustCIDR(t, ipv4DefaultRouteText)), network)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustCIDR(t, ipv6NetworkText), id)
	assert.Equal(t, sqlext.NewColumnValue(mustCIDR(t, ipv6DefaultRouteText)), network)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustCIDR(t, ipv4HostText+"/32"), id)
	assert.True(t, network.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowCIDRErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"zero CIDR":           postgres.CIDR{},
		"netip.Prefix":        ipv4Network,
		"host bits":           []byte(ipv4HostBitsText),
		"bare address":        []byte(ipv4HostText),
		"empty cidr text":     "",
		"int64 cidr value":    int64(7),
		"long ipv6 length":    []byte("2001:db8::/129"),
		"abbreviated network": []byte("10/8"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{cidrColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(cidrColumn, func(sqlext.ColumnValue[postgres.CIDR]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "net"`)
			assert.Zero(t, calls)
		})
	}
}
