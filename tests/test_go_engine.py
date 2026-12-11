"""Cross-engine parity: the Python reference engine vs the Go engine.

The Go engine is optional during the migration. These tests run whenever
`goengine/ptforge-go.exe` (or `goengine/ptforge-go` on POSIX) exists and
were used as the acceptance harness for P1-P5:

* containers written by Go decode in Python (and vice versa),
* inspect/report/state/check/patch/apply/note/web agree with the Python engine,
* `check --expect` accepts inline JSON (H3).
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from ptforge import edit, notes, state, web  # noqa: E402
from ptforge.ptcrypto import ptfile  # noqa: E402

BIN = ROOT / "goengine" / ("ptforge-go.exe" if os.name == "nt" else "ptforge-go")
DATA = ROOT / "tests" / "golden" / "data"
LAB = DATA / "lab.pkt"

ENV = {**os.environ, "PYTHONUTF8": "1", "PYTHONIOENCODING": "utf-8"}


def run_py(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, "-B", "-m", "ptforge", *args],
        cwd=ROOT,
        env=ENV,
        capture_output=True,
        text=True,
        encoding="utf-8",
    )


def run_go(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run([str(BIN), *args], cwd=ROOT, env=ENV, capture_output=True, text=True, encoding="utf-8")


def load_json(text: str) -> dict:
    start = text.find("{")
    return json.loads(text[start:] if start >= 0 else text)


TOOLS = {
    "pt_models",
    "pt_build",
    "pt_inspect",
    "pt_apply",
    "pt_open",
    "pt_gui",
    "pt_exec",
    "pt_assert",
    "pt_ping",
    "pt_http_get",
    "pt_server_page",
    "pt_ftp",
    "pt_note",
    "pt_state",
    "pt_check",
    "pt_patch",
    "pt_doctor",
    "pt_report",
}

COMMANDS = {
    "models",
    "build",
    "inspect",
    "apply",
    "demo",
    "state",
    "check",
    "patch",
    "doctor",
    "report",
    "web",
    "note",
    "open",
}

GUI_ACTIONS = {
    "click",
    "type",
    "key",
    "shot",
    "focus",
    "paste",
    "copy",
    "clipboard",
    "exec",
    "assert",
    "ping",
    "http",
    "ftp",
}


class CoverageTests(unittest.TestCase):
    """The migration is only complete when nothing dropped off the surface.

    These are source-level gates for the three public entry points; behaviour is
    covered by the golden contracts and the cross-engine tests above.
    """

    def test_plugin_registers_all_18_tools(self) -> None:
        source = (ROOT / "packages" / "dsh-ptforge" / "index.js").read_text(encoding="utf-8")
        found = set(re.findall(r'name: "(pt_[a-z_]+)"', source))
        self.assertEqual(found, TOOLS)

    def test_go_cli_covers_all_13_commands(self) -> None:
        source = (ROOT / "goengine" / "internal" / "cli" / "cli.go").read_text(encoding="utf-8")
        found = set(re.findall(r'case "([a-z]+)":', source))
        self.assertLessEqual(COMMANDS, found, f"missing: {sorted(COMMANDS - found)}")

    def test_go_engine_never_declares_dpi_awareness(self) -> None:
        """H1: Python is DPI-unaware, so screen metrics and mouse coordinates
        are virtualised by the OS. A Go binary that opted into DPI awareness
        would silently change both at 125%/150% scaling."""
        needles = ("SetProcessDpiAwareness", "SetProcessDPIAware", "DPI_AWARENESS_CONTEXT")
        offenders = []
        for path in sorted((ROOT / "goengine").rglob("*.go")):
            text = path.read_text(encoding="utf-8")
            offenders += [f"{path.relative_to(ROOT)}: {needle}" for needle in needles if needle in text]
        self.assertEqual(offenders, [])

    def test_console_io_stays_on_the_utf16_clipboard(self) -> None:
        """H2: PT's console ignores synthetic keys and has no pipeable stdout,
        so the Go port keeps the Python path: UTF-16 clipboard in, clipboard
        copy out, UTF-8 JSON on our own stdout. Nothing writes console handles."""
        winapi = (ROOT / "goengine" / "internal" / "winapi" / "winapi_windows.go").read_text(encoding="utf-8")
        guirun = (ROOT / "goengine" / "internal" / "guirun" / "guirun_windows.go").read_text(encoding="utf-8")
        self.assertIn("func SetClipboard", winapi)
        self.assertIn("func GetClipboard", winapi)
        self.assertIn("winapi.GetClipboard()", guirun)
        for path in sorted((ROOT / "goengine").rglob("*.go")):
            self.assertNotIn("WriteConsoleW", path.read_text(encoding="utf-8"), path.name)

    def test_go_guitool_covers_all_13_actions(self) -> None:
        go_source = (ROOT / "goengine" / "internal" / "guitool" / "guitool_windows.go").read_text(encoding="utf-8")
        go_actions = set(re.findall(r'case "([a-z]+)"', go_source)) & GUI_ACTIONS
        self.assertEqual(go_actions, GUI_ACTIONS)

        py_source = (ROOT / "ptforge" / "guitool.py").read_text(encoding="utf-8")
        py_actions = set(re.findall(r'add_parser\("([a-z]+)"\)', py_source))
        self.assertEqual(py_actions, GUI_ACTIONS)


@unittest.skipUnless(BIN.exists(), "go engine is not built (run scripts/build_engine.ps1)")
class GoEngineTests(unittest.TestCase):
    def setUp(self) -> None:
        if not LAB.exists():
            self.skipTest("tests/golden/data missing: run python -B tests/golden/capture.py")
        self.tmp = Path(tempfile.mkdtemp(prefix="ptforge-go-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)

    def copy_lab(self, name: str) -> Path:
        target = self.tmp / name
        shutil.copyfile(LAB, target)
        return target

    def test_inspect_matches_python_byte_for_byte(self) -> None:
        py = run_py("--json", "inspect", str(LAB))
        go = run_go("--json", "inspect", str(LAB))
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(go.stdout, py.stdout)

    def test_go_built_container_decodes_in_python(self) -> None:
        out = self.tmp / "go_lab.pkt"
        built = run_go("build", "examples/lab.json", "-o", str(out))
        self.assertEqual(built.returncode, 0, built.stderr)
        raw = out.read_bytes()
        xml = ptfile.decode_container(raw)
        self.assertTrue(xml.startswith(b"<PACKETTRACER5>"))
        root = edit.load(out)
        described = state.describe(root)
        self.assertEqual([d["name"] for d in described["devices"]], ["R1", "SW1", "PC1", "PC2"])
        # Python re-encodes the same XML; the container stays readable.
        self.assertEqual(ptfile.decode_container(ptfile.encode_container(xml)), xml)

    def test_python_container_decodes_in_go(self) -> None:
        go = run_go("--json", "inspect", str(LAB))
        self.assertEqual(go.returncode, 0, go.stderr)
        payload = load_json(go.stdout)
        self.assertEqual(len(payload["devices"]), 4)
        self.assertEqual(len(payload["links"]), 3)

    def test_report_files_match_python(self) -> None:
        go_dir = self.tmp / "go_report"
        py_dir = self.tmp / "py_report"
        go = run_go("report", str(LAB), "-o", str(go_dir))
        py = run_py("report", str(LAB), "-o", str(py_dir))
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        for name in ("report.md", "captions.json"):
            self.assertEqual((go_dir / name).read_bytes(), (py_dir / name).read_bytes(), name)

    def test_patch_matches_python(self) -> None:
        source = DATA / "office.pkt"
        if not source.exists():
            self.skipTest("tests/golden/data/office.pkt missing")
        ops = json.loads((ROOT / "tests" / "golden" / "patch_ops.json").read_text(encoding="utf-8"))["ops"]
        go_file = self.tmp / "go_patch.pkt"
        py_file = self.tmp / "py_patch.pkt"
        shutil.copyfile(source, go_file)
        shutil.copyfile(source, py_file)
        go = run_go("patch", str(go_file), "--ops", json.dumps(ops))
        py = run_py("patch", str(py_file), "--ops", json.dumps(ops))
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        self.assertEqual(
            state.describe(edit.load(go_file))["devices"],
            state.describe(edit.load(py_file))["devices"],
        )

    def test_apply_matches_python(self) -> None:
        go_file = self.copy_lab("go_apply.pkt")
        py_file = self.copy_lab("py_apply.pkt")
        go = run_go("apply", str(go_file), "--device", "R1", "--lines", "hostname EDGE")
        py = run_py("apply", str(py_file), "--device", "R1", "--lines", "hostname EDGE")
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        self.assertEqual(
            edit.config_lines(edit.device(edit.load(go_file), "R1")),
            edit.config_lines(edit.device(edit.load(py_file), "R1")),
        )

    def test_apply_with_ip_matches_python(self) -> None:
        source = DATA / "apply_in.pkt"
        if not source.exists():
            self.skipTest("tests/golden/data/apply_in.pkt missing")
        go_file = self.tmp / "go_ip.pkt"
        py_file = self.tmp / "py_ip.pkt"
        shutil.copyfile(source, go_file)
        shutil.copyfile(source, py_file)
        tail = [
            "--device", "PC0", "--lines", "hostname PC0", "--replace",
            "--ip", "192.168.99.7", "--mask", "255.255.255.0", "--gateway", "192.168.99.1",
            "--port", "FastEthernet0",
        ]
        go = run_go("apply", str(go_file), *tail)
        py = run_py("apply", str(py_file), *tail)
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        self.assertEqual(
            state.device_state(edit.load(go_file), "PC0"),
            state.device_state(edit.load(py_file), "PC0"),
        )
        iface = state.device_state(edit.load(go_file), "PC0")["interfaces"][0]
        self.assertEqual((iface["ip"], iface["gateway"]), ("192.168.99.7", "192.168.99.1"))

    def test_note_set_and_remove_match_python(self) -> None:
        go_file = self.copy_lab("go_notes.pkt")
        py_file = self.copy_lab("py_notes.pkt")
        engines = ((run_go, go_file), (run_py, py_file))
        for runner, path in engines:
            for text, x, y in (("one", "10", "20"), ("two", "30", "40")):
                result = runner("note", str(path), "--text", text, "--x", x, "--y", y)
                self.assertEqual(result.returncode, 0, result.stderr)
            result = runner("note", str(path), "--set-index", "1", "--text", "changed")
            self.assertEqual(result.returncode, 0, result.stderr)
            result = runner("note", str(path), "--remove", "0")
            self.assertEqual(result.returncode, 0, result.stderr)
        go_notes = [{k: v for k, v in item.items() if k != "uuid"} for item in notes.notes(edit.load(go_file))]
        py_notes = [{k: v for k, v in item.items() if k != "uuid"} for item in notes.notes(edit.load(py_file))]
        self.assertEqual(go_notes, py_notes)
        self.assertEqual([item["text"] for item in go_notes], ["changed"])
        self.assertEqual((go_notes[0]["x"], go_notes[0]["y"]), (30.0, 40.0))

    def test_report_with_figures_matches_python(self) -> None:
        figures = json.dumps([{"path": "figures/topo.png", "caption": "拓扑"}], ensure_ascii=False)
        go_dir = self.tmp / "go_figures"
        py_dir = self.tmp / "py_figures"
        go = run_go("report", str(LAB), "-o", str(go_dir), "--figure", figures, "--title", "实验室")
        py = run_py("report", str(LAB), "-o", str(py_dir), "--figure", figures, "--title", "实验室")
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        for name in ("report.md", "captions.json"):
            self.assertEqual((go_dir / name).read_bytes(), (py_dir / name).read_bytes(), name)

    def test_text_output_modes_match_python(self) -> None:
        office = DATA / "office.pkt"
        web_file = DATA / "web.pkt"
        noted = DATA / "noted.pkt"
        expect = ROOT / "tests" / "golden" / "expect_office.json"
        cases = [("models",), ("inspect", str(LAB)), ("state", str(LAB)), ("doctor", str(LAB))]
        if office.exists() and expect.exists():
            cases.append(("check", str(office), "--expect", str(expect)))
        if web_file.exists():
            cases.append(("web", "list", str(web_file)))
        if noted.exists():
            cases.append(("note", str(noted), "--list", "--human"))
        for args in cases:
            with self.subTest(args=args):
                go = run_go(*args)
                py = run_py(*args)
                self.assertEqual((go.returncode, go.stdout), (py.returncode, py.stdout))

    def test_check_accepts_inline_json(self) -> None:
        source = DATA / "office.pkt"
        if not source.exists():
            self.skipTest("tests/golden/data/office.pkt missing")
        expect = json.dumps(
            json.loads((ROOT / "tests" / "golden" / "expect_office.json").read_text(encoding="utf-8"))["expect"]
        )
        go = run_go("--json", "check", str(source), "--expect", expect)
        py = run_py("--json", "check", str(source), "--expect", expect)
        self.assertEqual(go.returncode, py.returncode, go.stderr)
        self.assertEqual(go.stdout, py.stdout)
        self.assertTrue(load_json(go.stdout)["ok"])

    def test_open_reports_a_missing_file(self) -> None:
        # Keep this outside the temp directory: Python resolves short 8.3 names
        # on Windows, the Go engine does not, and the test compares the path.
        missing = ROOT / "tests" / "golden" / "data" / "nope-missing.pkt"
        py = run_py("open", str(missing))
        go = run_go("open", str(missing))
        self.assertEqual(py.returncode, 1)
        self.assertEqual(go.returncode, 1, go.stderr)
        resolved = str(missing.resolve())
        self.assertIn(resolved, py.stderr)
        self.assertIn(resolved, go.stderr)

    def test_note_and_web_are_shared(self) -> None:
        target = self.copy_lab("go_note.pkt")
        go = run_go("--json", "note", str(target), "--text", "canvas label", "--x", "210", "--y", "150")
        self.assertEqual(go.returncode, 0, go.stderr)
        listed = notes.notes(edit.load(target))
        self.assertEqual([item["text"] for item in listed], ["canvas label"])

        source = DATA / "web.pkt"
        if not source.exists():
            self.skipTest("tests/golden/data/web.pkt missing")
        page = self.tmp / "go_web.pkt"
        shutil.copyfile(source, page)
        result = run_go("--json", "web", "set", str(page), "--html", "<h1>go</h1>")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(web.read_page(str(page))["html"], "<h1>go</h1>")

        # The byte count is a character count (Python len()), not UTF-8 bytes.
        py_page = self.tmp / "py_web.pkt"
        shutil.copyfile(source, py_page)
        go_cn = run_go("--json", "web", "set", str(page), "--html", "你好世界")
        py_cn = run_py("--json", "web", "set", str(py_page), "--html", "你好世界")
        self.assertEqual(go_cn.returncode, 0, go_cn.stderr)
        self.assertEqual(load_json(go_cn.stdout)["bytes"], load_json(py_cn.stdout)["bytes"])
        self.assertEqual(web.read_page(str(page))["html"], "你好世界")

    def test_enterprise_dhcp_dns_lab_matches_python(self) -> None:
        """The 2026 lab needs a DHCP client, DNS records and the new check kinds."""
        spec = {
            "name": "enterprise",
            "devices": [
                {
                    "name": "R1",
                    "model": "2911",
                    "config": [
                        "hostname R1",
                        "ip dhcp pool OFFICE",
                        " network 192.168.10.0 255.255.255.0",
                        " default-router 192.168.10.1",
                    ],
                },
                {
                    "name": "SW1",
                    "model": "2960-24TT",
                    "config": [
                        "hostname SW1",
                        "interface FastEthernet0/1",
                        " switchport mode trunk",
                        " switchport trunk allowed vlan 10,20",
                    ],
                },
                {"name": "S1", "model": "Server-PT", "ipv4": "203.0.113.10/24,203.0.113.1"},
                {"name": "PC0", "model": "PC-PT", "dhcp": True},
            ],
            "links": [
                {"from": "R1", "to": "SW1"},
                {"from": "S1", "to": "SW1"},
                {"from": "PC0", "to": "SW1"},
            ],
        }
        spec_path = self.tmp / "enterprise.json"
        spec_path.write_text(json.dumps(spec), encoding="utf-8")
        go_file = self.tmp / "go_enterprise.pkt"
        py_file = self.tmp / "py_enterprise.pkt"
        for runner, target in ((run_go, go_file), (run_py, py_file)):
            built = runner("build", str(spec_path), "-o", str(target))
            self.assertEqual(built.returncode, 0, built.stderr)

        ops = [
            {"op": "set_dns_record", "device": "S1", "name": "www.zhangsan.com",
             "address": "203.0.113.10", "ttl": 300},
            {"op": "set_dhcp", "device": "PC0", "port": "FastEthernet0", "enabled": True},
        ]
        for runner, target in ((run_go, go_file), (run_py, py_file)):
            patched = runner("patch", str(target), "--ops", json.dumps(ops))
            self.assertEqual(patched.returncode, 0, patched.stderr)
            page = runner("web", "set", str(target), "--html", "<html>Zhang San 20260001</html>")
            self.assertEqual(page.returncode, 0, page.stderr)

        go_root = edit.load(go_file)
        py_root = edit.load(py_file)
        self.assertEqual(state.describe(go_root)["devices"], state.describe(py_root)["devices"])
        for device in ("PC0", "S1", "R1", "SW1"):
            self.assertEqual(state.device_state(go_root, device), state.device_state(py_root, device), device)

        expect = {
            "devices": [
                {"name": "SW1", "interfaces": [
                    {"name": "FastEthernet0/1", "trunk_vlans": "10,20"},
                ]},
                {"name": "PC0", "interfaces": [
                    {"name": "FastEthernet0", "dhcp_client": True},
                ]},
                {"name": "R1", "dhcp_pool": {
                    "name": "OFFICE", "network": "192.168.10.0", "mask": "255.255.255.0",
                }},
                {"name": "S1",
                 "dns_record": {"name": "www.zhangsan.com", "address": "203.0.113.10"},
                 "http_page": {"name": "index.html", "contains": "20260001"}},
            ]
        }
        payload = json.dumps(expect)
        go = run_go("--json", "check", str(go_file), "--expect", payload)
        py = run_py("--json", "check", str(py_file), "--expect", payload)
        self.assertEqual(go.returncode, 0, go.stderr)
        self.assertEqual(py.returncode, 0, py.stderr)
        self.assertEqual(go.stdout, py.stdout)
        self.assertTrue(load_json(go.stdout)["ok"])



if __name__ == "__main__":
    unittest.main()
