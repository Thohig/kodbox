// Spelar in trailerns bilder (trailer/README.md): Ormtornets webbsida i en
// webbläsare och Kodbox i en ssh-session, i samma torn på den egna datorn.
// Dragen är bestämda i förväg och gäller fröet; sok.mjs letar upp dem.
//
//   node trailer/spela-in.mjs
//
// trailer/ut/webb/<ms>.jpg    webbsidans bilder
// trailer/ut/terminal.jsonl   terminalens skärmar
// trailer/ut/handelser.jsonl  vad som hände när
// trailer/ut/linan.jsonl      det Kodbox och tornet skickade till varandra

import { spawn, execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const har = path.dirname(fileURLToPath(import.meta.url)), kodbox = path.dirname(har);
const orm = process.env.ORMTORNET || path.join(kodbox, "..", "ormtornet");
const ut = path.join(har, "ut");
const FRO = 79, DRAG = "N+E N+S N+anfall E+E E+S N+S N+vanta".split(" ").map((d) => d.split("+"));
// Sedan de har mötts: Kodbox-vandraren slår, och webbvandraren slår tillbaka.
DRAG.push(["vanta", "anfall"], ["anfall", "vanta"], ["vanta", "vanta"]);
const TANGENT = { N: "\x1b[A", S: "\x1b[B", E: "\x1b[C", W: "\x1b[D", anfall: "a", vanta: " " };
const PIL = { N: "ArrowUp", S: "ArrowDown", E: "ArrowRight", W: "ArrowLeft", anfall: "a", vanta: "Space" };
const { chromium } = createRequire(path.join(orm, "klient", "x.js"))("playwright");
const vanta = (ms) => new Promise((r) => setTimeout(r, ms));

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "kodbox-trailer-"));
const barn = [];
process.on("exit", () => { barn.forEach((b) => b.kill()); fs.rmSync(tmp, { recursive: true, force: true }); });
for (const s of ["SIGINT", "SIGTERM"]) process.on(s, () => process.exit(1));
const starta = (bin, args, cwd) => { const b = spawn(bin, args, { cwd, stdio: ["pipe", "pipe", "pipe"] }); barn.push(b); b.logg = ""; b.stderr.on("data", (d) => (b.logg += d)); return b; };

for (const f of ["webb", "terminal.jsonl", "handelser.jsonl", "linan.jsonl", "start.json"]) fs.rmSync(path.join(ut, f), { recursive: true, force: true });
fs.mkdirSync(path.join(ut, "webb"), { recursive: true });
const skriv = (f, o) => fs.appendFileSync(path.join(ut, f), JSON.stringify(o) + "\n");

console.log("bygger …");
execFileSync("go", ["build", "-o", path.join(tmp, "tornet"), "."], { cwd: orm, stdio: "inherit" });
execFileSync("go", ["build", "-o", path.join(tmp, "kodbox"), "./cmd/kodbox"], { cwd: kodbox, stdio: "inherit" });
execFileSync("go", ["build", "-o", path.join(tmp, "terminal"), "./trailer/terminal"], { cwd: kodbox, stdio: "inherit" });

const P = 8300 + Math.floor(Math.random() * 100), bas = `http://127.0.0.1:${P}`;
starta(path.join(tmp, "tornet"), ["-addr", `127.0.0.1:${P}`, "-torn-flaggor", `-min 1 -turtid 25s -sol 40 -fro ${FRO}`], orm);

// En mellanhand mellan Kodbox och tornet, som skriver ner det som skickas.
const avlyssna = (riktning) => {
  let buf = Buffer.alloc(0), huvud = true;
  return (d) => {
    buf = Buffer.concat([buf, d]);
    if (huvud) {
      const i = buf.indexOf("\r\n\r\n");
      if (i < 0) return;
      if (!/upgrade: websocket/i.test(buf.subarray(0, i).toString())) { buf = Buffer.alloc(0); return; }
      huvud = false;
      buf = buf.subarray(i + 4);
    }
    for (;;) {
      if (buf.length < 2) return;
      let n = buf[1] & 127, o = 2;
      const mask = buf[1] & 128;
      if (n === 126) { if (buf.length < 4) return; n = buf.readUInt16BE(2); o = 4; }
      else if (n === 127) { if (buf.length < 10) return; n = Number(buf.readBigUInt64BE(2)); o = 10; }
      if (buf.length < o + (mask ? 4 : 0) + n) return;
      const nyckel = mask ? buf.subarray(o, o + 4) : null;
      if (mask) o += 4;
      const text = Buffer.from(buf.subarray(o, o + n));
      if (nyckel) for (let i = 0; i < n; i++) text[i] ^= nyckel[i & 3];
      if ((buf[0] & 15) === 1) skriv("linan.jsonl", { ms: Date.now(), riktning, text: text.toString() });
      buf = buf.subarray(o + n);
    }
  };
};
const mellan = net.createServer((a) => {
  const b = net.connect(P, "127.0.0.1");
  a.on("data", avlyssna("ut")); b.on("data", avlyssna("in"));
  a.pipe(b); b.pipe(a);
  a.on("error", () => b.destroy()); b.on("error", () => a.destroy());
});
await new Promise((r) => mellan.listen(0, "127.0.0.1", r));

