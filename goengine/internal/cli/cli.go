// Package cli is the Go port of ptforge/cli.py.  It grows command by command;
// every command keeps the Python exit codes and stdout text so the golden
// contracts in tests/golden/json stay the single reference.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"dsh-ptforge/goengine/internal/build"
	"dsh-ptforge/goengine/internal/catalog"
	"dsh-ptforge/goengine/internal/doctor"
	"dsh-ptforge/goengine/internal/edit"
	"dsh-ptforge/goengine/internal/notes"
	"dsh-ptforge/goengine/internal/patch"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/report"
	"dsh-ptforge/goengine/internal/spec"
	"dsh-ptforge/goengine/internal/state"
	"dsh-ptforge/goengine/internal/topo"
	"dsh-ptforge/goengine/internal/web"
)

// Run executes one command line and returns the process exit code.
func Run(argv []string, stdout, stderr io.Writer) int {
	asJSON := false
	for len(argv) > 0 && argv[0] == "--json" {
		asJSON = true
		argv = argv[1:]
	}
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "usage: ptforge [-h] [--json] {models,build,inspect,apply,demo,state,check,patch,doctor,report,web,note,open} ...")
		return 2
	}
	command := argv[0]
	rest := argv[1:]
	switch command {
	case "open":
		return cmdOpen(rest, asJSON, stdout, stderr)
	case "guitool":
		return guitoolMain(rest, stdout, stderr)
	case "models":
		return cmdModels(rest, asJSON, stdout, stderr)
	case "build":
		return cmdBuild(rest, asJSON, stdout, stderr)
	case "demo":
		return cmdDemo(rest, stdout, stderr)
	case "apply":
		return cmdApply(rest, asJSON, stdout, stderr)
	case "patch":
		return cmdPatch(rest, asJSON, stdout, stderr)
	case "inspect":
		return cmdInspect(rest, asJSON, stdout, stderr)
	case "state":
		return cmdState(rest, asJSON, stdout, stderr)
	case "check":
		return cmdCheck(rest, asJSON, stdout, stderr)
	case "report":
		return cmdReport(rest, asJSON, stdout, stderr)
	case "note":
		return cmdNote(rest, asJSON, stdout, stderr)
	case "web":
		return cmdWeb(rest, asJSON, stdout, stderr)
	case "doctor":
		return cmdDoctor(rest, asJSON, stdout, stderr)
	default:
		return unsupported(command, stderr)
	}
}

// EmitJSON prints Python-style json.dumps(..., ensure_ascii=False, indent=2).
func EmitJSON(w io.Writer, payload any) error {
	buf := &strings.Builder{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return err
	}
	_, err := io.WriteString(w, buf.String())
	return err
}

type modelInfo struct {
	Model string   `json:"model"`
	Kind  *string  `json:"kind"`
	Ports []string `json:"ports"`
}

func cmdModels(args []string, asJSON bool, stdout, stderr io.Writer) int {
	query := ""
	limit := 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-q", "--query":
			if i+1 < len(args) {
				query = args[i+1]
				i++
			}
		case "-n", "--limit":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &limit)
				i++
			}
		default:
			fmt.Fprintf(stderr, "unrecognized arguments: %s\n", args[i])
			return 2
		}
	}
	info := []modelInfo{}
	for _, model := range catalog.Models() {
		element, err := catalog.Template(model)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		var kind *string
		if eng := element.Child("ENGINE"); eng != nil {
			if typ := eng.Child("TYPE"); typ != nil && typ.Text != "" {
				text := typ.Text
				kind = &text
			}
		}
		ports := []string{}
		for _, name := range catalog.PortNames(element) {
			if name != "" {
				ports = append(ports, name)
			}
		}
		info = append(info, modelInfo{Model: model, Kind: kind, Ports: ports})
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query != "" {
		filtered := []modelInfo{}
		for _, item := range info {
			if strings.Contains(strings.ToLower(item.Model), query) {
				filtered = append(filtered, item)
			}
		}
		info = filtered
	}
	if limit > 0 && len(info) > limit {
		info = info[:limit]
	}
	if len(info) == 0 {
		fmt.Fprintln(stdout, "no models matched")
		return 0
	}
	if asJSON {
		EmitJSON(stdout, struct {
			Models []modelInfo `json:"models"`
		}{Models: info})
		return 0
	}
	for _, item := range info {
		shown := item.Ports
		if len(shown) > 8 {
			shown = shown[:8]
		}
		ports := strings.Join(shown, ", ")
		if len(item.Ports) > 8 {
			ports += fmt.Sprintf(", … (%d total)", len(item.Ports))
		}
		kind := "?"
		if item.Kind != nil {
			kind = *item.Kind
		}
		fmt.Fprintf(stdout, "%-22s %-10s %s\n", item.Model, kind, ports)
	}
	return 0
}

