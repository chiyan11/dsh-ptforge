"""Structured, assertable state read back from a ``.pkt`` file.

Packet Tracer only stores configuration, not live counters, so this module
reports what the file can prove: interface addressing, static routes, NAT
statements, ACLs and switch-port settings.  Everything is derived from the
device's ``RUNNINGCONFIG`` plus the ``PORT`` elements, which Packet Tracer
itself rewrites after it boots a device.
"""

from __future__ import annotations

import ipaddress
import re
import xml.etree.ElementTree as ET
from pathlib import Path

from . import catalog, edit, web
from .ptcrypto import ptfile

__all__ = [
    "StateError",
    "load",
    "describe",
    "device_state",
    "check",
]

_INTERFACE = re.compile(r"^interface\s+(\S+)")
_STATIC_ROUTE = re.compile(r"^ip route\s+(\S+)\s+(\S+)\s+(\S+)")
_ACCESS_VLAN = re.compile(r"^switchport access vlan\s+(\d+)")
_TRUNK_VLAN = re.compile(r"^switchport trunk allowed vlan\s+(.+)$")
_DHCP_POOL = re.compile(r"^ip dhcp pool\s+(\S+)\s*$", re.IGNORECASE)
_DHCP_NETWORK = re.compile(r"^network\s+(\S+)\s+(\S+)", re.IGNORECASE)
_DHCP_ROUTER = re.compile(r"^default-router\s+(.+)$", re.IGNORECASE)
_DHCP_DNS = re.compile(r"^dns-server\s+(.+)$", re.IGNORECASE)
_DHCP_POOL_COMMAND = re.compile(
    r"^(network|default-router|dns-server|lease|domain-name|option|"
    r"netbios-name-server|host|client-identifier|hardware-address)\b",
    re.IGNORECASE,
)
# Sub-commands that belong to an interface block even when written without
# indentation (hand-written specs and our own build input).
_INTERFACE_ATTRIBUTE = re.compile(
    r"^(ip address|ip helper|description|shutdown|no shutdown|switchport|"
    r"duplex|speed|channel-group|spanning-tree|ip access-group)\b"
)


class StateError(RuntimeError):
    """Raised when a requested device or interface cannot be found."""


def load(path: str | Path) -> ET.Element:
    return ptfile.decode(str(path))


def _sections(lines: list[str]) -> dict[str, list[str]]:
    """Split an IOS config into ``name -> body`` blocks."""
    sections: dict[str, list[str]] = {}
    current = "GLOBAL"
    sections[current] = []
    for raw in lines:
        line = raw.rstrip()
        match = _INTERFACE.match(line)
        if match:
            current = match.group(1)
            sections.setdefault(current, [])
            continue
        stripped = line.strip()
        # Packet Tracer indents sub-commands, but hand-written specs (and our
        # own build input) often do not. Keep known interface attributes in the
        # block even when they start in column 0.
        if (
            current != "GLOBAL"
            and stripped
            and not line[0].isspace()
            and not stripped.startswith("!")
            and not _INTERFACE_ATTRIBUTE.match(stripped)
        ):
            current = "GLOBAL"
        sections.setdefault(current, []).append(stripped)
    return sections


def _mask_prefix(mask: str | None) -> int | None:
    if not mask:
        return None
    try:
        return ipaddress.IPv4Network(f"0.0.0.0/{mask}").prefixlen
    except ValueError:
        return None


def _interface_state(name: str, body: list[str], port_el: ET.Element | None) -> dict:
    state = {
        "name": name,
        "ip": None,
        "mask": None,
        "prefix": None,
        "gateway": None,
        "shutdown": False,
        "description": None,
        "switchport_mode": None,
        "access_vlan": None,
        "trunk_vlans": None,
        "dhcp_client": False,
    }
    for line in body:
        if line.startswith("ip address "):
            parts = line.split()
            if len(parts) >= 4:
                state["ip"], state["mask"] = parts[2], parts[3]
                state["prefix"] = _mask_prefix(state["mask"])
        elif line == "shutdown":
            state["shutdown"] = True
        elif line.startswith("description "):
            state["description"] = line[len("description ") :]
        elif line.startswith("switchport mode "):
            state["switchport_mode"] = line.split()[-1]
        else:
            match = _ACCESS_VLAN.match(line)
            if match:
                state["access_vlan"] = int(match.group(1))
            match = _TRUNK_VLAN.match(line)
            if match:
                state["trunk_vlans"] = match.group(1)
    state["dhcp_client"] = any(
        line.strip().lower() == "ip address dhcp" for line in body
    )
    if port_el is not None:
        ip = port_el.findtext("IP")
        if ip:
            state["ip"] = ip
            state["mask"] = port_el.findtext("SUBNET")
            state["prefix"] = _mask_prefix(state["mask"])
        gateway = port_el.findtext("PORT_GATEWAY")
        if gateway:
            state["gateway"] = gateway
        if _truth(port_el.findtext("PORT_DHCP_ENABLE")):
            state["dhcp_client"] = True
    return state


