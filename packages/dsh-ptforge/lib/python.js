import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import os from "node:os";
import path from "node:path";

/** Absolute directory that holds the bundled `ptforge` Python package. */
export const ENGINE_DIR = fileURLToPath(new URL("../engine", import.meta.url));

const DEFAULT_TIMEOUTS = {
  models: 30_000,
  build: 90_000,
  inspect: 60_000,
  apply: 60_000,
  open: 90_000,
};

/** Commands that stay on the Python engine while the Go engine is being verified. */
const PYTHON_ONLY = new Set(["doctor"]);

const MISSING = Symbol("missing engine");

function pythonCandidates(config = {}) {
  const home = process.env.DSH_HOME ?? path.join(os.homedir(), ".dsh");
  const runtime = path.join(
    home,
    "dsh-runtimes",
    "dsh-primary-runtime",
    "dependencies",
    "python",
    "python.exe",
  );
  return [config.python, process.env.DSH_PTFORGE_PYTHON, process.env.DSH_PYTHON, runtime, "python", "py"].filter(
    (candidate) => typeof candidate === "string" && candidate.length > 0,
  );
}

/**
 * Locate the Go engine binary.
 *
 * Search order: explicit config, environment, a packaged `bin/` directory, the
 * engine directory itself, then the repository checkout used during migration.
 * Bare names are left for PATH resolution.
 */
export function goCandidates(config = {}) {
  const name = process.platform === "win32" ? "ptforge-go.exe" : "ptforge-go";
  const candidate = [
    config.goBinary,
    config.go,
    process.env.DSH_PTFORGE_GO,
    path.resolve(ENGINE_DIR, "..", "bin", name),
    path.join(ENGINE_DIR, name),
    path.resolve(ENGINE_DIR, "..", "..", "..", "goengine", name),
    "ptforge-go",
  ].filter((item) => typeof item === "string" && item.length > 0);
  return [...new Set(candidate)];
}

function envForEngine() {
  return {
    ...process.env,
    PYTHONPATH: ENGINE_DIR,
    PYTHONIOENCODING: "utf-8",
    PYTHONUTF8: "1",
  };
}

function runOnce(python, args, options) {
  return new Promise((resolve, reject) => {
    execFile(
      python,
      ["-m", options.module ?? "ptforge", ...(options.json === false ? [] : ["--json"]), ...args],
      {
        cwd: ENGINE_DIR,
        timeout: options.timeout ?? 60_000,
        maxBuffer: 32 * 1024 * 1024,
        windowsHide: true,
        env: envForEngine(),
      },
      (error, stdout, stderr) => {
        if (error && !(options.okCodes ?? [0]).includes(error.code)) {
          if (error.code === "ENOENT") {
            error.__missingInterpreter = true;
          } else {
            error.stderr = stderr;
            error.stdout = stdout;
          }
          reject(error);
          return;
        }
        resolve({ stdout, stderr });
      },
    );
  });
}

function runOnceGo(binary, args, options) {
  const argv =
    options.module === "ptforge.guitool"
      ? ["guitool", ...args]
      : [...(options.json === false ? [] : ["--json"]), ...args];
  return new Promise((resolve, reject) => {
    execFile(
      binary,
      argv,
      {
        cwd: ENGINE_DIR,
        timeout: options.timeout ?? 60_000,
        maxBuffer: 32 * 1024 * 1024,
        windowsHide: true,
        env: envForEngine(),
      },
      (error, stdout, stderr) => {
        if (error && !(options.okCodes ?? [0]).includes(error.code)) {
          if (error.code === "ENOENT") {
            error.__missingEngine = true;
          } else {
            error.stderr = stderr;
            error.stdout = stdout;
          }
          reject(error);
          return;
        }
        resolve({ stdout, stderr });
      },
    );
  });
}

function parsePayload(stdout) {
  const text = stdout.trim();
  if (text === "") return {};
  const start = text.indexOf("{");
  return JSON.parse(start >= 0 ? text.slice(start) : text);
}

function failure(label, args, error) {
  const detail = (error.stderr || "").trim().split("\n").slice(-6).join("\n");
  return new Error(`ptforge failed (${label} ${args.join(" ")}):\n${detail || error.message}`);
}

async function runPythonEngine(config, args, options, failures) {
  for (const python of pythonCandidates(config)) {
    if (python.includes(path.sep) && !existsSync(python)) {
      failures.push(`${python}: not found`);
      continue;
    }
    try {
      const { stdout } = await runOnce(python, args, options);
      return parsePayload(stdout);
    } catch (error) {
      if (error.__missingInterpreter) {
        failures.push(`${python}: not found`);
        continue;
      }
      throw failure(python, args, error);
    }
  }
  return MISSING;
}

async function runGoEngine(config, args, options, failures) {
  for (const binary of goCandidates(config)) {
    if (binary.includes(path.sep) && !existsSync(binary)) {
      continue;
    }
    try {
      const { stdout } = await runOnceGo(binary, args, options);
      return parsePayload(stdout);
    } catch (error) {
      if (error.__missingEngine) {
        continue;
      }
      throw failure(binary, args, error);
    }
  }
  return MISSING;
}

/** Which engine should answer this call. */
function engineOrder(config, args, options, module) {
  if (options.engine) return [options.engine];
  const command = module === "ptforge.guitool" ? "guitool" : args[0];
  const configured = config.engines?.[command];
  if (configured) return [configured];
  if (PYTHON_ONLY.has(command)) return ["python"];
  const forced = process.env.DSH_PTFORGE_ENGINE ?? config.engine;
  if (forced === "python" || forced === "go") return [forced];
  return ["go", "python"];
}

/** Run the bundled engine and return its parsed JSON payload. */
export async function runEngine(
  config,
  args,
  { timeout, module = "ptforge", json = true, okCodes = [0], engine } = {},
) {
  const options = { timeout, module, json, okCodes, engine };
  const failures = [];
  for (const selected of engineOrder(config ?? {}, args, options, module)) {
    if (selected === "go") {
      const result = await runGoEngine(config ?? {}, args, options, failures);
      if (result !== MISSING) return result;
      if (!options.engine && (process.env.DSH_PTFORGE_ENGINE ?? config?.engine) === "go") {
        throw new Error(
          `no Go engine found for the ptforge plugin. Set config.goBinary or DSH_PTFORGE_GO.\nTried: ${goCandidates(config).join(", ")}`,
        );
      }
      continue;
    }
    const result = await runPythonEngine(config ?? {}, args, options, failures);
    if (result !== MISSING) return result;
  }
  throw new Error(
    `no engine found for ptforge. Set config.goBinary/DSH_PTFORGE_GO for the Go engine or config.python/DSH_PTFORGE_PYTHON for the Python engine.\nTried: ${failures.join(", ")}`,
  );
}

export function timeoutFor(command) {
  return DEFAULT_TIMEOUTS[command] ?? 60_000;
}
