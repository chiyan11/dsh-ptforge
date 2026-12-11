// Package topo loads and saves .pkt documents and reproduces the read-only
// topology summary from ptforge/cli.py (_topology / _render_topology).
package topo

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/pkt"
	"dsh-ptforge/goengine/internal/pynum"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors EditError.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Load decodes a .pkt file into its XML tree.
func Load(path string) (*xmltree.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plain, err := pkt.DecodeContainer(data)
	if err != nil {
		return nil, err
	}
	return xmltree.Parse(plain)
}

// Save writes the tree back as a .pkt container.
func Save(root *xmltree.Node, path string) error {
	container, err := pkt.EncodeContainer(xmltree.Serialize(root))
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, container, 0o644)
}

// Device is one entry of NETWORK/DEVICES/DEVICE in document order.
type Device struct {
	Name string
	Node *xmltree.Node
}

// Devices lists named devices.
func Devices(root *xmltree.Node) []Device {
	var out []Device
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		eng := dev.Child("ENGINE")
		if eng == nil {
			continue
		}
		name := ""
		if n := eng.Child("NAME"); n != nil {
			name = n.Text
		}
		if name == "" {
			continue
		}
		out = append(out, Device{Name: name, Node: dev})
	}
	return out
}

// FindDevice resolves a device by case-insensitive name.
func FindDevice(root *xmltree.Node, name string) (*xmltree.Node, error) {
	all := Devices(root)
	for _, dev := range all {
		if strings.EqualFold(dev.Name, name) {
			return dev.Node, nil
		}
	}
	names := make([]string, 0, len(all))
	for _, dev := range all {
		names = append(names, dev.Name)
	}
	sort.Strings(names)
	return nil, &Error{Message: fmt.Sprintf("no device named %s; devices: %s", repr(name), strings.Join(names, ", "))}
}

// repr mimics Python's repr() for the strings Packet Tracer holds.
func repr(s string) string {
	if !strings.ContainsAny(s, "'\\") {
		return "'" + s + "'"
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\\\"") + "\""
}

// ConfigLines returns ENGINE/<tag>/LINE texts.
func ConfigLines(dev *xmltree.Node, tag string) []string {
	if tag == "" {
		tag = "RUNNINGCONFIG"
	}
	eng := dev.Child("ENGINE")
	if eng == nil {
		return []string{}
	}
	block := eng.Child(tag)
	if block == nil {
		return []string{}
	}
	out := []string{}
	for _, line := range block.ChildrenNamed("LINE") {
		out = append(out, line.Text)
	}
	return out
}

// Logical is WORKSPACE/LOGICAL.
type Logical struct {
	X pynum.Num `json:"x"`
	Y pynum.Num `json:"y"`
}

// Address is one configured interface.
type Address struct {
	Port    *string `json:"port"`
	IP      string  `json:"ip"`
	Mask    *string `json:"mask"`
	Gateway *string `json:"gateway,omitempty"`
}

// DeviceSummary is one row of the topology summary.
type DeviceSummary struct {
	Name      string    `json:"name"`
	Kind      *string   `json:"kind"`
	Model     *string   `json:"model"`
	X         pynum.Num `json:"x"`
	Y         pynum.Num `json:"y"`
	Logical   *Logical  `json:"logical"`
	Ports     []string  `json:"ports"`
	Addresses []Address `json:"addresses"`
	Config    []string  `json:"config"`
}

// LinkSummary is one row of the cable table.
type LinkSummary struct {
	From     string  `json:"from"`
	FromPort *string `json:"from_port"`
	To       string  `json:"to"`
	ToPort   *string `json:"to_port"`
	Cable    *string `json:"cable"`
}

// Summary is the payload of inspect/build.
type Summary struct {
	Version *string         `json:"version"`
	Devices []DeviceSummary `json:"devices"`
	Links   []LinkSummary   `json:"links"`
	Path    *string         `json:"path,omitempty"`
	Bytes   *int64          `json:"bytes,omitempty"`
}

func textPtr(n *xmltree.Node) *string {
	if n == nil {
		return nil
	}
	s := n.Text
	return &s
}

