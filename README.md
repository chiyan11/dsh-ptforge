# ptforge

**Draw Cisco Packet Tracer topologies in code: build labs, configure devices, assert on them, collect report material.**

[![ci](https://github.com/chiyan11/dsh-ptforge/actions/workflows/ci.yml/badge.svg)](https://github.com/chiyan11/dsh-ptforge/actions/workflows/ci.yml)
[![pypi](https://img.shields.io/pypi/v/dsh-ptforge.svg)](https://pypi.org/project/dsh-ptforge/)
[![python](https://img.shields.io/badge/python-3.10%2B-blue)](pyproject.toml)
[![go](https://img.shields.io/badge/go-1.22%2B-blue)](goengine/go.mod)
[![license](https://img.shields.io/badge/license-MIT-green)](LICENSE)

[中文](README.zh-CN.md)

```powershell
pip install dsh-ptforge
ptforge demo -o office.pkt          # builds a 2-device demo and prints the output path
```

Two lines and you have a `.pkt` that Packet Tracer 8.1 opens directly. From there you can describe a whole network as JSON, patch an existing file, run `show` commands in a real PT window, or turn the result into a report.

---

## Why it exists

Packet Tracer ships no public API: `PacketTracer.exe` contains no `PTAPI`, `plugins/` only loads Cisco-signed binaries, and `extensions/*.pts` are encrypted scripts. So an external program has exactly two paths:

| Path | Reality | What ptforge does with it |
| --- | --- | --- |
| Click the canvas, type in the console | Works, but depends on window focus, drifts with zoom, and the terminal only accepts clipboard paste via the context menu | Kept only for the **runtime** facts that exist nowhere else |
| Read and write `.pkt` directly | The container is Twofish-EAX + zlib around a `<PACKETTRACER5>` XML document | The main engine: topology, links, config, web pages, annotations |

In one sentence: **anything provable offline never opens a window; only runtime state (routing tables, NAT translations, reachability, rendered page content) goes through the GUI.**

## What it can do

| What you want | What to use |
| --- | --- |
| Describe a network as JSON and generate a `.pkt` | `pt_build` / `ptforge build` |
| Look up models, interface names, free ports | `pt_models` / `ptforge models` |
| Print a topology inventory, see which port each link lands on | `pt_inspect` |
| Open a built `.pkt` in Packet Tracer | `pt_open` / `ptforge open` |
| Change an IP, add a VLAN, rename a device, drop config | `pt_patch` / `pt_apply` |
| Read structured state (interfaces, static routes, NAT, ACLs) | `pt_state` |
| Assert on a `.pkt` (works in offline CI too) | `pt_check` |
| Diagnose the local environment and verify a `.pkt` file | `pt_doctor` / `ptforge doctor` |
| Label the canvas with IPs and port names | `pt_note` |
| Replace a Server-PT web page | `pt_server_page` |
| Run `show` commands in a real PT window and read the output back | `pt_exec` / `pt_assert` |
| Drive a PT window directly (focus, click, type, screenshot, clipboard) | `pt_gui` / `ptforge-gui` |
| ping / open a page / FTP | `pt_ping` / `pt_http_get` / `pt_ftp` |
| Produce "figure + caption + table" report material | `pt_report` |

18 tools in total: 12 offline, 6 runtime. Full parameter reference: [docs/TOOLS.md](docs/TOOLS.md).

## Install

| Way | Good for | Command |
| --- | --- | --- |
| pip | scripts, CI, containers | `pip install dsh-ptforge` |
| DSH bundle | calling the tools inside a DeepSeek Harness session | `plugin_manager install_bundle target="…/packages/dsh-ptforge"` |
| Docker | the offline half on Linux | `docker build -t ptforge:0.1.0 .` |

```powershell
pip install "dsh-ptforge[gui]"   # adds Pillow, needed by pt_exec / pt_assert / pt_ping / pt_http_get / pt_ftp / pt_gui
```

- The core engine has **zero third-party dependencies** and only needs Python 3.10+.
- Runtime tools are Windows-only and require Packet Tracer **8.1.x** plus an interactive desktop.
- Docker runs the offline CLI with `/work` as its working directory: `docker run --rm -v "$PWD:/work" ptforge:0.1.0 build lab.json -o lab.pkt`. `docker-compose.yml` uses the `ptforge:0.1.0` image with `./work` mounted at `/work`.
- The PyPI distribution is named `dsh-ptforge` (`ptforge` was already taken by an unrelated project); the import name and the command are still `ptforge`.
- The DSH bundle declares Node `^22.19.0 || >=24.0.0`; it ships its own copy of the Python engine under `engine/` and looks for a built Go binary under `bin/`.
- An optional **Go engine** (`goengine/`) carries the same offline commands and is what the DSH plugin prefers when a binary is present. Build it with `scripts/build_engine.ps1`; the Python engine stays the fallback (and still backs `doctor`). See [docs/GO-ENGINE.md](docs/GO-ENGINE.md).

### Configuration

| Setting | Applies to | Effect |
| --- | --- | --- |
| `PT_EXE` | environment | Overrides the Packet Tracer path that `ptforge doctor` checks; `ptforge open` / `pt_open` do not read it and use `D:\Cisco Packet Tracer 8.1.1\bin\PacketTracer.exe`. |
| `DSH_PTFORGE_ENGINE` / `config.engine` | DSH plugin | `python` or `go`; when unset the plugin tries Go first and falls back to Python (`doctor` always uses Python; `go` fails if no binary is found). |
| `config.engines` | DSH plugin | Per-command override, for example `{ build: "python" }`. |
| `DSH_PTFORGE_GO` / `config.goBinary` | DSH plugin | Explicit Go engine binary. |
| `DSH_PTFORGE_PYTHON` / `config.python` | DSH plugin | Explicit Python interpreter. |
| `PIP_INDEX_URL` | Docker build | Optional pip index override: `docker build --build-arg PIP_INDEX_URL=<url> -t ptforge:0.1.0 .` |

## Quick start

### 1. Write a spec

```json
{
  "name": "branch",
  "devices": [
    {"model": "2911", "name": "R1",
     "config": ["hostname R1", "interface GigabitEthernet0/0",
                "ip address 10.10.0.254 255.255.255.0", "no shutdown"]},
    {"model": "2960-24TT", "name": "SW1", "config": ["hostname SW1"]},
    {"model": "PC-PT", "name": "PC1", "ipv4": "10.10.0.11/24,10.10.0.254"},
    {"model": "PC-PT", "name": "PC2", "ipv4": "10.10.0.12/24,10.10.0.254"}
  ],
  "links": [
    {"from": "R1", "to": "SW1"},
    {"from": "PC1", "to": "SW1"},
    {"from": "PC2", "to": "SW1"}
  ]
}
```

Ports, cable types and coordinates are optional: free ports are picked automatically, same-kind devices get a crossover cable, different kinds get a straight-through cable, and layout is automatic.

### 2. Build and inspect

```powershell
ptforge build branch.json -o branch.pkt
ptforge inspect branch.pkt
ptforge check branch.pkt --expect '[{"device":"PC1","interface":"FastEthernet0","ip":"10.10.0.11"}]'
```

### 3. Open it in Packet Tracer

```powershell
ptforge open branch.pkt
```

Or double-click the `.pkt`. The file is 8.1.1 format, so you can keep editing it by hand and save it back.

`ptforge open` and `pt_open` use the fixed path `D:\Cisco Packet Tracer 8.1.1\bin\PacketTracer.exe`; if your copy lives elsewhere, double-click the `.pkt` instead.

### 4. Verify at runtime (optional)

Open each target device window in PT — for PCs, Desktop → Command Prompt; for routers, the CLI tab — then:

```powershell
ptforge-gui exec PC1 "ipconfig"
ptforge-gui ping PC1 10.10.0.12
ptforge-gui assert R1 --checks '[{"command":"show ip route","contains":"10.10.0.0/24"}]'
```

### 5. Produce a report

```powershell
ptforge report branch.pkt -o report --title "Branch acceptance"
```

You get `report/figures/`, `report/captions.json` and `report/report.md`.

## Three ways to call it

**Command line** (scripts, CI, containers)

```powershell
ptforge build lab.json -o lab.pkt
ptforge state lab.pkt --device R1
ptforge patch lab.pkt --ops '[{"op":"set_ipv4","device":"PC1","port":"FastEthernet0","address":"10.10.0.21"}]'
```

**Python API** (embed it in your own tooling)

```python
from ptforge import spec, state, report

data = spec.load_spec("lab.json")
spec.build_from_spec(data, "lab.pkt")
root = state.load("lab.pkt")
result = state.check(root, [{"device": "PC1", "interface": "FastEthernet0", "ip": "10.10.0.11"}])
print(result["ok"], result["results"])
report.build_report("lab.pkt", "report")
```

Full signatures and return shapes: [docs/API.md](docs/API.md).

**DSH tools** (let an AI call it inside a DeepSeek Harness session)

```
pt_build(spec={...}, open=true)
pt_assert(device="R1", checks=[{"command": "show ip route", "contains": "O 10.10.0.0/24"}])
```

## Examples

[`examples/`](examples) contains runnable scripts:

| Script | Shows |
| --- | --- |
| `01_build_and_check.py` | spec → `.pkt` → structured state → assertions |
| `02_patch_and_state.py` | incremental edit of IP / hostname, then read state back |
| `03_report.py` | generate report material and print a summary |
| `04_enterprise_lab.py` | four-VLAN campus with DHCP relay, NAPT, ACL, DNS and a web page, then assert it |

```powershell
python examples/01_build_and_check.py
```

These scripts use only the offline engine, so they need neither Packet Tracer nor Pillow.

## Documentation

| Doc | Content |
| --- | --- |
| [docs/QUICKSTART.md](docs/QUICKSTART.md) | End-to-end walkthrough from zero to a verified lab |
| [docs/API.md](docs/API.md) | Python API: signatures, return shapes, exceptions |
| [docs/TOOLS.md](docs/TOOLS.md) | Cheat sheet for the 18 DSH tools |
| [docs/GO-ENGINE.md](docs/GO-ENGINE.md) | Go engine: build, engine selection, parity rules, known deviations |
| [docs/QUICKSTART.zh-CN.md](docs/QUICKSTART.zh-CN.md), [docs/API.zh-CN.md](docs/API.zh-CN.md), [docs/TOOLS.zh-CN.md](docs/TOOLS.zh-CN.md) | Chinese translations: quickstart, Python API, DSH tools |
| [README.zh-CN.md](README.zh-CN.md) | Chinese README |

## Project layout

| Path | What it holds |
| --- | --- |
| `ptforge/` | Python engine: the Twofish-EAX container codec (`ptcrypto/`), bundled assets, spec/build/edit/state/report/web modules, and the Windows runtime plus `ptforge-gui` automation. |
| `goengine/` | Go engine: the same CLI contract, embedded assets, and Go contract tests. |
| `packages/dsh-ptforge/` | DSH bundle: registers the 18 `pt_*` tools in `index.js`, routes engine calls in `lib/`, and carries synced engine copies under `engine/` and built binaries under `bin/`; wired in by `cordis.patch.yml`. |
| `tests/` | Python unit tests, cross-engine tests, recorded CLI contracts (`tests/golden/json/`) and sample `.pkt` data (`tests/golden/data/`). |
| `examples/` | The four runnable scripts above plus `lab.json`. |
| `fixtures/` | Sample specs and other test fixtures used by tests and examples. |
| `docs/` | English guides and Chinese translations of the quickstart, API and tools docs. |
| `scripts/` | Engine sync/build helpers and plugin routing/tool checks. |
| `tools/` | Developer probes and capture helpers; not part of the installable package. |

Entry points: `ptforge.cli:main` (`ptforge`, `python -m ptforge`) and `ptforge.guitool:main` (`ptforge-gui`, `python -m ptforge.guitool`) for the Python side, `goengine/main.go` for the Go CLI, and `packages/dsh-ptforge/index.js` (loaded through `cordis.patch.yml`) for the DSH bundle. Only `ptforge` and `ptforge.ptcrypto` are packaged.

## Known limits

1. **No official API**: runtime capabilities are built on window automation, so PT must be visible, interactive and brought to the foreground.
2. **The console can only copy what is visible**: very long output scrolls away; long sessions keep the longest snapshot captured during the run.
3. **Same-name devices are ambiguous**: if two PT instances each have a `PC0`, close the duplicate or rename the device.
4. **8.1.x only**: other versions may use different container parameters; `pt_doctor` checks the file version first.
5. **UI coordinates vary between versions**: relative coordinates inside a device window may need small adjustments for a different PT build or zoom level.
6. **Go engine parity has one unverified step**: per [docs/GO-ENGINE.md](docs/GO-ENGINE.md), a Go-generated `.pkt` has an identical XML payload but a different DEFLATE byte size, and opening it in a real Packet Tracer window remains unverified. The Python engine stays the fallback, and `pt_doctor` always runs on Python.

## Development

```powershell
python -m unittest discover -s tests     # Python engine + cross-engine tests, no Packet Tracer needed
powershell -File scripts\sync_engine.ps1 # after changing the Python engine, sync it into the DSH bundle
powershell -File scripts\build_engine.ps1 # build the Go engine into packages/dsh-ptforge/bin
```

The Go engine has its own contract suite: `cd goengine; go test ./...` replays 27 recorded CLI contracts and checks assets/interface naming against the Python tree. Cross-engine tests live in `tests/test_go_engine.py` and skip when the binary is absent. CI ([ci.yml](.github/workflows/ci.yml)) runs the tests on Python 3.10/3.11/3.12, smokes the CLI and the examples, builds the wheel and checks the asset bank, verifies the Go engine and plugin routing, then builds the container image. Publishing goes through [publish.yml](.github/workflows/publish.yml) with Trusted Publishing — no PyPI token is stored in the repository.

## Disclaimer

- **Not affiliated with Cisco.** This is an independent project. Cisco, Cisco Packet Tracer, IOS and related marks are trademarks of Cisco Systems, Inc. Nothing here is endorsed, sponsored or supported by Cisco.
- **Bring your own Packet Tracer.** The runtime tools drive a locally installed, legitimately licensed copy of Cisco Packet Tracer. You are responsible for complying with Cisco's licence terms, your institution's rules and local law. The project does not bypass licensing, authentication or access controls, and it does not redistribute Cisco software or course content.
- **Use at your own risk.** The code is provided under the MIT Licence, without warranty of any kind. Offline operations rewrite `.pkt` files; runtime operations send synthetic mouse and keyboard input to the foreground window. Back up your labs, work on copies, and prefer a disposable VM or snapshot. Do not run the runtime tools unattended on a shared machine.
- **Interoperability, not endorsement.** `.pkt` is an undocumented container and IOS syntax is a de facto interface; both are handled here purely for interoperability in teaching and research. Generated files may be rejected by a different Packet Tracer version or build.
- **No network abuse.** `pt_ping`, `pt_http_get` and `pt_ftp` operate only inside your own Packet Tracer simulation. Do not point them at real infrastructure you are not authorised to test.
- **Third-party code.** The vendored Twofish/EAX implementation has its own provenance and licensing caveat; see [NOTICE](NOTICE).

## License

The project code is MIT (see [LICENSE](LICENSE)). The Twofish/EAX implementation under `ptforge/ptcrypto/` comes from [strykey/pka-decipher](https://github.com/strykey/pka-decipher); the upstream project has no LICENSE and that code is **not** covered by MIT — replace it or obtain permission before commercial distribution, see [NOTICE](NOTICE).
