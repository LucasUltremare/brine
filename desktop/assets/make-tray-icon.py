"""Draws the menu bar icon (an isometric cube, black on transparent) as PNGs.

Run: python3 assets/make-tray-icon.py  (writes trayTemplate.png and @2x)
"""
import math
import struct
import zlib
from pathlib import Path


def png(path, size, pixels):
    raw = b"".join(b"\x00" + bytes(pixels[y * size * 4:(y + 1) * size * 4]) for y in range(size))
    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)
    data = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0))
    data += chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")
    Path(path).write_bytes(data)


def inside(px, py, poly):
    c = False
    for i in range(len(poly)):
        x1, y1 = poly[i]
        x2, y2 = poly[i - 1]
        if (y1 > py) != (y2 > py) and px < (x2 - x1) * (py - y1) / (y2 - y1) + x1:
            c = not c
    return c


def draw(size):
    s = size / 16.0
    cx, top, r = 8 * s, 1.2 * s, 6.6 * s
    h = r * math.tan(math.radians(30))
    t = (cx, top); rt = (cx + r, top + h); l = (cx - r, top + h)
    m = (cx, top + 2 * h); b = (cx, 15 * s - 0.2 * s)
    rb = (cx + r, b[1] - h); lb = (cx - r, b[1] - h)
    faces = [([t, rt, m, l], 255), ([l, m, b, lb], 150), ([m, rt, rb, b], 210)]
    px = [0] * (size * size * 4)
    n = 4  # supersampling
    for y in range(size):
        for x in range(size):
            acc = 0
            for sy in range(n):
                for sx in range(n):
                    X, Y = x + (sx + 0.5) / n, y + (sy + 0.5) / n
                    for poly, a in faces:
                        if inside(X, Y, poly):
                            acc += a
                            break
            i = (y * size + x) * 4
            px[i + 3] = acc // (n * n)
    return px


here = Path(__file__).parent
for name, size in (("trayTemplate.png", 16), ("trayTemplate@2x.png", 32)):
    png(here / name, size, draw(size))
