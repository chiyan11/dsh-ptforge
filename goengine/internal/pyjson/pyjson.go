// Package pyjson reproduces the parts of Python's json.dumps(indent=2) and
// repr() that the Go engine needs to stay byte-identical with ptforge/cli.py.
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Kind tags a Value.
type Kind int

// The JSON kinds a Value can hold.
const (
	KNull Kind = iota
	KBool
	KInt
	KFloat
	KStr
	KArr
	KObj
)

// Value is one JSON value, in document order for objects.
type Value struct {
	K Kind
	B bool
	I int64
	F float64
	S string
	A []Value
	O *Object
}

// Object is a JSON object that remembers insertion order.
type Object struct {
	Keys []string
	Vals map[string]Value
}

// NewObject returns an empty ordered object.
func NewObject() *Object { return &Object{Vals: map[string]Value{}} }

// Set inserts or replaces a key, appending new keys at the end.
func (o *Object) Set(key string, value Value) {
	if o.Vals == nil {
		o.Vals = map[string]Value{}
	}
	if _, ok := o.Vals[key]; !ok {
		o.Keys = append(o.Keys, key)
	}
	o.Vals[key] = value
}

// Get returns the value stored under key.
func (o *Object) Get(key string) (Value, bool) {
	value, ok := o.Vals[key]
	return value, ok
}

// Has reports whether key is present.
func (o *Object) Has(key string) bool { _, ok := o.Vals[key]; return ok }

// Len returns the number of keys.
func (o *Object) Len() int { return len(o.Keys) }

// Null is a JSON null.
func Null() Value { return Value{K: KNull} }

// Bool is a JSON boolean.
func Bool(b bool) Value { return Value{K: KBool, B: b} }

// Int is a JSON integer.
func Int(n int64) Value { return Value{K: KInt, I: n} }

// Float is a JSON float.
func Float(f float64) Value { return Value{K: KFloat, F: f} }

// Str is a JSON string.
func Str(s string) Value { return Value{K: KStr, S: s} }

// Arr is a JSON array.
func Arr(items []Value) Value { return Value{K: KArr, A: items} }

// Obj wraps an ordered object as a Value.
func Obj(o *Object) Value { return Value{K: KObj, O: o} }

// StrPtr renders an optional string as a JSON string or null.
func StrPtr(s *string) Value {
	if s == nil {
		return Null()
	}
	return Str(*s)
}

// IsNull reports whether v is JSON null.
func (v Value) IsNull() bool { return v.K == KNull }

// StringValue returns the string payload, or "" for other kinds.
func (v Value) StringValue() string {
	if v.K == KStr {
		return v.S
	}
	return ""
}

// Items returns the array elements (nil for other kinds).
func (v Value) Items() []Value {
	if v.K == KArr {
		return v.A
	}
	return nil
}

// ObjectValue returns the wrapped object (nil for other kinds).
func (v Value) ObjectValue() *Object {
	if v.K == KObj {
		return v.O
	}
	return nil
}

// Field returns obj[key] for an object value.
func (v Value) Field(key string) (Value, bool) {
	if v.K != KObj || v.O == nil {
		return Null(), false
	}
	return v.O.Get(key)
}

// Truthy is Python's truth test (None/False/0/""/[]/{} are falsy).
func (v Value) Truthy() bool {
	switch v.K {
	case KNull:
		return false
	case KBool:
		return v.B
	case KInt:
		return v.I != 0
	case KFloat:
		return v.F != 0
	case KStr:
		return v.S != ""
	case KArr:
		return len(v.A) > 0
	case KObj:
		return v.O != nil && len(v.O.Keys) > 0
	}
	return false
}

// NumEquals compares two numbers the way Python does (10 == 10.0).
func NumEquals(left, right Value) bool {
	ln, lok := asFloat(left)
	rn, rok := asFloat(right)
	if !lok || !rok {
		return false
	}
	return ln == rn
}

func asFloat(v Value) (float64, bool) {
	switch v.K {
	case KInt:
		return float64(v.I), true
	case KFloat:
		return v.F, true
	}
	return 0, false
}

// Equal is Python's == for the JSON scalars this engine builds.
func Equal(left, right Value) bool {
	if left.K == KNull || right.K == KNull {
		return left.K == right.K
	}
	if (left.K == KBool) != (right.K == KBool) {
		return false
	}
	if left.K == KBool {
		return left.B == right.B
	}
	if isNum(left) && isNum(right) {
		return NumEquals(left, right)
	}
	if left.K != right.K {
		return false
	}
	if left.K == KStr {
		return left.S == right.S
	}
	return false
}

func isNum(v Value) bool { return v.K == KInt || v.K == KFloat }

// Dump renders v exactly like json.dumps(v, ensure_ascii=False, indent=2).
func (v Value) Dump(indent int) string {
	buf := &bytes.Buffer{}
	v.dump(buf, indent)
	return buf.String()
}

// DumpCompact renders v like json.dumps(v, ensure_ascii=False) with Python's
// default separators (", " and ": "), which is what ptforge.guitool prints.
func (v Value) DumpCompact() string {
	buf := &bytes.Buffer{}
	v.dumpCompact(buf)
	return buf.String()
}

