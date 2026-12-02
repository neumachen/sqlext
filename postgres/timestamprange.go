package postgres

import (
	"cmp"
	"fmt"
)

// TimestampRange is a PostgreSQL tsrange with finite bounds: the timestamps
// between a lower and an upper bound, each of which is either inclusive or
// exclusive, as RangeBound records. Either bound may be omitted, independently
// of the other, to leave that side unbounded.
//
// timestamp is a continuous type to PostgreSQL: it has no canonical form for
// tsrange, so it keeps each bound and its inclusive flag as given, and so does
// TimestampRange. "[a,b]" and "[a,b)" are different ranges, and so is
// "(a,b)" when b is a microsecond after a, which PostgreSQL stores as a
// non-empty range although no timestamp lies inside it. PostgreSQL applies
// only two rules, which TimestampRange applies too: equal bounds hold the
// single timestamp [t,t] when both are inclusive, and are the empty range
// otherwise; and an omitted bound has no inclusive flag. So a TimestampRange
// holds each range in exactly one way, the one PostgreSQL prints, and ==
// compares ranges as PostgreSQL's = does.
//
// The zero TimestampRange is the empty range, which contains no timestamps.
// It is a valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL.
// The empty range is also distinct from the fully unbounded range, which has
// neither bound and contains every timestamp. Build any other range with
// NewTimestampRange.
//
// TimestampRange holds finite bounds only. PostgreSQL also accepts the
// timestamps infinity and -infinity as bounds, which differ from an omitted
// bound: lower_inf and upper_inf report false for them, and they keep their
// inclusive flag. Such ranges are rejected rather than read as unbounded.
// TimestampRange has no range operators; compute them in SQL.
type TimestampRange struct {
	// The bounds are stored flat rather than as two RangeBound values, which
	// keeps the struct small enough to pass by value.
	lower    Timestamp
	upper    Timestamp
	lowerInc bool
	upperInc bool
	hasLower bool
	hasUpper bool
	// nonEmpty is false for the empty range, so that the zero TimestampRange
	// is empty. The bound fields are zero whenever it is false.
	nonEmpty bool
}

// NewTimestampRange returns the range between lower and upper, each inclusive
// or exclusive as its Inclusive field says. A nil lower or upper omits that
// bound, leaving the range unbounded on that side, so
// NewTimestampRange(nil, nil) is the fully unbounded range. The bounds are
// copied.
//
// Equal bounds return the single timestamp when both are inclusive, and the
// empty range, the zero TimestampRange, otherwise, as PostgreSQL does for
// [t,t), (t,t] and (t,t). No other range is made empty: TimestampRange
// explains why. A lower bound after the upper bound, which PostgreSQL rejects
// too, or an invalid Timestamp, such as the zero Timestamp, as a bound returns
// an error wrapping sqlext.ErrColumnType. The error does not quote the input.
func NewTimestampRange(lower, upper *RangeBound[Timestamp]) (TimestampRange, error) {
	r := TimestampRange{nonEmpty: true}
	if lower != nil {
		if !lower.Value.IsValid() {
			return TimestampRange{}, fmt.Errorf("%w: invalid lower bound for a TimestampRange", errColumnType)
		}
		r.lower, r.lowerInc, r.hasLower = lower.Value, lower.Inclusive, true
	}
	if upper != nil {
		if !upper.Value.IsValid() {
			return TimestampRange{}, fmt.Errorf("%w: invalid upper bound for a TimestampRange", errColumnType)
		}
		r.upper, r.upperInc, r.hasUpper = upper.Value, upper.Inclusive, true
	}
	if r.hasLower && r.hasUpper {
		switch compareTimestamps(r.lower, r.upper) {
		case 0:
			if !r.lowerInc || !r.upperInc {
				return TimestampRange{}, nil
			}
		case 1:
			return TimestampRange{}, fmt.Errorf("%w: TimestampRange lower bound is after its upper bound", errColumnType)
		}
	}
	return r, nil
}

// IsEmpty reports whether t is the empty range, which contains no timestamps.
func (t TimestampRange) IsEmpty() bool {
	return !t.nonEmpty
}

// Lower returns the lower bound of t and true, or the zero RangeBound and
// false when t has none: when t is unbounded below or empty.
func (t TimestampRange) Lower() (RangeBound[Timestamp], bool) {
	if !t.hasLower {
		return RangeBound[Timestamp]{}, false
	}
	return RangeBound[Timestamp]{Value: t.lower, Inclusive: t.lowerInc}, true
}

// Upper returns the upper bound of t and true, or the zero RangeBound and
// false when t has none: when t is unbounded above or empty.
func (t TimestampRange) Upper() (RangeBound[Timestamp], bool) {
	if !t.hasUpper {
		return RangeBound[Timestamp]{}, false
	}
	return RangeBound[Timestamp]{Value: t.upper, Inclusive: t.upperInc}, true
}

