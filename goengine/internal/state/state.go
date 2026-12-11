// Package state is the Go port of ptforge/state.py: it reads back what a .pkt
// file can prove (interface addressing, routes, NAT, ACLs) and evaluates the
// same expectation objects the Python engine accepts.
package state

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/topo"
	"dsh-ptforge/goengine/internal/web"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors state.StateError.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

// Load decodes one .pkt file into its XML tree.
func Load(path string) (*xmltree.Node, error) { return topo.Load(path) }

var (
	reInterface          = regexp.MustCompile("^interface\\s+(\\S+)")
	reStaticRoute        = regexp.MustCompile("^ip route\\s+(\\S+)\\s+(\\S+)\\s+(\\S+)")
	reAccessVLAN         = regexp.MustCompile("^switchport access vlan\\s+(\\d+)")
	reTrunkVLAN          = regexp.MustCompile("^switchport trunk allowed vlan\\s+(.+)$")
	reDHCPPool           = regexp.MustCompile("(?i)^ip dhcp pool\\s+(\\S+)\\s*$")
	reDHCPNetwork        = regexp.MustCompile("(?i)^network\\s+(\\S+)\\s+(\\S+)")
	reDHCPRouter         = regexp.MustCompile("(?i)^default-router\\s+(.+)$")
	reDHCPDNS            = regexp.MustCompile("(?i)^dns-server\\s+(.+)$")
	reDHCPPoolCommand    = regexp.MustCompile("(?i)^(network|default-router|dns-server|lease|domain-name|option|netbios-name-server|host|client-identifier|hardware-address)\\b")
	reInterfaceAttribute = regexp.MustCompile("^(ip address|ip helper|description|shutdown|no shutdown|switchport|duplex|speed|channel-group|spanning-tree|ip access-group)\\b")
)

// sections is the ordered equivalent of state._sections().
type sections struct {
	order   []string
	bodies  map[string][]string
	current string
}

func newSections() *sections {
	s := &sections{bodies: map[string][]string{}, current: "GLOBAL"}
	s.bodies["GLOBAL"] = []string{}
	s.order = append(s.order, "GLOBAL")
	return s
}

func (s *sections) ensure(name string) {
	if _, ok := s.bodies[name]; !ok {
		s.bodies[name] = []string{}
		s.order = append(s.order, name)
	}
}

func (s *sections) add(line string) { s.bodies[s.current] = append(s.bodies[s.current], line) }

func splitSections(lines []string) *sections {
	s := newSections()
	for _, raw := range lines {
		line := strings.TrimRightFunc(raw, unicode.IsSpace)
		if match := reInterface.FindStringSubmatch(line); match != nil {
			s.current = match[1]
			s.ensure(s.current)
			continue
		}
		stripped := strings.TrimSpace(line)
		first, _ := utf8.DecodeRuneInString(line)
		if s.current != "GLOBAL" && stripped != "" && !unicode.IsSpace(first) &&
			!strings.HasPrefix(stripped, "!") && !reInterfaceAttribute.MatchString(stripped) {
			s.current = "GLOBAL"
		}
		s.add(stripped)
	}
	return s
}

func maskPrefix(mask *string) *int {
	if mask == nil || *mask == "" {
		return nil
	}
	ip := net.ParseIP(*mask)
	if ip == nil {
		return nil
	}
	v4 := ip.To4()
	if v4 == nil {
		return nil
	}
	ones := 0
	seenZero := false
	for _, octet := range v4 {
		for bit := 7; bit >= 0; bit-- {
			if octet&(1<<uint(bit)) != 0 {
				if seenZero {
					return nil
				}
				ones++
			} else {
				seenZero = true
			}
		}
	}
	return &ones
}

func nodeTextPtr(node *xmltree.Node) *string {
	if node == nil {
		return nil
	}
	text := node.Text
	return &text
}

func attrPtr(node *xmltree.Node, name string) *string {
	if node == nil || !node.Has(name) {
		return nil
	}
	value := node.Get(name)
	return &value
}

func optInt(value *int64) pyjson.Value {
	if value == nil {
		return pyjson.Null()
	}
	return pyjson.Int(*value)
}

