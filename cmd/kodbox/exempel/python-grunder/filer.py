"""Läsa och skriva filer, och JSON."""

import json
import tempfile
from pathlib import Path


def visa():
    # with städar efter sig: här tas mappen bort när blocket är slut.
    with tempfile.TemporaryDirectory() as mapp:
        fil = Path(mapp) / "lista.txt"
        fil.write_text("mjölk\nbröd\nost\n", encoding="utf-8")

        # Att gå igenom en fil ger en rad i taget.
        with fil.open(encoding="utf-8") as f:
            for nummer, rad in enumerate(f, start=1):
                print(nummer, rad.strip())

        # JSON är ett vanligt sätt att spara listor och ordböcker.
        data = {"namn": "Ada", "språk": ["Python", "C"]}
        spara = Path(mapp) / "data.json"
        spara.write_text(json.dumps(data, ensure_ascii=False), encoding="utf-8")
        läst = json.loads(spara.read_text(encoding="utf-8"))
        print(läst["språk"][0], läst == data)

    print("filen finns kvar:", fil.exists())

    # Prova: räkna hur många rader och ord det finns i den här filen.
    # Tips: Path(__file__).
