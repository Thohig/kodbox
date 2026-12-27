"""Listor, tupler, ordböcker och mängder."""


def räkna_ord(text):
    antal = {}
    for ordet in text.lower().split():
        # get ger ett standardvärde om nyckeln inte finns.
        antal[ordet] = antal.get(ordet, 0) + 1
    return antal


def visa():
    # En lista kan ändras.
    frukt = ["äpple", "banan"]
    frukt.append("citron")
    frukt[0] = "apelsin"
    print(frukt, len(frukt), "banan" in frukt)

    # Två namn kan peka på samma lista. copy ger en egen.
    samma = frukt
    egen = frukt.copy()
    samma.remove("banan")
    print("originalet:", frukt, "kopian:", egen)

    # En tupel kan inte ändras. Den passar för sådant som hör ihop.
    punkt = (3, 4)
    x, y = punkt
    print("x är", x, "och y är", y)

    # En ordbok går från nyckel till värde, i den ordning man lade in.
    antal = räkna_ord("Hej hej på dig")
    for ordet, n in antal.items():
        print(" ", ordet, n)

    # En mängd har varje värde en gång.
    a, b = {1, 2, 3}, {3, 4}
    print("båda:", a & b, "någon:", a | b, "bara a:", a - b)

    # Gör en ny lista av en gammal på en rad.
    kvadrater = [n * n for n in range(6) if n % 2 == 0]
    längder = {o: len(o) for o in frukt}
    print(kvadrater, längder)

    # Prova: skriv ut orden i antal med det vanligaste först.
