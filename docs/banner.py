#!/usr/bin/env python3
"""Draws banner.svg, the picture at the top of the README.

Two pictures alternate, so that everyone keeps working. With a file name as
argument, also writes a PNG preview of both (needs Pillow).
"""
import os
import sys

W, H, SIZE = 160, 48, 8
SKY = 26  # rows above row 0, for the name
GROUND = 35  # first row of grass in front

LETTERS = {  # from the top of the tall ones to the bottom of the y
    "s": "..... ..... .#### #.... .###. ....# ####. ..... .....",
    "w": "..... ..... #...# #...# #.#.# #.#.# .#.#. ..... .....",
    "i": "# . # # # # # . .",
    "t": ".#.. .#.. #### .#.. .#.. .#.. ..## .... ....",
    "c": "..... ..... .#### #.... #.... #.... .#### ..... .....",
    "h": "#.... #.... ####. #...# #...# #...# #...# ..... .....",
    "-": "... ... ... ... ### ... ... ... ...",
    "y": "..... ..... #...# #...# #...# #...# .#### ....# .###.",
    "a": "..... ..... .###. ....# .#### #...# .#### ..... .....",
    "r": ".... .... #.## ##.. #... #... #... .... ....",
    "d": "....# ....# .#### #...# #...# #...# .#### ..... .....",
}

COLORS = {
    "sky": "#cfe8f5", "cloud": "#ffffff", "sun": "#ffd45e", "hill": "#a9cf8b", "hill2": "#94c077",
    "grass": "#7fb069", "blade": "#6a9a56", "soil": "#8a5a3b", "soil2": "#6f452b",
    "body": "#d97757", "shade": "#c0633f", "eye": "#2b1d17",
    "straw": "#edc65b", "straw2": "#cf9f36", "band": "#b5432e",
    "wood": "#b98a5a", "wood2": "#94693f", "iron": "#8b98a5", "iron2": "#6b7783",
    "carrot": "#ef8a32", "leaf": "#4f8a3c", "cow": "#fbf7f0", "spot": "#3d3432", "pink": "#f2a9a0",
    "milk": "#ffffff", "white": "#ffffff", "red": "#d3412f", "ink": "#5b6470",
}


class Picture:
    def __init__(self):
        self.pixels = {}

    def box(self, x, y, w, h, color):
        for i in range(x, x + w):
            for j in range(y, y + h):
                if 0 <= i < W and -SKY <= j < H:
                    self.pixels[i, j] = color

    def dots(self, color, *places):
        for x, y in places:
            self.box(x, y, 1, 1, color)


