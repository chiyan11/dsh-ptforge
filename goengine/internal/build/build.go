// Package build is the Go port of ptforge/build.py: it assembles a Packet
// Tracer document from templates, places a physical node for every generated
// device and wires the LINK/CABLE records Packet Tracer needs to keep a file
// openable after it is saved again.
package build

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	mathrand "math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"dsh-ptforge/goengine/assets"
	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/pkt"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors the ValueError/CatalogError pairs raised by build.py.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func errorf(format string, args ...any) *Error { return &Error{Message: fmt.Sprintf(format, args...)} }

// CABLE_TYPES maps a cable name to (link TYPE, CABLE TYPE, GEO_VIEW_COLOR).
var CABLE_TYPES = map[string][3]string{
	"straight": {"eCopper", "eStraightThrough", "#6ba72e"},
	"cross":    {"eCopper", "eCrossOver", "#b03a2e"},
	"fiber":    {"eFiber", "eFiber", "#d4ac0d"},
	"serial":   {"eSerial", "eSerial", "#2e86c1"},
	"console":  {"eConsole", "eConsole", "#7f8c8d"},
	"phone":    {"ePhone", "ePhone", "#8e44ad"},
	"coaxial":  {"eCoaxial", "eCoaxial", "#5d6d7e"},
}

// PHYSICAL_CHAIN is the physical workspace node chain generated devices live in.
var PHYSICAL_CHAIN = []string{"Intercity", "Home City", "Corporate Office", "Main Wiring Closet"}

// DEFAULT_PHYSICAL_PATH is the comma separated GUID path used when a spec does
// not override it.
var DEFAULT_PHYSICAL_PATH = strings.Join(PHYSICAL_CHAIN, ",")

// Handle is one device added to the builder (build.DeviceHandle).
type Handle struct {
	Name    string
	Model   string
	Ref     string
	Element *xmltree.Node
	used    map[string]bool
}

// Builder assembles a skeleton + devices + links in memory.
type Builder struct {
	Root      *xmltree.Node
	devicesEl *xmltree.Node
	linksEl   *xmltree.Node

	physical          []string
	physicalContainer *xmltree.Node

	devices map[string]*Handle
	refs    map[string]bool
	rng     *mathrand.Rand
}

// New builds an empty topology document.
func New() (*Builder, error) {
	raw, err := assets.Skeleton()
	if err != nil {
		return nil, err
	}
	root, err := xmltree.Parse(raw)
	if err != nil {
		return nil, err
	}
	network := root.Child("NETWORK")
	if network == nil {
		return nil, errorf("skeleton has no NETWORK element")
	}
	devicesEl := network.Child("DEVICES")
	linksEl := network.Child("LINKS")
	if devicesEl == nil || linksEl == nil {
		return nil, errorf("skeleton NETWORK lacks DEVICES/LINKS")
	}
	b := &Builder{
		Root:      root,
		devicesEl: devicesEl,
		linksEl:   linksEl,
		devices:   map[string]*Handle{},
		refs:      map[string]bool{},
		rng:       mathrand.New(mathrand.NewSource(time.Now().UnixNano())),
	}
	uuids, container, err := b.findPhysicalAnchor()
	if err != nil {
		return nil, err
	}
	b.physical = uuids
	b.physicalContainer = container
	return b, nil
}

func (b *Builder) randrange(lo, hi int64) int64 {
	return lo + b.rng.Int63n(hi-lo)
}

