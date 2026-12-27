"""Funktioner: parametrar, svar och funktioner som värden."""


def hälsa(namn, hälsning="Hej"):
    """Den här texten beskriver funktionen. help(hälsa) visar den."""
    return f"{hälsning}, {namn}!"


# Typerna är till för läsaren och verktyg. Python kontrollerar dem inte.
def dela(a: int, b: int) -> tuple[int, int]:
    return a // b, a % b


# * samlar resten av värdena, ** samlar dem som har namn.
def summa(*tal):
    totalt = 0
    for t in tal:
        totalt += t
    return totalt


def beskriv(**egenskaper):
    return ", ".join(f"{namn}={värde}" for namn, värde in egenskaper.items())


def medel(tal):
    """Ger medelvärdet, eller None om listan är tom."""
    if not tal:
        return None
    return sum(tal) / len(tal)


# Standardvärdet skapas en enda gång. Använd därför None och inte [].
def lägg_till(sak, lista=None):
    if lista is None:
        lista = []
    lista.append(sak)
    return lista


def visa():
    print(hälsa("Ada"))
    print(hälsa("Bo", hälsning="Tjena"))

    # Flera svar går att ta emot var för sig.
    kvot, rest = dela(17, 5)
    print("17 / 5 är", kvot, "rest", rest)

    print(summa(1, 2, 3), beskriv(färg="röd", antal=2))
    print("medel:", medel([1, 2, 6]))
    print(lägg_till("a"), lägg_till("b"))

    # En funktion är ett värde. lambda gör en liten utan namn.
    frukt = ["banan", "fikon", "äpple", "kiwi"]
    print(sorted(frukt, key=len))
    print(sorted(frukt, key=lambda o: o[-1]))

    # Prova: skriv en funktion störst(*tal) utan att använda max, och ett
    # test för den i test_grunder.py.
