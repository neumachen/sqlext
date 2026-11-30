package postgres_test

import (
	"net/netip"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ipv4NetworkAddrText   = "192.0.2.0"
	ipv4NetworkText       = ipv4NetworkAddrText + "/24"
	ipv6NetworkText       = "2001:db8::/32"
	ipv4DefaultRouteText  = "0.0.0.0/0"
	ipv6DefaultRouteText  = "::/0"
	ipv4MappedNetworkText = "::ffff:192.0.2.0/120"
	ipv4HostZeroLenText   = ipv4HostText + "/0"
	cidrLeakZone          = "hidden-zone"
	cidrLeakHost          = "hidden.example.com"
)

var (
	ipv4Network = netip.MustParsePrefix(ipv4NetworkText)
	ipv6Network = netip.MustParsePrefix(ipv6NetworkText)
)

func mustCIDR(t *testing.T, text string) postgres.CIDR {
	t.Helper()
	cidr, err := postgres.ParseCIDR(text)
	require.NoError(t, err)
	return cidr
}

func TestParseCIDRAccepts(t *testing.T) {
	for _, text := range []string{
		ipv4NetworkText,
		ipv6NetworkText,
		ipv4DefaultRouteText,
		ipv6DefaultRouteText,
		"192.0.2.1/32",
		"2001:db8::1/128",
		"10.0.0.0/8",
		ipv4MappedNetworkText,
	} {
		t.Run(text, func(t *testing.T) {
			cidr, err := postgres.ParseCIDR(text)
			require.NoError(t, err)
			assert.True(t, cidr.IsValid())
			assert.Equal(t, text, cidr.String())
			assert.Equal(t, netip.MustParsePrefix(text), cidr.Prefix())
			assert.Equal(t, cidr.Prefix().Masked(), cidr.Prefix())
		})
	}
}

func TestParseCIDRKeepsIPv4MappedIPv6(t *testing.T) {
	prefix := mustCIDR(t, ipv4MappedNetworkText).Prefix()
	assert.True(t, prefix.Addr().Is4In6())
	assert.Equal(t, 120, prefix.Bits())
}

// Host bits are rejected rather than masked, and no error quotes the input.
func TestParseCIDRRejects(t *testing.T) {
	tests := []struct {
		name string
		text string
		leak string
	}{
		{"ipv4 host bits", ipv4HostBitsText, ipv4HostText},
		{"ipv6 host bits", ipv6HostBitsText, ipv6HostText},
		{"ipv4 host bits under /0", ipv4HostZeroLenText, ipv4HostText},
		{"ipv6 host bits under /0", "2001:db8::1/0", ipv6HostText},
		{"bare ipv4 address", ipv4HostText, ipv4HostText},
		{"bare ipv6 address", ipv6HostText, ipv6HostText},
		{"abbreviated ipv4 network", "10/8", ""},
		{"abbreviated ipv4 network with two octets", "192.168/16", "192.168"},
		{"empty text", "", ""},
		{"empty mask", ipv4NetworkAddrText + "/", ipv4NetworkAddrText},
		{"mask without address", "/24", ""},
		{"ipv4 prefix length over 32", ipv4NetworkAddrText + "/33", ipv4NetworkAddrText},
		{"ipv6 prefix length over 128", "2001:db8::/129", "2001:db8::"},
		{"negative mask", ipv4NetworkAddrText + "/-1", ipv4NetworkAddrText},
		{"non-numeric mask", ipv4NetworkAddrText + "/abc", ipv4NetworkAddrText},
		{"two masks", ipv4NetworkText + "/8", ipv4NetworkAddrText},
		{"zoned network", "fe80::%" + cidrLeakZone + "/64", cidrLeakZone},
		{"leading space", " " + ipv4NetworkText, ipv4NetworkText},
		{"trailing space", ipv4NetworkText + " ", ipv4NetworkText},
		{"malformed", cidrLeakHost + "/24", cidrLeakHost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cidr, err := postgres.ParseCIDR(tt.text)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.CIDR{}, cidr)
			if tt.leak != "" {
				assert.NotContains(t, err.Error(), tt.leak, "errors must not quote the input")
			}
		})
	}
}

func TestNewCIDR(t *testing.T) {
	for _, prefix := range []netip.Prefix{
		ipv4Network,
		ipv6Network,
		netip.MustParsePrefix(ipv4DefaultRouteText),
		netip.MustParsePrefix(ipv6DefaultRouteText),
		ipv4Host,
		ipv6Host,
	} {
		cidr, err := postgres.NewCIDR(prefix)
		require.NoError(t, err, prefix)
		assert.Equal(t, prefix, cidr.Prefix())
		assert.True(t, cidr.IsValid())
		assert.Equal(t, prefix.String(), cidr.String())
		assert.Equal(t, mustCIDR(t, prefix.String()), cidr, "NewCIDR and ParseCIDR agree")
	}
}

func TestNewCIDRRejects(t *testing.T) {
	tests := []struct {
		name   string
		prefix netip.Prefix
	}{
		{"zero prefix", netip.Prefix{}},
		{"zero address", netip.PrefixFrom(netip.Addr{}, 0)},
		{"prefix length out of range", netip.PrefixFrom(netip.MustParseAddr(ipv4NetworkAddrText), 33)},
		{"ipv4 host bits", ipv4HostBits},
		{"ipv6 host bits", ipv6HostBits},
		{"ipv4 host bits under /0", netip.PrefixFrom(netip.MustParseAddr(ipv4HostText), 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cidr, err := postgres.NewCIDR(tt.prefix)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.CIDR{}, cidr)
		})
	}
}

// NewCIDR never masks: the caller drops host bits explicitly.
func TestNewCIDRFromMaskedInet(t *testing.T) {
	cidr, err := postgres.NewCIDR(ipv4HostBits.Masked())
	require.NoError(t, err)
	assert.Equal(t, ipv4NetworkText, cidr.String())
}

func TestZeroCIDR(t *testing.T) {
	var cidr postgres.CIDR
	assert.False(t, cidr.IsValid())
	assert.Equal(t, netip.Prefix{}, cidr.Prefix())
	assert.Equal(t, "invalid Prefix", cidr.String())
}
