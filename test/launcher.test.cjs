// Tests for the kvista.cjs launcher. Run: node --test test/launcher.test.cjs
"use strict";

const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const http = require("node:http");
const net = require("node:net");
const {
  parseUiArgs, parseStopArgs, parseBuildArgs, needsBuild, needsNpmCi, npmCommand, appHome, replaceBinary, cleanBinaries,
  readLock, identify, serveLoop, stopCommand, DEFAULT_PORT, RESTART_CODE,
} = require("../kvista.cjs");

test("ui defaults", () => {
  assert.deepStrictEqual(parseUiArgs([]), {
    port: DEFAULT_PORT, portSet: false, browser: true, verbose: false, background: false, detached: false, passthrough: [],
  });
  assert.strictEqual(parseUiArgs(["--verbose"]).verbose, true);
  assert.deepStrictEqual(parseUiArgs(["--help"]), { help: true });
  assert.deepStrictEqual(parseUiArgs(["--no-browser", "-h"]), { help: true });
});

test("ui options", () => {
  const o = parseUiArgs(["--port", "9200", "--no-browser", "--demo", "--context", "dev-eks", "--kubeconfig=/tmp/k"]);
  assert.strictEqual(o.port, 9200);
  assert.strictEqual(o.browser, false);
  assert.deepStrictEqual(o.passthrough, ["--demo", "--context", "dev-eks", "--kubeconfig=/tmp/k"]);
  assert.strictEqual(parseUiArgs(["--port=9300"]).port, 9300);
  assert.deepStrictEqual(parseUiArgs(["--kubeconfig-dir", "C:\\Users\\me\\.wayfinder\\kubeconfigs"]).passthrough,
    ["--kubeconfig-dir", "C:\\Users\\me\\.wayfinder\\kubeconfigs"]);
  assert.deepStrictEqual(parseUiArgs(["--kubeconfig-dir=/srv/kube"]).passthrough, ["--kubeconfig-dir=/srv/kube"]);
  assert.match(parseUiArgs(["--kubeconfig-dir"]).error, /needs a value/);
});

test("ui rejects bad input", () => {
  assert.match(parseUiArgs(["--port", "70000"]).error, /between 1 and 65535/);
  assert.match(parseUiArgs(["--bogus"]).error, /unknown option/);
  assert.match(parseUiArgs(["--context"]).error, /needs a value/);
});

test("needsBuild compares binary age with sources", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "kvista-"));
  fs.mkdirSync(path.join(root, "internal"));
  const src = path.join(root, "internal", "a.go");
  const bin = path.join(root, "kvista");
  fs.writeFileSync(src, "package a");
  assert.strictEqual(needsBuild(root, bin), true, "missing binary");

  fs.writeFileSync(bin, "");
  const old = new Date(Date.now() - 60_000);
  fs.utimesSync(src, old, old);
  assert.strictEqual(needsBuild(root, bin), false, "binary newer than sources");

  const future = new Date(Date.now() + 60_000);
  fs.utimesSync(src, future, future);
  assert.strictEqual(needsBuild(root, bin), true, "source changed");
  fs.rmSync(root, { recursive: true, force: true });
});

test("npm runs through node without a shell", () => {
  const winNode = path.join("C:", "Program Files", "nodejs", "node.exe");
  const winCli = path.join(path.dirname(winNode), "node_modules", "npm", "bin", "npm-cli.js");
  const n = npmCommand(winNode, {}, (p) => p === winCli);
  assert.deepStrictEqual(n, { file: winNode, pre: [winCli] });

  const viaEnv = npmCommand("/usr/bin/node", { npm_execpath: "/x/npm-cli.js" }, () => true);
  assert.deepStrictEqual(viaEnv, { file: "/usr/bin/node", pre: ["/x/npm-cli.js"] });
});

test("ui --background and stop options", () => {
  assert.strictEqual(parseUiArgs(["--background"]).background, true);
  assert.strictEqual(parseUiArgs(["-b", "--demo"]).background, true);
  assert.strictEqual(parseUiArgs(["--port", "9200"]).portSet, true);
  assert.deepStrictEqual(parseStopArgs([]), { port: 0 });
  assert.deepStrictEqual(parseStopArgs(["--port", "9200"]), { port: 9200 });
  assert.match(parseStopArgs(["--port", "0"]).error, /between/);
  assert.match(parseStopArgs(["--now"]).error, /unknown option/);
  assert.deepStrictEqual(parseBuildArgs(["--force", "--out", "bin/x"]), { force: true, out: "bin/x" });
  assert.match(parseBuildArgs(["--out"]).error, /needs a file/);
});

