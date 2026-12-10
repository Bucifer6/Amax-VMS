#!/usr/bin/env python3
"""Makes a small training kit of drawn pictures, for checking
train_detector.py end to end: python make_test_kit.py kit.zip"""

import random
import sys
import zipfile

import cv2
import numpy as np


def main():
    random.seed(1)
    out = zipfile.ZipFile(sys.argv[1], "w")
    out.writestr("classes.txt", "ball\ncrate\n")
    for i in range(40):
        w, h = 640, 360
        img = np.random.default_rng(i).integers(60, 140, (h, w, 3), dtype=np.uint8)
        lines = []
        for _ in range(random.randint(1, 3)):
            c = random.randint(0, 1)
            s = random.randint(40, 110)
            x, y = random.randint(0, w - s), random.randint(0, h - s)
            if c == 0:
                cv2.circle(img, (x + s // 2, y + s // 2), s // 2, (30, 30, 230), -1)
            else:
                cv2.rectangle(img, (x, y), (x + s, y + s), (40, 160, 200), -1)
                cv2.line(img, (x, y), (x + s, y + s), (20, 80, 100), 3)
            lines.append("%d %.6f %.6f %.6f %.6f" % (c, (x + s / 2) / w, (y + s / 2) / h, s / w, s / h))
        split = "val" if i % 5 == 4 else "train"
        ok, jpg = cv2.imencode(".jpg", img)
        out.writestr("images/%s/%06d.jpg" % (split, i), jpg.tobytes())
        out.writestr("labels/%s/%06d.txt" % (split, i), "\n".join(lines) + "\n")
    out.close()


if __name__ == "__main__":
    main()
