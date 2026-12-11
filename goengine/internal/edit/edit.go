// Package edit is the Go port of ptforge/edit.py: it rewrites device
// configuration, IPv4 addresses and labels while keeping PT's serialisation
// rules (configs are plain LINE lists under ENGINE/RUNNINGCONFIG).
package edit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/topo"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors edit.EditError.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

var sectionRe = regexp.MustCompile("(?i)^(?:interface|vlan|router|line)\\s")

// Load decodes a .pkt into its XML root.
func Load(path string) (*xmltree.Node, error) { return topo.Load(path) }

// Save encodes root and writes it to path, creating parent directories.
func Save(root *xmltree.Node, path string) (string, error) {
	out := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(out), 0o777); err != nil {
		return "", err
	}
	if err := topo.Save(root, out); err != nil {
		return "", err
	}
	return path, nil
}

// Devices lists named devices in document order.
func Devices(root *xmltree.Node) []topo.Device { return topo.Devices(root) }

// Device resolves a device by case-insensitive name.
func Device(root *xmltree.Node, name string) (*xmltree.Node, error) {
	devices := Devices(root)
	for _, dev := range devices {
		if strings.EqualFold(dev.Name, name) {
			return dev.Node, nil
		}
	}
	names := make([]string, 0, len(devices))
	for _, dev := range devices {
		names = append(names, dev.Name)
	}
	sort.Strings(names)
	return nil, &Error{Message: fmt.Sprintf("no device named %s; devices: %s", pyRepr(name), strings.Join(names, ", "))}
}

func pyRepr(s string) string {
	if !strings.ContainsAny(s, "'\\") {
		return "'" + s + "'"
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\\\"") + "\""
}

// ConfigLines returns ENGINE/<tag>/LINE texts.
func ConfigLines(dev *xmltree.Node, tag string) []string { return topo.ConfigLines(dev, tag) }

// SetText finds (or appends) a direct child and sets its text.
func SetText(parent *xmltree.Node, tag, text string) *xmltree.Node {
	el := parent.Child(tag)
	if el == nil {
		el = parent.NewChild(tag)
	}
	el.Text = text
	return el
}

func splitSections(lines []string) [][]string {
	groups := [][]string{{}}
	for _, line := range lines {
		if sectionRe.MatchString(line) {
			groups = append(groups, []string{line})
		} else {
			groups[len(groups)-1] = append(groups[len(groups)-1], line)
		}
	}
	out := [][]string{}
	for _, group := range groups {
		if len(group) > 0 {
			out = append(out, group)
		}
	}
	return out
}

func sectionKey(lines []string) string {
	if len(lines) == 0 || !sectionRe.MatchString(lines[0]) {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(lines[0]))
}

// MergeLines merges CLI lines, replacing whole sections that already exist.
func MergeLines(existing, extra []string) []string {
	body := []string{}
	for _, line := range existing {
		if strings.TrimSpace(line) != "end" {
			body = append(body, line)
		}
	}
	groups := splitSections(body)
	index := map[string]int{}
	for position, group := range groups {
		if key := sectionKey(group); key != "" {
			index[key] = position
		}
	}
	incoming := []string{}
	for _, line := range extra {
		if strings.TrimSpace(line) != "end" {
			incoming = append(incoming, line)
		}
	}
	for _, group := range splitSections(incoming) {
		key := sectionKey(group)
		if key != "" {
			if position, ok := index[key]; ok {
				groups[position] = group
				continue
			}
		}
		groups = append(groups, group)
	}
	merged := []string{}
	for _, group := range groups {
		merged = append(merged, group...)
	}
	if len(merged) == 0 || strings.TrimSpace(merged[len(merged)-1]) != "end" {
		merged = append(merged, "end")
	}
	return merged
}

// SetConfig writes CLI lines, replacing the config or merging it section-wise.
func SetConfig(dev *xmltree.Node, lines []string, tag string, replace bool) ([]string, error) {
	engine := dev.Child("ENGINE")
	if engine == nil {
		return nil, &Error{Message: "device has no ENGINE block"}
	}
	block := engine.Child(tag)
	if block == nil {
		block = engine.NewChild(tag)
	}
	current := ConfigLines(dev, tag)
	incoming := []string{}
	for _, line := range lines {
		if line != "" {
			incoming = append(incoming, line)
		}
	}
	var merged []string
	if replace || len(current) == 0 {
		merged = incoming
		if len(merged) > 0 && strings.TrimSpace(merged[len(merged)-1]) != "end" {
			merged = append(merged, "end")
		}
	} else {
		merged = MergeLines(current, incoming)
	}
	block.ClearChildren()
	for _, line := range merged {
		lineEl := block.NewChild("LINE")
		lineEl.Text = line
	}
	return merged, nil
}

