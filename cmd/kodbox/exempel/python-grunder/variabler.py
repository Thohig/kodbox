"""Variabler, tal och text."""


def visa():
    # En variabel skapas när den får ett värde. Typen följer värdet.
    namn = "Ada"
    ålder = 36
    längd = 1.72
    inne = True
    print(namn, ålder, längd, inne)

    # En f-sträng fyller i värden. Efter kolon står formatet.
    print(f"{namn} är {ålder} år och {längd:.1f} meter")

    # / ger alltid decimaler, // avrundar nedåt, % är resten.
    print(7 / 2, 7 // 2, 7 % 2, 2**10)

    # Heltal kan bli hur stora som helst.
    print(2**100)

    # Text är en följd av tecken. Första platsen är 0, sista är -1.
    ordet = "python"
    print(ordet[0], ordet[-1], ordet[1:4], ordet.upper(), len(ordet))

    # Text och tal blandas inte av sig själva. Gör om det först.
    svar = "42"
    print(int(svar) + 1, str(ålder) + " år")

    # None betyder att det inte finns något värde. Jämför med is.
    resultat = None
    print(resultat is None)

    # Prova: skriv ut namnet baklänges. Tips: ordet[start:slut:steg].