func positional(args []string, stderr io.Writer) (string, bool) {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return arg, true
		}
	}
	fmt.Fprintln(stderr, "the following arguments are required: pkt")
	return "", false
}

func cmdInspect(args []string, asJSON bool, stdout, stderr io.Writer) int {
	path, ok := positional(args, stderr)
	if !ok {
		return 2
	}
	root, err := topo.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	summary := topo.Describe(root)
	summary.Path = &path
	if asJSON {
		EmitJSON(stdout, summary)
		return 0
	}
	for _, line := range topo.Render(summary) {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

// withSuffix reproduces pathlib.Path.with_suffix(".pkt").
func withSuffix(path, suffix string) string {
	dir, base := splitLastSeparator(path)
	index := strings.LastIndex(base, ".")
	if index <= 0 || index == len(base)-1 {
		return joinPath(dir, base+suffix)
	}
	return joinPath(dir, base[:index]+suffix)
}

func splitLastSeparator(path string) (string, string) {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[:i+1], path[i+1:]
		}
	}
	return "", path
}

func joinPath(dir, base string) string {
	if dir == "" {
		return base
	}
	return dir + base
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return splitLines(string(data)), nil
}

func cmdBuild(args []string, asJSON bool, stdout, stderr io.Writer) int {
	specPath, out := "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o", "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "unrecognized arguments: %s\n", args[i])
				return 2
			}
			if specPath == "" {
				specPath = args[i]
			}
		}
	}
	if specPath == "" {
		fmt.Fprintln(stderr, "the following arguments are required: spec")
		return 2
	}
	data, err := spec.LoadSpec(specPath)
	if err != nil {
		fmt.Fprintf(stderr, "spec error: %v\n", err)
		return 2
	}
	target := out
	if target == "" {
		target = withSuffix(specPath, ".pkt")
	}
	path, err := spec.BuildFromSpec(data, target)
	if err != nil {
		fmt.Fprintf(stderr, "spec error: %v\n", err)
		return 2
	}
	root, err := topo.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	summary := topo.Describe(root)
	summary.Path = &path
	if info, err := os.Stat(path); err == nil {
		size := info.Size()
		summary.Bytes = &size
	}
	if asJSON {
		EmitJSON(stdout, summary)
		return 0
	}
	fmt.Fprintln(stdout, path)
	for _, line := range topo.Render(summary) {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

func cmdDemo(args []string, stdout, stderr io.Writer) int {
	out := "demo.pkt"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o", "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		default:
			fmt.Fprintf(stderr, "unrecognized arguments: %s\n", args[i])
			return 2
		}
	}
	builder, err := build.New()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	pcName := "PC0"
	pcIPv4 := &build.IPv4{Address: "192.168.10.10", Mask: "255.255.255.0", Gateway: "192.168.10.1"}
	if _, err := builder.AddDevice("PC-PT", &pcName, 260, 180, build.DeviceOptions{IPv4: pcIPv4}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	swName := "SW1"
	swConfig := []string{"enable", "configure terminal", "hostname SW1"}
	if _, err := builder.AddDevice("2960-24TT", &swName, 520, 300, build.DeviceOptions{Config: swConfig}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fastEthernet0 := "FastEthernet0"
	fastEthernet01 := "FastEthernet0/1"
	if err := builder.Connect("PC0", "SW1", &fastEthernet0, &fastEthernet01, nil); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	saved, err := builder.Save(out)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, saved)
	return 0
}

