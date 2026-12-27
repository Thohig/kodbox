"""Grunderna i Python, en lektion per fil.

Börja här och läs sedan filerna i samma ordning som i listan nedanför.

    python3 main.py           kör alla lektioner
    python3 main.py klasser   kör en lektion
"""

import sys

import fel
import filer
import funktioner
import generatorer
import klasser
import samlingar
import styrning
import variabler

LEKTIONER = {
    "variabler": variabler.visa,
    "styrning": styrning.visa,
    "funktioner": funktioner.visa,
    "samlingar": samlingar.visa,
    "klasser": klasser.visa,
    "fel": fel.visa,
    "generatorer": generatorer.visa,
    "filer": filer.visa,
}


def main(valda):
    for namn in valda or LEKTIONER:
        if namn not in LEKTIONER:
            print("Det finns ingen lektion som heter", namn)
            return 1
        print(f"== {namn} ==")
        LEKTIONER[namn]()
        print()
    return 0


# Det här är bara sant när filen körs direkt, inte när den importeras.
if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
