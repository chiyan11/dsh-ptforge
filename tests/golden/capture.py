"""Capture the Python engine's observable contract as golden JSON.

The Go engine must reproduce these stdout payloads byte-for-byte (after path
normalisation).  Run:  python -B tests/golden/capture.py
"""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
GOLDEN = ROOT / "tests" / "golden"
DATA = GOLDEN / "data"
JSONS = GOLDEN / "json"
OUT = GOLDEN / "out"


def clean() -> None:
    for d in (DATA, JSONS, OUT):
        if d.exists():
            shutil.rmtree(d)
        d.mkdir(parents=True, exist_ok=True)


def hoist(argv: list[str]) -> list[str]:
    """--json is a global flag: it must precede the subcommand (cli.py: parse_args)."""
    tail = list(argv)
    if "--json" in tail:
        tail.remove("--json")
        tail.insert(0, "--json")
    return tail


def pyrun(argv: list[str]) -> tuple[int, str, str]:
    tail = hoist(argv)
    env = dict(os.environ)
    env["PYTHONUTF8"] = "1"
    env["PYTHONIOENCODING"] = "utf-8"
    proc = subprocess.run(
        [sys.executable, "-B", "-m", "ptforge", *tail],
        cwd=ROOT, capture_output=True, text=True, encoding="utf-8", env=env,
    )
    return proc.returncode, proc.stdout, proc.stderr


def capture(name: str, argv: list[str]) -> None:
    code, out, err = pyrun(argv)
    rec = {"argv": hoist(argv), "code": code, "stdout": out, "stderr": err}
    (JSONS / f"{name}.json").write_text(json.dumps(rec, ensure_ascii=False, indent=2), encoding="utf-8")
    status = "ok" if code == 0 else f"exit {code}"
    print(f"{name:24} {status:8} {len(out):6d} B out  {len(err):5d} B err")


def main() -> int:
    clean()
    data = {
        "lab": DATA / "lab.pkt",
        "office": DATA / "office.pkt",
        "web": DATA / "web.pkt",
        "demo": DATA / "demo.pkt",
    }
    # --- specimens -------------------------------------------------------
    capture("build_lab", ["build", "examples/lab.json", "-o", "tests/golden/data/lab.pkt"])
    capture("build_office", ["build", "fixtures/specs/office_lan.json", "-o", "tests/golden/data/office.pkt"])
    capture("build_web", ["build", "fixtures/web_lab.json", "-o", "tests/golden/data/web.pkt"])
    capture("demo", ["demo", "-o", "tests/golden/data/demo.pkt"])

    # --- read-only -------------------------------------------------------
    capture("models", ["models", "--json"])
    capture("models_query", ["models", "--json", "-q", "2960"])
    capture("inspect_lab", ["inspect", "tests/golden/data/lab.pkt", "--json"])
    capture("inspect_office", ["inspect", "tests/golden/data/office.pkt", "--json"])
    capture("state_lab", ["state", "tests/golden/data/lab.pkt", "--json"])
    capture("state_office_sw1", ["state", "tests/golden/data/office.pkt", "--json", "--device", "SW1"])
    capture("check_office_fail", ["check", "tests/golden/data/office.pkt", "--json", "--expect", "fixtures/expect_demo.json"])
    capture("check_office_pass", ["check", "tests/golden/data/office.pkt", "--json", "--expect", "tests/golden/expect_office.json"])
    capture("report_office", ["report", "tests/golden/data/office.pkt", "-o", "tests/golden/out/report", "--json"])
    capture("doctor_env", ["doctor", "--json"])
    capture("doctor_file", ["doctor", "tests/golden/data/lab.pkt", "--json"])

    # --- mutations (each on its own copy) --------------------------------
    for src, dst in [("demo", "patch_in"), ("office", "apply_in"), ("lab", "note_in"), ("web", "web_in")]:
        shutil.copyfile(data[src], DATA / f"{dst}.pkt")

    # fixtures/patch_ops.json renames SW1->CORE and then addresses "CORE", but
    # patch.apply_ops resolves device names once up front (patch.py:83-99), so
    # that shipped fixture fails by design; both outcomes are captured.
    capture("patch_stale_fixture", ["patch", "tests/golden/data/patch_in.pkt", "--ops", "fixtures/patch_ops.json",
                                    "-o", "tests/golden/data/patched_stale.pkt"])
    capture("patch_ops", ["patch", "tests/golden/data/patch_in.pkt", "--ops", "tests/golden/patch_ops.json",
                          "-o", "tests/golden/data/patched.pkt"])
    capture("apply_lines", ["apply", "tests/golden/data/apply_in.pkt", "--device", "R1",
                            "--lines", "hostname R9", "-o", "tests/golden/data/applied.pkt"])
    capture("apply_ip", ["apply", "tests/golden/data/apply_in.pkt", "--device", "PC0",
                         "--lines", "hostname PC0", "--replace",
                         "--ip", "192.168.99.7", "--mask", "255.255.255.0", "--gateway", "192.168.99.1",
                         "--port", "FastEthernet0", "-o", "tests/golden/data/applied_ip.pkt"])
    capture("apply_ip_alone", ["apply", "tests/golden/data/apply_in.pkt", "--device", "PC0",
                               "--ip", "192.168.99.7", "--port", "FastEthernet0"])
    capture("note_add", ["note", "tests/golden/data/note_in.pkt", "--text", "hello canvas",
                         "--x", "210", "--y", "150", "-o", "tests/golden/data/noted.pkt"])
    capture("note_list", ["note", "tests/golden/data/noted.pkt", "--list", "--json"])
    capture("web_list", ["web", "list", "tests/golden/data/web_in.pkt", "--json"])
    capture("web_get", ["web", "get", "tests/golden/data/web_in.pkt", "--json", "--name", "index.html"])
    capture("web_set", ["web", "set", "tests/golden/data/web_in.pkt", "--html", "<h1>hi</h1>",
                        "-o", "tests/golden/data/web_set.pkt"])

    # --- derived artifacts (post-mutation reads) -------------------------
    capture("inspect_patched", ["inspect", "tests/golden/data/patched.pkt", "--json"])
    capture("state_noted", ["state", "tests/golden/data/noted.pkt", "--json"])

    # --- codec specimens -------------------------------------------------
    import sys as _sys
    _sys.path.insert(0, str(ROOT))
    from ptforge.ptcrypto import ptfile  # noqa: E402

    for name in ("lab", "office", "web", "demo", "patched", "noted"):
        pkt = DATA / f"{name}.pkt"
        if not pkt.exists():
            continue
        xml = ptfile.decode_container(pkt.read_bytes())
        (DATA / f"{name}.xml").write_bytes(xml)
        print(f"codec sample {name}: {pkt.stat().st_size} B pkt -> {len(xml)} B xml")

    print(f"\n{len(list(JSONS.glob('*.json')))} golden records in {JSONS}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