func optIntPtr(value *int) pyjson.Value {
	if value == nil {
		return pyjson.Null()
	}
	return pyjson.Int(int64(*value))
}

func interfaceState(name string, body []string, port *xmltree.Node) *pyjson.Object {
	var ip, mask, gateway *string
	var prefix *int
	shutdown := false
	dhcpClient := false
	var description, switchMode, trunk *string
	var accessVLAN *int64

	for _, line := range body {
		if strings.TrimSpace(strings.ToLower(line)) == "ip address dhcp" {
			dhcpClient = true
		}
		switch {
		case strings.HasPrefix(line, "ip address "):
			parts := strings.Fields(line)
			if len(parts) >= 4 {
				ip = &parts[2]
				mask = &parts[3]
				prefix = maskPrefix(mask)
			}
		case line == "shutdown":
			shutdown = true
		case strings.HasPrefix(line, "description "):
			value := line[len("description "):]
			description = &value
		case strings.HasPrefix(line, "switchport mode "):
			parts := strings.Fields(line)
			value := parts[len(parts)-1]
			switchMode = &value
		default:
			if match := reAccessVLAN.FindStringSubmatch(line); match != nil {
				number, err := strconv.ParseInt(match[1], 10, 64)
				if err == nil {
					accessVLAN = &number
				}
			}
			if match := reTrunkVLAN.FindStringSubmatch(line); match != nil {
				value := match[1]
				trunk = &value
			}
		}
	}
	if port != nil {
		if value := nodeTextPtr(port.Find("IP")); value != nil && *value != "" {
			ip = value
			mask = nodeTextPtr(port.Find("SUBNET"))
			prefix = maskPrefix(mask)
		}
		if value := nodeTextPtr(port.Find("PORT_GATEWAY")); value != nil && *value != "" {
			gateway = value
		}
		if truthText(port.FindText("PORT_DHCP_ENABLE")) {
			dhcpClient = true
		}
	}

	obj := pyjson.NewObject()
	obj.Set("name", pyjson.Str(name))
	obj.Set("ip", pyjson.StrPtr(ip))
	obj.Set("mask", pyjson.StrPtr(mask))
	obj.Set("prefix", optIntPtr(prefix))
	obj.Set("gateway", pyjson.StrPtr(gateway))
	obj.Set("shutdown", pyjson.Bool(shutdown))
	obj.Set("description", pyjson.StrPtr(description))
	obj.Set("switchport_mode", pyjson.StrPtr(switchMode))
	obj.Set("access_vlan", optInt(accessVLAN))
	obj.Set("trunk_vlans", pyjson.StrPtr(trunk))
	obj.Set("dhcp_client", pyjson.Bool(dhcpClient))
	return obj
}

func cidr(network, mask string) *string {
	_, parsed, err := net.ParseCIDR(network + "/" + mask)
	if err != nil {
		return nil
	}
	ones, _ := parsed.Mask.Size()
	value := parsed.IP.String() + "/" + strconv.Itoa(ones)
	return &value
}

func hostname(lines []string) *string {
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if !strings.HasPrefix(line, "hostname ") {
			continue
		}
		rest := strings.TrimLeftFunc(line[len("hostname"):], unicode.IsSpace)
		if rest == "" {
			continue
		}
		return &rest
	}
	return nil
}

func truthText(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func truthValue(value pyjson.Value) bool {
	if value.K == pyjson.KStr {
		return truthText(value.S)
	}
	return value.Truthy()
}

func vlanTokens(value string) map[string]bool {
	tokens := map[string]bool{}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	}) {
		if part != "" {
			tokens[part] = true
		}
	}
	return tokens
}

