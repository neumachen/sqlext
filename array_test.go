package sqlext_test

import (
	"math"
	"testing"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// maxUUIDText is the largest UUID, with every bit set.
	maxUUIDText = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	// arrayLeak appears only in rejected text, so an error that quoted its
	// input would contain it.
	arrayLeak = "7319"
	// emptyArrayText is how PostgreSQL prints an array without elements, and
	// nullElementArrayText an array of one NULL element.
	emptyArrayText       = "{}"
	nullElementArrayText = "{NULL}"
	// emptyArrayProbeName names the first probe of each type, the empty array.
	emptyArrayProbeName = "empty array"
)

// elem returns a pointer to a copy of v, for the array probes, in which a nil
// pointer is a NULL element.
func elem[T any](v T) *T {
	return &v
}

// arrayProbe is an array value, its elements with nil for each NULL element,
// and the text PostgreSQL 16 prints for it, which is also the text
// DriverValue sends. An empty elems is the empty array.
type arrayProbe[E any] struct {
	name  string
	elems []*E
	text  string
}

var textArrayProbeValues = []arrayProbe[string]{
	{name: emptyArrayProbeName, text: emptyArrayText},
	{name: "one word", elems: []*string{elem("x")}, text: "{x}"},
	{name: "plain elements", elems: []*string{elem("a"), elem("bc"), elem("def")}, text: "{a,bc,def}"},
	{name: "empty string element", elems: []*string{elem("")}, text: `{""}`},
	{name: "null element", elems: []*string{nil}, text: nullElementArrayText},
	{name: "only null elements", elems: []*string{nil, nil}, text: "{NULL,NULL}"},
	{name: "null element beside null text and empty string", elems: []*string{nil, elem("NULL"), elem("")},
		text: `{NULL,"NULL",""}`},
	{name: "null text in any letter case", elems: []*string{elem("NULL"), elem("null"), elem("Null"), elem("nUlL")},
		text: `{"NULL","null","Null","nUlL"}`},
	{name: "words near null", elems: []*string{elem("NULLS"), elem("NUL"), elem("xnull")}, text: "{NULLS,NUL,xnull}"},
	{name: "comma", elems: []*string{elem("a,b"), elem(",")}, text: `{"a,b",","}`},
	{name: "braces", elems: []*string{elem("{x}"), elem("{"), elem("}")}, text: `{"{x}","{","}"}`},
	{name: "backslash", elems: []*string{elem(`a\b`), elem(`\`)}, text: `{"a\\b","\\"}`},
	{name: "slash", elems: []*string{elem("a/b"), elem("/")}, text: "{a/b,/}"},
	{name: "double quote", elems: []*string{elem(`say "hi"`), elem(`"`)}, text: `{"say \"hi\"","\""}`},
	{name: "quote and backslash", elems: []*string{elem(`\"`)}, text: `{"\\\""}`},
	{name: "white space", elems: []*string{elem(" lead"), elem("trail "), elem("in side"), elem(" ")},
		text: `{" lead","trail ","in side"," "}`},
	{name: "control white space", elems: []*string{elem("t\tb"), elem("n\nl"), elem("c\rr"), elem("v\vt"), elem("f\ff")},
		text: "{\"t\tb\",\"n\nl\",\"c\rr\",\"v\vt\",\"f\ff\"}"},
	{name: "unquoted punctuation", elems: []*string{elem("a[1]"), elem("x:y"), elem("'q'"), elem("a=b"), elem("s;c"), elem("()")},
		text: "{a[1],x:y,'q',a=b,s;c,()}"},
	{name: "non-ascii", elems: []*string{elem("é"), elem("漢字"), elem("nb sp")}, text: "{é,漢字,nb sp}"},
	{name: "every special character", elems: []*string{elem(`{"a\b", c}`), nil},
		text: `{"{\"a\\b\", c}",NULL}`},
}

var bigIntArrayProbeValues = []arrayProbe[int64]{
	{name: emptyArrayProbeName, text: emptyArrayText},
	{name: "one value", elems: []*int64{elem(int64(42))}, text: "{42}"},
	{name: "full bigint range", elems: []*int64{elem(int64(math.MinInt64)), elem(int64(-1)), elem(int64(0)), elem(int64(1)),
		elem(int64(math.MaxInt64))}, text: "{-9223372036854775808,-1,0,1,9223372036854775807}"},
	{name: "null elements beside zero", elems: []*int64{nil, elem(int64(0)), nil}, text: "{NULL,0,NULL}"},
	{name: "only null element", elems: []*int64{nil}, text: nullElementArrayText},
}

var uuidArrayProbeValues = []arrayProbe[uuid.UUID]{
	{name: emptyArrayProbeName, text: emptyArrayText},
	{name: "one uuid", elems: []*uuid.UUID{elem(testUUID)}, text: "{" + uuidText + "}"},
	{name: "nil and max uuid", elems: []*uuid.UUID{elem(uuid.Nil), elem(uuid.MustParse(maxUUIDText)), elem(testUUID)},
		text: "{" + nilUUIDText + "," + maxUUIDText + "," + uuidText + "}"},
	{name: "null element beside nil uuid", elems: []*uuid.UUID{nil, elem(uuid.Nil)}, text: "{NULL," + nilUUIDText + "}"},
}

func (p arrayProbe[E]) hasNull() bool {
	for _, e := range p.elems {
		if e == nil {
			return true
		}
	}
	return false
}

// array builds the probe's array with the constructor without NULL elements
// where it can, so that both constructors are covered.
func (p arrayProbe[E]) array(withNulls func([]*E) any, without func(...E) any) any {
	if p.hasNull() {
		return withNulls(p.elems)
	}
	values := make([]E, len(p.elems))
	for i, e := range p.elems {
		values[i] = *e
	}
	return without(values...)
}

func textArray(p arrayProbe[string]) postgres.TextArray {
	return p.array(func(e []*string) any { return postgres.NewTextArrayWithNulls(e) },
		func(v ...string) any { return postgres.NewTextArray(v...) }).(postgres.TextArray)
}

func bigIntArray(p arrayProbe[int64]) postgres.BigIntArray {
	return p.array(func(e []*int64) any { return postgres.NewBigIntArrayWithNulls(e) },
		func(v ...int64) any { return postgres.NewBigIntArray(v...) }).(postgres.BigIntArray)
}

func uuidArray(p arrayProbe[uuid.UUID]) postgres.UUIDArray {
	return p.array(func(e []*uuid.UUID) any { return postgres.NewUUIDArrayWithNulls(e) },
		func(v ...uuid.UUID) any { return postgres.NewUUIDArray(v...) }).(postgres.UUIDArray)
}

// arrayElems reads every element of an array back through Len and At, with
// nil for a NULL element, and checks that At returns the zero value for one.
func arrayElems[E comparable](t *testing.T, n int, at func(int) (E, bool)) []*E {
	t.Helper()
	got := make([]*E, n)
	for i := range n {
		value, ok := at(i)
		if !ok {
			var zero E
			assert.Equal(t, zero, value, "a NULL element reads as the zero value")
			continue
		}
		got[i] = &value
	}
	return got
}

// The accessors return every element as it was given, with NULL elements
// reported apart from zero values, and Format returns the text PostgreSQL
// prints.
func TestArrayProbesElementsAndText(t *testing.T) {
	for _, p := range textArrayProbeValues {
		a := textArray(p)
		assert.Equal(t, normalizedElems(p.elems), arrayElems(t, a.Len(), a.At), "text[] %s", p.name)
		assert.Equal(t, p.text, postgres.FormatTextArray(a), "text[] %s", p.name)
	}
	for _, p := range bigIntArrayProbeValues {
		a := bigIntArray(p)
		assert.Equal(t, normalizedElems(p.elems), arrayElems(t, a.Len(), a.At), "bigint[] %s", p.name)
		assert.Equal(t, p.text, postgres.FormatBigIntArray(a), "bigint[] %s", p.name)
	}
	for _, p := range uuidArrayProbeValues {
		a := uuidArray(p)
		assert.Equal(t, normalizedElems(p.elems), arrayElems(t, a.Len(), a.At), "uuid[] %s", p.name)
		assert.Equal(t, p.text, postgres.FormatUUIDArray(a), "uuid[] %s", p.name)
	}
}

// normalizedElems returns a non-nil slice, so that the empty probe compares
// with what arrayElems returns.
func normalizedElems[E any](elems []*E) []*E {
	if elems == nil {
		return []*E{}
	}
	return elems
}

// Every array has one representation, so reflect.DeepEqual, which
// assert.Equal uses, compares arrays by their elements: the empty array is
// the zero value however it is built, and NewXArrayWithNulls without nil
// pointers equals NewXArray.
func TestArrayConstructorsAreCanonical(t *testing.T) {
	assert.Equal(t, postgres.TextArray{}, postgres.NewTextArray())
	assert.Equal(t, postgres.TextArray{}, postgres.NewTextArray([]string{}...))
	assert.Equal(t, postgres.TextArray{}, postgres.NewTextArrayWithNulls(nil))
	assert.Equal(t, postgres.TextArray{}, postgres.NewTextArrayWithNulls([]*string{}))
	assert.Equal(t, postgres.NewTextArray("a", ""), postgres.NewTextArrayWithNulls([]*string{elem("a"), elem("")}))
	assert.NotEqual(t, postgres.NewTextArray(""), postgres.NewTextArrayWithNulls([]*string{nil}), "a NULL element is not the empty string")
	assert.NotEqual(t, postgres.NewTextArray("NULL"), postgres.NewTextArrayWithNulls([]*string{nil}), `a NULL element is not "NULL"`)
	assert.NotEqual(t, postgres.TextArray{}, postgres.NewTextArrayWithNulls([]*string{nil}), "an array of one NULL element is not empty")

	assert.Equal(t, postgres.BigIntArray{}, postgres.NewBigIntArray())
	assert.Equal(t, postgres.BigIntArray{}, postgres.NewBigIntArrayWithNulls(nil))
	assert.Equal(t, postgres.NewBigIntArray(0, 1), postgres.NewBigIntArrayWithNulls([]*int64{elem(int64(0)), elem(int64(1))}))
	assert.NotEqual(t, postgres.NewBigIntArray(0), postgres.NewBigIntArrayWithNulls([]*int64{nil}), "a NULL element is not 0")

	assert.Equal(t, postgres.UUIDArray{}, postgres.NewUUIDArray())
	assert.Equal(t, postgres.UUIDArray{}, postgres.NewUUIDArrayWithNulls(nil))
	assert.Equal(t, postgres.NewUUIDArray(uuid.Nil), postgres.NewUUIDArrayWithNulls([]*uuid.UUID{elem(uuid.Nil)}))
	assert.NotEqual(t, postgres.NewUUIDArray(uuid.Nil), postgres.NewUUIDArrayWithNulls([]*uuid.UUID{nil}), "a NULL element is not uuid.Nil")
}

// The constructors copy their arguments, so changing the caller's slice or
// the values its pointers refer to afterwards does not change the array.
func TestArrayConstructorsCopyArguments(t *testing.T) {
	texts := []string{"a", "b"}
	text := postgres.NewTextArray(texts...)
	texts[0] = "changed"
	s := "c"
	textWithNulls := postgres.NewTextArrayWithNulls([]*string{&s, nil})
	s = "changed"
	assert.Equal(t, "{a,b}", postgres.FormatTextArray(text))
	assert.Equal(t, "{c,NULL}", postgres.FormatTextArray(textWithNulls))

	ints := []int64{1, 2}
	bigInts := postgres.NewBigIntArray(ints...)
	ints[0] = 9
	n := int64(3)
	pointers := []*int64{&n, nil}
	bigIntsWithNulls := postgres.NewBigIntArrayWithNulls(pointers)
	n = 9
	pointers[1] = &n
	assert.Equal(t, "{1,2}", postgres.FormatBigIntArray(bigInts))
	assert.Equal(t, "{3,NULL}", postgres.FormatBigIntArray(bigIntsWithNulls))

	ids := []uuid.UUID{testUUID}
	uuids := postgres.NewUUIDArray(ids...)
	ids[0] = uuid.Nil
	id := testUUID
	uuidsWithNulls := postgres.NewUUIDArrayWithNulls([]*uuid.UUID{&id})
	id[0] = 0
	assert.Equal(t, "{"+uuidText+"}", postgres.FormatUUIDArray(uuids))
	assert.Equal(t, "{"+uuidText+"}", postgres.FormatUUIDArray(uuidsWithNulls))
}

// At panics for an index out of range, as a slice does, rather than reporting
// a NULL element.
func TestArrayAtOutOfRangePanics(t *testing.T) {
	text := postgres.NewTextArray("a")
	assert.Panics(t, func() { text.At(1) })
	assert.Panics(t, func() { text.At(-1) })
	assert.Panics(t, func() { postgres.TextArray{}.At(0) })
	assert.Panics(t, func() { postgres.NewBigIntArrayWithNulls([]*int64{nil}).At(1) })
	assert.Panics(t, func() { postgres.UUIDArray{}.At(0) })
}

// arraySources returns the sources a Scan function accepts for an array:
// its text as a string and as a []byte, and the exact array.
func arraySources(text string, exact any) map[string]any {
	return map[string]any{"string": text, "[]byte": []byte(text), "exact array": exact}
}

// Scanning the text PostgreSQL prints, as a string or a []byte, returns the
// probe's array, and the Scan functions accept an exact array.
func TestScanArrayFunctionsAcceptProbes(t *testing.T) {
	for _, p := range textArrayProbeValues {
		for name, src := range arraySources(p.text, textArray(p)) {
			var got postgres.TextArray
			require.NoError(t, postgres.ScanTextArray(&got, src), "text[] %s from %s", p.name, name)
			assert.Equal(t, textArray(p), got, "text[] %s from %s", p.name, name)
		}
	}
	for _, p := range bigIntArrayProbeValues {
		for name, src := range arraySources(p.text, bigIntArray(p)) {
			var got postgres.BigIntArray
			require.NoError(t, postgres.ScanBigIntArray(&got, src), "bigint[] %s from %s", p.name, name)
			assert.Equal(t, bigIntArray(p), got, "bigint[] %s from %s", p.name, name)
		}
	}
	for _, p := range uuidArrayProbeValues {
		for name, src := range arraySources(p.text, uuidArray(p)) {
			var got postgres.UUIDArray
			require.NoError(t, postgres.ScanUUIDArray(&got, src), "uuid[] %s from %s", p.name, name)
			assert.Equal(t, uuidArray(p), got, "uuid[] %s from %s", p.name, name)
		}
	}
}

// Scan copies the driver's buffer: reusing it afterwards, as drivers do for
// the next row, does not change the scanned array.
func TestScanArrayDoesNotRetainBuffer(t *testing.T) {
	buf := []byte(`{"a b",c}`)
	var text postgres.TextArray
	require.NoError(t, postgres.ScanTextArray(&text, buf))
	copy(buf, `{"x y",z}`)
	assert.Equal(t, postgres.NewTextArray("a b", "c"), text)
}

// arrayFramingRejects returns array texts around elem, a valid element that
// holds arrayLeak, which every Scan function rejects for their framing:
// PostgreSQL prints none of them, though it accepts some as input.
func arrayFramingRejects(elem string) map[string]string {
	return map[string]string{
		"no braces":                elem,
		"missing closing brace":    "{" + elem,
		"missing opening brace":    elem + "}",
		"lower bound 0":            "[0:0]={" + elem + "}",
		"explicit lower bound 1":   "[1:1]={" + elem + "}",
		"two dimensions":           "{{" + elem + "},{" + elem + "}}",
		"nested single element":    "{{" + elem + "}}",
		"two dimensions decorated": "[1:1][1:1]={{" + elem + "}}",
		"space before element":     "{ " + elem + "}",
		"space after element":      "{" + elem + " }",
		"space after comma":        "{" + elem + ", " + elem + "}",
		"space before brace":       " {" + elem + "}",
		"space after brace":        "{" + elem + "} ",
		"trailing comma":           "{" + elem + ",}",
		"leading comma":            "{," + elem + "}",
		"empty element":            "{" + elem + ",," + elem + "}",
		"lower-case null":          "{null," + elem + "}",
		"title-case null":          "{Null," + elem + "}",
		"two arrays":               "{" + elem + "}{" + elem + "}",
		"closing brace inside":     "{" + elem + "}" + elem + "}",
		"parenthesized row":        "(" + elem + ")",
		"json array":               "[" + elem + "]",
	}
}

// withFramingRejects adds the framing rejects around elem to rejects.
func withFramingRejects(elem string, rejects map[string]string) map[string]string {
	for name, text := range arrayFramingRejects(elem) {
		rejects[name] = text
	}
	return rejects
}

// textArrayRejects are array texts that ScanTextArray rejects, each holding
// arrayLeak. Several of them are text PostgreSQL accepts as input but never
// prints.
var textArrayRejects = withFramingRejects("a"+arrayLeak, map[string]string{
	"tab inside element":         "{a\t" + arrayLeak + "}",
	"comma only":                 "{,}",
	"unneeded quotes":            `{"` + arrayLeak + `"}`,
	"unneeded quotes on NULLS":   `{"NULLS` + arrayLeak + `"}`,
	"unterminated element quote": `{"` + arrayLeak + " x}",
	"escaped closing quote":      `{"` + arrayLeak + ` \"}`,
	"text after closing quote":   `{"` + arrayLeak + ` "x}`,
	"quote inside element":       "{a\"" + arrayLeak + "}",
	"backslash inside element":   `{a\` + arrayLeak + "}",
	"escape of ordinary byte":    `{"\a ` + arrayLeak + `"}`,
	"trailing backslash":         `{" ` + arrayLeak + `\`,
	"quoted element then brace":  `{" ` + arrayLeak + `"}}`,
	"unclosed after elements":    `{"",NULL,` + arrayLeak + `,"null"`,
	"quoted element then quote":  `{" ` + arrayLeak + `""}`,
	"unquoted empty after quote": `{" ` + arrayLeak + `",}`,
})

var bigIntArrayRejects = withFramingRejects(arrayLeak, map[string]string{
	"leading plus":         "{+" + arrayLeak + "}",
	"leading zero":         "{0" + arrayLeak + "}",
	"negative zero":        "{-0," + arrayLeak + "}",
	"fraction":             "{" + arrayLeak + ".5}",
	"exponent notation":    "{" + arrayLeak + "e3}",
	"hex":                  "{0x" + arrayLeak + "}",
	"underscore":           "{1_" + arrayLeak + "}",
	"quoted bigint":        `{"` + arrayLeak + `"}`,
	"above max":            "{9223372036854775808," + arrayLeak + "}",
	"below min":            "{-9223372036854775809," + arrayLeak + "}",
	"word":                 "{abc" + arrayLeak + "}",
	"text element":         `{"a b",` + arrayLeak + "}",
	"numeric element text": "{" + arrayLeak + ".0}",
})

var uuidArrayRejects = withFramingRejects("6ba7"+arrayLeak+"-9dad-11d1-80b4-00c04fd430c8", map[string]string{
	"upper-case":         "{6BA7" + arrayLeak + "-9DAD-11D1-80B4-00C04FD430C8}",
	"no hyphens":         "{6ba7" + arrayLeak + "9dad11d180b400c04fd430c8}",
	"urn":                "{urn:uuid:6ba7" + arrayLeak + "-9dad-11d1-80b4-00c04fd430c8}",
	"quoted uuid":        `{"6ba7` + arrayLeak + `-9dad-11d1-80b4-00c04fd430c8"}`,
	"misplaced hyphens":  "{6ba7" + arrayLeak + "9-dad1-1d18-0b40-0c04fd430c8}",
	"non-hex digit":      "{6ba7" + arrayLeak + "-9dad-11d1-80b4-00c04fd430cg}",
	"short":              "{6ba7" + arrayLeak + "-9dad-11d1-80b4-00c04fd430c}",
	"integer element":    "{" + arrayLeak + "}",
	"hyphenated garbage": "{6ba7" + arrayLeak + "-9dad-11d1-80b4-00c04fd430c8-}",
})

// commonArrayRejects are sources every Scan function rejects by type or for
// having no array text.
func commonArrayRejects() map[string]any {
	return map[string]any{
		"blank array string":    "",
		"blank array bytes":     []byte{},
		"typed nil array bytes": []byte(nil),
		"nil":                   nil,
		"int64 scalar":          int64(7319),
		"bool scalar":           true,
		"string slice":          []string{arrayLeak},
		"int64 slice":           []int64{7319},
		"uuid slice":            []uuid.UUID{testUUID},
		"single uuid":           testUUID,
		"ColumnValue":           sqlext.NewColumnValue(postgres.NewTextArray(arrayLeak)),
	}
}

// Each Scan function rejects text PostgreSQL does not print for its type, the
// other array types and every other type, with an error that wraps
// ErrColumnType and does not quote the text, and leaves *dst as it was.
func TestScanArrayFunctionsReject(t *testing.T) {
	text := postgres.NewTextArray("keep")
	bigInts := postgres.NewBigIntArray(1)
	uuids := postgres.NewUUIDArray(testUUID)
	type scanCase struct {
		scan    func(any) (any, error)
		initial any
		rejects map[string]any
	}
	cases := map[string]scanCase{
		"text[]":   {scanFrom(postgres.ScanTextArray, text), text, withStrings(textArrayRejects, "bigint[] source", bigInts, uuids)},
		"bigint[]": {scanFrom(postgres.ScanBigIntArray, bigInts), bigInts, withStrings(bigIntArrayRejects, "text[] source", text, uuids)},
		"uuid[]":   {scanFrom(postgres.ScanUUIDArray, uuids), uuids, withStrings(uuidArrayRejects, "text[] source", text, bigInts)},
	}
	for typeName, c := range cases {
		for name, src := range c.rejects {
			t.Run(typeName+" "+name, func(t *testing.T) {
				got, err := c.scan(src)
				require.ErrorIs(t, err, sqlext.ErrColumnType)
				assert.NotContains(t, err.Error(), arrayLeak, "errors must not quote the value")
				assert.Equal(t, c.initial, got, "a rejected source leaves *dst as it was")
			})
		}
	}
}

// withStrings returns the rejected texts as string and []byte sources, the
// common rejects, and two exact arrays of other types.
func withStrings(texts map[string]string, otherName string, other, another any) map[string]any {
	srcs := commonArrayRejects()
	for name, text := range texts {
		srcs[name] = text
		srcs[name+" as []byte"] = []byte(text)
	}
	srcs[otherName] = other
	srcs["another array type"] = another
	return srcs
}

// scanFrom scans into a copy of initial, so each call starts from the same
// valid value, and returns the copy as Scan left it.
func scanFrom[T any](scan func(*T, any) error, initial T) func(any) (any, error) {
	return func(src any) (any, error) {
		dst := initial
		err := scan(&dst, src)
		return dst, err
	}
}

// Any text ScanTextArray accepts is the text FormatTextArray returns for the
// result, so that one text reads as each array and the array writes back as
// that text.
func FuzzScanTextArrayIsCanonical(f *testing.F) {
	for _, p := range textArrayProbeValues {
		f.Add(p.text)
	}
	for _, text := range textArrayRejects {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		var a postgres.TextArray
		if err := postgres.ScanTextArray(&a, text); err != nil {
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			return
		}
		assert.Equal(t, text, postgres.FormatTextArray(a))
	})
}

// Any strings format as text that ScanTextArray reads back as the same
// elements, NULL elements included.
func FuzzTextArrayRoundTrip(f *testing.F) {
	f.Add("", "NULL", true)
	f.Add(`a "b"`, `\{,}`, false)
	f.Add(" \t\n", "null", true)
	f.Fuzz(func(t *testing.T, first, second string, thirdNull bool) {
		elems := []*string{&first, &second, nil}
		if !thirdNull {
			elems[2] = elem("third")
		}
		want := postgres.NewTextArrayWithNulls(elems)
		var got postgres.TextArray
		require.NoError(t, postgres.ScanTextArray(&got, postgres.FormatTextArray(want)))
		assert.Equal(t, want, got)
	})
}
