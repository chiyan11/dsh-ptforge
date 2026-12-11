"""Freeze catalog.port_names output for every golden sample as a Go contract."""

from __future__ import annotations

import json
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))

from ptforge import catalog  # noqa: E402


def main() -> int:
    data = ROOT / "tests" / "golden" / "data"
    files: dict[str, dict[str, list[str]]] = {}
    for path in sorted(data.glob("*.xml")):
        root = ET.parse(path).getroot()
        devices: dict[str, list[str]] = {}
        for dev in root.findall("NETWORK/DEVICES/DEVICE"):
            engine = dev.find("ENGINE")
            if engine is None:
                continue
            name = engine.findtext("NAME") or "?"
            devices[name] = catalog.port_names(dev)
        files[path.name] = devices
    payload = {"models": list(catalog.models()), "files": files}
    out = ROOT / "tests" / "golden" / "ports.json"
    out.write_text(json.dumps(payload, ensure_ascii=False, indent=1), encoding="utf-8")
    print(f"wrote {out} ({len(files)} files)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
