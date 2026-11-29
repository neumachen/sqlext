package postgres

import (
	"fmt"
	"net/netip"
	"strings"
)

// ScanInet sets *dst from src, a value a driver returns for an inet column.
// PostgreSQL inet has no type of its own here: netip.Prefix holds it, address
// and prefix length together, with its host bits. ScanInet accepts a valid
// netip.Prefix, or inet text as a string or []byte, the form in which lib/pq
// returns inet columns. Text with a slash, such as "192.168.1.5/24" or
// "2001:db8::1/64", is parsed with netip.ParsePrefix. PostgreSQL prints an
// inet value whose prefix length is the full address length without one, so
// text without a slash, such as "192.168.1.5" or "2001:db8::1", is parsed with
// netip.ParseAddr and becomes a prefix of the full length, /32 or /128. Host
// bits are kept, not masked, and an IPv4-mapped IPv6 address, such as
// "::ffff:192.0.2.1", stays IPv6. Rejected are an invalid netip.Prefix, such
// as the zero netip.Prefix; empty text; a prefix length out of range for the
// address; an IPv6 zone, such as "fe80::1%eth0", which inet cannot hold; and
// any other text or type.
//
// ScanInet reads inet text, not the binary form of inet, because lib/pq
// returns inet columns as text. An exact netip.Prefix must be valid: the zero
// netip.Prefix, or one built by netip.PrefixFrom with a length out of range,
// holds no address and prefix length that PostgreSQL could store.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanInet(dst *netip.Prefix, src any) error {
	var text string
	switch s := src.(type) {
	case netip.Prefix:
		if !s.IsValid() {
			return fmt.Errorf("%w: invalid %T", errColumnType, src)
		}
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	prefix, ok := parseInet(text)
	if !ok {
		return fmt.Errorf("%w: %T is not inet text", errColumnType, src)
	}
	*dst = prefix
	return nil
}

// parseInet reports whether text is an inet value. netip errors are not
// returned because they quote the input. netip.ParsePrefix rejects zones
// itself, but netip.PrefixFrom silently drops one, so a bare address is
// checked for a zone here.
func parseInet(text string) (netip.Prefix, bool) {
	if strings.Contains(text, "/") {
		prefix, err := netip.ParsePrefix(text)
		return prefix, err == nil
	}
	addr, err := netip.ParseAddr(text)
	if err != nil || addr.Zone() != "" {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(addr, addr.BitLen()), true
}

// FormatInet returns the inet text of prefix, the text
// sqlext.ColumnValue.DriverValue sends for a netip.Prefix: its text form, as
// returned by netip.Prefix.String, such as "192.168.1.5/24", with host bits
// kept and an explicit prefix length, /32 or /128 for a host. Cast the
// parameter explicitly in the statement, as in @addr::inet; without a cast
// PostgreSQL infers the parameter type from its context, which may be text.
// An invalid netip.Prefix, such as the zero netip.Prefix, returns
// "invalid Prefix", which the ::inet cast rejects, but which a text parameter
// would store. Check netip.Prefix.IsValid before sending a prefix.
func FormatInet(prefix netip.Prefix) string {
	return prefix.String()
}
