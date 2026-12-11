// Package patch is the Go port of ptforge/patch.py: incremental edits on an
// existing topology, with the same operation names and summaries.
package patch

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"dsh-ptforge/goengine/internal/edit"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors PatchError.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error { return &Error{Message: fmt.Sprintf(format, args...)} }

// InterfaceBody returns the (start, end) line indexes of one interface block.
func InterfaceBody(lines []string, iface string) (int, int, error) {
	start := -1
	target := strings.ToLower("interface " + iface)
	for index, line := range lines {
		if strings.ToLower(strings.TrimSpace(line)) == target {
			start = index
			continue
		}
		if start >= 0 {
			stripped := strings.TrimSpace(line)
			first := byte(0)
			if line != "" {
				first = line[0]
			}
			if stripped != "" && first != ' ' && first != '\t' && first != '\n' && first != '\v' && first != '\f' && first != '\r' && !strings.HasPrefix(stripped, "!") {
				return start, index, nil
			}
		}
	}
	if start < 0 {
		return 0, 0, errorf("interface %s not found in running-config", pyjson.ReprString(iface))
	}
	return start, len(lines), nil
}

// SetSwitchport merges "switchport" settings into one interface block.
func SetSwitchport(dev *xmltree.Node, iface string, vlan int, mode string) (pyjson.Value, error) {
	lines := edit.ConfigLines(dev, "RUNNINGCONFIG")
	start, end, err := InterfaceBody(lines, iface)
	if err != nil {
		block := []string{
			"interface " + iface,
			" switchport mode " + mode,
			fmt.Sprintf(" switchport access vlan %d", vlan),
		}
		var rebuilt []string
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "end" {
			rebuilt = append([]string{}, lines[:len(lines)-1]...)
			rebuilt = append(rebuilt, block...)
			rebuilt = append(rebuilt, "end")
		} else {
			rebuilt = append([]string{}, lines...)
			rebuilt = append(rebuilt, block...)
		}
		if _, err := edit.SetConfig(dev, rebuilt, "RUNNINGCONFIG", true); err != nil {
			return pyjson.Null(), err
		}
		result := pyjson.NewObject()
		result.Set("interface", pyjson.Str(iface))
		result.Set("mode", pyjson.Str(mode))
		result.Set("vlan", pyjson.Int(int64(vlan)))
		result.Set("created", pyjson.Bool(true))
		return pyjson.Obj(result), nil
	}
	body := []string{}
	for _, line := range lines[start+1 : end] {
		body = append(body, strings.TrimSpace(line))
	}
	kept := []string{}
	for _, line := range body {
		if !strings.HasPrefix(line, "switchport ") {
			kept = append(kept, line)
		}
	}
	kept = append(kept, "switchport mode "+mode)
	kept = append(kept, fmt.Sprintf("switchport access vlan %d", vlan))
	rebuilt := append([]string{}, lines[:start+1]...)
	for _, line := range kept {
		rebuilt = append(rebuilt, " "+line)
	}
	rebuilt = append(rebuilt, lines[end:]...)
	if _, err := edit.SetConfig(dev, rebuilt, "RUNNINGCONFIG", true); err != nil {
		return pyjson.Null(), err
	}
	result := pyjson.NewObject()
	result.Set("interface", pyjson.Str(iface))
	result.Set("mode", pyjson.Str(mode))
	result.Set("vlan", pyjson.Int(int64(vlan)))
	return pyjson.Obj(result), nil
}

// RemoveLines deletes up to limit config lines containing needle.
func RemoveLines(dev *xmltree.Node, needle string, limit int) (pyjson.Value, error) {
	lines := edit.ConfigLines(dev, "RUNNINGCONFIG")
	kept := []string{}
	removed := []pyjson.Value{}
	lowerNeedle := strings.ToLower(needle)
	for _, line := range lines {
		if len(removed) < limit && strings.Contains(strings.ToLower(line), lowerNeedle) {
			removed = append(removed, pyjson.Str(line))
			continue
		}
		kept = append(kept, line)
	}
	if len(removed) == 0 {
		return pyjson.Null(), errorf("no config line contains %s", pyjson.ReprString(needle))
	}
	if _, err := edit.SetConfig(dev, kept, "RUNNINGCONFIG", true); err != nil {
		return pyjson.Null(), err
	}
	result := pyjson.NewObject()
	result.Set("removed", pyjson.Arr(removed))
	return pyjson.Obj(result), nil
}