func (b *Builder) findPhysicalAnchor() ([]string, *xmltree.Node, error) {
	workspace := b.Root.Child("PHYSICALWORKSPACE")
	if workspace == nil {
		return nil, nil, errorf("skeleton has no PHYSICALWORKSPACE")
	}
	uuids := []string{}
	nodes := workspace.ChildrenNamed("NODE")
	var node *xmltree.Node
	for _, wanted := range PHYSICAL_CHAIN {
		var match *xmltree.Node
		for _, candidate := range nodes {
			if candidate.FindText("NAME") == wanted {
				match = candidate
				break
			}
		}
		if match == nil {
			return nil, nil, errorf("physical workspace has no node %s", pyjson.ReprString(wanted))
		}
		uuid := match.FindText("UUID_STR")
		if uuid == "" {
			uuid = randomUUID()
			setText(match, "UUID_STR", uuid)
		}
		uuids = append(uuids, uuid)
		node = match
		children := match.Child("CHILDREN")
		if children == nil {
			children = match.NewChild("CHILDREN")
		}
		nodes = children.ChildrenNamed("NODE")
	}
	children := node.Child("CHILDREN")
	if children == nil {
		children = node.NewChild("CHILDREN")
	}
	var rack *xmltree.Node
	for _, candidate := range children.ChildrenNamed("NODE") {
		if candidate.FindText("NAME") == "Rack" {
			rack = candidate
			break
		}
	}
	if rack != nil {
		rackUUID := rack.FindText("UUID_STR")
		if rackUUID == "" {
			rackUUID = randomUUID()
			setText(rack, "UUID_STR", rackUUID)
		}
		uuids = append(uuids, rackUUID)
		inner := rack.Child("CHILDREN")
		if inner == nil {
			inner = rack.NewChild("CHILDREN")
		}
		return uuids, inner, nil
	}
	return uuids, children, nil
}

// attachPhysical creates the device's physical NODE and returns its GUID path.
func (b *Builder) attachPhysical(name string, index int) string {
	uuid := randomUUID()
	node := &xmltree.Node{Name: "NODE"}
	head := [][2]string{
		{"X", strconv.Itoa(index % 8)},
		{"Y", "0"},
		{"TYPE", "6"},
		{"NAME", name},
		{"SX", "1"},
		{"SY", "1"},
		{"W", "0"},
		{"H", "0"},
		{"D", "0"},
		{"PATH", "../art/Background/grid_100x100.png"},
	}
	for _, pair := range head {
		el := appendText(node, pair[0], pair[1])
		if pair[0] == "NAME" {
			el.Set("translate", "true")
		}
	}
	appendText(node, "CHILDREN", "")
	tail := [][2]string{
		{"MANUAL_SCALING", "false"},
		{"SCALED_PIXMAP_WIDTH", "0"},
		{"SCALED_PIXMAP_HEIGHT", "0"},
		{"INIT_WIDTH", "0"},
		{"INIT_HEIGHT", "0"},
		{"INIT_DEPTH", "0"},
		{"INIT_SX", "1"},
		{"INIT_SY", "1"},
		{"INIT_SZ", "1"},
		{"BG_TILED", "false"},
		{"CUSTOM_IMAGE_WIDTH", "-1"},
		{"CUSTOM_IMAGE_HEIGHT", "-1"},
		{"SCALE_FACTOR", "1"},
		{"UUID_STR", uuid},
		{"SLOT", "0"},
		{"SUB_SLOT", "0"},
	}
	for _, pair := range tail {
		appendText(node, pair[0], pair[1])
	}
	b.physicalContainer.Append(node)
	chain := append(append([]string{}, b.physical...), uuid)
	return strings.Join(chain, ",")
}

// DeviceOptions carries the optional add_device keywords.
type DeviceOptions struct {
	Config      []string
	StartConfig []string
	Physical    *string
	IPv4        *IPv4
	DHCP        bool
	Port        *string
}

// IPv4 is one static address assignment (address, mask, gateway).
type IPv4 struct {
	Address string
	Mask    string
	Gateway string
}