func cmdApply(args []string, asJSON bool, stdout, stderr io.Writer) int {
	pktPath, device, file, ip, mask, gateway, port, out := "", "", "", "", "255.255.255.0", "", "", ""
	lines := []string{}
	replace := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch arg {
		case "--device":
			device = next()
		case "--file":
			file = next()
		case "--lines":
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				lines = append(lines, args[i])
			}
		case "--replace":
			replace = true
		case "--ip":
			ip = next()
		case "--mask":
			mask = next()
		case "--gateway":
			gateway = next()
		case "--port":
			port = next()
		case "-o", "--out":
			out = next()
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(stderr, "unrecognized arguments: %s\n", arg)
				return 2
			}
			if pktPath == "" {
				pktPath = arg
			}
		}
	}
	if pktPath == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	if device == "" {
		fmt.Fprintln(stderr, "the following arguments are required: --device")
		return 2
	}
	root, err := edit.Load(pktPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	dev, err := edit.Device(root, device)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(lines) > 0 {
		if len(lines) == 1 {
			if info, err := os.Stat(lines[0]); err == nil && !info.IsDir() {
				fileLines, err := readLines(lines[0])
				if err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
				lines = fileLines
			}
		}
	} else if file != "" {
		fileLines, err := readLines(file)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		lines = fileLines
	} else {
		fmt.Fprintln(stderr, "apply needs --file or --lines")
		return 2
	}
	merged, err := edit.SetConfig(dev, lines, "RUNNINGCONFIG", replace)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ip != "" {
		if port == "" {
			fmt.Fprintln(stderr, "--ip needs --port")
			return 2
		}
		var gatewayPtr *string
		if gateway != "" {
			gatewayPtr = &gateway
		}
		if err := edit.SetIPv4(dev, port, ip, mask, gatewayPtr); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	target := out
	if target == "" {
		target = pktPath
	}
	saved, err := edit.Save(root, target)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	payload := struct {
		Path        string `json:"path"`
		Device      string `json:"device"`
		ConfigLines int    `json:"config_lines"`
	}{Path: saved, Device: device, ConfigLines: len(merged)}
	if asJSON {
		EmitJSON(stdout, payload)
	}
	return 0
}

func cmdPatch(args []string, asJSON bool, stdout, stderr io.Writer) int {
	pktPath, opsArg, out := "", "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--ops":
			if i+1 < len(args) {
				opsArg = args[i+1]
				i++
			}
		case "-o", "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "unrecognized arguments: %s\n", args[i])
				return 2
			}
			if pktPath == "" {
				pktPath = args[i]
			}
		}
	}
	if pktPath == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	if opsArg == "" {
		fmt.Fprintln(stderr, "the following arguments are required: --ops")
		return 2
	}
	ops, err := loadJSONArgument(opsArg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ops.K == pyjson.KObj {
		if value, ok := ops.Field("ops"); ok {
			ops = value
		} else {
			ops = pyjson.Arr(nil)
		}
	}
	var outPtr *string
	if out != "" {
		outPtr = &out
	}
	summary, err := patch.PatchFile(pktPath, ops, outPtr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if asJSON {
		io.WriteString(stdout, summary.Dump(0)+"\n")
		return 0
	}
	pathValue, _ := summary.Field("path")
	fmt.Fprintln(stdout, pathValue.StringValue())
	if changes, ok := summary.Field("ops"); ok {
		for _, change := range changes.Items() {
			fmt.Fprintf(stdout, "  %s %s\n", fieldString(change, "op"), pyText(fieldStringValue(change, "device")))
		}
	}
	return 0
}

func fieldStringValue(value pyjson.Value, key string) pyjson.Value {
	field, ok := value.Field(key)
	if !ok {
		return pyjson.Null()
	}
	return field
}

func unsupported(command string, stderr io.Writer) int {
	fmt.Fprintf(stderr, "ptforge: command %q is not implemented by the Go engine yet\n", command)
	return 2
}

func fieldString(value pyjson.Value, key string) string {
	field, ok := value.Field(key)
	if !ok || field.IsNull() {
		return ""
	}
	return field.StringValue()
}

func pyText(value pyjson.Value) string {
	if value.IsNull() {
		return "None"
	}
	if value.K == pyjson.KStr {
		return value.StringValue()
	}
	return value.Repr()
}

func pyOrEmpty(value pyjson.Value) string {
	if value.IsNull() {
		return ""
	}
	return value.StringValue()
}

func cmdState(args []string, asJSON bool, stdout, stderr io.Writer) int {
	path, device := "", ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--device" && i+1 < len(args) {
			device = args[i+1]
			i++
			continue
		}
		if !strings.HasPrefix(args[i], "-") && path == "" {
			path = args[i]
		}
	}
	if path == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	root, err := state.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	payload := state.Describe(root)
	if device != "" {
		payload, err = state.DeviceState(root, device)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if asJSON {
		io.WriteString(stdout, payload.Dump(0)+"\n")
		return 0
	}
	devices := []pyjson.Value{payload}
	if collected, ok := payload.Field("devices"); ok {
		devices = collected.Items()
	}
	for _, dev := range devices {
		kind, _ := dev.Field("kind")
		model, _ := dev.Field("model")
		fmt.Fprintf(stdout, "%s  %s  %s\n", fieldString(dev, "name"), pyText(kind), pyOrEmpty(model))
		if interfaces, ok := dev.Field("interfaces"); ok {
			for _, iface := range interfaces.Items() {
				ip, _ := iface.Field("ip")
				if !ip.Truthy() {
					continue
				}
				mask := ""
				if prefix, ok := iface.Field("prefix"); ok && !prefix.IsNull() {
					mask = "/" + prefix.Repr()
				}
				gateway := ""
				if value, ok := iface.Field("gateway"); ok && value.Truthy() {
					gateway = "  gw " + value.StringValue()
				}
				fmt.Fprintf(stdout, "  %-22s %s%s%s\n", fieldString(iface, "name"), ip.StringValue(), mask, gateway)
			}
		}
		if routes, ok := dev.Field("static_routes"); ok {
			for _, route := range routes.Items() {
				cidrValue, _ := route.Field("cidr")
				fmt.Fprintf(stdout, "  route %s via %s\n", pyText(cidrValue), fieldString(route, "next_hop"))
			}
		}
		if nat, ok := dev.Field("nat"); ok {
			for _, line := range nat.Items() {
				fmt.Fprintf(stdout, "  %s\n", line.StringValue())
			}
		}
	}
	return 0
}