def _find_engine(dev: ET.Element) -> ET.Element | None:
    return dev.find("ENGINE")


def _iter_devices(root: ET.Element):
    for dev in root.findall("NETWORK/DEVICES/DEVICE"):
        engine = _find_engine(dev)
        if engine is not None:
            yield dev, engine


def _truth(value: object) -> bool:
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "yes", "on"}
    return bool(value)


def _vlan_tokens(value: object) -> set[str]:
    return {part for part in re.split(r"[,\s]+", str(value).strip()) if part}


def _dhcp_pools(lines: list[str]) -> list[dict]:
    """Read IOS 'ip dhcp pool' blocks out of the running config."""
    pools: list[dict] = []
    current: dict | None = None
    for raw in lines:
        line = raw.strip()
        if not line or line == "!":
            current = None
            continue
        match = _DHCP_POOL.match(line)
        if match:
            current = {
                "name": match.group(1),
                "network": None,
                "mask": None,
                "default_router": None,
                "dns_servers": [],
            }
            pools.append(current)
            continue
        if current is None:
            continue
        if not _DHCP_POOL_COMMAND.match(line):
            current = None
            continue
        match = _DHCP_NETWORK.match(line)
        if match:
            current["network"] = match.group(1)
            current["mask"] = match.group(2)
            continue
        match = _DHCP_ROUTER.match(line)
        if match:
            current["default_router"] = match.group(1).strip()
            continue
        match = _DHCP_DNS.match(line)
        if match:
            current["dns_servers"] = match.group(1).split()
    return pools


def _dns_state(engine: ET.Element) -> tuple[bool, list[dict]]:
    dns = engine.find("DNS_SERVER")
    if dns is None:
        return False, []
    enabled = _truth(dns.findtext("ENABLED"))
    records: list[dict] = []
    database = dns.find("NAMESERVER-DATABASE")
    if database is not None:
        for entry in database.findall("RESOURCE-RECORD"):
            ttl_text = (entry.findtext("TTL") or "").strip()
            try:
                ttl = int(ttl_text) if ttl_text else None
            except ValueError:
                ttl = None
            records.append(
                {
                    "type": (entry.findtext("TYPE") or "").strip() or None,
                    "name": (entry.findtext("NAME") or "").strip() or None,
                    "ttl": ttl,
                    "address": (entry.findtext("IPADDRESS") or "").strip() or None,
                }
            )
    return enabled, records


def _device_element(root: ET.Element, name: str) -> ET.Element:
    lowered = name.lower()
    for dev, engine in _iter_devices(root):
        if (engine.findtext("NAME") or "").lower() == lowered:
            return dev
    available = ", ".join(e.findtext("NAME") or "?" for _, e in _iter_devices(root))
    raise StateError(f"device {name!r} not found (have: {available})")