// AddDevice appends one device.  A nil name reproduces Python's
// "{model}-{n}" default.
func (b *Builder) AddDevice(model string, name *string, x, y float64, opt DeviceOptions) (*Handle, error) {
	deviceName := ""
	if name != nil {
		deviceName = *name
	}
	if deviceName != "" {
		if _, exists := b.devices[deviceName]; exists {
			return nil, errorf("duplicate device name: %s", deviceName)
		}
	}
	element, err := catalog.Template(model)
	if err != nil {
		return nil, err
	}
	eng, err := catalog.Engine(element)
	if err != nil {
		return nil, err
	}
	if deviceName == "" {
		deviceName = fmt.Sprintf("%s-%d", model, len(b.devices))
	}
	nameEl := eng.Child("NAME")
	if nameEl == nil {
		nameEl = eng.NewChild("NAME")
	}
	nameEl.Text = deviceName
	nameEl.Set("translate", "true")

	ref := b.newRef()
	refEl := eng.Child("SAVE_REF_ID")
	if refEl == nil {
		refEl = eng.NewChild("SAVE_REF_ID")
	}
	refEl.Text = ref

	coord := eng.Child("COORD_SETTINGS")
	if coord == nil {
		coord = eng.NewChild("COORD_SETTINGS")
	}
	setText(coord, "X_COORD", strconv.FormatFloat(x, 'f', 2, 64))
	setText(coord, "Y_COORD", strconv.FormatFloat(y, 'f', 2, 64))
	setText(coord, "Z_COORD", "0")

	physicalPath := ""
	if opt.Physical == nil {
		physicalPath = b.attachPhysical(deviceName, len(b.devices))
	} else {
		physicalPath = *opt.Physical
	}
	b.place(element, x, y, physicalPath)

	setText(eng, "POWER", "true")
	if serial := eng.Child("SERIALNUMBER"); serial != nil {
		serial.Text = "PTT" + randomHexString(b.rng, 8)
	}

	for _, portEl := range catalog.Ports(element) {
		mac := b.macAddress()
		setText(portEl, "MACADDRESS", mac)
		setText(portEl, "BIA", mac)
	}

	if opt.IPv4 != nil && opt.DHCP {
		return nil, errorf("ipv4 and dhcp are mutually exclusive")
	}
	if opt.IPv4 != nil {
		if err := b.applyIPv4(element, *opt.IPv4, opt.Port); err != nil {
			return nil, err
		}
	} else if opt.DHCP {
		if err := b.applyDHCP(element, opt.Port); err != nil {
			return nil, err
		}
	}

	applyConfig(eng, "RUNNINGCONFIG", opt.Config)
	applyConfig(eng, "STARTUPCONFIG", opt.StartConfig)

	b.devicesEl.Append(element)
	handle := &Handle{Name: deviceName, Model: model, Ref: ref, Element: element, used: map[string]bool{}}
	b.devices[deviceName] = handle
	return handle, nil
}

// Connect adds one LINK/CABLE record between two named devices.
func (b *Builder) Connect(a, c string, aPort, bPort *string, cable *string) error {
	da, err := b.device(a)
	if err != nil {
		return err
	}
	db, err := b.device(c)
	if err != nil {
		return err
	}
	pa, err := b.pickPort(da, aPort)
	if err != nil {
		return err
	}
	pb, err := b.pickPort(db, bPort)
	if err != nil {
		return err
	}
	cableName := ""
	if cable != nil {
		cableName = *cable
	}
	if cableName == "" {
		if cableFamily(da.Model) == cableFamily(db.Model) {
			cableName = "cross"
		} else {
			cableName = "straight"
		}
	}
	types, ok := CABLE_TYPES[cableName]
	if !ok {
		types = CABLE_TYPES["straight"]
	}
	link := b.linksEl.NewChild("LINK")
	appendText(link, "TYPE", types[0])
	cableEl := link.NewChild("CABLE")
	appendText(cableEl, "LENGTH", "1")
	appendText(cableEl, "FUNCTIONAL", "true")
	appendText(cableEl, "FROM", da.Ref)
	appendText(cableEl, "PORT", pa)
	appendText(cableEl, "TO", db.Ref)
	appendText(cableEl, "PORT", pb)
	fromAddr, err := devAddr(da.Element)
	if err != nil {
		return err
	}
	toAddr, err := devAddr(db.Element)
	if err != nil {
		return err
	}
	appendText(cableEl, "FROM_DEVICE_MEM_ADDR", fromAddr)
	appendText(cableEl, "TO_DEVICE_MEM_ADDR", toAddr)
	appendText(cableEl, "FROM_PORT_MEM_ADDR", strconv.FormatInt(b.randrange(1<<41, 1<<42), 10))
	appendText(cableEl, "TO_PORT_MEM_ADDR", strconv.FormatInt(b.randrange(1<<41, 1<<42), 10))
	appendText(cableEl, "GEO_VIEW_COLOR", types[2])
	appendText(cableEl, "IS_MANAGED_IN_RACK_VIEW", "false")
	appendText(cableEl, "TYPE", types[1])
	return nil
}

