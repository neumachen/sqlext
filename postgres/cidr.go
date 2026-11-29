package postgres

import (
	"fmt"
	"net/netip"
)

// CIDR is a network address for PostgreSQL cidr columns: an address and prefix
// length with every bit to the right of the prefix zero, as in 192.168.1.0/24.
// Unlike a netip.Prefix, which holds an inet value with its host bits, a valid
// CIDR never has host bits set, the same rule PostgreSQL applies to cidr.
//
// NewCIDR and ParseCIDR are the only ways to build a valid CIDR, and neither
// masks host bits away: a prefix with host bits set is rejected, because
// silently changing the network would hide a mistake in the input. Convert a
// netip.Prefix with NewCIDR(prefix.Masked()) when dropping the host bits is
// intended.
//
// The zero CIDR is not a valid network and is not SQL NULL either; use the
// zero sqlext.ColumnValue for NULL.
type CIDR struct {
	// prefix is masked when valid; the zero CIDR holds the zero netip.Prefix.
	prefix netip.Prefix
}

// NewCIDR returns the CIDR for prefix. It returns an error wrapping
// sqlext.ErrColumnType when prefix is not valid, such as the zero
// netip.Prefix, or when it has host bits set, that is, when prefix differs
// from prefix.Masked(). The error does not quote prefix.
func NewCIDR(prefix netip.Prefix) (CIDR, error) {
	if !prefix.IsValid() {
		return CIDR{}, fmt.Errorf("%w: invalid network prefix", errColumnType)
	}
	if prefix != prefix.Masked() {
		return CIDR{}, fmt.Errorf("%w: network prefix has host bits set", errColumnType)
	}
	return CIDR{prefix: prefix}, nil
}

// ParseCIDR returns the CIDR for text in the form netip.ParsePrefix accepts:
// a full IPv4 or IPv6 address, a slash and a decimal prefix length, such as
// "192.168.1.0/24" or "2001:db8::/32", which is the form PostgreSQL prints
// for cidr values. Unlike PostgreSQL input, the prefix length is required,
// and abbreviated addresses, such as "10/8" or "192.168/16", are rejected.
// So are IPv6 zones, prefix lengths out of range for the address, and host
// bits set to the right of the prefix. An IPv4-mapped IPv6 address, such as
// "::ffff:192.0.2.0/120", stays IPv6.
//
// Errors wrap sqlext.ErrColumnType and do not quote text.
func ParseCIDR(text string) (CIDR, error) {
	prefix, err := netip.ParsePrefix(text)
	if err != nil {
		// netip errors are not wrapped because they quote the input.
		return CIDR{}, fmt.Errorf("%w: text is not a network prefix", errColumnType)
	}
	return NewCIDR(prefix)
}

// Prefix returns the network as a netip.Prefix, which is masked when c is
// valid, or the zero netip.Prefix for the zero CIDR.
func (c CIDR) Prefix() netip.Prefix {
	return c.prefix
}

// IsValid reports whether c holds a network, which is false only for the zero
// CIDR.
func (c CIDR) IsValid() bool {
	return c.prefix.IsValid()
}

// String returns the text form of c, as returned by netip.Prefix.String,
// such as "192.168.1.0/24", or "invalid Prefix" for the zero CIDR.
//
// sqlext.ColumnValue.DriverValue sends this text for a CIDR, always with an
// explicit prefix length. Cast the parameter explicitly in the statement, as
// in @net::cidr; without a cast PostgreSQL infers the parameter type from its
// context, which may be text. The zero CIDR is not NULL: its text,
// "invalid Prefix", is rejected by the ::cidr cast, but a text parameter would
// store it. Build a CIDR with NewCIDR or ParseCIDR.
func (c CIDR) String() string {
	return c.prefix.String()
}

// ScanCIDR sets *dst from src, a value a driver returns for a cidr column. It
// accepts a valid CIDR, or cidr text as a string or []byte, the form in which
// lib/pq returns cidr columns, parsed with ParseCIDR. The text needs a full
// address and an explicit prefix length, as PostgreSQL prints cidr values,
// such as "192.168.1.0/24" or "2001:db8::/32". Rejected are the zero CIDR;
// text with host bits set to the right of the prefix, such as the inet text
// "192.168.1.5/24", which is never masked; text without a prefix length or
// with an abbreviated address; an IPv6 zone; a netip.Prefix source, even a
// masked one, since CIDR is a distinct type; and any other text or type.
//
// ScanCIDR reads cidr text, not the binary form of cidr, because lib/pq
// returns cidr columns as text. A netip.Prefix source is rejected by type, so
// that an inet value never becomes a CIDR implicitly.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanCIDR(dst *CIDR, src any) error {
	var text string
	switch s := src.(type) {
	case CIDR:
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
	cidr, err := ParseCIDR(text)
	if err != nil {
		return fmt.Errorf("%w: %T is not cidr text", errColumnType, src)
	}
	*dst = cidr
	return nil
}
