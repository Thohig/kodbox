// Gör trailern (trailer/README.md) av inspelningen från spela-in.mjs:
// scen.html ritas bild för bild, spelets eget ljud (web/audio.js) spelas in
// i en webbläsare, och Blender skriver filmen.
//
//   node trailer/film.mjs                hela filmen, trailer/ut/kodbox-ormtornet.mp4
//   node trailer/film.mjs bilder 3 12 …  bara bilderna vid de sekunderna, trailer/ut/prov/

import { execFile } from "node:child_process";
import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";
import { promisify } from "node:util";
import { fileURLToPath, pathToFileURL } from "node:url";

const har = path.dirname(fileURLToPath(import.meta.url)), ut = path.join(har, "ut");
const orm = process.env.ORMTORNET || path.join(har, "..", "..", "ormtornet");
const { chromium } = createRequire(path.join(orm, "klient", "x.js"))("playwright");
const LANGD = 65, FPS = 30, SIDOR = 5;
const BLENDER = "/Applications/Blender.app/Contents/MacOS/Blender";
const las = (f) => fs.readFileSync(path.join(ut, f), "utf8").trim().split("\n").map((r) => JSON.parse(r));

const handelser = las("handelser.jsonl"), linan = las("linan.jsonl"), terminal = las("terminal.jsonl");
const t0 = handelser.find((h) => h.vad === "menyn").ms;
const RUNDA = 5; // rundan som teknikdelen visar
const drag = handelser.find((h) => h.vad === "drag" && h.runda === RUNDA), efter = handelser.find((h) => h.vad === "runda" && h.runda === RUNDA + 1);
const act = linan.find((l) => l.riktning === "ut" && l.ms >= drag.ms - 50 && l.text.includes('"act"'));
const lage = linan.filter((l) => l.text.startsWith('{"t":"state"')).map((l) => JSON.parse(l.text)).find((s) => s.round === RUNDA + 1);
const jag = lage.players.find((p) => p.id === lage.you);
const kort = (o) => JSON.stringify(o).slice(0, -1) + ', …}';
const data = {
  t0, ute: pathToFileURL(path.join(orm, "trailer", "utsidan", "oppning")) + "/", webbmapp: pathToFileURL(path.join(ut, "webb")) + "/",
  webb: fs.readdirSync(path.join(ut, "webb")).map((f) => parseInt(f, 10)).sort((a, b) => a - b),
  terminal, termtid: terminal.map((r) => r.ms), runda: RUNDA,
  kodbox: jag.name, webbnamn: handelser.findLast((h) => h.vad === "webbnamn")?.namn || lage.players.find((p) => p.id !== lage.you).name,
  actK: act.text, actW: JSON.stringify({ t: "act", a: drag.webben }),
  lageK: kort({ t: "state", round: lage.round, x: jag.x, y: jag.y, hp: lage.hp, guld: jag.treasure }).replace(/"guld"/, '"treasure"'),
  lageW: kort({ t: "state", round: efter.runda, x: efter.x, y: efter.y, hp: efter.liv, treasure: efter.guld }),
};

async function sida(browser) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
  page.on("pageerror", (e) => console.log("skriptfel:", e.message));
  await page.goto(pathToFileURL(path.join(har, "scen.html")).href);
  await page.evaluate((d) => ladda(d), data);
  return page;
}
async function fota(browser, tider, fil) {
  const page = await sida(browser);
  for (const [i, t] of tider) {
    await page.evaluate((t) => rita(t), t);
    await page.screenshot({ path: fil(i, t), type: "jpeg", quality: 94 });
  }
  await page.close();
}

const browser = await chromium.launch({ args: ["--allow-file-access-from-files", "--autoplay-policy=no-user-gesture-required"] });
if (process.argv[2] === "bilder") {
  fs.mkdirSync(path.join(ut, "prov"), { recursive: true });
  await fota(browser, process.argv.slice(3).map((t, i) => [i, +t]), (i, t) => path.join(ut, "prov", `${String(t).padStart(5, "0")}.jpg`));
  await browser.close();
  process.exit(0);
}

