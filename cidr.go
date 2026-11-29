package sqlext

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
// zero ColumnValue for NULL.
type CIDR struct {
	// prefix is masked when valid; the zero CIDR holds the zero netip.Prefix.
	prefix netip.Prefix
}

// NewCIDR returns the CIDR for prefix. It returns an error wrapping
// ErrColumnType when prefix is not valid, such as the zero netip.Prefix, or
// when it has host bits set, that is, when prefix differs from prefix.Masked().
// The error does not quote prefix.
func NewCIDR(prefix netip.Prefix) (CIDR, error) {
	if !prefix.IsValid() {
		return CIDR{}, fmt.Errorf("%w: invalid network prefix", ErrColumnType)
	}
	if prefix != prefix.Masked() {
		return CIDR{}, fmt.Errorf("%w: network prefix has host bits set", ErrColumnType)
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
// Errors wrap ErrColumnType and do not quote text.
func ParseCIDR(text string) (CIDR, error) {
	prefix, err := netip.ParsePrefix(text)
	if err != nil {
		// netip errors are not wrapped because they quote the input.
		return CIDR{}, fmt.Errorf("%w: text is not a network prefix", ErrColumnType)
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
func (c CIDR) String() string {
	return c.prefix.String()
}
