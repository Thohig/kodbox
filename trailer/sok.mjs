// Letar upp ett frö där två vandrare hinner mötas (trailer/README.md).
// Två enkla klienter går rakt ut, så att slutet visar hela tornet, och
// sedan går samma torn om med kortaste vägen till varandra.
//
//   node trailer/sok.mjs <tornväktarens adress> <första fröet> <antal>

const [bas, forsta, antal] = [process.argv[2], +process.argv[3], +process.argv[4]];
const origin = new URL(bas).origin;
const DRAG = ["N", "E", "S", "W"], DX = [0, 1, 0, -1], DY = [-1, 0, 1, 0];
const vanta = (ms) => new Promise((r) => setTimeout(r, ms));

export function vag(rum, fran, till) {
  const nyckel = (x, y) => x + "," + y;
  const karta = new Map(rum.map((r) => [nyckel(r.x, r.y), r]));
  const ko = [[fran, []]], sedda = new Set([nyckel(fran.x, fran.y)]);
  while (ko.length) {
    const [p, steg] = ko.shift();
    if (p.x === till.x && p.y === till.y) return steg;
    const r = karta.get(nyckel(p.x, p.y));
    if (!r) continue;
    for (let d = 0; d < 4; d++) {
      const n = { x: p.x + DX[d], y: p.y + DY[d] };
      if (!r.d[d] || r.exit === d || sedda.has(nyckel(n.x, n.y)) || !karta.has(nyckel(n.x, n.y))) continue;
      sedda.add(nyckel(n.x, n.y));
      ko.push([n, [...steg, d]]);
    }
  }
  return null;
}

// narmast är första steget mot närmaste rum som ingen har sett.
function narmast(rum, fran, upptagna) {
  const ko = [[fran, null]], sedda = new Set([fran.x + "," + fran.y]);
  while (ko.length) {
    const [p, forst] = ko.shift();
    const r = rum.get(p.x + "," + p.y);
    if (!r) {
      if (upptagna.has(p.x + "," + p.y)) continue;
      upptagna.add(p.x + "," + p.y);
      return forst;
    }
    for (let d = 0; d < 4; d++) {
      const n = { x: p.x + DX[d], y: p.y + DY[d] }, namn = n.x + "," + n.y;
      if (!r.d[d] || r.exit === d || sedda.has(namn)) continue;
      sedda.add(namn);
      ko.push([n, forst ?? d]);
    }
  }
  return null;
}

async function klient(torn, namn) {
  const ws = new WebSocket(`${bas.replace("http", "ws")}/${torn.kod}/ws?nyckel=${torn.nyckel}`, { headers: { origin } });
  const k = { st: null, svar: "", logg: [], skicka: (m) => ws.send(JSON.stringify(m)), stang: () => ws.close() };
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (m.t === "state") k.st = m;
    if (m.t === "svar") k.svar = m.text;
    if (m.t === "runda") k.logg.push([m.round, ...(m.kort || []).map((c) => c.rubrik), ...(m.lines || []).map((l) => l.text)].join(" | "));
  };
  await new Promise((r, f) => { ws.onopen = r; ws.onerror = f; });
  k.skicka({ t: "join", name: "", sprak: "sv", sida: namn + "sidasidasidasida", marke: namn + torn.kod });
  return k;
}
async function tills(f, ms = 15000) {
  for (const t = Date.now(); Date.now() - t < ms; await vanta(5)) if (f()) return true;
  return false;
}
const jag = (k) => k.st.players.find((p) => p.id === k.st.you);

async function borja(fro) {
  const torn = await (await fetch(bas + "/nytt", { method: "POST", headers: { origin, "Content-Type": "application/json" }, body: '{"sprak":"sv"}' })).json();
  const a = await klient(torn, "a");
  await tills(() => a.st);
  const b = await klient(torn, "b");
  await tills(() => b.st);
  for (const k of [a, b]) { k.skicka({ t: "ai", m: 0 }); k.skicka({ t: "fro", m: fro }); }
  await vanta(60);
  for (const k of [a, b]) k.skicka({ t: "ready" });
  if (!await tills(() => a.st.phase === "spel" && b.st.phase === "spel")) throw new Error("började aldrig: " + JSON.stringify(a.st.lobby));
  return [a, b];
}
async function runda(ks, drag) {
  const n = ks[0].st.round;
  ks.forEach((k, i) => jag(k).status === "inne" && k.skicka({ t: "act", a: drag[i] }));
  await vanta(30);
  return tills(() => ks.every((k) => k.st.round > n || k.st.phase !== "spel"), 400);
}

async function prova(fro) {
  let ks = await borja(fro);
  const start = ks.map((k) => ({ x: jag(k).x, y: jag(k).y }));
  // Utforska tills de två kartorna hänger ihop.
  const rum = new Map(), storlek = ks[0].st.size;
  const lar = () => ks.forEach((k) => k.st.rooms.forEach((r) => r.k !== "" && rum.set(r.x + "," + r.y, r)));
  let steg = null;
  for (let i = 0; i < 90 && !steg; i++) {
    lar();
    steg = vag([...rum.values()], start[0], start[1]);
    if (steg || ks.every((k) => jag(k).status !== "inne")) break;
    const upptagna = new Set();
    await runda(ks, ks.map((k) => {
      if (k.st.strid) return "anfall";
      const n = narmast(rum, jag(k), upptagna);
      return n === null ? "vanta" : DRAG[n];
    }));
  }
  ks.forEach((k) => k.stang());
  if (!steg) return `${fro}: ingen väg (${rum.size} rum)`;
  const kanda = () => [...rum.values()];
  // Andra gången möts de på mitten.
  ks = await borja(fro);
  let rundor = 0, mott = false, krock = "";
  const dragen = [];
  for (; rundor < 30; rundor++) {
    const [p, q] = ks.map(jag);
    if (p.status !== "inne" || q.status !== "inne") { krock = "ute/död"; break; }
    if (p.x === q.x && p.y === q.y) { mott = true; break; }
    const v = vag(kanda(), p, q), w = vag(kanda(), q, p);
    if (!v || !w) { krock = "vägen bröts"; break; }
    const strid = ks.map((k) => !!k.st.strid);
    // När ett rum skiljer dem åt väntar den ena, så att de inte går om varandra.
    const d = [strid[0] ? "anfall" : DRAG[v[0]], strid[1] ? "anfall" : v.length === 1 && !strid[0] ? "vanta" : DRAG[w[0]]];
    dragen.push(d.join("+"));
    if (!await runda(ks, d)) { krock = "runda stod still: " + ks.map((k) => k.svar).join("/"); break; }
  }
  const rad = `${fro}: storlek ${storlek}, avstånd ${steg.length}, ${mott ? "MÖTS" : "nej " + krock} efter ${rundor}, liv ${ks.map((k) => k.st.hp)}, start ${JSON.stringify(start)}, drag ${dragen.join(" ")}`;
  const logg = ks.map((k, i) => `   ${"ab"[i]} ${k.logg.join(" / ")}`).join("\n");
  ks.forEach((k) => k.stang());
  return mott ? rad + "\n" + logg : rad;
}

if (process.argv[1].endsWith("sok.mjs")) {
  for (let i = forsta; i < forsta + antal; i++) console.log(await prova(i).catch((e) => `${i}: ${e.message}`));
  process.exit(0);
}