test("appHome follows internal/apphome", () => {
  const home = path.join("h");
  assert.strictEqual(appHome({ KVISTA_HOME: "/k" }, home, () => false), "/k");
  assert.strictEqual(appHome({ KURIX_HOME: "/old" }, home, () => false), "/old");
  assert.strictEqual(appHome({}, home, () => false), path.join(home, ".kvista"));
  assert.strictEqual(appHome({}, home, (p) => p === path.join(home, ".clustersight")), path.join(home, ".clustersight"));
  assert.strictEqual(appHome({}, home, (p) => p === path.join(home, ".kvista") || p === path.join(home, ".kurix")), path.join(home, ".kvista"));
});

test("replaceBinary swaps in the new build and cleans up", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "kvista-bin-"));
  const bin = path.join(dir, "kvista");
  const next = path.join(dir, "kvista-next");
  const old = path.join(dir, "kvista-old");
  fs.writeFileSync(bin, "v1");
  fs.writeFileSync(next, "v2");
  replaceBinary(next, bin, old);
  assert.strictEqual(fs.readFileSync(bin, "utf8"), "v2");
  assert.ok(!fs.existsSync(next) && !fs.existsSync(old));
  // No binary yet: the new one just moves in.
  fs.rmSync(bin);
  fs.writeFileSync(next, "v3");
  replaceBinary(next, bin, old);
  assert.strictEqual(fs.readFileSync(bin, "utf8"), "v3");
  // A missing new build leaves the old one in place.
  assert.throws(() => replaceBinary(next, bin, old));
  assert.strictEqual(fs.readFileSync(bin, "utf8"), "v3");
  fs.writeFileSync(path.join(dir, "kvista-old.123"), "");
  fs.writeFileSync(path.join(dir, "kvista-next"), "");
  cleanBinaries(dir);
  assert.deepStrictEqual(fs.readdirSync(dir).sort(), ["kvista"]);
  fs.rmSync(dir, { recursive: true, force: true });
});

test("needsNpmCi after package-lock.json changes", () => {
  const web = fs.mkdtempSync(path.join(os.tmpdir(), "kvista-web-"));
  fs.writeFileSync(path.join(web, "package-lock.json"), "{}");
  assert.strictEqual(needsNpmCi(web), true, "no node_modules");
  fs.mkdirSync(path.join(web, "node_modules"));
  fs.writeFileSync(path.join(web, "node_modules", ".package-lock.json"), "{}");
  const old = new Date(Date.now() - 60_000);
  fs.utimesSync(path.join(web, "package-lock.json"), old, old);
  assert.strictEqual(needsNpmCi(web), false);
  const later = new Date(Date.now() + 60_000);
  fs.utimesSync(path.join(web, "package-lock.json"), later, later);
  assert.strictEqual(needsNpmCi(web), true, "lock changed by an update");
  fs.rmSync(web, { recursive: true, force: true });
});

// A stand-in for bin/kvista: serves /healthz and /api/v1/app, exits 0 on
// Quit and RESTART_CODE on Update. Its version is the text of the "binary"
// file it is given, so a swapped file shows as a new version.
const FAKE_ENGINE = `
const http = require("node:http");
const fs = require("node:fs");
const [binary] = process.argv.slice(2);
const addr = process.argv[process.argv.indexOf("--addr") + 1];
const port = Number(addr.split(":")[1]);
const version = fs.readFileSync(binary, "utf8");
const instance = String(Math.random());
const srv = http.createServer((req, res) => {
  const json = (code, v) => { res.writeHead(code, { "Content-Type": "application/json" }); res.end(JSON.stringify(v)); };
  if (req.url === "/healthz") return res.end("ok");
  if (req.method === "GET" && req.url === "/api/v1/app") {
    return json(200, { app: "kvista", pid: process.pid, supervisor: Number(process.env.KVISTA_SUPERVISOR_PID), instance, version,
      root: process.env.KVISTA_LAUNCHER_ROOT });
  }
  if (req.method === "POST" && req.headers["x-kvista-request"] !== "1") return json(403, { error: "no" });
  let body = "";
  req.on("data", (c) => { body += c; });
  req.on("end", () => {
    // Like the engine: Quit and Update need { confirm: true }.
    let confirm = false;
    try { confirm = JSON.parse(body).confirm === true; } catch { /* not JSON */ }
    if (req.method === "POST" && !confirm) return json(400, { error: "confirm first", needsConfirm: true });
    if (req.method === "POST" && req.url === "/api/v1/app/quit") { json(200, { ok: true }); return setTimeout(() => process.exit(0), 50); }
    if (req.method === "POST" && req.url === "/api/v1/app/update/apply") { json(202, {}); return setTimeout(() => process.exit(${RESTART_CODE}), 50); }
    json(404, {});
  });
});
srv.listen(port, "127.0.0.1");
`;

