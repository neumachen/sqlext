package postgres_test

import (
	"database/sql/driver"
	"net/netip"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	inetColumn       = "addr"
	ipv4HostText     = "192.0.2.1"
	ipv4HostBitsText = "192.0.2.1/24"
	ipv6HostText     = "2001:db8::1"
	ipv6HostBitsText = "2001:db8::1/64"
	ipv4MappedText   = "::ffff:192.0.2.1"
)

var (
	ipv4Host     = netip.PrefixFrom(netip.MustParseAddr(ipv4HostText), 32)
	ipv4HostBits = netip.MustParsePrefix(ipv4HostBitsText)
	ipv6Host     = netip.PrefixFrom(netip.MustParseAddr(ipv6HostText), 128)
	ipv6HostBits = netip.MustParsePrefix(ipv6HostBitsText)
	ipv4Mapped   = netip.PrefixFrom(netip.MustParseAddr(ipv4MappedText), 128)
)

func TestColumnValueInetScanAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want netip.Prefix
	}{
		{"exact ipv4 host", ipv4Host, ipv4Host},
		{"exact ipv6 with host bits", ipv6HostBits, ipv6HostBits},
		{"exact default route", netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("0.0.0.0/0")},
		{"bare ipv4 string", ipv4HostText, ipv4Host},
		{"bare ipv4 bytes", []byte(ipv4HostText), ipv4Host},
		{"ipv4 /32 string", ipv4HostText + "/32", ipv4Host},
		{"ipv4 host bits string", ipv4HostBitsText, ipv4HostBits},
		{"ipv4 host bits bytes", []byte(ipv4HostBitsText), ipv4HostBits},
		{"ipv4 /0 keeps host bits", "192.0.2.1/0", netip.PrefixFrom(netip.MustParseAddr(ipv4HostText), 0)},
		{"bare ipv6 string", ipv6HostText, ipv6Host},
		{"bare ipv6 bytes", []byte(ipv6HostText), ipv6Host},
		{"ipv6 /128 string", ipv6HostText + "/128", ipv6Host},
		{"ipv6 host bits string", ipv6HostBitsText, ipv6HostBits},
		{"ipv6 host bits bytes", []byte(ipv6HostBitsText), ipv6HostBits},
		{"ipv6 unspecified route", "::/0", netip.MustParsePrefix("::/0")},
		{"bare ipv4-mapped ipv6", ipv4MappedText, ipv4Mapped},
		{"ipv4-mapped ipv6 with host bits", ipv4MappedText + "/120", netip.PrefixFrom(netip.MustParseAddr(ipv4MappedText), 120)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(netip.MustParsePrefix("198.51.100.0/24"))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, tt.want, value.Value())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Host bits stay, and an IPv4-mapped IPv6 address is not unmapped: the value
// is the one PostgreSQL stores, not a normalised form of it.
func TestColumnValueInetKeepsHostBitsAndMapping(t *testing.T) {
	v4 := scannedInet(t, ipv4HostBitsText).Value()
	assert.Equal(t, netip.MustParseAddr(ipv4HostText), v4.Addr())
	assert.Equal(t, 24, v4.Bits())
	assert.NotEqual(t, v4.Masked(), v4)

	v6 := scannedInet(t, []byte(ipv6HostBitsText)).Value()
	assert.Equal(t, netip.MustParseAddr(ipv6HostText), v6.Addr())
	assert.Equal(t, 64, v6.Bits())

	mapped := scannedInet(t, ipv4MappedText).Value()
	assert.True(t, mapped.Addr().Is4In6())
	assert.False(t, mapped.Addr().Is4())
	assert.Equal(t, 128, mapped.Bits())
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueInetScanRejects(t *testing.T) {
	tests := []struct {
		name string
		src  any
		text string
	}{
		{"exact zero prefix", netip.Prefix{}, ""},
		{"exact prefix length out of range", netip.PrefixFrom(netip.MustParseAddr(ipv4HostText), 33), ""},
		{"exact prefix of the zero address", netip.PrefixFrom(netip.Addr{}, 0), ""},
		{"empty inet string", "", ""},
		{"empty inet bytes", []byte{}, ""},
		{"typed nil inet bytes", []byte(nil), ""},
		{"ipv4 mask too long", ipv4HostText + "/33", ipv4HostText},
		{"ipv6 mask too long", []byte(ipv6HostText + "/129"), ipv6HostText},
		{"negative mask", ipv4HostText + "/-1", ipv4HostText},
		{"empty mask", ipv4HostText + "/", ipv4HostText},
		{"non-numeric mask", ipv4HostText + "/abc", ipv4HostText},
		{"mask without address", "/24", ""},
		{"two masks", ipv4HostText + "/24/8", ipv4HostText},
		{"zoned bare address string", "fe80::1%eth0", "eth0"},
		{"zoned bare address bytes", []byte("fe80::1%secret-zone"), "secret-zone"},
		{"zoned prefix", "fe80::1%eth0/64", "eth0"},
		{"malformed string", "not-an-address-secret", "not-an-address-secret"},
		{"malformed bytes", []byte("secret.example.com"), "secret.example.com"},
		{"octet out of range", "192.0.2.256", "192.0.2.256"},
		{"short ipv4", "192.0.2", "192.0.2"},
		{"leading space", " " + ipv4HostText, ipv4HostText},
		{"trailing space", ipv4HostText + " ", ipv4HostText},
		{"exact address", netip.MustParseAddr(ipv4HostText), ""},
		{"exact address pointer", &ipv4Host, ""},
		{"raw four bytes", [4]byte{192, 0, 2, 1}, ""},
		{"int64 value", int64(1), ""},
		{"bool value", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(ipv4HostBits)
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[netip.Prefix]{}, value, "a failed scan clears the earlier value")
			if tt.text != "" {
				assert.NotContains(t, err.Error(), tt.text, "errors must not quote the value")
			}
		})
	}
}

