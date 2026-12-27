"""if, for, while och match. Indraget visar vad som hör ihop."""


def betyg(poäng):
    if poäng >= 90:
        return "A"
    elif poäng >= 50:
        return "godkänt"
    else:
        return "underkänt"


def beskriv(kommando):
    # match jämför mot mönster och kan plocka isär värdet. _ är resten.
    match kommando.split():
        case ["gå", riktning]:
            return f"går åt {riktning}"
        case ["ta", *saker]:
            return f"tar {len(saker)} saker"
        case _:
            return "förstår inte"


def visa():
    print(betyg(95), betyg(60), betyg(10))

    # for går igenom en samling. range ger tal, och slutet räknas inte med.
    for n in range(3):
        print(n, end=" ")
    print()

    # enumerate ger platsen också.
    for plats, färg in enumerate(["röd", "grön"], start=1):
        print(plats, färg)

    tal = 1
    while tal < 100:
        tal *= 2
    print("första tvåpotensen över hundra är", tal)

    # break lämnar loopen, continue hoppar till nästa varv.
    for n in range(10):
        if n % 2 == 0:
            continue
        if n > 5:
            break
        print(n, end=" ")
    print()

    # Tomma samlingar, 0 och None räknas som falskt.
    if not []:
        print("listan är tom")

    print(beskriv("gå norr"), "|", beskriv("ta nyckel lampa"), "|", beskriv("hoppa"))

    # Prova: skriv FizzBuzz. Skriv talen 1 till 20, men Fizz om talet går
    # att dela med 3, Buzz om med 5, och FizzBuzz om med båda.