func (v Value) dumpCompact(buf *bytes.Buffer) {
	switch v.K {
	case KNull:
		buf.WriteString("null")
	case KBool:
		if v.B {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case KInt:
		buf.WriteString(strconv.FormatInt(v.I, 10))
	case KFloat:
		buf.WriteString(PyFloat(v.F))
	case KStr:
		buf.WriteString(Quote(v.S))
	case KArr:
		buf.WriteByte('[')
		for i, item := range v.A {
			if i > 0 {
				buf.WriteString(", ")
			}
			item.dumpCompact(buf)
		}
		buf.WriteByte(']')
	case KObj:
		buf.WriteByte('{')
		if v.O != nil {
			for i, key := range v.O.Keys {
				if i > 0 {
					buf.WriteString(", ")
				}
				buf.WriteString(Quote(key))
				buf.WriteString(": ")
				v.O.Vals[key].dumpCompact(buf)
			}
		}
		buf.WriteByte('}')
	}
}

// MarshalJSON lets a Value be stored inside ordinary structs.
func (v Value) MarshalJSON() ([]byte, error) { return []byte(v.Dump(0)), nil }

func (v Value) dump(buf *bytes.Buffer, indent int) {
	switch v.K {
	case KNull:
		buf.WriteString("null")
	case KBool:
		if v.B {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case KInt:
		buf.WriteString(strconv.FormatInt(v.I, 10))
	case KFloat:
		buf.WriteString(PyFloat(v.F))
	case KStr:
		buf.WriteString(Quote(v.S))
	case KArr:
		if len(v.A) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, item := range v.A {
			buf.WriteString(strings.Repeat(" ", indent+2))
			item.dump(buf, indent+2)
			if i < len(v.A)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(strings.Repeat(" ", indent))
		buf.WriteByte(']')
	case KObj:
		if v.O == nil || len(v.O.Keys) == 0 {
			buf.WriteString("{}")
			return
		}
		buf.WriteString("{\n")
		for i, key := range v.O.Keys {
			buf.WriteString(strings.Repeat(" ", indent+2))
			buf.WriteString(Quote(key))
			buf.WriteString(": ")
			v.O.Vals[key].dump(buf, indent+2)
			if i < len(v.O.Keys)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(strings.Repeat(" ", indent))
		buf.WriteByte('}')
	}
}

// Quote renders a Python json.dumps string literal (ensure_ascii=False).
func Quote(s string) string {
	buf := &strings.Builder{}
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString("\\\"")
		case '\\':
			buf.WriteString("\\\\")
		case '\n':
			buf.WriteString("\\n")
		case '\r':
			buf.WriteString("\\r")
		case '\t':
			buf.WriteString("\\t")
		case '\b':
			buf.WriteString("\\b")
		case '\f':
			buf.WriteString("\\f")
		default:
			if r < 0x20 {
				fmt.Fprintf(buf, "\\u%04x", r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return buf.String()
}

// PyFloat renders a float the way Python's repr does.
func PyFloat(f float64) string {
	text := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eEnN") {
		text += ".0"
	}
	return text
}

// Repr renders v exactly like Python's repr().
func (v Value) Repr() string {
	switch v.K {
	case KNull:
		return "None"
	case KBool:
		if v.B {
			return "True"
		}
		return "False"
	case KInt:
		return strconv.FormatInt(v.I, 10)
	case KFloat:
		return PyFloat(v.F)
	case KStr:
		return ReprString(v.S)
	case KArr:
		parts := make([]string, len(v.A))
		for i, item := range v.A {
			parts[i] = item.Repr()
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case KObj:
		if v.O == nil {
			return "{}"
		}
		parts := make([]string, 0, len(v.O.Keys))
		for _, key := range v.O.Keys {
			parts = append(parts, ReprString(key)+": "+v.O.Vals[key].Repr())
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "None"
}

// ReprString renders a string the way Python's repr() does.
func ReprString(s string) string {
	quote := byte('\'')
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	buf := &strings.Builder{}
	buf.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote):
			buf.WriteByte('\\')
			buf.WriteRune(r)
		case r == '\\':
			buf.WriteString("\\\\")
		case r == '\n':
			buf.WriteString("\\n")
		case r == '\r':
			buf.WriteString("\\r")
		case r == '\t':
			buf.WriteString("\\t")
		case r < 0x20:
			fmt.Fprintf(buf, "\\x%02x", r)
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte(quote)
	return buf.String()
}

// Decode parses JSON text, preserving object key order and number literals.
func Decode(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := decodeValue(dec)
	if err != nil {
		return Null(), err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Null(), fmt.Errorf("trailing data after JSON value")
	}
	return value, nil
}

func decodeValue(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return Null(), err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch byte(t) {
		case '{':
			obj := NewObject()
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return Null(), err
				}
				key, ok := keyTok.(string)
				if !ok {
					return Null(), fmt.Errorf("object key is not a string")
				}
				value, err := decodeValue(dec)
				if err != nil {
					return Null(), err
				}
				obj.Set(key, value)
			}
			if _, err := dec.Token(); err != nil {
				return Null(), err
			}
			return Obj(obj), nil
		case '[':
			items := []Value{}
			for dec.More() {
				value, err := decodeValue(dec)
				if err != nil {
					return Null(), err
				}
				items = append(items, value)
			}
			if _, err := dec.Token(); err != nil {
				return Null(), err
			}
			return Arr(items), nil
		}
	case string:
		return Str(t), nil
	case json.Number:
		raw := string(t)
		if !strings.ContainsAny(raw, ".eE") {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				return Int(n), nil
			}
		}
		f, err := t.Float64()
		if err != nil {
			return Null(), err
		}
		return Float(f), nil
	case bool:
		return Bool(t), nil
	case nil:
		return Null(), nil
	}
	return Null(), fmt.Errorf("unsupported JSON token %v", tok)
}
