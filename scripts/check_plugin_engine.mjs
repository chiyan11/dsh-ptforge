#!/usr/bin/env node
// Smoke test: the DSH plugin runner reaches the Go engine and keeps the Python
// fallback for `doctor`. Run after scripts/build_engine.ps1 with
// DSH_PTFORGE_GO pointing at the binary (or let the candidate search find it).
import { runEngine, goCandidates } from "../packages/dsh-ptforge/lib/python.js";

const models = await runEngine({ engine: "go" }, ["models"], { timeout: 30_000 });
if (!Array.isArray(models.models) || models.models.length === 0) {
  throw new Error(`go engine returned no models (looked for ${goCandidates({}).join(", ")})`);
}

const doctor = await runEngine({}, ["doctor"], { okCodes: [0, 1] });
if (typeof doctor.environment?.ok !== "boolean") {
  throw new Error("doctor did not return the Python engine payload");
}

console.log(`plugin engine ok: ${models.models.length} models, doctor.ok=${doctor.environment.ok}`);
