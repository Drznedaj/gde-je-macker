"""Re-encode demo photos: max 1280 px long side, JPEG, no metadata.

Usage: uv run --with pillow python web/tools/reencode.py SRC_DIR DEST_DIR
Reads every SRC_DIR/*.src, writes DEST_DIR/<name>.jpg at the highest JPEG
quality (>= 58) that stays under 140 KB, shrinking the image if needed. Pixels are copied into a fresh image, so no
EXIF/ICC/XMP data survives. Prints name, width, height, bytes as JSON lines.
"""
import io
import json
import pathlib
import sys

from PIL import Image, ImageOps

MAX_SIDE = 1280
MAX_BYTES = 140_000

src_dir, dest_dir = map(pathlib.Path, sys.argv[1:3])
dest_dir.mkdir(parents=True, exist_ok=True)
for src in sorted(src_dir.glob("*.src")):
    im = ImageOps.exif_transpose(Image.open(src)).convert("RGB")
    im.thumbnail((MAX_SIDE, MAX_SIDE), Image.LANCZOS)
    clean = Image.new("RGB", im.size)
    clean.paste(im)
    while True:
        for q in range(86, 55, -4):
            buf = io.BytesIO()
            clean.save(buf, "JPEG", quality=q, optimize=True, progressive=True)
            if buf.tell() <= MAX_BYTES:
                break
        if buf.tell() <= MAX_BYTES:
            break
        clean = clean.resize((round(clean.width * 0.88), round(clean.height * 0.88)), Image.LANCZOS)
    out = dest_dir / (src.stem + ".jpg")
    out.write_bytes(buf.getvalue())
    print(json.dumps({"file": out.name, "w": clean.width, "h": clean.height, "bytes": buf.tell(), "q": q}))
