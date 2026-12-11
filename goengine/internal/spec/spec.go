// Package spec is the Go port of ptforge/spec.py: declarative topology specs,
// including the forgiving IPv4 spellings and the per-row auto layout.
package spec

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dsh-ptforge/goengine/internal/build"
	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/pyjson"
)

// Error mirrors SpecError.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error { return &Error{Message: fmt.Sprintf(format, args...)} }

// IPv4 is one normalised static address.
type IPv4 struct {
	Address string
	Mask    string
	Gateway string
}

// Device is one parsed device entry.
type Device struct {
	Name        string
	Model       string
	X, Y        *float64
	Config      []string
	StartConfig []string
	IPv4        *IPv4
	DHCP        bool
	Port        *string
	Physical    *string
}

// Link is one parsed link entry.
type Link struct {
	Source     string
	Target     string
	SourcePort *string
	TargetPort *string
	Cable      string
}

// LoadSpec reads a .json specification.
func LoadSpec(path string) (pyjson.Value, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return pyjson.Null(), err
	}
	suffix := strings.ToLower(filepath.Ext(path))
	if suffix != ".json" {
		return pyjson.Null(), errorf("unsupported spec format %s; use .json", pyjson.ReprString(suffix))
	}
	return pyjson.Decode(raw)
}

func pyStr(value pyjson.Value) string {
	switch value.K {
	case pyjson.KStr:
		return value.S
	case pyjson.KInt:
		return strconv.FormatInt(value.I, 10)
	case pyjson.KFloat:
		return pyjson.PyFloat(value.F)
	case pyjson.KBool:
		if value.B {
			return "True"
		}
		return "False"
	case pyjson.KNull:
		return "None"
	default:
		return value.Repr()
	}
}

func prefixToMask(prefix int) (string, error) {
	if prefix < 0 || prefix > 32 {
		return "", errorf("ipv4 prefix /%d is out of range", prefix)
	}
	mask := net.CIDRMask(prefix, 32)
	return net.IP(mask).String(), nil
}

func parseIPv4(value pyjson.Value, device string) (*IPv4, error) {
	if value.IsNull() {
		return nil, nil
	}
	switch value.K {
	case pyjson.KObj:
		address, _ := value.Field("address")
		if !address.Truthy() {
			if alt, ok := value.Field("ip"); ok {
				address = alt
			}
		}
		mask, hasMask := value.Field("mask")
		if !mask.Truthy() {
			if alt, ok := value.Field("netmask"); ok {
				mask = alt
			}
		}
		gateway, _ := value.Field("gateway")
		if !address.Truthy() {
			return nil, errorf("%s: ipv4 object needs 'address'", device)
		}
		addressText := pyStr(address)
		if (!hasMask || !mask.Truthy()) && strings.Contains(addressText, "/") {
			head, tail, _ := strings.Cut(addressText, "/")
			prefix, err := strconv.Atoi(strings.TrimSpace(tail))
			if err != nil {
				return nil, errorf("invalid literal for int() with base 10: %s", pyjson.ReprString(tail))
			}
			maskText, err := prefixToMask(prefix)
			if err != nil {
				return nil, err
			}
			addressText = head
			mask = pyjson.Str(maskText)
		}
		if !mask.Truthy() {
			return nil, errorf("%s: ipv4 object needs 'mask' (or address with /prefix)", device)
		}
		gatewayText := ""
		if gateway.Truthy() {
			gatewayText = pyStr(gateway)
		}
		return &IPv4{Address: addressText, Mask: pyStr(mask), Gateway: gatewayText}, nil
	case pyjson.KStr:
		text := strings.ReplaceAll(strings.ReplaceAll(value.S, ",", " "), ";", " ")
		fields := strings.Fields(text)
		if len(fields) == 0 {
			return nil, errorf("%s: ipv4 string %s must be 'address mask [gateway]' or 'address/prefix [gateway]'", device, pyjson.ReprString(value.S))
		}
		if strings.Contains(fields[0], "/") {
			head, tail, _ := strings.Cut(text, " ")
			address, prefixText, _ := strings.Cut(head, "/")
			prefix, err := strconv.Atoi(strings.TrimSpace(prefixText))
			if err != nil {
				return nil, errorf("invalid literal for int() with base 10: %s", pyjson.ReprString(prefixText))
			}
			mask, err := prefixToMask(prefix)
			if err != nil {
				return nil, err
			}
			return &IPv4{Address: address, Mask: mask, Gateway: strings.TrimSpace(tail)}, nil
		}
		if len(fields) == 2 {
			return &IPv4{Address: fields[0], Mask: fields[1], Gateway: ""}, nil
		}
		if len(fields) == 3 {
			return &IPv4{Address: fields[0], Mask: fields[1], Gateway: fields[2]}, nil
		}
		return nil, errorf("%s: ipv4 string %s must be 'address mask [gateway]' or 'address/prefix [gateway]'", device, pyjson.ReprString(value.S))
	case pyjson.KArr:
		items := value.Items()
		switch len(items) {
		case 1:
			return parseIPv4(items[0], device)
		case 2:
			head := pyStr(items[0])
			if strings.Contains(head, "/") {
				return parseIPv4(pyjson.Str(head+" "+pyStr(items[1])), device)
			}
			return &IPv4{Address: head, Mask: pyStr(items[1]), Gateway: ""}, nil
		case 3:
			return &IPv4{Address: pyStr(items[0]), Mask: pyStr(items[1]), Gateway: pyStr(items[2])}, nil
		default:
			return nil, errorf("%s: ipv4 list needs 1, 2 or 3 items, got %d", device, len(items))
		}
	default:
		return nil, errorf("%s: unsupported ipv4 value %s", device, value.Repr())
	}
}