func TestColumnValueInetNull(t *testing.T) {
	value := sqlext.NewColumnValue(ipv4HostBits)
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[netip.Prefix]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, netip.Prefix{}, value.Value(), "Value of NULL is the zero prefix; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// NewColumnValue does not validate: an invalid prefix is held as a non-NULL
// value, and DriverValue turns it into text that an ::inet cast rejects, never
// into SQL NULL.
func TestColumnValueInetInvalidConstructedPrefix(t *testing.T) {
	for _, prefix := range []netip.Prefix{{}, netip.PrefixFrom(netip.MustParseAddr(ipv6HostText), 129)} {
		value := sqlext.NewColumnValue(prefix)
		assert.False(t, value.IsNull())
		assert.False(t, value.Value().IsValid())
		assert.Equal(t, "invalid Prefix", value.DriverValue())
	}
}

func scannedInet(t *testing.T, src any) sqlext.ColumnValue[netip.Prefix] {
	t.Helper()
	var value sqlext.ColumnValue[netip.Prefix]
	require.NoError(t, value.Scan(src))
	return value
}

// The rows hold what lib/pq returns for an inet column: text in a []byte, or
// nil for NULL. The string row stands in for drivers that return text as a
// string.
func TestTypedRowInetColumns(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, inetColumn},
		Values: [][]driver.Value{
			{[]byte(ipv4HostText), []byte(ipv4HostBitsText)},
			{ipv6HostText, ipv6HostBitsText},
			{ipv4Mapped, nil},
		},
	})
	var id netip.Prefix
	var addr sqlext.ColumnValue[netip.Prefix]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v netip.Prefix) error { id = v; return nil }),
		sqlext.BindNullableColumn(inetColumn, func(v sqlext.ColumnValue[netip.Prefix]) error { addr = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, ipv4Host, id)
	assert.Equal(t, sqlext.NewColumnValue(ipv4HostBits), addr)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, ipv6Host, id)
	assert.Equal(t, sqlext.NewColumnValue(ipv6HostBits), addr)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, ipv4Mapped, id)
	assert.True(t, addr.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowInetErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"invalid exact prefix": netip.Prefix{},
		"zoned address":        []byte("fe80::1%eth0"),
		"mask too long":        []byte(ipv4HostText + "/33"),
		"empty inet text":      "",
		"int64 value":          int64(7),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{inetColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(inetColumn, func(sqlext.ColumnValue[netip.Prefix]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "addr"`)
			assert.Zero(t, calls)
		})
	}
}