func dhcpPools(lines []string) []pyjson.Value {
	pools := []pyjson.Value{}
	var current *pyjson.Object
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || line == "!" {
			current = nil
			continue
		}
		if match := reDHCPPool.FindStringSubmatch(line); match != nil {
			current = pyjson.NewObject()
			current.Set("name", pyjson.Str(match[1]))
			current.Set("network", pyjson.Null())
			current.Set("mask", pyjson.Null())
			current.Set("default_router", pyjson.Null())
			current.Set("dns_servers", pyjson.Arr([]pyjson.Value{}))
			pools = append(pools, pyjson.Obj(current))
			continue
		}
		if current == nil {
			continue
		}
		if !reDHCPPoolCommand.MatchString(line) {
			current = nil
			continue
		}
		if match := reDHCPNetwork.FindStringSubmatch(line); match != nil {
			current.Set("network", pyjson.Str(match[1]))
			current.Set("mask", pyjson.Str(match[2]))
			continue
		}
		if match := reDHCPRouter.FindStringSubmatch(line); match != nil {
			current.Set("default_router", pyjson.Str(strings.TrimSpace(match[1])))
			continue
		}
		if match := reDHCPDNS.FindStringSubmatch(line); match != nil {
			servers := []pyjson.Value{}
			for _, server := range strings.Fields(match[1]) {
				servers = append(servers, pyjson.Str(server))
			}
			current.Set("dns_servers", pyjson.Arr(servers))
		}
	}
	return pools
}

func cleanText(node *xmltree.Node) *string {
	if node == nil {
		return nil
	}
	text := strings.TrimSpace(node.Text)
	if text == "" {
		return nil
	}
	return &text
}

func dnsState(engine *xmltree.Node) (bool, []pyjson.Value) {
	dns := engine.Find("DNS_SERVER")
	if dns == nil {
		return false, []pyjson.Value{}
	}
	enabled := truthText(dns.FindText("ENABLED"))
	records := []pyjson.Value{}
	database := dns.Find("NAMESERVER-DATABASE")
	if database != nil {
		for _, entry := range database.ChildrenNamed("RESOURCE-RECORD") {
			ttlText := strings.TrimSpace(entry.FindText("TTL"))
			var ttl *int64
			if ttlText != "" {
				if number, err := strconv.ParseInt(ttlText, 10, 64); err == nil {
					ttl = &number
				}
			}
			record := pyjson.NewObject()
			record.Set("type", pyjson.StrPtr(cleanText(entry.Child("TYPE"))))
			record.Set("name", pyjson.StrPtr(cleanText(entry.Child("NAME"))))
			record.Set("ttl", optInt(ttl))
			record.Set("address", pyjson.StrPtr(cleanText(entry.Child("IPADDRESS"))))
			records = append(records, pyjson.Obj(record))
		}
	}
	return enabled, records
}

func firstField(entry pyjson.Value, keys ...string) (pyjson.Value, bool) {
	for _, key := range keys {
		if value, ok := entry.Field(key); ok && value.Truthy() {
			return value, true
		}
	}
	return pyjson.Null(), false
}

func pyListRepr(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = pyjson.ReprString(item)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func pyReprValue(value pyjson.Value) string {
	if value.K == pyjson.KStr {
		return pyjson.ReprString(value.S)
	}
	return value.Repr()
}

func deviceElement(root *xmltree.Node, name string) (*xmltree.Node, error) {
	lowered := strings.ToLower(name)
	available := []string{}
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		engine := dev.Child("ENGINE")
		if engine == nil {
			continue
		}
		engineName := engine.FindText("NAME")
		if engineName == "" {
			engineName = "?"
		}
		available = append(available, engineName)
		if strings.ToLower(engine.FindText("NAME")) == lowered {
			return dev, nil
		}
	}
	return nil, &Error{Message: fmt.Sprintf("device %s not found (have: %s)", pyjson.ReprString(name), strings.Join(available, ", "))}
}