// parseDHCP interprets the spellings an author might use for a boolean.
func parseDHCP(value pyjson.Value, device string) (bool, error) {
	if value.IsNull() {
		return false, nil
	}
	switch value.K {
	case pyjson.KBool:
		return value.B, nil
	case pyjson.KInt:
		return value.I != 0, nil
	case pyjson.KFloat:
		return value.F != 0, nil
	case pyjson.KStr:
		switch strings.ToLower(strings.TrimSpace(value.S)) {
		case "1", "true", "yes", "on":
			return true, nil
		case "", "0", "false", "no", "off":
			return false, nil
		}
	}
	return false, errorf("%s: unsupported dhcp value %s (use true or false)", device, value.Repr())
}

func floatField(entry pyjson.Value, key string) (*float64, error) {
	value, ok := entry.Field(key)
	if !ok || value.K == pyjson.KNull {
		return nil, nil
	}
	var number float64
	switch value.K {
	case pyjson.KInt:
		number = float64(value.I)
	case pyjson.KFloat:
		number = value.F
	case pyjson.KStr:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value.S), 64)
		if err != nil {
			return nil, err
		}
		number = parsed
	default:
		return nil, fmt.Errorf("could not convert %s to float", value.Repr())
	}
	return &number, nil
}

func stringList(entry pyjson.Value, key string) []string {
	out := []string{}
	value, ok := entry.Field(key)
	if !ok || value.K == pyjson.KNull {
		return out
	}
	for _, item := range value.Items() {
		out = append(out, pyStr(item))
	}
	return out
}

func optionalString(entry pyjson.Value, key string) *string {
	value, ok := entry.Field(key)
	if !ok || value.K == pyjson.KNull {
		return nil
	}
	text := pyStr(value)
	return &text
}

// Parse validates a specification and returns its devices and links.
func Parse(data pyjson.Value) ([]*Device, []Link, error) {
	devicesRaw, _ := data.Field("devices")
	if devicesRaw.K != pyjson.KArr || len(devicesRaw.Items()) == 0 {
		return nil, nil, errorf("spec needs a non-empty 'devices' list")
	}
	devices := []*Device{}
	for _, entry := range devicesRaw.Items() {
		if entry.K != pyjson.KObj {
			return nil, nil, errorf("device entry must be an object: %s", entry.Repr())
		}
		model, ok := entry.Field("model")
		if !ok || !model.Truthy() {
			return nil, nil, errorf("device entry needs 'model': %s", entry.Repr())
		}
		modelText := pyStr(model)
		if _, err := catalog.Template(modelText); err != nil {
			return nil, nil, errorf("unknown model %s", pyjson.ReprString(modelText))
		}
		nameValue, hasName := entry.Field("name")
		nameText := modelText
		if hasName && nameValue.Truthy() {
			nameText = pyStr(nameValue)
		}
		ipv4, err := parseIPv4(mustField(entry, "ipv4"), nameText)
		if err != nil {
			return nil, nil, err
		}
		x, err := floatField(entry, "x")
		if err != nil {
			return nil, nil, err
		}
		y, err := floatField(entry, "y")
		if err != nil {
			return nil, nil, err
		}
		dhcp, err := parseDHCP(mustField(entry, "dhcp"), nameText)
		if err != nil {
			return nil, nil, err
		}
		if ipv4 != nil && dhcp {
			return nil, nil, errorf("%s: 'ipv4' and 'dhcp' are mutually exclusive", nameText)
		}
		devices = append(devices, &Device{
			Name:        nameText,
			Model:       modelText,
			X:           x,
			Y:           y,
			Config:      stringList(entry, "config"),
			StartConfig: stringList(entry, "startConfig"),
			IPv4:        ipv4,
			DHCP:        dhcp,
			Port:        optionalString(entry, "port"),
			Physical:    optionalString(entry, "physical"),
		})
	}
	links := []Link{}
	if linksValue, ok := data.Field("links"); ok && linksValue.K != pyjson.KNull {
		if linksValue.K != pyjson.KArr {
			return nil, nil, errorf("link entry must be an object: %s", linksValue.Repr())
		}
		for _, entry := range linksValue.Items() {
			if entry.K != pyjson.KObj {
				return nil, nil, errorf("link entry must be an object: %s", entry.Repr())
			}
			source := firstTruthy(entry, "from", "source")
			target := firstTruthy(entry, "to", "target")
			if !source.Truthy() || !target.Truthy() {
				return nil, nil, errorf("link needs 'from' and 'to': %s", entry.Repr())
			}
			cable := pyjson.Str("straight")
			if value, ok := entry.Field("cable"); ok {
				cable = pyjson.Str(pyStr(value))
			}
			links = append(links, Link{
				Source:     pyStr(source),
				Target:     pyStr(target),
				SourcePort: firstTruthyPtr(entry, "fromPort", "sourcePort", "from_port", "source_port"),
				TargetPort: firstTruthyPtr(entry, "toPort", "targetPort", "to_port", "target_port"),
				Cable:      cable.S,
			})
		}
	}
	seen := map[string]bool{}
	for _, dev := range devices {
		if seen[dev.Name] {
			return nil, nil, errorf("duplicate device name %s", pyjson.ReprString(dev.Name))
		}
		seen[dev.Name] = true
	}
	for _, link := range links {
		for _, endpoint := range []string{link.Source, link.Target} {
			if !seen[endpoint] {
				return nil, nil, errorf("link references unknown device %s", pyjson.ReprString(endpoint))
			}
		}
	}
	return devices, links, nil
}

