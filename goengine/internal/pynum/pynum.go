// Package pynum reproduces the two places where Python's text and JSON
// output differ from Go's defaults: _num() turns numeric strings into int or
// float, and json.dumps prints those numbers the way repr() does.
package pynum

import (
	"strconv"
	"strings"
)

// Kind is the Python type _num() would have produced.
type Kind int

const (
	// Null is an absent value (None).
	Null Kind = iota
	// Int is a Python int.
	Int
	// Float is a Python float.
	Float
	// Str is a non-numeric string kept verbatim.
	Str
)

// Num is an optional number that marshals like Python's json module.
type Num struct {
	Kind Kind
	I    int64
	F    float64
	S    string
}

// FromText implements ptforge.cli._num.
func FromText(value *string) Num {
	if value == nil || *value == "" {
		return Num{Kind: Null}
	}
	text := strings.TrimSpace(*value)
	if text == "" {
		return Num{Kind: Str, S: *value}
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		if f == float64(int64(f)) && f >= -9.223372036854776e18 && f <= 9.223372036854776e18 {
			return Num{Kind: Int, I: int64(f)}
		}
		return Num{Kind: Float, F: f}
	}
	return Num{Kind: Str, S: *value}
}

// IntOf builds an int Num.
func IntOf(v int64) Num { return Num{Kind: Int, I: v} }

// String renders the value the way Python's print() would.
func (n Num) String() string {
	switch n.Kind {
	case Int:
		return strconv.FormatInt(n.I, 10)
	case Float:
		return FormatFloat(n.F)
	case Str:
		return n.S
	default:
		return "None"
	}
}

// FormatFloat matches repr(float) closely enough for coordinates.
func FormatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// MarshalJSON emits the Python json.dumps representation.
func (n Num) MarshalJSON() ([]byte, error) {
	switch n.Kind {
	case Int:
		return []byte(strconv.FormatInt(n.I, 10)), nil
	case Float:
		return []byte(FormatFloat(n.F)), nil
	case Str:
		return []byte(strconv.Quote(n.S)), nil
	default:
		return []byte("null"), nil
	}
}