def device_state(root: ET.Element, name: str) -> dict:
    """Return the configured state of one device."""
    lowered = name.lower()
    for dev, engine in _iter_devices(root):
        if (engine.findtext("NAME") or "").lower() != lowered:
            continue
        lines = edit.config_lines(dev)
        sections = _sections(lines)
        names = catalog.port_names(dev)
        ports = catalog.ports(dev)
        interfaces = []
        for index, port_el in enumerate(ports):
            port_name = names[index] if index < len(names) else None
            if not port_name:
                continue
            interfaces.append(
                _interface_state(port_name, sections.get(port_name, []), port_el)
            )
        # Interfaces configured but absent from the port tree (e.g. Vlan1,
        # loopbacks) still deserve a row.
        seen = {item["name"] for item in interfaces}
        for section, body in sections.items():
            if section in seen or section == "GLOBAL":
                continue
            if any(_INTERFACE.match(line) for line in [f"interface {section}"]):
                interfaces.append(_interface_state(section, body, None))
        routes = []
        nat = []
        acls: dict[str, list[str]] = {}
        for line in lines:
            match = _STATIC_ROUTE.match(line)
            if match:
                routes.append(
                    {
                        "network": match.group(1),
                        "mask": match.group(2),
                        "cidr": _cidr(match.group(1), match.group(2)),
                        "next_hop": match.group(3),
                    }
                )
            if line.startswith("ip nat "):
                nat.append(line)
            if line.startswith("access-list "):
                acls.setdefault(line.split()[1], []).append(line)
        type_el = engine.find("TYPE")
        dns_enabled, dns_records = _dns_state(engine)
        return {
            "name": engine.findtext("NAME"),
            "kind": type_el.text if type_el is not None else None,
            "model": (type_el.get("model") if type_el is not None else None),
            "hostname": _hostname(lines),
            "interfaces": interfaces,
            "static_routes": routes,
            "nat": nat,
            "acls": acls,
            "dhcp_pools": _dhcp_pools(lines),
            "dns_enabled": dns_enabled,
            "dns_records": dns_records,
            "config_lines": lines,
        }
    available = ", ".join(e.findtext("NAME") or "?" for _, e in _iter_devices(root))
    raise StateError(f"device {name!r} not found (have: {available})")


def _hostname(lines: list[str]) -> str | None:
    for line in reversed(lines):
        if line.startswith("hostname "):
            return line.split(None, 1)[1]
    return None


def _cidr(network: str, mask: str) -> str | None:
    try:
        return str(ipaddress.IPv4Network(f"{network}/{mask}", strict=False))
    except ValueError:
        return None


def describe(root: ET.Element) -> dict:
    return {
        "version": root.findtext("VERSION"),
        "devices": [
            device_state(root, engine.findtext("NAME") or "")
            for _, engine in _iter_devices(root)
        ],
    }


