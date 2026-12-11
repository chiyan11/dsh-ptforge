// Package xmltree is an order-preserving XML tree with the exact
// serialisation rules of Python's xml.etree.ElementTree.
//
// Packet Tracer files are whitespace-sensitive: the indentation lives in text
// nodes and ElementTree writes <TAG /> for empty elements.  The Go standard
// library's encoding/xml decoder/encoder would normalise both, so the tree is
// parsed here and rendered by hand; TestRoundTrip pins byte equality against
// the reference files produced by the Python engine.
package xmltree

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Node is one XML element.
type Node struct {
	Name     string
	Attrs    []Attr
	Text     string // character data before the first child
	Children []*Node
	Tail     string // character data after this element, owned by the parent
}

// Attr is one attribute in document order.
type Attr struct {
	Name  string
	Value string
}

// Parse builds a tree from an XML document.
func Parse(data []byte) (*Node, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var stack []*Node
	var root *Node
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &Node{Name: qualified(t.Name)}
			for _, a := range t.Attr {
				n.Attrs = append(n.Attrs, Attr{Name: qualified(a.Name), Value: a.Value})
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("xmltree: multiple root elements")
				}
				root = n
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("xmltree: unbalanced end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				continue
			}
			parent := stack[len(stack)-1]
			if len(parent.Children) == 0 {
				parent.Text += string(t)
			} else {
				parent.Children[len(parent.Children)-1].Tail += string(t)
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			// ElementTree's default parser drops comments, PIs and directives.
		}
	}
	if root == nil {
		return nil, errors.New("xmltree: empty document")
	}
	if len(stack) != 0 {
		return nil, errors.New("xmltree: unexpected EOF")
	}
	return root, nil
}

func qualified(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// Serialize renders the tree the way ET.tostring(root, encoding="utf-8") does.
func Serialize(root *Node) []byte {
	var b bytes.Buffer
	writeNode(&b, root, true)
	return b.Bytes()
}

func writeNode(b *bytes.Buffer, n *Node, isRoot bool) {
	b.WriteByte('<')
	b.WriteString(n.Name)
	for _, a := range n.Attrs {
		b.WriteByte(' ')
		b.WriteString(a.Name)
		b.WriteString("=\"")
		escapeAttrib(b, a.Value)
		b.WriteByte('"')
	}
	if n.Text == "" && len(n.Children) == 0 {
		b.WriteString(" />")
	} else {
		b.WriteByte('>')
		escapeCData(b, n.Text)
		for _, c := range n.Children {
			writeNode(b, c, false)
		}
		b.WriteString("</")
		b.WriteString(n.Name)
		b.WriteByte('>')
	}
	b.WriteString(n.Tail)
	_ = isRoot
}

func escapeCData(b *bytes.Buffer, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
}

func escapeAttrib(b *bytes.Buffer, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\r':
			b.WriteString("&#13;")
		case '\n':
			b.WriteString("&#10;")
		case '\t':
			b.WriteString("&#09;")
		default:
			b.WriteRune(r)
		}
	}
}

// --- queries ---------------------------------------------------------------

// ChildrenNamed returns direct children with the given tag.
func (n *Node) ChildrenNamed(name string) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// Child returns the first direct child with the given tag.
func (n *Node) Child(name string) *Node {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Find resolves a slash separated path of tag names (like ElementTree.find).
func (n *Node) Find(path string) *Node {
	if path == "" {
		return n
	}
	cur := n
	for _, part := range strings.Split(path, "/") {
		cur = cur.Child(part)
		if cur == nil {
			return nil
		}
	}
	return cur
}

// FindAll resolves a slash separated path, returning every match in document
// order (like ElementTree.findall).
func (n *Node) FindAll(path string) []*Node {
	parts := strings.Split(path, "/")
	current := []*Node{n}
	for _, part := range parts {
		var next []*Node
		for _, parent := range current {
			next = append(next, parent.ChildrenNamed(part)...)
		}
		current = next
		if len(current) == 0 {
			return nil
		}
	}
	return current
}

// Iter walks this node and all descendants with the given tag, in document
// order (ElementTree.iter).
func (n *Node) Iter(name string) []*Node {
	var out []*Node
	var walk func(*Node)
	walk = func(cur *Node) {
		if name == "" || cur.Name == name {
			out = append(out, cur)
		}
		for _, c := range cur.Children {
			walk(c)
		}
	}
	walk(n)
	return out
}

// FindText returns the stripped text of the first matching descendant
// (ElementTree.findtext).
func (n *Node) FindText(path string) string {
	if found := n.Find(path); found != nil {
		return found.Text
	}
	return ""
}

// Get returns an attribute value, or "" when absent.
func (n *Node) Get(name string) string {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

// Has reports whether the attribute exists.
func (n *Node) Has(name string) bool {
	for _, a := range n.Attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// Set sets (or replaces) an attribute, keeping existing attribute order.
func (n *Node) Set(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, Attr{Name: name, Value: value})
}

// Append adds a child at the end and returns it.
func (n *Node) Append(child *Node) *Node {
	n.Children = append(n.Children, child)
	return child
}

// NewChild appends a new empty child.
func (n *Node) NewChild(name string) *Node { return n.Append(&Node{Name: name}) }

// Remove detaches the first child equal to target.
func (n *Node) Remove(target *Node) bool {
	for i, c := range n.Children {
		if c == target {
			n.Children = append(n.Children[:i], n.Children[i+1:]...)
			return true
		}
	}
	return false
}

// ClearChildren removes every child.
func (n *Node) ClearChildren() { n.Children = nil }

// InsertChild inserts child at index.
func (n *Node) InsertChild(index int, child *Node) {
	if index < 0 || index > len(n.Children) {
		n.Append(child)
		return
	}
	n.Children = append(n.Children, nil)
	copy(n.Children[index+1:], n.Children[index:])
	n.Children[index] = child
}

// Clone deep-copies the subtree.
func (n *Node) Clone() *Node {
	out := &Node{Name: n.Name, Text: n.Text, Tail: n.Tail}
	out.Attrs = append(out.Attrs, n.Attrs...)
	for _, c := range n.Children {
		out.Children = append(out.Children, c.Clone())
	}
	return out
}

// IndexOf returns the position of child in n.Children.
func (n *Node) IndexOf(child *Node) int {
	for i, c := range n.Children {
		if c == child {
			return i
		}
	}
	return -1
}

// String is a debug helper.
func (n *Node) String() string { return fmt.Sprintf("<%s>", n.Name) }
