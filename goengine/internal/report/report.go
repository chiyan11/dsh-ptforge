// Package report ports ptforge/report.py: figures/ plus captions.json and
// report.md.  Python writes text files with newline=None, so on Windows the
// layout files must carry CRLF line endings.
package report

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/state"
	"dsh-ptforge/goengine/internal/topo"
	"dsh-ptforge/goengine/internal/xmltree"
)

// Error mirrors ReportError style failures.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

func addressTable(devices []pyjson.Value) []pyjson.Value {
	rows := []pyjson.Value{}
	for _, dev := range devices {
		interfaces, _ := dev.Field("interfaces")
		for _, iface := range interfaces.Items() {
			ip, _ := iface.Field("ip")
			if !ip.Truthy() {
				continue
			}
			address := ip.StringValue()
			if prefix, ok := iface.Field("prefix"); ok && !prefix.IsNull() {
				address = fmt.Sprintf("%s/%s", ip.StringValue(), prefix.Repr())
			}
			gateway := ""
			if value, ok := iface.Field("gateway"); ok && value.Truthy() {
				gateway = value.StringValue()
			}
			row := pyjson.NewObject()
			row.Set("device", pyjson.Str(fieldString(dev, "name")))
			row.Set("interface", pyjson.Str(fieldString(iface, "name")))
			row.Set("address", pyjson.Str(address))
			row.Set("gateway", pyjson.Str(gateway))
			rows = append(rows, pyjson.Obj(row))
		}
	}
	return rows
}

func fieldString(value pyjson.Value, key string) string {
	field, ok := value.Field(key)
	if !ok || field.IsNull() {
		return ""
	}
	return field.StringValue()
}

func linkTable(root *xmltree.Node) []pyjson.Value {
	refToName := map[string]string{}
	for _, dev := range root.FindAll("NETWORK/DEVICES/DEVICE") {
		engine := dev.Child("ENGINE")
		if engine == nil {
			continue
		}
		name := "?"
		if text := engine.FindText("NAME"); text != "" {
			name = text
		}
		refToName[engine.FindText("SAVE_REF_ID")] = name
	}
	rows := []pyjson.Value{}
	for _, link := range root.FindAll("NETWORK/LINKS/LINK") {
		cable := link.Child("CABLE")
		if cable == nil {
			continue
		}
		ports := cable.ChildrenNamed("PORT")
		fromPort, toPort := "", ""
		if len(ports) > 0 {
			fromPort = ports[0].Text
		}
		if len(ports) > 1 {
			toPort = ports[1].Text
		}
		from, ok := refToName[cable.FindText("FROM")]
		if !ok {
			from = "?"
		}
		to, ok := refToName[cable.FindText("TO")]
		if !ok {
			to = "?"
		}
		row := pyjson.NewObject()
		row.Set("from", pyjson.Str(from))
		row.Set("from_port", pyjson.Str(fromPort))
		row.Set("to", pyjson.Str(to))
		row.Set("to_port", pyjson.Str(toPort))
		row.Set("cable", pyjson.Str(cable.FindText("TYPE")))
		rows = append(rows, pyjson.Obj(row))
	}
	return rows
}

