"""Generatorer och dekoratorer: lite mer avancerat."""

import functools
from itertools import islice


# yield lämnar ifrån sig ett värde och fortsätter där vid nästa varv.
# Därför kan följden vara oändlig utan att ta plats.
def fibonacci():
    a, b = 0, 1
    while True:
        yield a
        a, b = b, a + b


# En dekorator är en funktion som lägger något runt en annan.
def räkna_anrop(funktion):
    @functools.wraps(funktion)
    def runt(*args, **kwargs):
        runt.antal += 1
        return funktion(*args, **kwargs)

    runt.antal = 0
    return runt


@räkna_anrop
def dubbla(n):
    return n * 2


# cache minns svaren. Utan den tar långsam_fib(80) längre än ett liv.
@functools.cache
def långsam_fib(n):
    return n if n < 2 else långsam_fib(n - 1) + långsam_fib(n - 2)


def visa():
    print(list(islice(fibonacci(), 10)))

    # Runda parenteser gör en generator i stället för en lista.
    print(sum(n * n for n in range(1000)))

    print([dubbla(n) for n in range(4)], "efter", dubbla.antal, "anrop")
    print(långsam_fib(80))

    # Prova: skriv en generator som ger alla primtal.
