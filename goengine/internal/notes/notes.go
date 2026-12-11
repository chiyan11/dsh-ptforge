// Package notes ports ptforge/notes.py: canvas annotations live under
// PHYSICALWORKSPACE/NOTES/NOTE with a stacking Z and a cluster id.
package notes

import (
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"

	"dsh-ptforge/goengine/internal/edit"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors NoteError.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

func container(root *xmltree.Node) (*xmltree.Node, error) {
	workspace := root.Child("PHYSICALWORKSPACE")
	if workspace == nil {
		return nil, &Error{Message: "file has no PHYSICALWORKSPACE element"}
	}
	notes := workspace.Child("NOTES")
	if notes == nil {
		notes = workspace.NewChild("NOTES")
	}
	return notes, nil
}

func floatText(node *xmltree.Node, tag string) float64 {
	text := node.FindText(tag)
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return 0
	}
	return value
}

func textOf(note *xmltree.Node) string {
	element := note.Child("TEXT")
	if element == nil {
		return ""
	}
	return element.Text
}

func formatG(value float64) string { return strconv.FormatFloat(value, 'g', 6, 64) }

// Notes lists canvas annotations in document order.
func Notes(root *xmltree.Node) []pyjson.Value {
	workspace := root.Child("PHYSICALWORKSPACE")
	if workspace == nil {
		return []pyjson.Value{}
	}
	container := workspace.Child("NOTES")
	if container == nil {
		return []pyjson.Value{}
	}
	out := []pyjson.Value{}
	for _, note := range container.ChildrenNamed("NOTE") {
		item := pyjson.NewObject()
		item.Set("uuid", pyjson.Str(note.Get("uuid")))
		item.Set("x", pyjson.Float(floatText(note, "X")))
		item.Set("y", pyjson.Float(floatText(note, "Y")))
		item.Set("z", pyjson.Float(floatText(note, "Z")))
		item.Set("text", pyjson.Str(textOf(note)))
		out = append(out, pyjson.Obj(item))
	}
	return out
}

func uuid4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// AddNote appends a canvas note, optionally anchored next to a device.
func AddNote(root *xmltree.Node, text string, x, y float64, z *float64, anchor *string, dx, dy float64) (pyjson.Value, error) {
	if text == "" {
		return pyjson.Null(), &Error{Message: "note text must not be empty"}
	}
	if anchor != nil {
		device, err := edit.Device(root, *anchor)
		if err != nil {
			return pyjson.Null(), err
		}
		logical := device.Find("WORKSPACE/LOGICAL")
		if logical == nil {
			return pyjson.Null(), &Error{Message: *anchor + " has no logical workspace position"}
		}
		x = floatText(logical, "X") + dx
		y = floatText(logical, "Y") + dy
	}
	box, err := container(root)
	if err != nil {
		return pyjson.Null(), err
	}
	zValue := 40000.0
	if z != nil {
		zValue = *z
	} else {
		zValue = float64(40000 + len(box.ChildrenNamed("NOTE")))
	}
	uuid := "{" + uuid4() + "}"
	note := box.NewChild("NOTE")
	note.Set("uuid", uuid)
	note.NewChild("X").Text = formatG(x)
	note.NewChild("Y").Text = formatG(y)
	note.NewChild("Z").Text = formatG(zValue)
	textNode := note.NewChild("TEXT")
	textNode.Set("translate", "true")
	textNode.Text = text
	note.NewChild("NOTECLUSTERID").Text = "1-1"
	payload := pyjson.NewObject()
	payload.Set("uuid", pyjson.Str(uuid))
	payload.Set("x", pyjson.Float(x))
	payload.Set("y", pyjson.Float(y))
	payload.Set("z", pyjson.Int(int64(zValue)))
	payload.Set("text", pyjson.Str(text))
	return pyjson.Obj(payload), nil
}

func noteAt(root *xmltree.Node, index int) (*xmltree.Node, error) {
	workspace := root.Child("PHYSICALWORKSPACE")
	if workspace == nil || workspace.Child("NOTES") == nil {
		return nil, &Error{Message: "file has no notes"}
	}
	box := workspace.Child("NOTES")
	list := box.ChildrenNamed("NOTE")
	if index < 0 || index >= len(list) {
		return nil, &Error{Message: fmt.Sprintf("note index %d out of range (0..%d)", index, len(list)-1)}
	}
	return list[index], nil
}

// SetNoteText replaces the text of the note at index.
func SetNoteText(root *xmltree.Node, index int, text string) (pyjson.Value, error) {
	note, err := noteAt(root, index)
	if err != nil {
		return pyjson.Null(), err
	}
	element := note.Child("TEXT")
	if element == nil {
		element = note.NewChild("TEXT")
		element.Set("translate", "true")
	}
	element.Text = text
	payload := pyjson.NewObject()
	payload.Set("uuid", pyjson.Str(note.Get("uuid")))
	payload.Set("text", pyjson.Str(text))
	return pyjson.Obj(payload), nil
}

// RemoveNote deletes the note at index and reports what was removed.
func RemoveNote(root *xmltree.Node, index int) (pyjson.Value, error) {
	note, err := noteAt(root, index)
	if err != nil {
		return pyjson.Null(), err
	}
	payload := pyjson.NewObject()
	payload.Set("uuid", pyjson.Str(note.Get("uuid")))
	payload.Set("text", pyjson.Str(textOf(note)))
	workspace := root.Child("PHYSICALWORKSPACE")
	if workspace != nil && workspace.Child("NOTES") != nil {
		workspace.Child("NOTES").Remove(note)
	}
	return pyjson.Obj(payload), nil
}