func loadExpectations(argument string) ([]pyjson.Value, error) {
	text := strings.TrimSpace(argument)
	var (
		value pyjson.Value
		err   error
	)
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		value, err = pyjson.Decode([]byte(argument))
	} else {
		data, readErr := os.ReadFile(argument)
		if readErr != nil {
			return nil, readErr
		}
		value, err = pyjson.Decode(data)
	}
	if err != nil {
		return nil, err
	}
	if value.K == pyjson.KObj {
		if value, ok := value.Field("expect"); ok {
			return value.Items(), nil
		}
		return nil, nil
	}
	return value.Items(), nil
}

func cmdCheck(args []string, asJSON bool, stdout, stderr io.Writer) int {
	path, expectArgument := "", ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--expect" && i+1 < len(args) {
			expectArgument = args[i+1]
			i++
			continue
		}
		if !strings.HasPrefix(args[i], "-") && path == "" {
			path = args[i]
		}
	}
	if path == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	root, err := state.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	expectations, err := loadExpectations(expectArgument)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	report, err := state.Check(root, expectations)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if asJSON {
		io.WriteString(stdout, report.Dump(0)+"\n")
	}
	if ok, _ := report.Field("ok"); ok.Truthy() {
		if asJSON {
			return 0
		}
	}
	if !asJSON {
		results, _ := report.Field("results")
		for _, item := range results.Items() {
			mark := "FAIL"
			if ok, _ := item.Field("ok"); ok.Truthy() {
				mark = "PASS"
			}
			expect, _ := item.Field("expect")
			fmt.Fprintf(stdout, "%s %s: %s\n", mark, fieldString(item, "device"), expect.Repr())
			if problems, ok := item.Field("problems"); ok {
				for _, problem := range problems.Items() {
					fmt.Fprintf(stdout, "     - %s\n", problem.StringValue())
				}
			}
		}
	}
	if ok, _ := report.Field("ok"); ok.Truthy() {
		return 0
	}
	return 1
}