// Build writes figures/, captions.json and report.md and returns the summary.
func Build(pktPath, outDir string, figures []pyjson.Value, title *string) (pyjson.Value, error) {
	root, err := topo.Load(pktPath)
	if err != nil {
		return pyjson.Null(), err
	}
	described := state.Describe(root)
	devices, _ := described.Field("devices")
	addresses := addressTable(devices.Items())
	links := linkTable(root)
	source := filepath.FromSlash(pktPath)
	target := filepath.FromSlash(outDir)
	if err := os.MkdirAll(filepath.Join(target, "figures"), 0o777); err != nil {
		return pyjson.Null(), err
	}
	if figures == nil {
		figures = []pyjson.Value{}
	}
	stem := filepath.Base(source)
	stem = strings.TrimSuffix(stem, filepath.Ext(stem))
	heading := stem
	if title != nil && *title != "" {
		heading = *title
	}
	deviceRows := []pyjson.Value{}
	for _, dev := range devices.Items() {
		row := pyjson.NewObject()
		row.Set("device", pyjson.Str(fieldString(dev, "name")))
		kind, _ := dev.Field("kind")
		row.Set("kind", kind)
		model, _ := dev.Field("model")
		row.Set("model", model)
		ifaces, _ := dev.Field("interfaces")
		row.Set("interfaces", pyjson.Int(int64(len(ifaces.Items()))))
		deviceRows = append(deviceRows, pyjson.Obj(row))
	}
	tables := pyjson.NewObject()
	tables.Set("devices", pyjson.Arr(deviceRows))
	tables.Set("addresses", pyjson.Arr(addresses))
	tables.Set("links", pyjson.Arr(links))
	captions := pyjson.NewObject()
	captions.Set("title", pyjson.Str(heading))
	captions.Set("source", pyjson.Str(source))
	version, _ := described.Field("version")
	captions.Set("version", version)
	captions.Set("figures", pyjson.Arr(figures))
	captions.Set("tables", pyjson.Obj(tables))
	captionsPath := filepath.Join(target, "captions.json")
	reportPath := filepath.Join(target, "report.md")
	if err := writeText(captionsPath, pyjson.Obj(captions).Dump(0)); err != nil {
		return pyjson.Null(), err
	}
	if err := writeText(reportPath, markdown(pyjson.Obj(captions))); err != nil {
		return pyjson.Null(), err
	}
	payload := pyjson.NewObject()
	payload.Set("dir", pyjson.Str(target))
	payload.Set("captions", pyjson.Str(captionsPath))
	payload.Set("report", pyjson.Str(reportPath))
	payload.Set("devices", pyjson.Int(int64(len(devices.Items()))))
	payload.Set("figures", pyjson.Int(int64(len(figures))))
	payload.Set("addresses", pyjson.Int(int64(len(addresses))))
	payload.Set("links", pyjson.Int(int64(len(links))))
	return pyjson.Obj(payload), nil
}

func writeText(path, content string) error {
	if runtime.GOOS == "windows" {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	return os.WriteFile(path, []byte(content), 0o666)
}

func orEmpty(value pyjson.Value) string {
	if value.IsNull() {
		return ""
	}
	return value.StringValue()
}

func markdown(captions pyjson.Value) string {
	title, _ := captions.Field("title")
	source, _ := captions.Field("source")
	lines := []string{"# " + title.StringValue(), "", "来源文件：\u0060" + source.StringValue() + "\u0060", ""}
	lines = append(lines, "## 设备", "", "| 设备 | 类型 | 型号 | 接口数 |", "| --- | --- | --- | --- |")
	tables, _ := captions.Field("tables")
	deviceRows, _ := tables.Field("devices")
	for _, row := range deviceRows.Items() {
		kind, _ := row.Field("kind")
		model, _ := row.Field("model")
		count, _ := row.Field("interfaces")
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s |", fieldString(row, "device"), orEmpty(kind), orEmpty(model), count.Repr()))
	}
	lines = append(lines, "", "## 地址表", "", "| 设备 | 接口 | 地址 | 网关 |", "| --- | --- | --- | --- |")
	addressRows, _ := tables.Field("addresses")
	for _, row := range addressRows.Items() {
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s |", fieldString(row, "device"), fieldString(row, "interface"), fieldString(row, "address"), fieldString(row, "gateway")))
	}
	lines = append(lines, "", "## 链路", "", "| 起点 | 端口 | 终点 | 端口 | 线型 |", "| --- | --- | --- | --- | --- |")
	linkRows, _ := tables.Field("links")
	for _, row := range linkRows.Items() {
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s | %s |", fieldString(row, "from"), fieldString(row, "from_port"), fieldString(row, "to"), fieldString(row, "to_port"), fieldString(row, "cable")))
	}
	figures, _ := captions.Field("figures")
	if len(figures.Items()) > 0 {
		lines = append(lines, "", "## 图", "")
		for _, figure := range figures.Items() {
			caption, _ := figure.Field("caption")
			path, _ := figure.Field("path")
			lines = append(lines, fmt.Sprintf("![%s](%s)", orEmpty(caption), path.StringValue()))
			lines = append(lines, "")
			lines = append(lines, "*"+orEmpty(caption)+"*")
		}
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}