// compareTimestamps orders valid timestamps by date, then by time of day.
func compareTimestamps(a, b Timestamp) int {
	if c := compareDates(a.date, b.date); c != 0 {
		return c
	}
	return cmp.Compare(a.clock.microseconds, b.clock.microseconds)
}

// ScanTimestampRange sets *dst from src, a value a driver returns for a
// tsrange column. It accepts a TimestampRange, or tsrange text as a string or
// []byte, the form in which lib/pq returns tsrange columns, and what a
// tsrange::text projection returns. The text is what PostgreSQL prints for a
// tsrange in the ISO DateStyle, the default: "empty"; or "[" before an
// inclusive lower bound, or "(" before an exclusive or omitted one, then a
// comma, the upper bound, if any, and "]" after an inclusive upper bound, or
// ")" after an exclusive or omitted one. A bound is timestamp text as for
// ScanTimestamp, in its exact microseconds and with any " BC" suffix, always
// enclosed in double quotes, as PostgreSQL quotes it, such as
// `["2024-01-01 00:00:00","2024-02-01 00:00:00")`,
// `("2024-01-01 12:34:56.5","2024-01-01 12:34:56.500001"]`,
// `(,"2024-02-01 00:00:00")`, `["0044-03-15 12:00:00 BC",)` or "(,)".
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// normalized: an omitted bound with an inclusive bracket, such as "[,)";
// equal bounds that are not both inclusive, which PostgreSQL prints as
// "empty"; reversed bounds; unquoted bounds; white space outside the quotes;
// and "empty" in another letter case. Also rejected are the bounds infinity
// and -infinity, which PostgreSQL keeps apart from an omitted bound and which
// TimestampRange cannot hold; bounds outside the range of Timestamp; other
// DateStyles; any other text; and any other type, including Timestamp,
// time.Time and DateRange. Keep DateStyle at ISO on sessions that read
// TimestampRange columns. The empty range, the zero TimestampRange, is a
// valid value.
//
// Every TimestampRange is built by NewTimestampRange or is the zero value, so
// an exact source needs no check.
//
// As for ScanDate, a nil src is rejected, *dst is set only on success, dst
// must not be nil, and errors wrap sqlext.ErrColumnType.
func ScanTimestampRange(dst *TimestampRange, src any) error {
	var text string
	switch s := src.(type) {
	case TimestampRange:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	r, ok := parseTimestampRange(text)
	if !ok {
		return fmt.Errorf("%w: %T is not ISO tsrange text with finite bounds", errColumnType, src)
	}
	*dst = r
	return nil
}

// FormatTimestampRange returns r as PostgreSQL prints a tsrange in the ISO
// DateStyle, the text sqlext.ColumnValue.DriverValue sends for a
// TimestampRange and the text ScanTimestampRange reads: "empty", or the
// bounds in their brackets, each quoted and formatted as FormatTimestamp
// does, such as `["2024-01-01 00:00:00","2024-02-01 00:00:00")`,
// `(,"2024-02-01 00:00:00"]` or "(,)". PostgreSQL reads its bounds as the
// same timestamps in every DateStyle. Cast the parameter explicitly in the
// statement, as in @period::tsrange; without a cast PostgreSQL infers the
// parameter type from its context, which may be text or tstzrange, and
// tstzrange would read the bounds in the session's TimeZone. The zero
// TimestampRange is the empty range and returns "empty".
func FormatTimestampRange(r TimestampRange) string {
	if r.IsEmpty() {
		return emptyRangeText
	}
	var lower, upper *RangeBound[Timestamp]
	if bound, ok := r.Lower(); ok {
		lower = &bound
	}
	if bound, ok := r.Upper(); ok {
		upper = &bound
	}
	return formatQuotedRange(lower, upper, FormatTimestamp)
}

// parseTimestampRange reads only the text FormatTimestampRange returns, which
// is how PostgreSQL prints a tsrange in the ISO DateStyle. parseQuotedRange
// rejects the brackets and quoting PostgreSQL never prints, parseTimestamp
// infinite and malformed bounds, and NewTimestampRange reversed bounds. A
// range NewTimestampRange makes empty is rejected as well, because
// PostgreSQL prints it as "empty".
func parseTimestampRange(text string) (TimestampRange, bool) {
	if text == emptyRangeText {
		return TimestampRange{}, true
	}
	lower, upper, ok := parseQuotedRange(text, parseTimestamp)
	if !ok {
		return TimestampRange{}, false
	}
	r, err := NewTimestampRange(lower, upper)
	if err != nil || r.IsEmpty() {
		return TimestampRange{}, false
	}
	return r, true
}
