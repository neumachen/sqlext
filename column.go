package sqlext

// Column is the name of a result column. It is a defined string type, not an
// alias for string. Bindings and mapped rows match names exactly, including
// case.
type Column string

// String returns the column name.
func (c Column) String() string {
	return string(c)
}

// Columns is a list of column names.
type Columns []Column

// HasColumn reports whether c contains column, compared exactly.
func (c Columns) HasColumn(column Column) bool {
	found := false
	for i := range c {
		if found = c[i] == column; found {
			return found
		}
	}
	return found
}