// Describe reproduces the device walk of cli._topology.
func Describe(root *xmltree.Node) *Summary {
	refToName := map[string]string{}
	devices := []DeviceSummary{}
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		eng := dev.Child("ENGINE")
		if eng == nil {
			continue
		}
		deviceName := "?"
		if name := eng.Child("NAME"); name != nil && name.Text != "" {
			deviceName = name.Text
		}
		typ := eng.Child("TYPE")
		var kindPtr *string
		if typ == nil {
			text := "?"
			kindPtr = &text
		} else if typ.Text != "" {
			text := typ.Text
			kindPtr = &text
		}
		modelAttr := ""
		if typ != nil {
			modelAttr = typ.Get("model")
		}
		var modelPtr *string
		if modelAttr != "" {
			m := modelAttr
			modelPtr = &m
		}
		if ref := textPtr(eng.Child("SAVE_REF_ID")); ref != nil && *ref != "" {
			refToName[*ref] = deviceName
		}
		ws := dev.Find("WORKSPACE/LOGICAL")
		coords := dev.Find("ENGINE/COORD_SETTINGS")
		var xPtr, yPtr *string
		if coords != nil {
			xPtr = textPtr(coords.Child("X_COORD"))
			yPtr = textPtr(coords.Child("Y_COORD"))
		}
		ports := []string{}
		for _, name := range catalog.PortNames(dev) {
			if name != "" {
				ports = append(ports, name)
			}
		}
		names := catalog.PortNames(dev)
		addresses := []Address{}
		for index, portEl := range catalog.Ports(dev) {
			ip := textPtr(portEl.Child("IP"))
			if ip == nil || *ip == "" {
				continue
			}
			address := Address{IP: *ip, Mask: textPtr(portEl.Child("SUBNET"))}
			if index < len(names) {
				portName := names[index]
				address.Port = &portName
			}
			if gw := textPtr(portEl.Child("PORT_GATEWAY")); gw != nil && *gw != "" {
				address.Gateway = gw
			}
			addresses = append(addresses, address)
		}
		var logical *Logical
		if ws != nil {
			logical = &Logical{
				X: pynum.FromText(textPtr(ws.Child("X"))),
				Y: pynum.FromText(textPtr(ws.Child("Y"))),
			}
		}
		devices = append(devices, DeviceSummary{
			Name:      deviceName,
			Kind:      kindPtr,
			Model:     modelPtr,
			X:         pynum.FromText(xPtr),
			Y:         pynum.FromText(yPtr),
			Logical:   logical,
			Ports:     ports,
			Addresses: addresses,
			Config:    ConfigLines(dev, "RUNNINGCONFIG"),
		})
	}
	links := []LinkSummary{}
	for _, link := range root.FindAll("NETWORK/LINKS/LINK") {
		cable := link.Child("CABLE")
		if cable == nil {
			continue
		}
		endpoints := cable.ChildrenNamed("PORT")
		fromRef := ""
		if n := cable.Child("FROM"); n != nil {
			fromRef = n.Text
		}
		toRef := ""
		if n := cable.Child("TO"); n != nil {
			toRef = n.Text
		}
		from := fromRef
		if mapped, ok := refToName[fromRef]; ok {
			from = mapped
		}
		to := toRef
		if mapped, ok := refToName[toRef]; ok {
			to = mapped
		}
		var fromPort, toPort *string
		if len(endpoints) > 0 {
			fromPort = textPtr(endpoints[0])
		}
		if len(endpoints) > 1 {
			toPort = textPtr(endpoints[1])
		}
		links = append(links, LinkSummary{
			From:     from,
			FromPort: fromPort,
			To:       to,
			ToPort:   toPort,
			Cable:    textPtr(cable.Child("TYPE")),
		})
	}
	return &Summary{
		Version: textPtr(root.Child("VERSION")),
		Devices: devices,
		Links:   links,
	}
}

// PyString renders an optional string the way Python's print() does.
func PyString(value *string) string {
	if value == nil {
		return "None"
	}
	return *value
}

// PyOr renders "value or fallback".
func PyOr(value *string, fallback string) string {
	if value == nil || *value == "" {
		return fallback
	}
	return *value
}

// Render reproduces cli._render_topology.
func Render(s *Summary) []string {
	lines := []string{
		fmt.Sprintf("version  %s", PyString(s.Version)),
		fmt.Sprintf("devices  %d", len(s.Devices)),
	}
	for _, dev := range s.Devices {
		where := ""
		if dev.Logical != nil {
			where = fmt.Sprintf("(%s,%s)", dev.Logical.X.String(), dev.Logical.Y.String())
		}
		lines = append(lines, fmt.Sprintf("  %-14s %-10s %-12s ports=%d", dev.Name, PyOr(dev.Kind, "?"), where, len(dev.Ports)))
		if len(dev.Config) > 0 {
			lines = append(lines, fmt.Sprintf("      config: %d lines", len(dev.Config)))
		}
	}
	lines = append(lines, fmt.Sprintf("links    %d", len(s.Links)))
	for _, link := range s.Links {
		lines = append(lines, fmt.Sprintf("  %s %s -> %s %s [%s]", link.From, PyString(link.FromPort), link.To, PyString(link.ToPort), PyString(link.Cable)))
	}
	return lines
}
