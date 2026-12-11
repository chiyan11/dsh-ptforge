"""Build the 2026 enterprise lab and assert every requirement it can prove offline.

Run:  python examples/04_enterprise_lab.py

The lab models the four-department campus from the course assignment:

* four VLANs (TECH / SALES / FIN / HR) behind a 3560 multilayer switch,
* DHCP pools on R1 with relay on the L3 switch, so the PCs are clients,
* one public address (203.0.113.1) with NAPT overload,
* an extended ACL that blocks ICMP from the campus to the web server,
* a Server-PT hosting www.<name>.com and a DNS A record for it.

Replace STUDENT_NAME / STUDENT_ID below with your own before submitting the
.pkt and report; the generated web page shows both.
"""

from __future__ import annotations

import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from ptforge import patch, report, spec, state, web

ROOT = Path(__file__).resolve().parents[1]
HERE = ROOT / "fixtures" / "specs" / "enterprise_lab.json"
OUT_DIR = Path(__file__).with_name("out")

STUDENT_NAME = "Zhang San"
STUDENT_ID = "20260001"
DOMAIN = "www.zhangsan.com"
PUBLIC_WEB = "203.0.113.10"

EXPECT = [
    {"device": "PC-TECH", "interface": "FastEthernet0", "dhcp_client": True},
    {"device": "PC-SALES", "interface": "FastEthernet0", "dhcp_client": True},
    {"device": "PC-FIN", "interface": "FastEthernet0", "dhcp_client": True},
    {"device": "PC-HR", "interface": "FastEthernet0", "dhcp_client": True},
    {"device": "CORE", "config_contains": "ip routing"},
    {"device": "CORE", "config_contains": "ip helper-address 10.0.0.2"},
    {"device": "SW1", "interface": "FastEthernet0/1", "trunk_vlans": "10,20,30,40"},
    {"device": "R1", "dhcp_pool": {"name": "TECH", "network": "172.16.10.0",
                                   "mask": "255.255.255.0"}},
    {"device": "R1", "dhcp_pool": {"name": "SALES", "network": "172.16.20.0",
                                   "mask": "255.255.255.0"}},
    {"device": "R1", "dhcp_pool": {"name": "FIN", "network": "172.16.30.0",
                                   "mask": "255.255.255.0"}},
    {"device": "R1", "dhcp_pool": {"name": "HR", "network": "172.16.40.0",
                                   "mask": "255.255.255.0"}},
    {"device": "R1", "config_contains": "ip nat inside source list 1 interface GigabitEthernet0/1 overload"},
    {"device": "R1", "config_contains": "access-list 100 deny icmp 172.16.0.0 0.0.255.255 host 203.0.113.10"},
    {"device": "DNS", "dns_record": {"name": DOMAIN, "address": PUBLIC_WEB}},
    {"device": "WEB", "http_page": {"name": "index.html", "contains": STUDENT_ID}},
    {"device": "WEB", "http_page": {"name": "index.html", "contains": STUDENT_NAME}},
]


def main() -> int:
    OUT_DIR.mkdir(exist_ok=True)
    data = json.loads(HERE.read_text(encoding="utf-8"))
    pkt = spec.build_from_spec(data, OUT_DIR / "enterprise_lab.pkt")
    print(f"built {pkt} ({pkt.stat().st_size} bytes)")

    patch.patch_file(
        pkt,
        [
            {"op": "set_dns_record", "device": "DNS", "name": DOMAIN,
             "address": PUBLIC_WEB, "ttl": 300},
        ],
    )
    web.set_page(
        str(pkt),
        f"<html><body><h1>{STUDENT_NAME}</h1><p>{STUDENT_ID}</p></body></html>",
        device="WEB",
        name="index.html",
    )

    result = state.check(state.load(pkt), EXPECT)
    for item in result["results"]:
        mark = "PASS" if item["ok"] else "FAIL"
        extra = "" if item["ok"] else f" -- {'; '.join(item['problems'])}"
        print(f"{mark} {item['device']} {item['expect']}{extra}")

    report_path = report.build_report(pkt, OUT_DIR / "report")
    print(f"report {report_path}")
    print("export report.md to PDF as 班级-学号-姓名.pdf and rename the .pkt accordingly")
    return 0 if result["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
