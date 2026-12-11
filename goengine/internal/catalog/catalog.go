// Package catalog ports ptforge/catalog.py: it resolves device templates and
// reproduces Packet Tracer's IOS interface naming rules.
package catalog

import (
	"fmt"
	"strings"

	"dsh-ptforge/goengine/assets"
	"dsh-ptforge/goengine/internal/xmltree"
)

// FAMILY maps PT's XML port type enum to the IOS interface family.
var FAMILY = map[string]string{
	"eCopperFastEthernet":         "FastEthernet",
	"eCopperGigabitEthernet":      "GigabitEthernet",
	"eCopperTenGigabitEthernet":   "TenGigabitEthernet",
	"eCopperEthernet":             "Ethernet",
	"eSerial":                     "Serial",
	"eFiberFastEthernet":          "FastEthernet",
	"eFiberGigabitEthernet":       "GigabitEthernet",
	"eCopperGigabitEthernetFiber": "GigabitEthernet",
	"eDot11abg":                   "Wireless",
	"eWireless":                   "Wireless",
}

// SWITCH_TYPES lists models whose ports are numbered per module from 1.
var SWITCH_TYPES = []string{
	"2960", "2950", "3550", "3560", "3650", "3750", "CGR", "IE-", "Cat", "Switch-PT",
}

// Error mirrors CatalogError.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Models lists every template stem, sorted.
func Models() []string { return assets.Models() }

// Template returns a fresh copy of the device template for model.
func Template(model string) (*xmltree.Node, error) {
	raw, err := assets.Template(model)
	if err != nil {
		return nil, &Error{Message: err.Error()}
	}
	root, err := xmltree.Parse(raw)
	if err != nil {
		return nil, err
	}
	return root, nil
}

// Engine returns the ENGINE child, mirroring catalog.engine.
func Engine(device *xmltree.Node) (*xmltree.Node, error) {
	eng := device.Child("ENGINE")
	if eng == nil {
		return nil, &Error{Message: "device XML has no ENGINE element"}
	}
	return eng, nil
}

// ModelOf returns TYPE@model, or "".
func ModelOf(device *xmltree.Node) string {
	eng := device.Child("ENGINE")
	if eng == nil {
		return ""
	}
	typ := eng.Child("TYPE")
	if typ == nil {
		return ""
	}
	return typ.Get("model")
}

// Ports returns every PORT element in document order.
func Ports(device *xmltree.Node) []*xmltree.Node {
	eng := device.Child("ENGINE")
	if eng == nil {
		return nil
	}
	return eng.Iter("PORT")
}

// PortFamily returns the IOS family of one PORT.
func PortFamily(port *xmltree.Node) (string, bool) {
	typ := ""
	if t := port.Child("TYPE"); t != nil {
		typ = t.Text
	}
	fam, ok := FAMILY[typ]
	return fam, ok
}

func isSwitch(model string) bool {
	for _, prefix := range SWITCH_TYPES {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
}

type walkedPort struct {
	path []int
	port *xmltree.Node
}

// walkPorts reproduces catalog._walk_ports: slots and modules first, then the
// module's own ports.
func walkPorts(module *xmltree.Node, path []int) []walkedPort {
	var out []walkedPort
	for slotIndex, slot := range module.ChildrenNamed("SLOT") {
		for _, sub := range slot.ChildrenNamed("MODULE") {
			child := append(append([]int{}, path...), slotIndex)
			out = append(out, walkPorts(sub, child)...)
		}
	}
	for _, port := range module.ChildrenNamed("PORT") {
		out = append(out, walkedPort{path: path, port: port})
	}
	return out
}

func portName(model string, path []int, index int, family string, total int) string {
	if total == 1 && (family == "FastEthernet" || family == "GigabitEthernet" || family == "Ethernet") {
		return family + "0"
	}
	if isSwitch(model) {
		return fmt.Sprintf("%s0/%d", family, index+1)
	}
	var suffix strings.Builder
	for _, step := range path[1:] {
		fmt.Fprintf(&suffix, "/%d", step)
	}
	return fmt.Sprintf("%s0%s/%d", family, suffix.String(), index)
}

// PortNames computes the IOS name of every PORT in walk order.
func PortNames(device *xmltree.Node) []string {
	model := ModelOf(device)
	eng := device.Child("ENGINE")
	if eng == nil {
		return nil
	}
	root := eng.Child("MODULE")
	if root == nil {
		return nil
	}
	walked := walkPorts(root, nil)
	total := 0
	for _, item := range walked {
		if _, ok := PortFamily(item.port); ok {
			total++
		}
	}
	names := make([]string, 0, len(walked))
	counters := map[string]int{}
	familyNext := map[string]int{}
	seen := map[string]bool{}
	sw := isSwitch(model)
	for _, item := range walked {
		family, ok := PortFamily(item.port)
		if !ok {
			names = append(names, "")
			continue
		}
		key := pathKey(item.path)
		if sw {
			key += "|" + family
		}
		index := counters[key]
		counters[key] = index + 1
		name := portName(model, item.path, index, family, total)
		if seen[name] {
			nxt := familyNext[family]
			for seen[fmt.Sprintf("%s0/%d", family, nxt+1)] {
				nxt++
			}
			name = fmt.Sprintf("%s0/%d", family, nxt+1)
			familyNext[family] = nxt + 1
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

func pathKey(path []int) string {
	if len(path) == 0 {
		return ""
	}
	var b strings.Builder
	for i, step := range path {
		if i > 0 {
			b.WriteByte('/')
		}
		fmt.Fprintf(&b, "%d", step)
	}
	return b.String()
}

// PortIndex resolves an interface name to its PORT index, or -1.
func PortIndex(device *xmltree.Node, name string) int {
	for idx, candidate := range PortNames(device) {
		if candidate == name {
			return idx
		}
	}
	return -1
}

// FreePort is one uncabled interface.
type FreePort struct {
	Index  int
	Family string
	Name   string
}

// FreePorts lists interfaces not present in used.
func FreePorts(device *xmltree.Node, used map[string]bool) []FreePort {
	out := []FreePort{}
	names := PortNames(device)
	ports := Ports(device)
	for idx, name := range names {
		if name == "" || used[name] {
			continue
		}
		family := ""
		if idx < len(ports) {
			if fam, ok := PortFamily(ports[idx]); ok {
				family = fam
			}
		}
		out = append(out, FreePort{Index: idx, Family: family, Name: name})
	}
	return out
}
