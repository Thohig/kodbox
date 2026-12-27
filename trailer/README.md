# Trailern: webben och Kodbox i samma torn

65 sekunder, 1920 × 1080. En vandrare spelar Ormtornet i webbläsaren och en i
Kodbox över ssh. De går i samma torn, möts i samma rum, och däremellan visar
filmen hur det fungerar.

```bash
node trailer/spela-in.mjs
node trailer/film.mjs
```

Filmen hamnar i `trailer/ut/kodbox-ormtornet.mp4`. `trailer/ut/` följer inte med i git.

- `spela-in.mjs` startar en tornväktare och ett tomt Kodbox på den egna datorn,
  och spelar in webbsidan, terminalen och det Kodbox och tornet skickar till
  varandra. Fröet och dragen är bestämda i förväg.
- `terminal/` ringer upp Kodbox och skriver ner skärmen varje gång den ändras.
- `sok.mjs` letar upp frön där två vandrare hinner mötas. Behövs när reglerna i
  Ormtornet har ändrats så att de inte längre möts.
- `scen.html` är filmens bild vid en viss tid, med texterna och diagrammet.
- `film.mjs` fotograferar scenen bild för bild, spelar in spelets ljud och
  låter Blender skriva filmen. `node trailer/film.mjs bilder 31 50` gör bara
  bilderna vid de sekunderna.

Det som behövs: Ormtornets repo bredvid Kodbox (eller `ORMTORNET=<mapp>`), med
Playwright installerat i `klient/` och bilderna av utsidan i
`trailer/utsidan/oppning/`, samt Blender.

Rundorna i teknikdelen är saktade. Kodbox drag är avlyssnat från inspelningen.
Webbsidans drag och de två lägena är hopsatta av inspelningens värden, och
lägena är kraftigt förkortade: på riktigt är de runt tvåtusen tecken.
