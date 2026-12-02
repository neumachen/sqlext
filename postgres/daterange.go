package postgres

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
// valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. The
// empty range is also distinct from the fully unbounded range, which has
// neither bound and contains every date. Build any other range with
// NewDateRange.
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
// sqlext.ErrColumnType. The error does not quote the input.
//
// To include a last day d, pass the day after d as upper. The last date
// PostgreSQL 16 accepts, 5874897-12-31, has no day after it; omit upper to
// include it. See DateRange.
func NewDateRange(lower, upper *Date) (DateRange, error) {
	r := DateRange{nonEmpty: true}
	if lower != nil {
		if !lower.IsValid() {
			return DateRange{}, fmt.Errorf("%w: invalid lower bound for a DateRange", errColumnType)
		}
		r.lower, r.hasLower = *lower, true
	}
	if upper != nil {
		if !upper.IsValid() {
			return DateRange{}, fmt.Errorf("%w: invalid upper bound for a DateRange", errColumnType)
		}
		r.upper, r.hasUpper = *upper, true
	}
	if r.hasLower && r.hasUpper {
		switch compareDates(r.lower, r.upper) {
		case 0:
			return DateRange{}, nil
		case 1:
			return DateRange{}, fmt.Errorf("%w: DateRange lower bound is after its upper bound", errColumnType)
		}
	}
	return r, nil
}

// IsEmpty reports whether d is the empty range, which contains no dates.
func (d DateRange) IsEmpty() bool {
	return !d.nonEmpty
}

// Lower returns the inclusive lower bound of d and true, or the zero Date and
// false when d has none: when d is unbounded below or empty.
func (d DateRange) Lower() (Date, bool) {
	return d.lower, d.hasLower
}

// Upper returns the exclusive upper bound of d and true, or the zero Date and
// false when d has none: when d is unbounded above or empty.
func (d DateRange) Upper() (Date, bool) {
	return d.upper, d.hasUpper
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

// ScanDateRange sets *dst from src, a value a driver returns for a daterange
// column. It accepts a DateRange, or daterange text as a string or []byte,
// the form in which lib/pq returns daterange columns, and what a
// daterange::text projection returns. The text is what PostgreSQL prints for
// a daterange in the ISO DateStyle, the default, which is always canonical:
// "empty"; or "[" and an inclusive lower bound, or "(" where there is none,
// then a comma, an exclusive upper bound, if any, and ")". A bound is a date
// as for ScanDate, enclosed in double quotes exactly when it has the " BC"
// suffix, as PostgreSQL quotes it, such as "[2024-01-01,2024-02-01)",
// "(,2024-02-01)", "[2024-01-01,)", "(,)" or `["0044-03-15 BC",0001-01-01)`.
// Text PostgreSQL accepts as input but never prints is rejected rather than
// canonicalized: an inclusive upper bound, such as "[2024-01-01,2024-01-31]";
// an exclusive lower bound; equal or reversed bounds; white space; other
// quoting; and "empty" in another letter case. PostgreSQL never prints such
// text for a daterange column, so ScanDateRange does not guess at its
// meaning, and canonicalizing an inclusive upper bound of 5874897-12-31 would
// need a day after it, which is not a Date; DateRange explains why such a
// range has no finite upper bound. Also rejected are the bounds infinity and
// -infinity, which PostgreSQL keeps apart from an omitted bound and which
// DateRange cannot hold; bounds outside the range of Date; other DateStyles;
// any other text; and any other type, including Date and time.Time. Keep
// DateStyle at ISO on sessions that read DateRange columns. The empty range,
// the zero DateRange, is a valid value.
//
// Every DateRange is canonical, so an exact source needs no check. A Date or
// time.Time source is rejected by type: a single day is not a range.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanDateRange(dst *DateRange, src any) error {
	var text string
	switch s := src.(type) {
	case DateRange:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	r, ok := parseDateRange(text)
	if !ok {
		return fmt.Errorf("%w: %T is not canonical ISO daterange text with finite bounds", errColumnType, src)
	}
	*dst = r
	return nil
}

// FormatDateRange returns r as PostgreSQL prints a daterange in the ISO
// DateStyle, the text sqlext.ColumnValue.DriverValue sends for a DateRange and
// the text ScanDateRange reads: "empty", or "[" and the lower bound, or "("
// when there is none, then a comma, the upper bound, if any, and ")", such as
// "[2024-01-01,2024-02-01)", "(,2024-02-01)", "[2024-01-01,)", "(,)" or
// `["0044-03-15 BC",0001-01-01)`. PostgreSQL reads its bounds as the same
// dates in every DateStyle. Cast the parameter explicitly in the statement,
// as in @period::daterange; without a cast PostgreSQL infers the parameter
// type from its context, which may be text. The zero DateRange is the empty
// range and returns "empty".
func FormatDateRange(r DateRange) string {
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
	text := FormatDate(d)
	if strings.HasSuffix(text, bcSuffix) {
		return dateRangeQuote + text + dateRangeQuote
	}
	return text
}

// parseDateRange reads only the text FormatDateRange returns, which is how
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