// Ett tomt Kodbox med ett konto, i en tillfällig mapp.
const K = P + 1000, konf = path.join(tmp, "kodbox.toml");
fs.writeFileSync(konf, `listen = "127.0.0.1:${K}"\ndata_dir = "${tmp}/data"\n[ormtornet]\nserver = "http://127.0.0.1:${mellan.address().port}/ormtornet"\norigin = "${bas}"\n`);
execFileSync("ssh-keygen", ["-q", "-t", "ed25519", "-N", "", "-C", "trailer", "-f", path.join(tmp, "nyckel")]);
execFileSync(path.join(tmp, "kodbox"), ["-config", konf, "sysop", "Vera", path.join(tmp, "nyckel.pub")], { cwd: tmp });
const kb = starta(path.join(tmp, "kodbox"), ["-config", konf, "serve"], tmp);
for (let i = 0; ; i++) {
  if (await fetch(bas + "/").then(() => true, () => false)) break;
  if (i > 100) throw new Error("tornet startade inte: " + barn[0].logg);
  await vanta(100);
}
await vanta(500);

// Webbläsaren.
const browser = await chromium.launch({ args: ["--use-angle=metal", "--enable-gpu", "--ignore-gpu-blocklist"] });
const ctx = await browser.newContext({ viewport: { width: 1200, height: 950 }, deviceScaleFactor: 1.25 });
const page = await ctx.newPage();
page.on("pageerror", (e) => console.log("skriptfel:", e.message));
await page.addInitScript(() => { try { localStorage.setItem("ormtornet-sprak", "sv"); localStorage.setItem("ormtornet-styrning", "1"); } catch {} });
await page.goto(bas + "/?trailer");
await page.waitForFunction(() => !document.getElementById("enter").classList.contains("waiting"), null, { timeout: 20000 }).catch(() => page.mouse.click(600, 475));
await page.keyboard.press("Enter");
await page.locator("#salenNytt:not([disabled])").waitFor({ timeout: 20000 });

// Terminalen.
const term = starta(path.join(tmp, "terminal"), [`127.0.0.1:${K}`, path.join(tmp, "nyckel")], tmp);
let skarm = "", rest = "";
term.stdout.setEncoding("utf8").on("data", (d) => {
  rest += d;
  for (let i; (i = rest.indexOf("\n")) >= 0; rest = rest.slice(i + 1)) {
    const rad = rest.slice(0, i);
    fs.appendFileSync(path.join(ut, "terminal.jsonl"), rad + "\n");
    skarm = JSON.parse(rad).rader.map((r) => r.map((b) => b[0]).join("").trimEnd()).join("\n");
  }
});
const tryck = (k) => { skriv("handelser.jsonl", { ms: Date.now(), vad: "tangent", tangent: k }); term.stdin.write(JSON.stringify(k) + "\n"); };
const ser = async (text, ms = 10000) => {
  for (const t = Date.now(); Date.now() - t < ms; await vanta(20)) if (skarm.includes(text)) return;
  throw new Error(`terminalen visade aldrig "${text}":\n${skarm}\n${kb.logg}\n${term.logg}`);
};
const hande = (vad, mer = {}) => { skriv("handelser.jsonl", { ms: Date.now(), vad, ...mer }); console.log(vad, JSON.stringify(mer)); };

const cdp = await ctx.newCDPSession(page);
let senast = 0;
cdp.on("Page.screencastFrame", (f) => {
  cdp.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {});
  const ms = Math.round(f.metadata.timestamp * 1000);
  if (ms - senast < 31) return;
  senast = ms;
  fs.writeFileSync(path.join(ut, "webb", ms + ".jpg"), Buffer.from(f.data, "base64"));
});
await cdp.send("Page.startScreencast", { format: "jpeg", quality: 92, maxWidth: 1500, maxHeight: 1188, everyNthFrame: 1 });

await ser("[O] Ormtornet");
hande("menyn");
await vanta(1500);
await page.click("#salenNytt");
await page.waitForFunction(() => typeof joined !== "undefined" && joined && state && state.phase === "lobby", null, { timeout: 20000 });
await page.evaluate(() => send({ t: "ai", m: 0 }));
hande("webben i lobbyn");
await vanta(1200);
tryck("o");
await ser("› Torn");
hande("salen i terminalen");
await vanta(1800);
tryck("\r");
await ser("(du)");
hande("bada i lobbyn");
await vanta(2500);
tryck(" "); // önskar den klass som är markerad
await vanta(1200);
await page.keyboard.press("Enter");
await vanta(1000);
tryck("\r");
await page.waitForFunction(() => state.phase === "spel", null, { timeout: 60000 });
await page.evaluate(() => { Trailer.folj(2, 900); });
hande("vandringen");
await ser("lägg undan kortet");
await vanta(2500);
tryck("\r");
await vanta(1000);
const lage = () => page.evaluate(() => {
  const me = state.players.find((p) => p.id === state.you);
  return { runda: state.round, x: me.x, y: me.y, liv: state.hp, guld: me.treasure, moter: state.players.filter((p) => p.id !== state.you && !p.hidden && p.x === me.x && p.y === me.y).map((p) => p.name) };
});
for (const [w, k] of DRAG) {
  const fore = await lage();
  if (skarm.includes("lägg undan kortet")) { tryck("\r"); await vanta(700); }
  hande("drag", { webben: w, kodbox: k, runda: fore.runda });
  tryck(TANGENT[k]);
  await vanta(450);
  await page.keyboard.press(PIL[w]);
  await page.waitForFunction((n) => state.round > n, fore.runda, { timeout: 15000 });
  hande("runda", await lage());
  await vanta(2600);
}
await vanta(1500);
hande("klart");
await cdp.send("Page.stopScreencast");
await browser.close();
term.stdin.end();
console.log(skarm);
process.exit(0);