// ToXML renders the document the way ET.tostring(root, encoding="utf-8") does.
func (b *Builder) ToXML() []byte { return xmltree.Serialize(b.Root) }

// Save encodes and writes the .pkt container.
func (b *Builder) Save(path string) (string, error) {
	container, err := pkt.EncodeContainer(b.ToXML())
	if err != nil {
		return "", err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(path, container, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func (b *Builder) applyIPv4(element *xmltree.Node, ipv4 IPv4, portName *string) error {
	plist := catalog.Ports(element)
	if len(plist) == 0 {
		return errorf("%s: no ports", catalog.ModelOf(element))
	}
	var port *xmltree.Node
	if portName != nil && *portName != "" {
		idx := catalog.PortIndex(element, *portName)
		if idx < 0 {
			available := []string{}
			for _, n := range catalog.PortNames(element) {
				if n != "" {
					available = append(available, n)
				}
			}
			return errorf("no interface %s; available: %s", pyjson.ReprString(*portName), strings.Join(available, ", "))
		}
		port = plist[idx]
	} else {
		port = plist[0]
	}
	setText(port, "IP", ipv4.Address)
	setText(port, "SUBNET", ipv4.Mask)
	setText(port, "PORT_GATEWAY", ipv4.Gateway)
	setText(port, "PORT_DHCP_ENABLE", "false")
	eng, err := catalog.Engine(element)
	if err != nil {
		return err
	}
	setText(eng, "GATEWAY", ipv4.Gateway)
	if dhcp := eng.Child("DHCP_CLIENT"); dhcp != nil {
		setText(dhcp, "ENABLED", "false")
	}
	return nil
}

func (b *Builder) applyDHCP(element *xmltree.Node, portName *string) error {
	plist := catalog.Ports(element)
	if len(plist) == 0 {
		return errorf("%s: no ports", catalog.ModelOf(element))
	}
	var port *xmltree.Node
	if portName != nil && *portName != "" {
		idx := catalog.PortIndex(element, *portName)
		if idx < 0 {
			available := []string{}
			for _, n := range catalog.PortNames(element) {
				if n != "" {
					available = append(available, n)
				}
			}
			return errorf("no interface %s; available: %s", pyjson.ReprString(*portName), strings.Join(available, ", "))
		}
		port = plist[idx]
	} else {
		port = plist[0]
	}
	setText(port, "IP", "")
	setText(port, "SUBNET", "")
	setText(port, "PORT_GATEWAY", "")
	setText(port, "PORT_DHCP_ENABLE", "true")
	eng, err := catalog.Engine(element)
	if err != nil {
		return err
	}
	setText(eng, "GATEWAY", "")
	if dhcp := eng.Child("DHCP_CLIENT"); dhcp != nil {
		setText(dhcp, "ENABLED", "true")
	}
	return nil
}

func (b *Builder) place(element *xmltree.Node, x, y float64, physical string) {
	ws := element.Child("WORKSPACE")
	if ws == nil {
		ws = element.NewChild("WORKSPACE")
	}
	logical := ws.Child("LOGICAL")
	if logical == nil {
		logical = ws.NewChild("LOGICAL")
	}
	setText(logical, "X", strconv.FormatFloat(x, 'g', -1, 64))
	setText(logical, "Y", strconv.FormatFloat(y, 'g', -1, 64))
	if logical.Child("DEVCLUSTERID") == nil {
		setText(logical, "DEVCLUSTERID", "1-1")
	}
	setText(logical, "MEM_ADDR", strconv.FormatInt(b.randrange(1<<41, 1<<42), 10))
	setText(logical, "DEV_ADDR", strconv.FormatInt(b.randrange(1<<41, 1<<42), 10))

	ph := ws.Child("PHYSICAL")
	if ph == nil {
		ph = ws.NewChild("PHYSICAL")
		ph.Set("translate", "true")
	}
	ph.Text = physical
}

func (b *Builder) device(name string) (*Handle, error) {
	if handle, ok := b.devices[name]; ok {
		return handle, nil
	}
	known := make([]string, 0, len(b.devices))
	for key := range b.devices {
		known = append(known, key)
	}
	sort.Strings(known)
	return nil, errorf("unknown device %s; known: %s", pyjson.ReprString(name), strings.Join(known, ", "))
}

func (b *Builder) pickPort(dev *Handle, requested *string) (string, error) {
	if requested != nil && *requested != "" && *requested != "auto" {
		name := *requested
		if catalog.PortIndex(dev.Element, name) < 0 {
			available := []string{}
			for _, n := range catalog.PortNames(dev.Element) {
				if n != "" {
					available = append(available, n)
				}
			}
			return "", errorf("%s: no interface %s; available: %s", dev.Name, pyjson.ReprString(name), strings.Join(available, ", "))
		}
		if dev.used[name] {
			return "", errorf("%s: interface %s already cabled", dev.Name, name)
		}
		dev.used[name] = true
		return name, nil
	}
	candidates := catalog.FreePorts(dev.Element, dev.used)
	chosen := []catalog.FreePort{}
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate.Family, "eCopper") {
			chosen = append(chosen, candidate)
		}
	}
	if len(chosen) == 0 {
		chosen = candidates
	}
	if len(chosen) == 0 {
		return "", errorf("%s: no free ports left", dev.Name)
	}
	dev.used[chosen[0].Name] = true
	return chosen[0].Name, nil
}

func (b *Builder) newRef() string {
	for {
		ref := fmt.Sprintf("save-ref-id:%d", b.randrange(100000000000000000, 1000000000000000000))
		if !b.refs[ref] {
			b.refs[ref] = true
			return ref
		}
	}
}

func (b *Builder) macAddress() string {
	octets := []int{0x00, 0xE0, 0xF9, b.rng.Intn(256), b.rng.Intn(256), b.rng.Intn(256)}
	var sb strings.Builder
	for _, octet := range octets {
		fmt.Fprintf(&sb, "%02X", octet)
	}
	hexs := sb.String()
	return hexs[0:4] + "." + hexs[4:8] + "." + hexs[8:12]
}

func cableFamily(model string) string {
	text := strings.ToLower(model)
	for _, prefix := range []string{"2960", "2950", "3550", "3560", "3650", "3750", "switch", "hub", "cgr", "ie-", "cat"} {
		if strings.HasPrefix(text, prefix) {
			return "switch"
		}
	}
	for _, prefix := range []string{"pc", "laptop", "server", "printer", "smart", "tablet"} {
		if strings.HasPrefix(text, prefix) {
			return "host"
		}
	}
	for _, prefix := range []string{"router", "isr", "1841", "1941", "2620", "2801", "2811", "2901", "2911", "4321", "4331", "819", "829", "1240"} {
		if strings.HasPrefix(text, prefix) {
			return "router"
		}
	}
	if len(text) > 4 {
		return text[:4]
	}
	return text
}

func devAddr(element *xmltree.Node) (string, error) {
	addr := element.Find("WORKSPACE/LOGICAL/DEV_ADDR")
	if addr == nil || addr.Text == "" {
		return "", errorf("device is missing WORKSPACE/LOGICAL/DEV_ADDR")
	}
	return addr.Text, nil
}

func appendText(parent *xmltree.Node, tag, text string) *xmltree.Node {
	el := parent.NewChild(tag)
	el.Text = text
	return el
}

func setText(parent *xmltree.Node, tag, text string) *xmltree.Node {
	el := parent.Child(tag)
	if el == nil {
		el = parent.NewChild(tag)
	}
	el.Text = text
	return el
}

func applyConfig(eng *xmltree.Node, tag string, lines []string) {
	el := eng.Child(tag)
	if el == nil {
		if len(lines) == 0 {
			return
		}
		el = eng.NewChild(tag)
	}
	el.ClearChildren()
	for _, line := range lines {
		appendText(el, "LINE", line)
	}
}

func randomUUID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	dst := make([]byte, 36)
	hex.Encode(dst[0:8], buf[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], buf[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], buf[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], buf[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], buf[10:16])
	return "{" + string(dst) + "}"
}

func randomHexString(rng *mathrand.Rand, n int) string {
	const alphabet = "0123456789ABCDEF"
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}
