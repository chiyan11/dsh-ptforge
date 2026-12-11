#!/usr/bin/env node
// End-to-end smoke for all 18 DSH tools through the plugin's own registration.
// Offline tools must complete; runtime tools must reach the engine and fail with
// the expected "no Packet Tracer window" error instead of a wiring error.
import assert from "node:assert/strict";
import { cpSync, existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { apply } from "../packages/dsh-ptforge/index.js";

const ROOT = fileURLToPath(new URL("..", import.meta.url));
const DATA = path.join(ROOT, "tests", "golden", "data");
const tmp = mkdtempSync(path.join(os.tmpdir(), "ptforge-tools-"));
const tools = new Map();
const ENGINE = process.env.PTFORGE_TEST_ENGINE ?? "go";
// Runtime tools need a real Packet Tracer window. CI runs this script on Linux,
// where the Python engine cannot import its Win32 modules, so it exercises the
// offline half there and the Windows release check covers the rest.
const RUNTIME = process.env.PTFORGE_TEST_RUNTIME !== "0";

apply(
  { tools: { register: (definition) => tools.set(definition.name, definition) } },
  { engine: ENGINE },
);

const copy = (name, as = name) => {
  const target = path.join(tmp, as);
  cpSync(path.join(DATA, name), target);
  return target;
};

async function fails(promise, pattern) {
  try {
    await promise;
  } catch (error) {
    assert.match(error.message, pattern);
    return;
  }
  throw new Error(`expected failure matching ${pattern}`);
}

try {
  assert.equal(tools.size, 18, `registered ${tools.size} tools`);

  const models = await tools.get("pt_models").execute({ query: "2960" });
  assert.ok(models.total >= 1);

  const built = path.join(tmp, "built.pkt");
  const build = await tools.get("pt_build").execute({
    spec_path: path.join(ROOT, "examples", "lab.json"),
    out: built,
  });
  assert.ok(existsSync(build.path ?? built));

  const lab = copy("lab.pkt", "lab.pkt");
  const inspect = await tools.get("pt_inspect").execute({ file: lab });
  assert.equal(inspect.devices.length, 4);

  const applied = copy("lab.pkt", "applied.pkt");
  const applyResult = await tools.get("pt_apply").execute({
    file: applied,
    device: "R1",
    lines: ["hostname EDGE"],
  });
  assert.ok(applyResult.config_lines >= 1);

  if (RUNTIME) {
    await fails(tools.get("pt_open").execute({ file: path.join(tmp, "missing.pkt") }), /missing\.pkt/);

    const focus = await tools.get("pt_gui").execute({ action: "focus", title: "NoSuchWindowXYZ" });
    assert.equal(focus.found, false);

    for (const name of ["pt_exec", "pt_assert", "pt_ping", "pt_http_get", "pt_ftp"]) {
    const args = {
      pt_exec: { device: "NoSuchDevice", commands: ["show version"] },
      pt_assert: { device: "NoSuchDevice", checks: [{ command: "show version", contains: "x" }] },
      pt_ping: { device: "NoSuchDevice", target: "1.1.1.1" },
      pt_http_get: { device: "NoSuchDevice", url: "http://192.0.2.1" },
      pt_ftp: { device: "NoSuchDevice", server: "192.0.2.1" },
    }[name];
      await fails(tools.get(name).execute(args), /no Packet Tracer window titled/);
    }
  }

  const web = copy("web.pkt", "web.pkt");
  const pages = await tools.get("pt_server_page").execute({ file: web, action: "list" });
  assert.ok(pages.pages.includes("index.html"));
  const setPage = await tools.get("pt_server_page").execute({
    file: web,
    action: "set",
    name: "index.html",
    html: "你好世界",
  });
  assert.equal(setPage.bytes, 4);
  const gotPage = await tools.get("pt_server_page").execute({ file: web, action: "get", name: "index.html" });
  assert.equal(gotPage.html, "你好世界");

  const noted = copy("lab.pkt", "noted.pkt");
  const note = await tools.get("pt_note").execute({ file: noted, action: "add", text: "tool smoke", x: 100, y: 100 });
  assert.equal(note.text, "tool smoke");
  const renamed = await tools.get("pt_note").execute({ file: noted, action: "set", index: 0, text: "tool smoke 2" });
  assert.equal(renamed.text, "tool smoke 2");
  const removed = await tools.get("pt_note").execute({ file: noted, action: "remove", index: 0 });
  assert.equal(removed.text, "tool smoke 2");
  const empty = await tools.get("pt_note").execute({ file: noted, action: "list" });
  assert.deepEqual(empty.notes, []);

  const state = await tools.get("pt_state").execute({ file: lab, device: "R1" });
  assert.equal(state.name, "R1");
  assert.ok(state.interfaces.length > 0);

  const expect = JSON.parse(readFileSync(path.join(ROOT, "tests", "golden", "expect_office.json"), "utf8")).expect;
  const check = await tools.get("pt_check").execute({ file: copy("office.pkt", "office.pkt"), expect });
  assert.equal(check.ok, true);

  const ops = JSON.parse(readFileSync(path.join(ROOT, "tests", "golden", "patch_ops.json"), "utf8")).ops;
  const patched = await tools.get("pt_patch").execute({ file: copy("office.pkt", "patched.pkt"), ops });
  assert.equal(patched.ops.length, ops.length);

  const doctor = await tools.get("pt_doctor").execute({ file: lab });
  assert.equal(doctor.ok, true);

  const report = await tools.get("pt_report").execute({ file: lab, out_dir: path.join(tmp, "report") });
  assert.ok(existsSync(path.join(report.dir ?? report.path ?? path.join(tmp, "report"), "report.md")));

  console.log(
    `plugin tools ok (${ENGINE} engine): ${tools.size} registered, ${RUNTIME ? 18 : 11} exercised`,
  );
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
