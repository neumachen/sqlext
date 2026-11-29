package sqlext

import (
	"cmp"
	"fmt"
	"strings"
)

// DateRange is a PostgreSQL daterange with finite bounds: the days from an
// inclusive lower bound up to, but not including, an exclusive upper bound.
// Either bound may be omitted, independently of the other, to leave that side
// unbounded. This is the canonical form in which PostgreSQL stores and prints
// every daterange, so a DateRange holds each range in exactly one way and ==
// compares ranges.
//
// The zero DateRange is the empty range, which contains no dates. It is a
// valid value, not SQL NULL; use the zero ColumnValue for NULL. The empty
// range is also distinct from the fully unbounded range, which has neither
// bound and contains every date. Build any other range with NewDateRange.
//
// The upper bound is exclusive because that is the only form PostgreSQL 16
// can store for every finite range it accepts. PostgreSQL turns an inclusive
// upper bound into the exclusive bound of the next day, and so rejects with
// "date out of range" any range whose inclusive upper bound is 5874897-12-31,
// the last date it accepts: the next day is not a date. A range that ends with
// that date therefore has no finite upper bound; omit the upper bound to
// include it, as PostgreSQL does in [5874897-12-31,). DateRange never turns a
// finite bound into an omitted one, or the reverse.
//
// DateRange holds finite bounds only. PostgreSQL also accepts the dates
// infinity and -infinity as bounds, which differ from an omitted bound: lower_inf
// and upper_inf report false for them, and an infinite upper bound may stay
// inclusive. Such ranges are rejected rather than read as unbounded. DateRange
// has no range operators; compute them in SQL.
type DateRange struct {
	lower    Date
	upper    Date
	hasLower bool
	hasUpper bool
	// nonEmpty is false for the empty range, so that the zero DateRange is
	// empty. The bound fields are zero whenever it is false.
	nonEmpty bool
}

const (
	// emptyDateRangeText is how PostgreSQL prints the empty range.
	emptyDateRangeText = "empty"
	// dateRangeQuote encloses a bound that PostgreSQL quotes, which for ISO
	// date text is a bound with the " BC" suffix: range_out quotes any bound
	// containing white space.
	dateRangeQuote = `"`
)

// NewDateRange returns the range of the days from lower, inclusive, up to
// upper, exclusive. A nil lower or upper omits that bound, leaving the range
// unbounded on that side, so NewDateRange(nil, nil) is the fully unbounded
// range. Equal bounds return the empty range, the zero DateRange, as
// PostgreSQL does for [d,d). A lower bound after the upper bound, or an
// invalid Date, such as the zero Date, as a bound, returns an error wrapping
// ErrColumnType. The error does not quote the input.
//
// To include a last day d, pass the day after d as upper. The last date
// PostgreSQL 16 accepts, 5874897-12-31, has no day after it; omit upper to
// include it. See DateRange.
func NewDateRange(lower, upper *Date) (DateRange, error) {
	r := DateRange{nonEmpty: true}
	if lower != nil {
		if !lower.IsValid() {
			return DateRange{}, fmt.Errorf("%w: invalid lower bound for a DateRange", ErrColumnType)
		}
		r.lower, r.hasLower = *lower, true
	}
	if upper != nil {
		if !upper.IsValid() {
			return DateRange{}, fmt.Errorf("%w: invalid upper bound for a DateRange", ErrColumnType)
		}
		r.upper, r.hasUpper = *upper, true
	}
	if r.hasLower && r.hasUpper {
		switch compareDates(r.lower, r.upper) {
		case 0:
			return DateRange{}, nil
		case 1:
			return DateRange{}, fmt.Errorf("%w: DateRange lower bound is after its upper bound", ErrColumnType)
		}
	}
	return r, nil
}

// IsEmpty reports whether r is the empty range, which contains no dates.
func (r DateRange) IsEmpty() bool {
	return !r.nonEmpty
}