// emitPayload reproduces cli._emit: JSON mode hides the "_text" helper key,
// text mode prints that key line by line (and nothing when it is absent).
func emitPayload(payload pyjson.Value, asJSON bool, stdout io.Writer) {
	if asJSON {
		object := payload.ObjectValue()
		filtered := pyjson.NewObject()
		for _, key := range object.Keys {
			if key == "_text" {
				continue
			}
			value, _ := object.Get(key)
			filtered.Set(key, value)
		}
		io.WriteString(stdout, pyjson.Obj(filtered).Dump(0)+"\n")
		return
	}
	if text, ok := payload.Field("_text"); ok {
		for _, line := range text.Items() {
			fmt.Fprintln(stdout, line.StringValue())
		}
	}
}

func numberText(value pyjson.Value) string { return value.Repr() }

func cmdReport(args []string, asJSON bool, stdout, stderr io.Writer) int {
	pkt, out, figure, title := "", "report", "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o", "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
		case "--figure":
			if i+1 < len(args) {
				figure = args[i+1]
				i++
			}
		case "--title":
			if i+1 < len(args) {
				title = args[i+1]
				i++
			}
		default:
			if !strings.HasPrefix(args[i], "-") && pkt == "" {
				pkt = args[i]
			}
		}
	}
	if pkt == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	figures := []pyjson.Value{}
	if figure != "" {
		value, err := loadJSONArgument(figure)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		figures = value.Items()
	}
	var heading *string
	if title != "" {
		heading = &title
	}
	summary, err := report.Build(pkt, out, figures, heading)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	emitPayload(summary, asJSON, stdout)
	if !asJSON {
		fmt.Fprintln(stdout, fieldString(summary, "dir"))
		addresses, _ := summary.Field("addresses")
		links, _ := summary.Field("links")
		fmt.Fprintf(stdout, "  %s addresses, %s links\n", numberText(addresses), numberText(links))
	}
	return 0
}

func loadJSONArgument(argument string) (pyjson.Value, error) {
	text := strings.TrimSpace(argument)
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		return pyjson.Decode([]byte(argument))
	}
	data, err := os.ReadFile(argument)
	if err != nil {
		return pyjson.Null(), err
	}
	return pyjson.Decode(data)
}