def landscape(p):
    p.box(0, -SKY, W, SKY + H, "sky")
    p.box(147, 4 - SKY, 8, 8, "sun")
    p.box(148, 3 - SKY, 6, 10, "sun")
    p.box(146, 5 - SKY, 10, 6, "sun")
    for x, y, w in ((14, 6, 14), (62, 3, 12), (104, 8, 16)):
        p.box(x, y + 2, w, 3, "cloud")
        p.box(x + 3, y, w - 7, 2, "cloud")
    for x in range(W):  # two rows of hills, in steps
        p.box(x, 24 - abs((x // 4 * 4) % 80 - 40) // 6, 1, H, "hill")
    for x in range(W):
        p.box(x, 29 - abs((x // 3 * 3 + 30) % 60 - 30) // 8, 1, H, "hill2")
    p.box(0, GROUND, W, H, "grass")
    for i in range(70):
        p.dots("blade", ((i * 37) % W, GROUND + 2 + (i * 11) % (H - GROUND - 2)))


def name(p, text):
    """Writes in the sky, in the middle, with pixels of 2 by 2 and a shadow."""
    glyphs = [LETTERS[c].split() for c in text]
    width = sum(2 * len(g[0]) + 3 for g in glyphs) - 3
    for color, shift in (("shade", 1), ("body", 0)):
        x = (W - width) // 2 + shift
        for g in glyphs:
            for j, row in enumerate(g):
                for i, dot in enumerate(row):
                    if dot == "#":
                        p.box(x + 2 * i, 2 * j + 4 - SKY + shift, 2, 2, color)
            x += 2 * len(g[0]) + 3


def fence(p, x):
    """A fence seen from the side: it goes away from us, between two fields."""
    for i in range(3):
        px, top = x + i * 5, 24 + i * 5
        p.box(px, top + 1, 3, 13, "wood")
        p.box(px + 2, top + 1, 1, 13, "wood2")
        p.box(px + 1, top, 1, 1, "wood")
    for rail in (4, 9):
        for i in range(12):
            p.box(x + 1 + i, 24 + rail + i, 1, 2, "wood" if rail == 4 else "wood2")


def critter(p, x, y, look=0, hat=True):
    """x and y are the top left of the body, 14 by 9."""
    for leg in (1, 4, 9, 12):
        p.box(x + leg, y + 9, 1, 3, "shade")
    p.box(x, y, 14, 9, "body")
    p.box(x, y + 8, 14, 1, "shade")
    for eye in (3, 10):
        p.box(x + eye + look, y + 3, 1, 3, "eye")
    if hat:
        p.box(x - 3, y - 1, 20, 1, "straw")
        p.box(x - 2, y, 18, 1, "straw2")
        p.box(x + 2, y - 2, 10, 1, "band")
        p.box(x + 2, y - 4, 10, 2, "straw")
        p.box(x + 3, y - 5, 8, 1, "straw")
        p.dots("straw2", (x + 4, y - 4), (x + 7, y - 3), (x + 9, y - 4))
        p.dots("straw", (x - 4, y - 2), (x + 17, y - 2))


def gardener(p, up):
    for row in range(3):
        y = 38 + row * 3
        p.box(3, y, 25, 2, "soil")
        p.box(3, y + 1, 25, 1, "soil2")
        for x in range(5 + row, 26, 5):
            p.dots("leaf", (x, y - 1), (x - 1, y - 2), (x + 1, y - 2), (x, y - 2))
            p.dots("carrot", (x, y))
    critter(p, 34, 27 - up, look=-1)
    p.box(27, 37, 7, 3, "soil")
    p.box(27, 39, 7, 1, "soil2")
    if up:  # the spade is raised, and throws some earth
        p.box(31, 18, 2, 14, "wood")
        p.box(29, 17, 6, 1, "wood2")
        p.box(29, 32, 5, 4, "iron")
        p.box(30, 36, 3, 1, "iron2")
        p.dots("soil", (24, 31), (26, 28), (22, 34), (28, 30))
        p.dots("soil2", (25, 33))
        p.box(31, 28, 3, 2, "shade")
    else:
        p.box(31, 22, 2, 14, "wood")
        p.box(29, 21, 6, 1, "wood2")
        p.box(29, 35, 5, 2, "iron")
        p.box(31, 31, 3, 2, "shade")


def caller(p, up):
    """The one that needs you."""
    critter(p, 74, 28, hat=False)
    p.box(71, 33, 3, 2, "shade")
    if up:
        p.box(88, 25, 2, 6, "shade")
    else:
        p.box(88, 30, 4, 2, "shade")
    p.box(77, 13, 8, 10, "white")
    p.box(76, 14, 10, 8, "white")
    p.box(79, 23, 3, 2, "white")
    p.box(80, 15, 2, 4, "red")
    p.box(80, 20, 2, 2, "red")
    for x, y, color in ((66, 41, "white"), (69, 44, "sun"), (93, 42, "white"), (97, 45, "pink"), (86, 45, "sun")):
        p.dots(color, (x - 1, y), (x + 1, y), (x, y - 1), (x, y + 1))
        p.dots("straw2", (x, y))


def milker(p, up):
    x, y = 129, 22
    p.box(x, y, 22, 11, "cow")
    p.box(x + 3, y, 6, 4, "spot")
    p.box(x + 4, y + 4, 3, 1, "spot")
    p.box(x + 13, y + 3, 6, 5, "spot")
    p.box(x + 14, y + 2, 3, 1, "spot")
    for leg in (1, 18):
        p.box(x + leg, y + 11, 3, 6, "cow")
        p.box(x + leg, y + 16, 3, 1, "spot")
    p.box(x + 7, y + 11, 6, 2, "pink")
    p.dots("pink", (x + 8, y + 13), (x + 11, y + 13))
    head = y - 4 + up  # it chews
    p.box(x + 20, head, 9, 8, "cow")
    p.box(x + 20, head, 3, 3, "spot")
    p.box(x + 22, head + 6, 8, 3, "pink")
    p.dots("spot", (x + 24, head + 7), (x + 27, head + 7))
    p.box(x + 26, head + 2, 1, 2, "eye")
    p.dots("cow", (x + 19, head + 1), (x + 18, head + 1))
    p.dots("straw2", (x + 22, head - 1), (x + 27, head - 1))
    p.box(x - 1, y + 1, 1, 4 + 2 * up, "cow")  # the tail
    p.box(x - 2, y + 5 + 2 * up, 2, 2, "spot")
    # the stool, the critter and the bucket
    critter(p, 111, 28 + up, look=1)
    p.box(114, 40, 9, 2, "wood")
    p.box(115, 42, 2, 3, "wood2")
    p.box(120, 42, 2, 3, "wood2")
    p.box(125, 33 + up, 12 - 1, 2, "shade")
    p.box(134, 40, 9, 5, "iron")
    p.box(135, 45, 7, 1, "iron2")
    p.box(134, 40, 9, 1, "milk")
    for i in range(3):
        p.dots("milk", (137 if up else 140, 36 + i + (i + up) % 2))


def scene(up):
    p = Picture()
    landscape(p)
    name(p, "switch-yard")
    fence(p, 53)
    fence(p, 97)
    gardener(p, up)
    caller(p, up)
    milker(p, up)
    return p.pixels


def rectangles(pixels):
    """Groups the pixels of one color: runs in a row, then equal runs below."""
    done = set()
    for y in range(-SKY, H):
        for x in range(W):
            color = pixels.get((x, y))
            if color is None or (x, y) in done:
                continue
            w = 1
            while pixels.get((x + w, y)) == color and (x + w, y) not in done:
                w += 1
            h = 1
            while all(pixels.get((x + i, y + h)) == color and (x + i, y + h) not in done for i in range(w)):
                h += 1
            done.update((x + i, y + j) for i in range(w) for j in range(h))
            yield x, y, w, h, color


def paths(pixels):
    by_color = {}
    for x, y, w, h, color in rectangles(pixels):
        by_color.setdefault(color, []).append(f"M{x} {y}h{w}v{h}h-{w}z")
    return "\n".join(f'<path fill="{COLORS[c]}" d="{"".join(d)}"/>' for c, d in by_color.items())


def main():
    a, b = scene(0), scene(1)
    common = {k: v for k, v in a.items() if b[k] == v}
    only = [{k: v for k, v in s.items() if k not in common} for s in (a, b)]
    svg = f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 {-SKY} {W} {SKY + H}" width="{W * SIZE}" height="{(SKY + H) * SIZE}" shape-rendering="crispEdges" role="img">
<title>switch-yard: three small creatures at work in fenced fields: one digs, one calls you, one milks a cow</title>
<style>
.b {{ animation: turn 1.2s infinite step-end }}
@keyframes turn {{ 0% {{ visibility: hidden }} 50% {{ visibility: visible }} }}
@media (prefers-reduced-motion: reduce) {{ .b {{ animation: none; visibility: hidden }} }}
</style>
{paths(common)}
<g>
{paths(only[0])}
</g>
<g class="b">
{paths(only[1])}
</g>
</svg>
'''
    with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "banner.svg"), "w") as f:
        f.write(svg)
    if len(sys.argv) > 1:
        from PIL import Image
        image = Image.new("RGB", (W, 2 * (SKY + H) + 1))
        for i, s in enumerate((a, b)):
            for (x, y), c in s.items():
                image.putpixel((x, y + SKY + i * (SKY + H + 1)), tuple(bytes.fromhex(COLORS[c][1:])))
        image.resize((W * SIZE, (2 * (SKY + H) + 1) * SIZE), Image.NEAREST).save(sys.argv[1])


if __name__ == "__main__":
    main()