// Lower returns the inclusive lower bound of r and true, or the zero Date and
// false when r has none: when r is unbounded below or empty.
func (r DateRange) Lower() (Date, bool) {
	return r.lower, r.hasLower
}

// Upper returns the exclusive upper bound of r and true, or the zero Date and
// false when r has none: when r is unbounded above or empty.
func (r DateRange) Upper() (Date, bool) {
	return r.upper, r.hasUpper
}

// compareDates orders valid dates by their fields, which for astronomical
// years is calendar order.
func compareDates(a, b Date) int {
	if c := cmp.Compare(a.year, b.year); c != 0 {
		return c
	}
	if c := cmp.Compare(a.month, b.month); c != 0 {
		return c
	}
	return cmp.Compare(a.day, b.day)
}

// formatDateRange returns r as PostgreSQL prints a daterange in the ISO
// DateStyle: "empty", or "[" and the lower bound, or "(" when there is none,
// then a comma, the upper bound, if any, and ")", such as
// "[2024-01-01,2024-02-01)", "(,2024-02-01)", "[2024-01-01,)", "(,)" or
// `["0044-03-15 BC",0001-01-01)`.
func formatDateRange(r DateRange) string {
	if r.IsEmpty() {
		return emptyDateRangeText
	}
	lowerText := "("
	if lower, ok := r.Lower(); ok {
		lowerText = "[" + formatDateRangeBound(lower)
	}
	upperText := ""
	if upper, ok := r.Upper(); ok {
		upperText = formatDateRangeBound(upper)
	}
	return lowerText + "," + upperText + ")"
}

func formatDateRangeBound(d Date) string {
	text := formatDate(d)
	if strings.HasSuffix(text, bcSuffix) {
		return dateRangeQuote + text + dateRangeQuote
	}
	return text
}

// parseDateRange reads only the text formatDateRange returns, which is how
// PostgreSQL prints a daterange in the ISO DateStyle. Everything PostgreSQL
// accepts as input but never prints is rejected: an inclusive upper bound, an
// exclusive lower bound, bounds that are equal or reversed, white space,
// quotes around a bound without " BC" or none around one with it, and
// "empty" in any letter case other than lower case. So are infinite bounds,
// which parseDate rejects.
func parseDateRange(text string) (DateRange, bool) {
	if text == emptyDateRangeText {
		return DateRange{}, true
	}
	body, ok := strings.CutSuffix(text, ")")
	if !ok || body == "" {
		return DateRange{}, false
	}
	// Neither ISO date text nor its quotes contain a comma, so the first
	// comma separates the bounds, and a second one fails parseDate.
	lowerText, upperText, ok := strings.Cut(body[1:], ",")
	if !ok {
		return DateRange{}, false
	}
	// PostgreSQL prints "[" before a lower bound and "(" where there is none.
	open := byte('[')
	if lowerText == "" {
		open = '('
	}
	lower, okLower := parseOptionalDateRangeBound(lowerText)
	upper, okUpper := parseOptionalDateRangeBound(upperText)
	if body[0] != open || !okLower || !okUpper {
		return DateRange{}, false
	}
	r, err := NewDateRange(lower, upper)
	// PostgreSQL prints a range with equal bounds as empty.
	if err != nil || r.IsEmpty() {
		return DateRange{}, false
	}
	return r, true
}

// parseOptionalDateRangeBound returns nil for an omitted bound, which is
// empty text.
func parseOptionalDateRangeBound(text string) (*Date, bool) {
	if text == "" {
		return nil, true
	}
	d, ok := parseDateRangeBound(text)
	if !ok {
		return nil, false
	}
	return &d, true
}

func parseDateRangeBound(text string) (Date, bool) {
	inner, quoted := strings.CutPrefix(text, dateRangeQuote)
	if quoted {
		if inner, quoted = strings.CutSuffix(inner, dateRangeQuote); !quoted {
			return Date{}, false
		}
	}
	if quoted != strings.HasSuffix(inner, bcSuffix) {
		return Date{}, false
	}
	return parseDate(inner)
}
