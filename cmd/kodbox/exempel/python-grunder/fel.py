"""Fel: try, except, finally och egna fel."""


class FörUng(Exception):
    """Ett eget fel ärver från Exception."""


def läs_ålder(text):
    ålder = int(text)  # ger ValueError om texten inte är ett tal
    if ålder < 18:
        raise FörUng(f"{ålder} år är för ungt")
    return ålder


def visa():
    for text in ["30", "12", "tolv"]:
        try:
            ålder = läs_ålder(text)
        except FörUng as e:
            print("nej:", e)
        except ValueError:
            print(f"{text!r} är inget tal")
        else:
            print(ålder, "går bra")  # körs bara om inget gick fel

    # finally körs alltid, även när något går fel.
    try:
        print(1 / 0)
    except ZeroDivisionError as e:
        print("fel:", e)
    finally:
        print("städar")

    # Fånga bara fel du vet vad du ska göra med. Ett tomt except: döljer
    # även stavfel.

    # Prova: ge ett eget fel för negativa åldrar.
