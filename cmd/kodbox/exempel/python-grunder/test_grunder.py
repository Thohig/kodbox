"""Tester. Kör dem med: python3 -m unittest"""

import unittest
from itertools import islice

from fel import FörUng, läs_ålder
from funktioner import dela, medel, summa
from generatorer import fibonacci
from klasser import Konto
from samlingar import räkna_ord


class TestGrunder(unittest.TestCase):
    # Varje metod som börjar på test är ett test.
    def test_dela(self):
        self.assertEqual(dela(17, 5), (3, 2))

    def test_summa(self):
        for tal, vill in [((), 0), ((7,), 7), ((1, 2, 3), 6)]:
            with self.subTest(tal=tal):
                self.assertEqual(summa(*tal), vill)

    def test_medel(self):
        self.assertAlmostEqual(medel([0.1, 0.2]), 0.15)
        self.assertIsNone(medel([]))

    def test_räkna_ord(self):
        self.assertEqual(räkna_ord("a B b"), {"a": 1, "b": 2})

    def test_fibonacci(self):
        self.assertEqual(list(islice(fibonacci(), 6)), [0, 1, 1, 2, 3, 5])

    def test_fel(self):
        with self.assertRaises(FörUng):
            läs_ålder("12")
        with self.assertRaises(ValueError):
            Konto("Ada").sätt_in(-1)


if __name__ == "__main__":
    unittest.main()