func mustField(entry pyjson.Value, key string) pyjson.Value {
	value, ok := entry.Field(key)
	if !ok {
		return pyjson.Null()
	}
	return value
}

func firstTruthy(entry pyjson.Value, keys ...string) pyjson.Value {
	for _, key := range keys {
		if value, ok := entry.Field(key); ok && value.Truthy() {
			return value
		}
	}
	return pyjson.Null()
}

func firstTruthyPtr(entry pyjson.Value, keys ...string) *string {
	value := firstTruthy(entry, keys...)
	if value.IsNull() {
		return nil
	}
	text := pyStr(value)
	return &text
}

// AutoLayout assigns canvas positions to devices that did not specify one.
func AutoLayout(devices []*Device, spacing float64) {
	pending := []*Device{}
	for _, dev := range devices {
		if dev.X == nil || dev.Y == nil {
			pending = append(pending, dev)
		}
	}
	if len(pending) == 0 {
		return
	}
	rows := [3][]*Device{}
	for _, dev := range pending {
		model := strings.ToUpper(dev.Model)
		switch {
		case hasAnyPrefix(model, "28", "19", "18", "ISR", "819", "829", "ROUTER"):
			rows[0] = append(rows[0], dev)
		case hasAnyPrefix(model, "29", "35", "36", "SWITCH"):
			rows[1] = append(rows[1], dev)
		default:
			rows[2] = append(rows[2], dev)
		}
	}
	top := 160.0
	for rowIndex, row := range rows {
		if len(row) == 0 {
			continue
		}
		width := float64(len(row)-1) * spacing
		startX := 320.0 - width/2
		for i, dev := range row {
			if dev.X == nil {
				x := startX + float64(i)*spacing
				dev.X = &x
			}
			if dev.Y == nil {
				y := top + float64(rowIndex)*spacing
				dev.Y = &y
			}
		}
	}
}

func hasAnyPrefix(text string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// BuildFromSpec parses data, lays it out and writes the .pkt file.
func BuildFromSpec(data pyjson.Value, outPath string) (string, error) {
	devices, links, err := Parse(data)
	if err != nil {
		return "", err
	}
	AutoLayout(devices, 190.0)
	builder, err := build.New()
	if err != nil {
		return "", err
	}
	for _, dev := range devices {
		opts := build.DeviceOptions{
			Config:      dev.Config,
			StartConfig: dev.StartConfig,
			Physical:    dev.Physical,
			Port:        dev.Port,
		}
		if dev.IPv4 != nil {
			opts.IPv4 = &build.IPv4{Address: dev.IPv4.Address, Mask: dev.IPv4.Mask, Gateway: dev.IPv4.Gateway}
		} else if dev.DHCP {
			opts.DHCP = true
		}
		x, y := 0.0, 0.0
		if dev.X != nil {
			x = *dev.X
		}
		if dev.Y != nil {
			y = *dev.Y
		}
		if _, err := builder.AddDevice(dev.Model, &dev.Name, x, y, opts); err != nil {
			return "", err
		}
	}
	for _, link := range links {
		cable := link.Cable
		if err := builder.Connect(link.Source, link.Target, link.SourcePort, link.TargetPort, &cable); err != nil {
			return "", err
		}
	}
	return builder.Save(outPath)
}