// SetIPv4 sets a static IPv4 address on an end device interface.
func SetIPv4(dev *xmltree.Node, port, address, mask string, gateway *string) error {
	ports := catalog.Ports(dev)
	index := catalog.PortIndex(dev, port)
	if index < 0 {
		names := []string{}
		for _, name := range catalog.PortNames(dev) {
			if name != "" {
				names = append(names, name)
			}
		}
		return &Error{Message: fmt.Sprintf("%s: no interface %s; available: %s", catalog.ModelOf(dev), pyRepr(port), strings.Join(names, ", "))}
	}
	portEl := ports[index]
	SetText(portEl, "IP", address)
	SetText(portEl, "SUBNET", mask)
	SetText(portEl, "PORT_DHCP_ENABLE", "false")
	if gateway != nil && *gateway != "" {
		SetText(portEl, "PORT_GATEWAY", *gateway)
		engine, err := catalog.Engine(dev)
		if err != nil {
			return err
		}
		SetText(engine, "GATEWAY", *gateway)
		if dhcp := engine.Child("DHCP_CLIENT"); dhcp != nil {
			SetText(dhcp, "ENABLED", "false")
		}
	}
	return nil
}

// SetDHCP switches an end-device interface between DHCP and static addressing.
func SetDHCP(dev *xmltree.Node, port string, enabled bool) (*pyjson.Object, error) {
	ports := catalog.Ports(dev)
	index := catalog.PortIndex(dev, port)
	if index < 0 {
		names := []string{}
		for _, name := range catalog.PortNames(dev) {
			if name != "" {
				names = append(names, name)
			}
		}
		return nil, &Error{Message: fmt.Sprintf("%s: no interface %s; available: %s", catalog.ModelOf(dev), pyRepr(port), strings.Join(names, ", "))}
	}
	portEl := ports[index]
	engine, err := catalog.Engine(dev)
	if err != nil {
		return nil, err
	}
	if enabled {
		SetText(portEl, "IP", "")
		SetText(portEl, "SUBNET", "")
		SetText(portEl, "PORT_GATEWAY", "")
		SetText(portEl, "PORT_DHCP_ENABLE", "true")
		SetText(engine, "GATEWAY", "")
	} else {
		SetText(portEl, "PORT_DHCP_ENABLE", "false")
	}
	if dhcp := engine.Child("DHCP_CLIENT"); dhcp != nil {
		if enabled {
			SetText(dhcp, "ENABLED", "true")
		} else {
			SetText(dhcp, "ENABLED", "false")
		}
	}
	result := pyjson.NewObject()
	result.Set("port", pyjson.Str(port))
	result.Set("enabled", pyjson.Bool(enabled))
	return result, nil
}

// SetDNSRecord adds or updates one A record in a Server-PT DNS database.
func SetDNSRecord(dev *xmltree.Node, name, address string, ttl int64) (*pyjson.Object, error) {
	if name == "" || address == "" {
		return nil, &Error{Message: "set_dns_record needs a record name and an address"}
	}
	engine, err := catalog.Engine(dev)
	if err != nil {
		return nil, err
	}
	dns := engine.Child("DNS_SERVER")
	if dns == nil {
		return nil, &Error{Message: fmt.Sprintf("%s has no DNS server", catalog.ModelOf(dev))}
	}
	SetText(dns, "ENABLED", "1")
	database := dns.Child("NAMESERVER-DATABASE")
	if database == nil {
		database = dns.NewChild("NAMESERVER-DATABASE")
	}
	var record *xmltree.Node
	for _, candidate := range database.ChildrenNamed("RESOURCE-RECORD") {
		sameName := strings.EqualFold(strings.TrimSpace(candidate.FindText("NAME")), name)
		sameType := strings.ToUpper(strings.TrimSpace(candidate.FindText("TYPE"))) == "A-REC"
		if sameName && sameType {
			record = candidate
			break
		}
	}
	if record == nil {
		record = database.NewChild("RESOURCE-RECORD")
		SetText(record, "TYPE", "A-REC")
		SetText(record, "NAME", name)
	} else {
		SetText(record, "NAME", name)
	}
	SetText(record, "TTL", strconv.FormatInt(ttl, 10))
	SetText(record, "IPADDRESS", address)
	result := pyjson.NewObject()
	result.Set("name", pyjson.Str(name))
	result.Set("address", pyjson.Str(address))
	result.Set("ttl", pyjson.Int(ttl))
	return result, nil
}

// Rename sets the device label and keeps the IOS prompt in step.
func Rename(dev *xmltree.Node, name string) error {
	engine, err := catalog.Engine(dev)
	if err != nil {
		return err
	}
	nameEl := engine.Child("NAME")
	if nameEl == nil {
		nameEl = engine.NewChild("NAME")
	}
	nameEl.Text = name
	nameEl.Set("translate", "true")
	SetText(engine, "SYS_NAME", name)
	lines := ConfigLines(dev, "RUNNINGCONFIG")
	patched := make([]string, len(lines))
	copy(patched, lines)
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(line, "hostname ") {
			patched[i] = "hostname " + name
			changed = true
		}
	}
	if changed {
		_, err := SetConfig(dev, patched, "RUNNINGCONFIG", true)
		return err
	}
	return nil
}