func cmdDoctor(args []string, asJSON bool, stdout, stderr io.Writer) int {
	path := ""
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") && path == "" {
			path = arg
		}
	}
	payload := pyjson.NewObject()
	payload.Set("environment", doctor.Environment())
	ok := true
	if env, _ := payload.Get("environment"); env.Truthy() {
		flag, _ := env.Field("ok")
		ok = flag.Truthy()
	}
	if path != "" {
		fileInfo, err := doctor.VerifyFile(path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		payload.Set("file", fileInfo)
		if flag, okField := fileInfo.Field("ok"); okField {
			ok = flag.Truthy()
		}
	}
	payload.Set("ok", pyjson.Bool(ok))
	emitPayload(pyjson.Obj(payload), asJSON, stdout)
	if !asJSON {
		env, _ := payload.Get("environment")
		tracer, _ := env.Field("packet_tracer")
		shown := "missing"
		if tracer.Truthy() {
			shown = tracer.StringValue()
		}
		fmt.Fprintf(stdout, "packet tracer: %s\n", shown)
		if issues, ok := env.Field("issues"); ok {
			for _, issue := range issues.Items() {
				fmt.Fprintf(stdout, "  ! %s\n", issue.StringValue())
			}
		}
		if fileInfo, ok := payload.Get("file"); ok {
			version, _ := fileInfo.Field("version")
			devices, _ := fileInfo.Field("devices")
			links, _ := fileInfo.Field("links")
			fmt.Fprintf(stdout, "file: %s version=%s devices=%s links=%s\n", fieldString(fileInfo, "path"), version.StringValue(), numberText(devices), numberText(links))
			if issues, ok := fileInfo.Field("issues"); ok {
				for _, issue := range issues.Items() {
					fmt.Fprintf(stdout, "  ! %s\n", issue.StringValue())
				}
			}
		}
	}
	if ok {
		return 0
	}
	return 1
}

func cmdWeb(args []string, asJSON bool, stdout, stderr io.Writer) int {
	action, pkt := "", ""
	device, name := "", "index.html"
	html, htmlFile, out := "", "", ""
	positionals := 0
	extra := []string{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--device":
			if i+1 < len(args) {
				device = args[i+1]
				i++
			}
			continue
		case "--name":
			if i+1 < len(args) {
				name = args[i+1]
				i++
			}
			continue
		case "--html":
			if i+1 < len(args) {
				html = args[i+1]
				i++
			}
			continue
		case "--html-file":
			if i+1 < len(args) {
				htmlFile = args[i+1]
				i++
			}
			continue
		case "-o", "--out":
			if i+1 < len(args) {
				out = args[i+1]
				i++
			}
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			continue
		}
		switch positionals {
		case 0:
			action = args[i]
		case 1:
			pkt = args[i]
		default:
			extra = append(extra, args[i])
		}
		positionals++
	}
	if len(extra) > 0 {
		fmt.Fprintf(stderr, "unrecognized arguments: %s\n", strings.Join(extra, " "))
		return 2
	}
	if action == "" || pkt == "" {
		fmt.Fprintln(stderr, "usage: ptforge web {list,get,set} pkt")
		return 2
	}
	var payload pyjson.Value
	var err error
	switch action {
	case "list":
		payload, err = web.ListPages(pkt)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		pages, _ := payload.Field("pages")
		names := []string{}
		for _, page := range pages.Items() {
			names = append(names, page.StringValue())
		}
		text := fieldString(payload, "device") + ": " + strings.Join(names, ", ")
		payload.ObjectValue().Set("_text", pyjson.Arr([]pyjson.Value{pyjson.Str(text)}))
	case "get":
		var target *string
		if device != "" {
			target = &device
		}
		payload, err = web.ReadPage(pkt, target, name)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		text, _ := payload.Field("html")
		payload.ObjectValue().Set("_text", pyjson.Arr([]pyjson.Value{pyjson.Str(text.StringValue())}))
	default:
		if htmlFile != "" {
			data, readErr := os.ReadFile(htmlFile)
			if readErr != nil {
				fmt.Fprintln(stderr, readErr)
				return 1
			}
			html = string(data)
		}
		if html == "" {
			fmt.Fprintln(stderr, "web set needs --html or --html-file")
			return 1
		}
		var target, outPath *string
		if device != "" {
			target = &device
		}
		if out != "" {
			outPath = &out
		}
		payload, err = web.SetPage(pkt, html, target, name, outPath)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		bytes, _ := payload.Field("bytes")
		text := fmt.Sprintf("%s:%s <- %s chars", fieldString(payload, "device"), fieldString(payload, "page"), numberText(bytes))
		payload.ObjectValue().Set("_text", pyjson.Arr([]pyjson.Value{pyjson.Str(text)}))
	}
	emitPayload(payload, asJSON, stdout)
	return 0
}

