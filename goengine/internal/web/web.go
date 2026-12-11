// Package web ports ptforge/web.py: read and rewrite the HTTP pages a
// Server-PT stores under FILES/FILE[NAME=http:]/FILES/FILE.
package web

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"dsh-ptforge/goengine/internal/edit"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors WebError.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

const httpName = "http:"

func httpRoot(device *xmltree.Node) (*xmltree.Node, error) {
	for _, files := range device.Iter("FILES") {
		for _, entry := range files.ChildrenNamed("FILE") {
			if strings.ToLower(strings.TrimSpace(entry.FindText("NAME"))) == httpName {
				return entry, nil
			}
		}
	}
	return nil, &Error{Message: "this device has no HTTP file system (is it a Server-PT?)"}
}

func page(node *xmltree.Node, name string) (*xmltree.Node, error) {
	root, err := httpRoot(node)
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(strings.TrimSpace(name))
	for _, entry := range root.Iter("FILE") {
		if strings.ToLower(strings.TrimSpace(entry.FindText("NAME"))) == want {
			return entry, nil
		}
	}
	return nil, &Error{Message: fmt.Sprintf("no page named %s on this server", pyRepr(name))}
}

func pyRepr(s string) string {
	if !strings.ContainsAny(s, "'\\") {
		return "'" + s + "'"
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\\\"") + "\""
}

func token(device *xmltree.Node) string {
	engine := device.Child("ENGINE")
	if engine == nil {
		return ""
	}
	typeNode := engine.Child("TYPE")
	if typeNode == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(typeNode.Text))
}

func pickServer(root *xmltree.Node) (string, error) {
	servers := []string{}
	for _, device := range edit.Devices(root) {
		if token(device.Node) == "server" {
			servers = append(servers, strings.TrimSpace(device.Name))
		}
	}
	if len(servers) == 0 {
		return "", &Error{Message: "this topology has no Server-PT device"}
	}
	return servers[0], nil
}

// ListPages returns the pages served by the first Server-PT.
func ListPages(path string) (pyjson.Value, error) {
	root, err := edit.Load(path)
	if err != nil {
		return pyjson.Null(), err
	}
	server, err := pickServer(root)
	if err != nil {
		return pyjson.Null(), err
	}
	node, err := edit.Device(root, server)
	if err != nil {
		return pyjson.Null(), err
	}
	http, err := httpRoot(node)
	if err != nil {
		return pyjson.Null(), err
	}
	names := []pyjson.Value{}
	for _, entry := range http.Iter("FILE") {
		name := strings.TrimSpace(entry.FindText("NAME"))
		if strings.ToLower(name) == httpName || entry.Child("FILE_CONTENT") == nil || name == "" {
			continue
		}
		names = append(names, pyjson.Str(name))
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(server))
	payload.Set("pages", pyjson.Arr(names))
	return pyjson.Obj(payload), nil
}

// PageHTML returns one page's HTML from an already-decoded device element.
func PageHTML(device *xmltree.Node, name string) (string, error) {
	entry, err := page(device, name)
	if err != nil {
		return "", err
	}
	if content := entry.Child("FILE_CONTENT"); content != nil {
		return content.FindText("TEXT"), nil
	}
	return "", nil
}

// ReadPage returns the HTML of one server page.
func ReadPage(path string, device *string, name string) (pyjson.Value, error) {
	root, err := edit.Load(path)
	if err != nil {
		return pyjson.Null(), err
	}
	target := ""
	if device != nil {
		target = *device
	} else {
		target, err = pickServer(root)
		if err != nil {
			return pyjson.Null(), err
		}
	}
	node, err := edit.Device(root, target)
	if err != nil {
		return pyjson.Null(), err
	}
	entry, err := page(node, name)
	if err != nil {
		return pyjson.Null(), err
	}
	html := ""
	if content := entry.Child("FILE_CONTENT"); content != nil {
		html = content.FindText("TEXT")
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(target))
	payload.Set("page", pyjson.Str(name))
	payload.Set("html", pyjson.Str(html))
	return pyjson.Obj(payload), nil
}

// SetPage replaces the HTML of one server page and saves the file.
func SetPage(path, html string, device *string, name string, out *string) (pyjson.Value, error) {
	root, err := edit.Load(path)
	if err != nil {
		return pyjson.Null(), err
	}
	target := ""
	if device != nil {
		target = *device
	} else {
		target, err = pickServer(root)
		if err != nil {
			return pyjson.Null(), err
		}
	}
	node, err := edit.Device(root, target)
	if err != nil {
		return pyjson.Null(), err
	}
	entry, err := page(node, name)
	if err != nil {
		return pyjson.Null(), err
	}
	content := entry.Child("FILE_CONTENT")
	if content == nil {
		content = entry.NewChild("FILE_CONTENT")
		content.Set("class", "CHttpPage")
	}
	textNode := content.Child("TEXT")
	if textNode == nil {
		textNode = content.NewChild("TEXT")
	}
	textNode.Text = html
	targetPath := path
	if out != nil && *out != "" {
		targetPath = *out
	}
	if _, err := edit.Save(root, targetPath); err != nil {
		return pyjson.Null(), err
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(target))
	payload.Set("page", pyjson.Str(name))
	payload.Set("bytes", pyjson.Int(int64(utf8.RuneCountInString(html))))
	payload.Set("path", pyjson.Str(filepath.FromSlash(targetPath)))
	return pyjson.Obj(payload), nil
}