func buildState(dev, engine *xmltree.Node) *pyjson.Object {
	lines := topo.ConfigLines(dev, "RUNNINGCONFIG")
	block := splitSections(lines)
	names := catalog.PortNames(dev)
	ports := catalog.Ports(dev)

	interfaces := []pyjson.Value{}
	seen := map[string]bool{}
	for index, port := range ports {
		portName := ""
		if index < len(names) {
			portName = names[index]
		}
		if portName == "" {
			continue
		}
		seen[portName] = true
		interfaces = append(interfaces, pyjson.Obj(interfaceState(portName, block.bodies[portName], port)))
	}
	for _, section := range block.order {
		if section == "GLOBAL" || seen[section] {
			continue
		}
		interfaces = append(interfaces, pyjson.Obj(interfaceState(section, block.bodies[section], nil)))
	}

	routes := []pyjson.Value{}
	nat := []pyjson.Value{}
	acls := pyjson.NewObject()
	for _, line := range lines {
		if match := reStaticRoute.FindStringSubmatch(line); match != nil {
			route := pyjson.NewObject()
			route.Set("network", pyjson.Str(match[1]))
			route.Set("mask", pyjson.Str(match[2]))
			route.Set("cidr", pyjson.StrPtr(cidr(match[1], match[2])))
			route.Set("next_hop", pyjson.Str(match[3]))
			routes = append(routes, pyjson.Obj(route))
		}
		if strings.HasPrefix(line, "ip nat ") {
			nat = append(nat, pyjson.Str(line))
		}
		if strings.HasPrefix(line, "access-list ") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			key := fields[1]
			existing, ok := acls.Get(key)
			if !ok {
				acls.Set(key, pyjson.Arr([]pyjson.Value{}))
				existing, _ = acls.Get(key)
			}
			items := append(append([]pyjson.Value{}, existing.Items()...), pyjson.Str(line))
			acls.Set(key, pyjson.Arr(items))
		}
	}

	obj := pyjson.NewObject()
	obj.Set("name", pyjson.StrPtr(nodeTextPtr(engine.Find("NAME"))))
	typeEl := engine.Find("TYPE")
	if typeEl != nil {
		obj.Set("kind", pyjson.Str(typeEl.Text))
		obj.Set("model", pyjson.StrPtr(attrPtr(typeEl, "model")))
	} else {
		obj.Set("kind", pyjson.Null())
		obj.Set("model", pyjson.Null())
	}
	obj.Set("hostname", pyjson.StrPtr(hostname(lines)))
	obj.Set("interfaces", pyjson.Arr(interfaces))
	obj.Set("static_routes", pyjson.Arr(routes))
	obj.Set("nat", pyjson.Arr(nat))
	obj.Set("acls", pyjson.Obj(acls))
	dnsEnabled, dnsRecords := dnsState(engine)
	obj.Set("dhcp_pools", pyjson.Arr(dhcpPools(lines)))
	obj.Set("dns_enabled", pyjson.Bool(dnsEnabled))
	obj.Set("dns_records", pyjson.Arr(dnsRecords))
	config := make([]pyjson.Value, len(lines))
	for i, line := range lines {
		config[i] = pyjson.Str(line)
	}
	obj.Set("config_lines", pyjson.Arr(config))
	return obj
}

// DeviceState returns the configured state of one device.
func DeviceState(root *xmltree.Node, name string) (pyjson.Value, error) {
	lowered := strings.ToLower(name)
	var devices []*xmltree.Node
	var available []string
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		engine := dev.Child("ENGINE")
		if engine == nil {
			continue
		}
		devices = append(devices, dev)
		engineName := engine.FindText("NAME")
		if engineName == "" {
			engineName = "?"
		}
		available = append(available, engineName)
		if strings.ToLower(engine.FindText("NAME")) == lowered {
			return pyjson.Obj(buildState(dev, dev.Child("ENGINE"))), nil
		}
	}
	return pyjson.Null(), &Error{Message: fmt.Sprintf("device %s not found (have: %s)", pyjson.ReprString(name), strings.Join(available, ", "))}
}

// Describe returns the same summary object as state.describe().
func Describe(root *xmltree.Node) pyjson.Value {
	devices := []pyjson.Value{}
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		engine := dev.Child("ENGINE")
		if engine == nil {
			continue
		}
		devices = append(devices, pyjson.Obj(buildState(dev, engine)))
	}
	obj := pyjson.NewObject()
	obj.Set("version", pyjson.StrPtr(nodeTextPtr(root.Find("VERSION"))))
	obj.Set("devices", pyjson.Arr(devices))
	return pyjson.Obj(obj)
}

func interfaceNamed(state pyjson.Value, name string) (pyjson.Value, bool) {
	interfaces, ok := state.Field("interfaces")
	if !ok {
		return pyjson.Null(), false
	}
	lowered := strings.ToLower(name)
	for _, iface := range interfaces.Items() {
		current, ok := iface.Field("name")
		if ok && strings.ToLower(current.StringValue()) == lowered {
			return iface, true
		}
	}
	return pyjson.Null(), false
}

