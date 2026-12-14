"""Build a stable palette per clip, then encode only changed pixels."""

import json
import subprocess
import sys
from pathlib import Path

from PIL import Image

out = Path(__file__).resolve().parent
work = Path(sys.argv[1])
for name in sys.argv[2:] or [
    "quick-start",
    "tool-policy",
    "dashboard",
    "schema-review",
    "change-review",
]:
    folder = work / name
    marks = json.loads((folder / "marks.json").read_text())
    holds = [i for i, m in enumerate(marks) if m["ms"] >= 900]

    def rgb(i, folder=folder, marks=marks):
        return Image.open(folder / marks[i]["file"]).convert("RGB")

    w, h = rgb(0).size
    sample = Image.new("RGB", (w, h * len(holds)))
    for n, i in enumerate(holds):
        sample.paste(rgb(i), (0, n * h))
    # Keep fine text and colored indicators in the palette, even over a large dark canvas.
    palette = sample.quantize(
        colors=192 if name == "dashboard" else 256, method=Image.Quantize.MAXCOVERAGE
    )
    if name == "dashboard":
        # Reserve neutral shades for the near-black cards, grid, and borders.
        surfaces = sample.quantize(colors=64, method=Image.Quantize.MEDIANCUT)
        palette.putpalette(palette.getpalette()[:576] + surfaces.getpalette()[:192])
    frames = [
        rgb(i).quantize(palette=palette, dither=Image.Dither.NONE)
        for i in range(len(marks))
    ]
    file = out / (name + ".gif")
    temp = folder / "raw.gif"
    frames[0].save(
        temp,
        save_all=True,
        append_images=frames[1:],
        loop=0,
        disposal=1,
        duration=[m["ms"] for m in marks],
        optimize=True,
    )
    subprocess.run(["gifsicle", "-O3", temp, "-o", file], check=True)
    # Inspect the decoded GIF, including its frame disposal and final hold.
    gif = Image.open(file)
    assert gif.n_frames == len(marks)
    sheet = Image.new(
        "RGB", (w, len(holds) * ((h + 1) // 2 + 6) // 2 + h // 2), "#515158"
    )
    for n, i in enumerate(holds):
        gif.seek(i)
        shot = gif.convert("RGB")
        shot.save(folder / f"hold-{n}.png")
        sheet.paste(
            shot.resize((w // 2, h // 2), Image.Resampling.LANCZOS),
            ((n % 2) * w // 2, (n // 2) * (h // 2 + 6)),
        )
    sheet.crop((0, 0, w, ((len(holds) + 1) // 2) * (h // 2 + 6) - 6)).save(
        work / (name + ".png")
    )
    print(file, (w, h), gif.n_frames, file.stat().st_size)