def check(root: ET.Element, expectations: list[dict]) -> dict:
    """Evaluate simple expectations and report a line-level diff.

    ``expectations`` items::

        {"device": "R1", "route": "172.18.20.0/24"}
        {"device": "R1", "interface": "Gi0/0", "ip": "192.168.10.1"}
        {"device": "SW1", "interface": "Fa0/1", "access_vlan": 10}
        {"device": "R1", "nat": "inside"}
        {"device": "R1", "config_contains": "ip nat inside"}
    """
    results = []
    for expect in expectations:
        name = expect.get("device", "")
        state = device_state(root, name)
        problems: list[str] = []
        evidence: list[str] = []
        if "route" in expect:
            wanted = expect["route"]
            found = [r["cidr"] for r in state["static_routes"]]
            if wanted in found:
                evidence.append(f"route {wanted} present")
            else:
                problems.append(f"route {wanted} missing (have: {found or 'none'})")
        if "interface" in expect:
            iface = next(
                (i for i in state["interfaces"] if i["name"].lower() == expect["interface"].lower()),
                None,
            )
            if iface is None:
                problems.append(f"interface {expect['interface']} missing")
            else:
                if "ip" in expect and iface["ip"] != expect["ip"]:
                    problems.append(
                        f"{iface['name']} ip {iface['ip']} != {expect['ip']}"
                    )
                if "access_vlan" in expect and iface["access_vlan"] != expect["access_vlan"]:
                    problems.append(
                        f"{iface['name']} access vlan {iface['access_vlan']}"
                        f" != {expect['access_vlan']}"
                    )
                if "trunk_vlans" in expect:
                    actual = iface["trunk_vlans"]
                    if actual is None:
                        problems.append(f"{iface['name']} has no trunk allowed vlan list")
                    elif _vlan_tokens(actual) != _vlan_tokens(expect["trunk_vlans"]):
                        problems.append(
                            f"{iface['name']} trunk vlans {actual}"
                            f" != {expect['trunk_vlans']}"
                        )
                if "dhcp_client" in expect:
                    actual_client = bool(iface["dhcp_client"])
                    wanted_client = _truth(expect["dhcp_client"])
                    if actual_client != wanted_client:
                        problems.append(
                            f"{iface['name']} dhcp_client {actual_client}"
                            f" != {wanted_client}"
                        )
                if not problems:
                    evidence.append(f"{iface['name']} matches")
        if "nat" in expect:
            hint = expect["nat"]
            hits = [line for line in state["nat"] if hint in line]
            if hits:
                evidence.extend(hits)
            else:
                problems.append(f"no 'ip nat' line containing {hint!r}")
        if "config_contains" in expect:
            needle = expect["config_contains"]
            if any(needle in line for line in state["config_lines"]):
                evidence.append(f"config contains {needle!r}")
            else:
                problems.append(f"config lacks {needle!r}")
        if "dhcp_pool" in expect:
            pool_spec = expect["dhcp_pool"]
            if isinstance(pool_spec, dict):
                pool_name = pool_spec.get("name")
                wanted_network = pool_spec.get("network") or expect.get("network")
                wanted_mask = pool_spec.get("mask") or expect.get("mask")
            else:
                pool_name = str(pool_spec)
                wanted_network = expect.get("network")
                wanted_mask = expect.get("mask")
            pool = next(
                (
                    item
                    for item in state["dhcp_pools"]
                    if (item["name"] or "").casefold() == str(pool_name).casefold()
                ),
                None,
            )
            before = len(problems)
            if pool is None:
                names = [item["name"] for item in state["dhcp_pools"]]
                problems.append(f"dhcp pool {pool_name!r} missing (have: {names or 'none'})")
            else:
                if wanted_network is not None and pool["network"] != wanted_network:
                    problems.append(
                        f"dhcp pool {pool_name} network {pool['network']}"
                        f" != {wanted_network}"
                    )
                if wanted_mask is not None and pool["mask"] != wanted_mask:
                    problems.append(
                        f"dhcp pool {pool_name} mask {pool['mask']} != {wanted_mask}"
                    )
            if len(problems) == before:
                evidence.append(f"dhcp pool {pool_name} present")
        if "dns_record" in expect:
            record_spec = expect["dns_record"]
            if isinstance(record_spec, dict):
                record_name = record_spec.get("name") or record_spec.get("host")
                wanted_address = (
                    record_spec.get("address")
                    or record_spec.get("ip")
                    or expect.get("address")
                )
            else:
                record_name = str(record_spec)
                wanted_address = expect.get("address") or expect.get("ip")
            before = len(problems)
            if not record_name:
                problems.append("dns_record needs a record name")
            else:
                matches = [
                    item
                    for item in state["dns_records"]
                    if (item["name"] or "").casefold() == str(record_name).casefold()
                    and (item["type"] or "").upper() == "A-REC"
                ]
                if not matches:
                    names = [item["name"] for item in state["dns_records"]]
                    problems.append(
                        f"dns record {record_name!r} missing (have: {names or 'none'})"
                    )
                elif not state["dns_enabled"]:
                    problems.append("DNS server is disabled")
                elif wanted_address is not None and matches[0]["address"] != wanted_address:
                    problems.append(
                        f"dns record {record_name} address {matches[0]['address']}"
                        f" != {wanted_address}"
                    )
            if len(problems) == before:
                evidence.append(f"dns record {record_name} present")
        if "http_page" in expect:
            page_spec = expect["http_page"]
            if isinstance(page_spec, dict):
                page_name = page_spec.get("name") or page_spec.get("page")
                needle = page_spec.get("contains", expect.get("contains"))
            else:
                page_name = str(page_spec)
                needle = expect.get("contains")
            before = len(problems)
            if not page_name:
                problems.append("http_page needs a page name")
            else:
                try:
                    html = web.page_html(
                        _device_element(root, state["name"]),
                        str(page_name),
                    )
                except web.WebError as exc:
                    problems.append(str(exc))
                else:
                    if needle is not None and str(needle) not in html:
                        problems.append(
                            f"http page {page_name!r} does not contain {needle!r}"
                        )
            if len(problems) == before:
                evidence.append(f"http page {page_name} present")
        results.append(
            {
                "device": state["name"],
                "expect": expect,
                "ok": not problems,
                "evidence": evidence,
                "problems": problems,
            }
        )
    return {
        "ok": all(item["ok"] for item in results),
        "results": results,
    }
