import unittest

from net_scale_audit import eval_stats, slope_pairs, verdict


class ScaleTest(unittest.TestCase):
    def test_paired_scale_and_crossing(self):
        baseline = [-198, -100, 0, 100, 198]
        scores = [value // 2 for value in baseline]
        pairs = slope_pairs(baseline, number=32)
        self.assertEqual(pairs, slope_pairs(baseline, number=32))
        self.assertEqual(eval_stats(scores, baseline, pairs),
                         ([0, 50, 50, 99, 99, 99, 99], 0.5, 0.5, [40, 40, 0, 0]))

        _, _, _, crossings = eval_stats([98, 57, 301, 106, 0], baseline, pairs)
        self.assertEqual(crossings, [60, 80, 20, 40])

    def test_verdict(self):
        self.assertEqual(verdict({"V": ((1.0, 1.0), (1.0, 1.0)),
                                  "W90": ((0.9, 0.92), (0.92, 0.9))}), "transfers")
        self.assertEqual(verdict({"W90": ((0.86, 0.87), (0.88, 0.86))}),
                         "rescale — multiply score margins by W90 0.860.")
        self.assertEqual(verdict({"W90": ((0.5, 0.9), (0.5, 0.9))}),
                         "ablate — `setoption name W2MaterialScale value 0`")


if __name__ == "__main__":
    unittest.main()
