"""Klasser: egna typer med data och metoder."""

import math
from dataclasses import dataclass


class Konto:
    def __init__(self, ägare, saldo=0):
        # self är det enskilda kontot. _ först betyder: rör inte utifrån.
        self.ägare = ägare
        self._saldo = saldo

    def sätt_in(self, belopp):
        if belopp <= 0:
            raise ValueError("beloppet måste vara större än noll")
        self._saldo += belopp

    # property gör att metoden läses som ett vanligt värde.
    @property
    def saldo(self):
        return self._saldo

    # print använder __str__ för att skriva ut kontot.
    def __str__(self):
        return f"{self.ägare} har {self._saldo} kr"


# En dataclass skriver __init__, __repr__ och jämförelsen åt dig.
@dataclass
class Rektangel:
    bredd: float
    höjd: float

    def yta(self):
        return self.bredd * self.höjd


@dataclass
class Cirkel:
    radie: float

    def yta(self):
        return math.pi * self.radie**2


# Sparkonto ärver allt från Konto och lägger till något eget.
class Sparkonto(Konto):
    def __init__(self, ägare, saldo=0, ränta=0.02):
        super().__init__(ägare, saldo)
        self.ränta = ränta

    def årets_ränta(self):
        return self.saldo * self.ränta


def visa():
    konto = Konto("Ada")
    konto.sätt_in(100)
    print(konto)

    spar = Sparkonto("Bo", 1000)
    print(spar, "och får", spar.årets_ränta(), "kr i ränta")
    print("är ett Konto:", isinstance(spar, Konto))

    print(Rektangel(2, 3), Rektangel(2, 3) == Rektangel(2, 3))

    # Allt som har metoden yta går bra. Klasserna behöver inte vara släkt.
    for form in [Rektangel(2, 3), Cirkel(1)]:
        print(type(form).__name__, round(form.yta(), 2))

    # Prova: lägg till en metod ta_ut som vägrar om pengarna inte räcker.