function freePort() {
  return new Promise((resolve) => {
    const s = net.createServer();
    s.listen(0, "127.0.0.1", () => { const { port } = s.address(); s.close(() => resolve(port)); });
  });
}

function post(port, p, body = "{\"confirm\":true}") {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: "127.0.0.1", port, method: "POST", path: p, headers: { "X-KVista-Request": "1", "Content-Type": "application/json" } },
      (res) => { res.resume(); res.on("end", () => resolve(res.statusCode)); });
    req.on("error", reject);
    req.end(body);
  });
}

async function waitFor(fn, ms = 10000) {
  for (const end = Date.now() + ms; Date.now() < end;) {
    const v = await fn();
    if (v) return v;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("timed out");
}

test("the launcher restarts the engine after Update, and stop ends it", { timeout: 60000 }, async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "kvista-run-"));
  const home = path.join(dir, "home");
  const script = path.join(dir, "fake-engine.cjs");
  const binary = path.join(dir, "kvista");
  const next = path.join(dir, "kvista-next");
  fs.writeFileSync(script, FAKE_ENGINE);
  fs.writeFileSync(binary, "v1");
  const port = await freePort();
  const out = [];
  const opts = { ...parseUiArgs(["--port", String(port), "--no-browser"]) };
  const deps = { home, binary, next, engine: { file: process.execPath, pre: [script, binary] }, openBrowser: () => assert.fail("no browser") };
  const loop = serveLoop(opts, (s) => out.push(s), (s) => out.push(s), deps);

  const first = await waitFor(() => identify(port).then((id) => id && id.app === "kvista" && id));
  assert.strictEqual(first.version, "v1");
  assert.strictEqual(first.supervisor, process.pid);
  assert.strictEqual(first.root, path.resolve(__dirname, ".."));
  assert.deepStrictEqual(readLock(home).port, port);

  // Update: the engine has built kvista-next and exits with RESTART_CODE.
  fs.writeFileSync(next, "v2");
  assert.strictEqual(await post(port, "/api/v1/app/update/apply", "{}"), 400); // not confirmed
  assert.strictEqual(await post(port, "/api/v1/app/update/apply"), 202);
  const second = await waitFor(() => identify(port).then((id) => id && id.app === "kvista" && id.instance !== first.instance && id));
  assert.strictEqual(second.version, "v2");
  assert.strictEqual(fs.readFileSync(binary, "utf8"), "v2");
  assert.ok(!fs.existsSync(next));

  // stop asks it to quit; the launcher then ends with code 0 and drops its lock.
  const said = [];
  assert.strictEqual(await stopCommand([], (s) => said.push(s), (s) => said.push(s), { home }), 0);
  assert.match(said.join(""), new RegExp(`Stopped K-Vista on port ${port}`));
  assert.strictEqual(await loop, 0);
  assert.strictEqual(readLock(home), null);
  assert.match(out.join(""), /Restarting K-Vista with the update/);

  // Nothing running: stop says so.
  said.length = 0;
  assert.strictEqual(await stopCommand(["--port", String(port)], (s) => said.push(s), (s) => said.push(s), { home }), 0);
  assert.match(said.join(""), /not running/);
  fs.rmSync(dir, { recursive: true, force: true });
});

test("Quit in the UI ends the launcher", { timeout: 30000 }, async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "kvista-quit-"));
  const script = path.join(dir, "fake-engine.cjs");
  const binary = path.join(dir, "kvista");
  fs.writeFileSync(script, FAKE_ENGINE);
  fs.writeFileSync(binary, "v1");
  const port = await freePort();
  const out = [];
  const loop = serveLoop(parseUiArgs(["--port", String(port), "--no-browser"]), (s) => out.push(s), (s) => out.push(s),
    { home: path.join(dir, "home"), binary, engine: { file: process.execPath, pre: [script, binary] } });
  await waitFor(() => identify(port).then((id) => id && id.app === "kvista"));
  assert.strictEqual(await post(port, "/api/v1/app/quit"), 200);
  assert.strictEqual(await loop, 0);
  assert.match(out.join(""), /K-Vista stopped/);
  fs.rmSync(dir, { recursive: true, force: true });
});
