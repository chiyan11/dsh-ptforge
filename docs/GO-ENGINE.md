# Go engine

The repository carries a second engine written in Go (`goengine/`). It exists so
the offline half of ptforge can run without a Python interpreter and so the
plugin has one implementation of the codec and the .pkt model instead of two
divergent ones. The Python engine stays in place and remains the reference for
`doctor` until the cross-engine period ends.

## Build

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build_engine.ps1
```

or directly:

```bash
cd goengine
go test ./...
go build -o ptforge-go .
```

`scripts/build_engine.ps1` also copies the binary to
`packages/dsh-ptforge/bin/ptforge-go.exe`, which is where the published plugin
looks for it first.

## How the plugin picks an engine

`packages/dsh-ptforge/lib/python.js` resolves candidates in this order:

1. `config.goBinary` / `config.go`
2. `DSH_PTFORGE_GO`
3. `packages/dsh-ptforge/bin/ptforge-go[.exe]`
4. `packages/dsh-ptforge/engine/ptforge-go[.exe]`
5. `goengine/ptforge-go[.exe]` (repository checkout)
6. `ptforge-go` on `PATH`

Default routing is `auto`: use Go when a candidate exists, otherwise the
Python engine. `doctor` is pinned to Python during the migration; every other
tool already routes to Go. Overrides:

| Setting | Effect |
| --- | --- |
| `DSH_PTFORGE_ENGINE=python` | force the bundled Python engine |
| `DSH_PTFORGE_ENGINE=go` | require the Go engine (fails if absent) |
| `config.engine` | same, per plugin instance |
| `config.engines = { doctor: "python" }` | per-command override |

The Go engine is invoked as `ptforge-go [--json] <command> ...`; guitool actions
are reached through `ptforge-go guitool <action> ...`, which mirrors
`python -m ptforge.guitool`.

## Parity rules

* Containers written by either engine decode in the other; `tests/test_go_engine.py`
  checks both directions on every sample in `tests/golden/data`.
* `tests/golden/capture.py` records 27 CLI contracts (argv, exit code, stdout)
  from the Python engine; `goengine/internal/cli` replays them against the Go
  binary, JSON-aware and path-normalised.
* `tests/golden/capture_ports.py` + `goengine/internal/catalog` pin interface
  naming, including the historical `port_names` index mapping.
* Asset bytes are compared by `goengine/assets`: the embedded skeleton and
  templates must equal `ptforge/assets` byte for byte.

**Known deviation:** Go's `compress/flate` writes a different but valid DEFLATE
stream than zlib, so re-encoding an existing .pkt changes its byte size even
though the XML payload and the decoded result are identical. `tools/probe_pkt.py`
compares `rebuilt == data` for real Packet Tracer saves; the Go engine cannot
satisfy that byte-equality and does not claim to. Its containers are verified
through the Python decoder and the CLI contract suite; opening one in a real
Packet Tracer was not possible in the development environment and remains
unverified.

## Platform notes

* GUI/runtime commands (`guitool`, `open`) build only on Windows. The offline
  commands build and run on Linux, which is what the container and CI use.
* The Go process deliberately does **not** declare DPI awareness, matching
  Python's `gui.py`. Declaring it would change screenshot pixel dimensions and
  the meaning of every stored click coordinate. Re-test clicking at 100% and
  150% before adding a manifest.
* Console input still goes through the clipboard (PT ignores synthetic
  keystrokes); text is UTF-16 on the clipboard and UTF-8 on stdout.