func fieldOr(entry pyjson.Value, keys ...string) (pyjson.Value, bool) {
	for _, key := range keys {
		if value, ok := entry.Field(key); ok && value.Truthy() {
			return value, true
		}
	}
	return pyjson.Null(), false
}

func asBool(value pyjson.Value, fallback bool) bool {
	if value.IsNull() {
		return fallback
	}
	if value.K == pyjson.KStr {
		switch strings.ToLower(strings.TrimSpace(value.S)) {
		case "", "0", "false", "no", "off":
			return false
		default:
			return true
		}
	}
	return value.Truthy()
}

func intValue(value pyjson.Value) (int64, error) {
	switch value.K {
	case pyjson.KInt:
		return value.I, nil
	case pyjson.KFloat:
		return int64(value.F), nil
	case pyjson.KStr:
		number, err := strconv.ParseInt(strings.TrimSpace(value.S), 10, 64)
		if err != nil {
			return 0, err
		}
		return number, nil
	default:
		return 0, fmt.Errorf("invalid literal for int() with base 10: %s", value.Repr())
	}
}

// ApplyOps applies each operation in order and returns {"ops": [...]}.
func ApplyOps(root *xmltree.Node, ops pyjson.Value) (pyjson.Value, error) {
	changes := []pyjson.Value{}
	resolved := map[string]struct {
		name string
		dev  *xmltree.Node
	}{}
	known := []string{}
	for _, device := range edit.Devices(root) {
		key := strings.ToLower(device.Name)
		if _, exists := resolved[key]; !exists {
			known = append(known, device.Name)
		}
		resolved[key] = struct {
			name string
			dev  *xmltree.Node
		}{name: device.Name, dev: device.Node}
	}
	sort.Strings(known)
	if ops.K != pyjson.KArr {
		return pyjson.Null(), errorf("ops must be a list")
	}
	for index, op := range ops.Items() {
		if op.K != pyjson.KObj {
			return pyjson.Null(), errorf("op #%d is not an object", index)
		}
		kindValue, hasKind := op.Field("op")
		if !hasKind || kindValue.IsNull() {
			return pyjson.Null(), errorf("op #%d is missing 'op'", index)
		}
		kind := kindValue.StringValue()
		nameValue, hasName := op.Field("device")
		if !hasName || !nameValue.Truthy() {
			return pyjson.Null(), errorf("op #%d (%s) needs 'device'", index, kind)
		}
		key := strings.ToLower(nameValue.StringValue())
		entry, ok := resolved[key]
		if !ok {
			return pyjson.Null(), errorf("op #%d (%s): no device named %s; devices: %s", index, kind, pyjson.ReprString(nameValue.StringValue()), strings.Join(known, ", "))
		}
		name := entry.name
		dev := entry.dev
		switch kind {
		case "set_ipv4":
			portValue, hasPort := fieldOr(op, "port", "interface")
			addressValue, hasAddress := op.Field("address")
			if !hasPort || !hasAddress || !addressValue.Truthy() {
				return pyjson.Null(), errorf("set_ipv4 needs 'port' and 'address'")
			}
			mask := "255.255.255.0"
			if value, ok := op.Field("mask"); ok && value.K != pyjson.KNull {
				mask = value.StringValue()
			}
			var gateway *string
			if value, ok := op.Field("gateway"); ok && value.K != pyjson.KNull {
				text := value.StringValue()
				gateway = &text
			}
			if err := edit.SetIPv4(dev, portValue.StringValue(), addressValue.StringValue(), mask, gateway); err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			change.Set("port", pyjson.Str(portValue.StringValue()))
			changes = append(changes, pyjson.Obj(change))
		case "set_config":
			linesValue, hasLines := op.Field("lines")
			lines := []string{}
			if hasLines {
				for _, item := range linesValue.Items() {
					lines = append(lines, item.StringValue())
				}
			}
			if len(lines) == 0 {
				return pyjson.Null(), errorf("set_config needs 'lines'")
			}
			replace := false
			if value, ok := op.Field("replace"); ok {
				replace = value.Truthy()
			}
			merged, err := edit.SetConfig(dev, lines, "RUNNINGCONFIG", replace)
			if err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			change.Set("config_lines", pyjson.Int(int64(len(merged))))
			changes = append(changes, pyjson.Obj(change))
		case "rename":
			newName, ok := fieldOr(op, "name")
			if !ok {
				return pyjson.Null(), errorf("rename needs 'name'")
			}
			if err := edit.Rename(dev, newName.StringValue()); err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			change.Set("new_name", pyjson.Str(newName.StringValue()))
			changes = append(changes, pyjson.Obj(change))
		case "set_switchport":
			ifaceValue, hasInterface := fieldOr(op, "port", "interface")
			_, hasVLAN := op.Field("vlan")
			if !hasInterface || !hasVLAN {
				return pyjson.Null(), errorf("set_switchport needs 'port' and 'vlan'")
			}
			vlanValue, _ := op.Field("vlan")
			vlan, err := intValue(vlanValue)
			if err != nil {
				return pyjson.Null(), err
			}
			mode := "access"
			if value, ok := op.Field("mode"); ok && value.K != pyjson.KNull {
				mode = value.StringValue()
			}
			detail, err := SetSwitchport(dev, ifaceValue.StringValue(), int(vlan), mode)
			if err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			for _, key := range detail.ObjectValue().Keys {
				value, _ := detail.Field(key)
				change.Set(key, value)
			}
			changes = append(changes, pyjson.Obj(change))
		case "set_dhcp":
			portValue, hasPort := fieldOr(op, "port", "interface")
			if !hasPort {
				return pyjson.Null(), errorf("set_dhcp needs 'port'")
			}
			enabled := true
			if value, ok := op.Field("enabled"); ok {
				enabled = asBool(value, true)
			}
			detail, err := edit.SetDHCP(dev, portValue.StringValue(), enabled)
			if err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			for _, key := range detail.Keys {
				value, _ := detail.Get(key)
				change.Set(key, value)
			}
			changes = append(changes, pyjson.Obj(change))
		case "set_dns_record":
			recordName, hasName := fieldOr(op, "name", "record")
			address, hasAddress := op.Field("address")
			if !hasName || !hasAddress || !address.Truthy() {
				return pyjson.Null(), errorf("set_dns_record needs 'name' and 'address'")
			}
			ttl := int64(86400)
			if value, ok := op.Field("ttl"); ok && value.K != pyjson.KNull {
				parsed, err := intValue(value)
				if err != nil {
					return pyjson.Null(), errorf("set_dns_record: invalid ttl %s", value.Repr())
				}
				ttl = parsed
			}
			detail, err := edit.SetDNSRecord(dev, recordName.StringValue(), address.StringValue(), ttl)
			if err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			for _, key := range detail.Keys {
				value, _ := detail.Get(key)
				change.Set(key, value)
			}
			changes = append(changes, pyjson.Obj(change))
		case "remove_config":
			needle, ok := fieldOr(op, "contains")
			if !ok {
				return pyjson.Null(), errorf("remove_config needs 'contains'")
			}
			limit := int64(1)
			if value, ok := op.Field("limit"); ok && value.K != pyjson.KNull {
				parsed, err := intValue(value)
				if err != nil {
					return pyjson.Null(), err
				}
				limit = parsed
			}
			detail, err := RemoveLines(dev, needle.StringValue(), int(limit))
			if err != nil {
				return pyjson.Null(), err
			}
			change := pyjson.NewObject()
			change.Set("op", pyjson.Str(kind))
			change.Set("device", pyjson.Str(name))
			for _, key := range detail.ObjectValue().Keys {
				value, _ := detail.Field(key)
				change.Set(key, value)
			}
			changes = append(changes, pyjson.Obj(change))
		default:
			return pyjson.Null(), errorf("unknown op %s", pyjson.ReprString(kind))
		}
	}
	result := pyjson.NewObject()
	result.Set("ops", pyjson.Arr(changes))
	return pyjson.Obj(result), nil
}

// PatchFile loads source, applies ops and writes the result (out or source).
func PatchFile(source string, ops pyjson.Value, out *string) (pyjson.Value, error) {
	root, err := edit.Load(source)
	if err != nil {
		return pyjson.Null(), err
	}
	summary, err := ApplyOps(root, ops)
	if err != nil {
		return pyjson.Null(), err
	}
	target := source
	if out != nil {
		target = *out
	}
	saved, err := edit.Save(root, target)
	if err != nil {
		return pyjson.Null(), err
	}
	info, err := os.Stat(saved)
	if err != nil {
		return pyjson.Null(), err
	}
	result := pyjson.NewObject()
	for _, key := range summary.ObjectValue().Keys {
		value, _ := summary.Field(key)
		result.Set(key, value)
	}
	result.Set("path", pyjson.Str(saved))
	result.Set("bytes", pyjson.Int(info.Size()))
	return pyjson.Obj(result), nil
}