// Check evaluates simple expectations exactly like state.check().
func Check(root *xmltree.Node, expectations []pyjson.Value) (pyjson.Value, error) {
	results := []pyjson.Value{}
	allOK := true
	for _, expect := range expectations {
		device := ""
		if value, ok := expect.Field("device"); ok {
			device = value.StringValue()
		}
		current, err := DeviceState(root, device)
		if err != nil {
			return pyjson.Null(), err
		}
		problems := []pyjson.Value{}
		evidence := []pyjson.Value{}

		if wanted, ok := expect.Field("route"); ok {
			found := ""
			var cidrs []string
			if routes, ok := current.Field("static_routes"); ok {
				for _, route := range routes.Items() {
					cidrValue, _ := route.Field("cidr")
					cidrs = append(cidrs, cidrValue.Repr())
				}
			}
			if len(cidrs) > 0 {
				found = "[" + strings.Join(cidrs, ", ") + "]"
			} else {
				found = "none"
			}
			hit := false
			if routes, ok := current.Field("static_routes"); ok {
				for _, route := range routes.Items() {
					cidrValue, _ := route.Field("cidr")
					if pyjson.Equal(cidrValue, wanted) {
						hit = true
						break
					}
				}
			}
			if hit {
				evidence = append(evidence, pyjson.Str("route "+wanted.StringValue()+" present"))
			} else {
				problems = append(problems, pyjson.Str("route "+wanted.StringValue()+" missing (have: "+found+")"))
			}
		}
		if name, ok := expect.Field("interface"); ok {
			iface, found := interfaceNamed(current, name.StringValue())
			if !found {
				problems = append(problems, pyjson.Str("interface "+name.StringValue()+" missing"))
			} else {
				ifaceName, _ := iface.Field("name")
				if wantedIP, ok := expect.Field("ip"); ok {
					actualIP, _ := iface.Field("ip")
					if !pyjson.Equal(actualIP, wantedIP) {
						problems = append(problems, pyjson.Str(ifaceName.StringValue()+" ip "+pyRender(actualIP)+" != "+pyRender(wantedIP)))
					}
				}
				if wantedVLAN, ok := expect.Field("access_vlan"); ok {
					actualVLAN, _ := iface.Field("access_vlan")
					if !pyjson.Equal(actualVLAN, wantedVLAN) {
						problems = append(problems, pyjson.Str(ifaceName.StringValue()+" access vlan "+pyRender(actualVLAN)+" != "+pyRender(wantedVLAN)))
					}
				}
				if wantedTrunk, ok := expect.Field("trunk_vlans"); ok {
					actualTrunk, _ := iface.Field("trunk_vlans")
					if actualTrunk.IsNull() {
						problems = append(problems, pyjson.Str(ifaceName.StringValue()+" has no trunk allowed vlan list"))
					} else if !sameVLANs(pyRender(actualTrunk), pyRender(wantedTrunk)) {
						problems = append(problems, pyjson.Str(ifaceName.StringValue()+" trunk vlans "+pyRender(actualTrunk)+" != "+pyRender(wantedTrunk)))
					}
				}
				if wantedClient, ok := expect.Field("dhcp_client"); ok {
					actualClientValue, _ := iface.Field("dhcp_client")
					actualClient := actualClientValue.Truthy()
					wantedClientValue := truthValue(wantedClient)
					if actualClient != wantedClientValue {
						problems = append(problems, pyjson.Str(ifaceName.StringValue()+" dhcp_client "+pyBool(actualClient)+" != "+pyBool(wantedClientValue)))
					}
				}
				if len(problems) == 0 {
					evidence = append(evidence, pyjson.Str(ifaceName.StringValue()+" matches"))
				}
			}
		}
		if hint, ok := expect.Field("nat"); ok {
			lines, _ := current.Field("nat")
			hits := []pyjson.Value{}
			for _, line := range lines.Items() {
				if strings.Contains(line.StringValue(), hint.StringValue()) {
					hits = append(hits, line)
				}
			}
			if len(hits) > 0 {
				evidence = append(evidence, hits...)
			} else {
				problems = append(problems, pyjson.Str("no 'ip nat' line containing "+hint.Repr()))
			}
		}
		if needle, ok := expect.Field("config_contains"); ok {
			lines, _ := current.Field("config_lines")
			hit := false
			for _, line := range lines.Items() {
				if strings.Contains(line.StringValue(), needle.StringValue()) {
					hit = true
					break
				}
			}
			if hit {
				evidence = append(evidence, pyjson.Str("config contains "+needle.Repr()))
			} else {
				problems = append(problems, pyjson.Str("config lacks "+needle.Repr()))
			}
		}
		if poolSpec, ok := expect.Field("dhcp_pool"); ok {
			poolNameValue := poolSpec
			var wantedNetwork, wantedMask pyjson.Value
			hasNetwork, hasMask := false, false
			if poolSpec.K == pyjson.KObj {
				if value, ok := firstField(poolSpec, "name"); ok {
					poolNameValue = value
				} else {
					poolNameValue = pyjson.Null()
				}
				if value, ok := firstField(poolSpec, "network"); ok {
					wantedNetwork, hasNetwork = value, true
				} else if value, ok := firstField(expect, "network"); ok {
					wantedNetwork, hasNetwork = value, true
				}
				if value, ok := firstField(poolSpec, "mask"); ok {
					wantedMask, hasMask = value, true
				} else if value, ok := firstField(expect, "mask"); ok {
					wantedMask, hasMask = value, true
				}
			} else {
				if value, ok := firstField(expect, "network"); ok {
					wantedNetwork, hasNetwork = value, true
				}
				if value, ok := firstField(expect, "mask"); ok {
					wantedMask, hasMask = value, true
				}
			}
			poolName := pyRender(poolNameValue)
			var pool pyjson.Value
			found := false
			pools, _ := current.Field("dhcp_pools")
			poolNames := []string{}
			for _, item := range pools.Items() {
				nameValue, _ := item.Field("name")
				poolNames = append(poolNames, pyRender(nameValue))
				if strings.EqualFold(nameValue.StringValue(), poolName) {
					pool = item
					found = true
				}
			}
			before := len(problems)
			if !found {
				names := "none"
				if len(poolNames) > 0 {
					names = pyListRepr(poolNames)
				}
				problems = append(problems, pyjson.Str("dhcp pool "+pyReprValue(poolNameValue)+" missing (have: "+names+")"))
			} else {
				if hasNetwork {
					actualNetwork, _ := pool.Field("network")
					if !pyjson.Equal(actualNetwork, wantedNetwork) {
						problems = append(problems, pyjson.Str("dhcp pool "+poolName+" network "+pyRender(actualNetwork)+" != "+pyRender(wantedNetwork)))
					}
				}
				if hasMask {
					actualMask, _ := pool.Field("mask")
					if !pyjson.Equal(actualMask, wantedMask) {
						problems = append(problems, pyjson.Str("dhcp pool "+poolName+" mask "+pyRender(actualMask)+" != "+pyRender(wantedMask)))
					}
				}
			}
			if len(problems) == before {
				evidence = append(evidence, pyjson.Str("dhcp pool "+poolName+" present"))
			}
		}
		if recordSpec, ok := expect.Field("dns_record"); ok {
			var recordName pyjson.Value
			hasRecordName := false
			var wantedAddress pyjson.Value
			hasWantedAddress := false
			if recordSpec.K == pyjson.KObj {
				if value, ok := firstField(recordSpec, "name", "host"); ok {
					recordName, hasRecordName = value, true
				}
				if value, ok := firstField(recordSpec, "address", "ip"); ok {
					wantedAddress, hasWantedAddress = value, true
				} else if value, ok := firstField(expect, "address"); ok {
					wantedAddress, hasWantedAddress = value, true
				}
			} else {
				recordName, hasRecordName = recordSpec, true
				if value, ok := firstField(expect, "address", "ip"); ok {
					wantedAddress, hasWantedAddress = value, true
				}
			}
			before := len(problems)
			if !hasRecordName {
				problems = append(problems, pyjson.Str("dns_record needs a record name"))
			} else {
				typeOf := func(item pyjson.Value) string {
					value, _ := item.Field("type")
					return strings.ToUpper(value.StringValue())
				}
				nameOf := func(item pyjson.Value) string {
					value, _ := item.Field("name")
					return value.StringValue()
				}
				records, _ := current.Field("dns_records")
				matches := []pyjson.Value{}
				names := []string{}
				for _, item := range records.Items() {
					names = append(names, pyRender(func() pyjson.Value { value, _ := item.Field("name"); return value }()))
					if strings.EqualFold(nameOf(item), pyRender(recordName)) && typeOf(item) == "A-REC" {
						matches = append(matches, item)
					}
				}
				enabled, _ := current.Field("dns_enabled")
				if len(matches) == 0 {
					have := "none"
					if len(names) > 0 {
						have = pyListRepr(names)
					}
					problems = append(problems, pyjson.Str("dns record "+pyReprValue(recordName)+" missing (have: "+have+")"))
				} else if !enabled.Truthy() {
					problems = append(problems, pyjson.Str("DNS server is disabled"))
				} else if hasWantedAddress {
					actualAddress, _ := matches[0].Field("address")
					if !pyjson.Equal(actualAddress, wantedAddress) {
						problems = append(problems, pyjson.Str("dns record "+pyRender(recordName)+" address "+pyRender(actualAddress)+" != "+pyRender(wantedAddress)))
					}
				}
			}
			if len(problems) == before {
				evidence = append(evidence, pyjson.Str("dns record "+pyRender(recordName)+" present"))
			}
		}
		if pageSpec, ok := expect.Field("http_page"); ok {
			var pageName pyjson.Value
			hasPageName := false
			var needle pyjson.Value
			hasNeedle := false
			if pageSpec.K == pyjson.KObj {
				if value, ok := firstField(pageSpec, "name", "page"); ok {
					pageName, hasPageName = value, true
				}
				if value, ok := pageSpec.Field("contains"); ok {
					needle, hasNeedle = value, !value.IsNull()
				} else if value, ok := expect.Field("contains"); ok {
					needle, hasNeedle = value, !value.IsNull()
				}
			} else {
				pageName, hasPageName = pageSpec, true
				if value, ok := expect.Field("contains"); ok {
					needle, hasNeedle = value, !value.IsNull()
				}
			}
			before := len(problems)
			if !hasPageName {
				problems = append(problems, pyjson.Str("http_page needs a page name"))
			} else {
				deviceName, _ := current.Field("name")
				element, err := deviceElement(root, deviceName.StringValue())
				if err != nil {
					problems = append(problems, pyjson.Str(err.Error()))
				} else {
					html, err := web.PageHTML(element, pyRender(pageName))
					if err != nil {
						problems = append(problems, pyjson.Str(err.Error()))
					} else if hasNeedle && !strings.Contains(html, pyRender(needle)) {
						problems = append(problems, pyjson.Str("http page "+pyReprValue(pageName)+" does not contain "+pyReprValue(needle)))
					}
				}
			}
			if len(problems) == before {
				evidence = append(evidence, pyjson.Str("http page "+pyRender(pageName)+" present"))
			}
		}

		ok := len(problems) == 0
		if !ok {
			allOK = false
		}
		deviceName, _ := current.Field("name")
		result := pyjson.NewObject()
		result.Set("device", deviceName)
		result.Set("expect", expect)
		result.Set("ok", pyjson.Bool(ok))
		result.Set("evidence", pyjson.Arr(evidence))
		result.Set("problems", pyjson.Arr(problems))
		results = append(results, pyjson.Obj(result))
	}
	report := pyjson.NewObject()
	report.Set("ok", pyjson.Bool(allOK))
	report.Set("results", pyjson.Arr(results))
	return pyjson.Obj(report), nil
}

func sameVLANs(left, right string) bool {
	a := vlanTokens(left)
	b := vlanTokens(right)
	if len(a) != len(b) {
		return false
	}
	for token := range a {
		if !b[token] {
			return false
		}
	}
	return true
}

func pyBool(value bool) string {
	if value {
		return "True"
	}
	return "False"
}

// pyRender is Python's str() for the values that reach the check messages.
func pyRender(value pyjson.Value) string {
	if value.IsNull() {
		return "None"
	}
	if value.K == pyjson.KStr {
		return value.StringValue()
	}
	return value.Repr()
}
