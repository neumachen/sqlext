package sqlext

import (
	"fmt"
	"strings"
	"time"
)

// Date is a finite PostgreSQL date: a day of the proleptic Gregorian calendar,
// with no time of day and no time zone, so that a value never shifts to a
// neighboring day when it crosses a zone boundary.
//
// Years use astronomical numbering, as time.Time does: year 0 is 1 BC, year
// -1 is 2 BC, and so on. A valid Date lies in the range PostgreSQL 16 accepts
// for date, from -4713-11-24 (4714-11-24 BC) through 5874897-12-31, both
// inclusive. Build one with NewDate; == compares dates.
//
// The zero Date is not a valid date and is not SQL NULL either; use the zero
// ColumnValue for NULL. Date holds finite dates only: the PostgreSQL values
// infinity and -infinity are rejected.
type Date struct {
	year  int32
	month time.Month
	day   uint8
}

// The finite range of PostgreSQL 16 date, from DATETIME_MIN_JULIAN and
// DATE_END_JULIAN in src/include/datatype/timestamp.h. The end is exclusive
// there, 5874898-01-01, so the last date is the last day of the year before,
// and a year below the maximum year never needs a month or day check.
const (
	minDateYear  = -4713
	minDateMonth = time.November
	minDateDay   = 24
	maxDateYear  = 5874897
	// maxDateYearDigits is the number of digits in maxDateYear; longer year
	// text is out of range without being parsed.
	maxDateYearDigits = 7
	// minDateYearDigits is the width PostgreSQL pads years to in ISO output.
	minDateYearDigits = 4
	// invalidDateText is what DriverValue sends for an invalid Date, in the
	// manner of "invalid Prefix" for the zero netip.Prefix.
	invalidDateText = "invalid Date"
	bcSuffix        = " BC"
)

// monthDays is the length of each month in a common year.
var monthDays = [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// NewDate returns the Date for year, month and day, with year numbered
// astronomically: 0 is 1 BC. Unlike time.Date it does not normalize: a month
// outside January through December, a day outside its month, such as
// February 29 in a common year, or a date outside the range PostgreSQL 16
// accepts returns an error wrapping ErrColumnType. The error does not quote
// the input.
func NewDate(year int, month time.Month, day int) (Date, error) {
	if !isDate(year, month, day) {
		return Date{}, fmt.Errorf("%w: not a finite PostgreSQL date", ErrColumnType)
	}
	return Date{year: int32(year), month: month, day: uint8(day)}, nil //nolint:gosec // isDate bounds year and day
}

// Date returns the year, numbered astronomically, the month and the day of d,
// or zeros for the zero Date.
func (d Date) Date() (year int, month time.Month, day int) {
	return int(d.year), d.month, int(d.day)
}

// IsValid reports whether d holds a date, which is false only for the zero
// Date.
func (d Date) IsValid() bool {
	return isDate(int(d.year), d.month, int(d.day))
}

// isDate checks the month and day before the range, and compares fields
// rather than building a time.Time, so that no input, however large, is
// normalized or overflows into a different date.
func isDate(year int, month time.Month, day int) bool {
	if month < time.January || month > time.December || day < 1 || day > daysInMonth(year, month) {
		return false
	}
	switch {
	case year < minDateYear || year > maxDateYear:
		return false
	case year == minDateYear:
		return month > minDateMonth || month == minDateMonth && day >= minDateDay
	}
	return true
}

// daysInMonth applies the Gregorian leap year rule to astronomical years, as
// PostgreSQL does, so 1 BC (year 0) is a leap year. month must be valid.
func daysInMonth(year int, month time.Month) int {
	days := monthDays[month-1]
	if month == time.February && year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		days++
	}
	return days
}

// dateFromTime reads the calendar date of t in t's own location, without
// converting it to UTC, so midnight in any zone is the date it names there.
// A time of day other than midnight is rejected rather than truncated.
func dateFromTime(t time.Time) (Date, bool) {
	hour, minute, second := t.Clock()
	if hour != 0 || minute != 0 || second != 0 || t.Nanosecond() != 0 {
		return Date{}, false
	}
	d, err := NewDate(t.Date())
	return d, err == nil
}

// formatDate returns d as PostgreSQL prints a date in the ISO DateStyle: the
// year of its era padded to four digits, two-digit month and day, and " BC"
// for years before 1 AD, such as "2024-02-29" or "4714-11-24 BC".
func formatDate(d Date) string {
	if !d.IsValid() {
		return invalidDateText
	}
	year, month, day := d.Date()
	suffix := ""
	if year <= 0 {
		year, suffix = 1-year, bcSuffix
	}
	return fmt.Sprintf("%0*d-%02d-%02d%s", minDateYearDigits, year, int(month), day, suffix)
}

// parseDate reads only the text formatDate returns, which is how PostgreSQL
// prints a date in the ISO DateStyle: at least four year digits, with no
// leading zero beyond four, two-digit month and day, and an optional " BC".
// Year 0 does not exist in that numbering and is rejected, as are infinity,
// -infinity, signs, spaces and every other DateStyle.
func parseDate(text string) (Date, bool) {
	text, bc := strings.CutSuffix(text, bcSuffix)
	yearText, rest, ok := strings.Cut(text, "-")
	if !ok || len(rest) != len("01-01") || rest[2] != '-' {
		return Date{}, false
	}
	if len(yearText) < minDateYearDigits || len(yearText) > maxDateYearDigits ||
		len(yearText) > minDateYearDigits && yearText[0] == '0' {
		return Date{}, false
	}
	year, okYear := parseDateDigits(yearText)
	month, okMonth := parseDateDigits(rest[:2])
	day, okDay := parseDateDigits(rest[3:])
	if !okYear || !okMonth || !okDay || year == 0 {
		return Date{}, false
	}
	if bc {
		year = 1 - year
	}
	d, err := NewDate(year, time.Month(month), day)
	return d, err == nil
}

// parseDateDigits accepts ASCII digits only; strconv.Atoi would also accept a
// sign. Callers bound the length, so the result cannot overflow.
func parseDateDigits(text string) (int, bool) {
	n := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*decimalBase + int(c-'0')
	}
	return n, true
}