const LJUD = [
  [0, "storm"], [1.0, "thunder", 1], [4.4, "thunder", 0.6], [6.0, "calm", 2.4], [8.8, "play", "val"], [11.0, "play", "val"], [12.4, "play", "ansluter"], [14.0, "play", "start"],
  [14.8, "play", "steg"], [17.9, "play", "monster"], [18.1, "play", "steg"], [21.0, "play", "hugg"], [21.8, "play", "monster_dor"], [22.2, "play", "skatt"],
  [24.0, "breath", 0], [30.0, "play", "val"], [32.9, "play", "tick"], [35.3, "play", "tick"], [36.4, "play", "runda"], [41.2, "play", "steg"],
  [46.4, "play", "steg"], [47.6, "play", "nyttrum"], [51.0, "play", "hugg"], [54.0, "play", "parera"], [56.0, "breath", 1],
  [57.8, "breath", -1], [57.8, "storm"], [58.6, "thunder", 1], [59.0, "play", "intro"], [62.5, "calm", 2.4],
];
async function spelaLjud(browser, fil) {
  const page = await browser.newPage();
  page.on("pageerror", (e) => console.log("skriptfel i ljudet:", e.message));
  // Samma sätt som i Ormtornets verktyg/klipp-trailer.mjs: allt som går
  // till högtalarna går också till en inspelare.
  const html = path.join(ut, "ljud.html");
  fs.writeFileSync(html, `<!DOCTYPE html><meta charset="utf-8"><script>
const Bas = window.AudioContext; window.__ljud = [[], []]; window.__spelar = false;
window.AudioContext = class extends Bas {
  constructor() { super({ sampleRate: 48000 }); const ut = super.destination; this.__ut = this.createGain(); this.__ut.connect(ut);
    const p = this.createScriptProcessor(4096, 2, 2);
    p.onaudioprocess = (e) => { if (window.__spelar) for (let c = 0; c < 2; c++) window.__ljud[c].push(new Float32Array(e.inputBuffer.getChannelData(c))); };
    this.__ut.connect(p); p.connect(ut); }
  get destination() { return this.__ut || super.destination; }
};</script><script src="${pathToFileURL(path.join(orm, "web", "audio.js"))}"></script>`);
  await page.goto(pathToFileURL(html).href);
  const wav = await page.evaluate(async ({ ljud, langd }) => {
    const vanta = (ms) => new Promise((r) => setTimeout(r, ms));
    Sound.start(); await vanta(300); window.__spelar = true;
    const t0 = performance.now();
    for (const [t, gor, med] of ljud) { await vanta(Math.max(0, t * 1000 - (performance.now() - t0))); Sound[gor](med); }
    await vanta(langd * 1000 - (performance.now() - t0) + 200); window.__spelar = false;
    const [v, h] = window.__ljud.map((d) => { const a = new Float32Array(d.reduce((s, x) => s + x.length, 0)); let o = 0; for (const x of d) { a.set(x, o); o += x.length; } return a; });
    const n = Math.min(v.length, langd * 48000), buf = new DataView(new ArrayBuffer(44 + n * 4));
    const skriv = (o, s) => [...s].forEach((c, i) => buf.setUint8(o + i, c.charCodeAt(0)));
    skriv(0, "RIFF"); buf.setUint32(4, 36 + n * 4, true); skriv(8, "WAVEfmt "); buf.setUint32(16, 16, true); buf.setUint16(20, 1, true); buf.setUint16(22, 2, true);
    buf.setUint32(24, 48000, true); buf.setUint32(28, 192000, true); buf.setUint16(32, 4, true); buf.setUint16(34, 16, true); skriv(36, "data"); buf.setUint32(40, n * 4, true);
    let topp = 0;
    for (let i = 0; i < n; i++) for (const [c, a] of [[0, v], [2, h]]) { topp = Math.max(topp, Math.abs(a[i])); buf.setInt16(44 + i * 4 + c, Math.max(-1, Math.min(1, a[i])) * 32767, true); }
    let bin = ""; const u = new Uint8Array(buf.buffer);
    for (let i = 0; i < u.length; i += 32768) bin += String.fromCharCode(...u.subarray(i, i + 32768));
    return { data: btoa(bin), topp, sek: n / 48000 };
  }, { ljud: LJUD, langd: LANGD });
  fs.writeFileSync(fil, Buffer.from(wav.data, "base64"));
  console.log(`ljudet: ${wav.sek.toFixed(1)} s, topp ${wav.topp.toFixed(2)}`);
}

const bilder = path.join(ut, "film"), ljud = path.join(ut, "ljud.wav"), film = path.join(ut, "kodbox-ormtornet.mp4");
fs.rmSync(bilder, { recursive: true, force: true });
fs.mkdirSync(bilder);
const alla = Array.from({ length: LANGD * FPS }, (_, i) => [i, i / FPS]), del = Math.ceil(alla.length / SIDOR);
const start = Date.now();
await Promise.all([
  process.argv[2] === "utanljud" ? null : chromium.launch({ args: ["--allow-file-access-from-files", "--autoplay-policy=no-user-gesture-required"] }).then(async (b) => { await spelaLjud(b, ljud); await b.close(); }),
  ...Array.from({ length: SIDOR }, (_, n) => fota(browser, alla.slice(n * del, (n + 1) * del), (i) => path.join(bilder, String(i + 1).padStart(5, "0") + ".jpg"))),
]);
await browser.close();
console.log(`${alla.length} bilder på ${Math.round((Date.now() - start) / 1000)} s`);
const plan = path.join(ut, "plan.json");
fs.writeFileSync(plan, JSON.stringify({ fps: FPS, bredd: 1920, hojd: 1080, langd: LANGD, svart: [], texter: [], ljud, ut: film,
  klipp: [{ mapp: bilder, filer: fs.readdirSync(bilder).sort(), start: 0, langd: LANGD }] }));
await promisify(execFile)(BLENDER, ["--background", "--factory-startup", "--python", path.join(orm, "verktyg", "klipp-trailer.py"), "--", plan], { maxBuffer: 1 << 28 });
console.log("klart:", film, Math.round(fs.statSync(film).size / 1e6), "MB");