func cmdNote(args []string, asJSON bool, stdout, stderr io.Writer) int {
	pkt, text, device, out := "", "", "", ""
	list := false
	human := false
	var xArg, yArg *float64
	var setIndex, removeIndex *int
	setIndexValue, removeIndexValue := 0, 0
	dx, dy := 0.0, -60.0
	for i := 0; i < len(args); i++ {
		value := ""
		if i+1 < len(args) {
			value = args[i+1]
		}
		switch args[i] {
		case "--list":
			list = true
			continue
		case "--human":
			human = true
			continue
		case "--text", "--device", "-o", "--out":
			i++
			switch args[i-1] {
			case "--text":
				text = value
			case "--device":
				device = value
			default:
				out = value
			}
			continue
		case "--x", "--y", "--dx", "--dy", "--set-index", "--remove":
			i++
			flag := args[i-1]
			if flag == "--set-index" || flag == "--remove" {
				parsed, err := strconv.Atoi(value)
				if err != nil {
					fmt.Fprintf(stderr, "argument %s: invalid int value: %s\n", flag, pyjson.ReprString(value))
					return 2
				}
				if flag == "--set-index" {
					setIndexValue = parsed
					setIndex = &setIndexValue
				} else {
					removeIndexValue = parsed
					removeIndex = &removeIndexValue
				}
				continue
			}
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				fmt.Fprintf(stderr, "argument %s: invalid float value: %s\n", flag, pyjson.ReprString(value))
				return 2
			}
			switch flag {
			case "--x":
				xArg = &parsed
			case "--y":
				yArg = &parsed
			case "--dx":
				dx = parsed
			case "--dy":
				dy = parsed
			}
			continue
		}
		if !strings.HasPrefix(args[i], "-") && pkt == "" {
			pkt = args[i]
		}
	}
	if pkt == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	root, err := edit.Load(pkt)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	savePath := pkt
	if out != "" {
		savePath = out
	}
	var payload pyjson.Value
	if list {
		payload = pyjson.Obj(func() *pyjson.Object {
			object := pyjson.NewObject()
			object.Set("notes", pyjson.Arr(notes.Notes(root)))
			return object
		}())
	} else if removeIndex != nil {
		payload, err = notes.RemoveNote(root, *removeIndex)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if _, err := edit.Save(root, savePath); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		payload.ObjectValue().Set("path", pyjson.Str(savePath))
	} else if setIndex != nil {
		payload, err = notes.SetNoteText(root, *setIndex, text)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if _, err := edit.Save(root, savePath); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		payload.ObjectValue().Set("path", pyjson.Str(savePath))
	} else {
		if text == "" {
			fmt.Fprintln(stderr, "note needs --text when adding")
			return 1
		}
		x, y := 200.0, 200.0
		if xArg != nil {
			x = *xArg
		}
		if yArg != nil {
			y = *yArg
		}
		var anchor *string
		if device != "" {
			anchor = &device
		}
		payload, err = notes.AddNote(root, text, x, y, nil, anchor, dx, dy)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if _, err := edit.Save(root, savePath); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		payload.ObjectValue().Set("path", pyjson.Str(savePath))
	}
	emitPayload(payload, !human, stdout)
	return 0
}
