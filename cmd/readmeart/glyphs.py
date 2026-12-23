# /// script
# dependencies = ["fonttools==4.69.1", "brotli==1.2.1", "uharfbuzz==0.57.0"]
# ///
"""Write glyphs.json, the outlines, widths and kerning that readmeart draws text with.

Run it from the repository root when the font or CHARACTERS changes:

    uv run cmd/readmeart/glyphs.py

Geist is under the SIL Open Font License; see web/static/third-party-notices.txt.
"""

import io
import json
import string
from pathlib import Path

import uharfbuzz
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont

SOURCE = Path("web/static/fonts/geist.woff2")
OUTPUT = Path("cmd/readmeart/glyphs.json")
WEIGHTS = {"regular": 400, "strong": 600}
CHARACTERS = string.ascii_letters + string.digits + " $+,./-"


def extract_face(weight):
    font = instantiateVariableFont(TTFont(SOURCE), {"wght": weight})
    shaper = make_shaper(font)
    widths = {char: advance(shaper, char) for char in CHARACTERS}
    pairs = (left + right for left in CHARACTERS for right in CHARACTERS)
    kerning = {pair: advance(shaper, pair) - widths[pair[0]] - widths[pair[1]] for pair in pairs}
    return {
        "outlines": outlines(font),
        "widths": widths,
        "kerning": {pair: units for pair, units in kerning.items() if units},
    }


def make_shaper(font):
    font.flavor = None  # HarfBuzz does not read WOFF2.
    data = io.BytesIO()
    font.save(data)
    return uharfbuzz.Font(uharfbuzz.Face(data.getvalue()))


def advance(shaper, text):
    buffer = uharfbuzz.Buffer()
    buffer.add_str(text)
    buffer.guess_segment_properties()
    uharfbuzz.shape(shaper, buffer, {"liga": False})
    return sum(position.x_advance for position in buffer.glyph_positions)


def outlines(font):
    glyphs, names = font.getGlyphSet(), font.getBestCmap()
    result = {}
    for char in CHARACTERS:
        pen = SVGPathPen(glyphs, ntos=lambda value: str(round(value)))
        glyphs[names[ord(char)]].draw(pen)
        result[char] = pen.getCommands()
    return result


faces = {name: extract_face(weight) for name, weight in WEIGHTS.items()}
OUTPUT.write_text(json.dumps(faces, indent=1, sort_keys=True) + "\n")
