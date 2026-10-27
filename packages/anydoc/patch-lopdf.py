"""Replace lopdf's giant generated glyph match with the same sorted data.

Wago ARM64 correctly rejects the original >1 MiB native conditional branch.
Keep every glyph/alias and its UTF-16 value, using a small binary-search body.
Run against the copied Cargo vendor directory before the offline build.
"""
import hashlib
import json
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
paths = list(root.glob("**/lopdf*/src/encodings/glyphnames.rs"))
if not paths and (root / "src/encodings/glyphnames.rs").exists():
    paths = [root / "src/encodings/glyphnames.rs"]
assert len(paths) == 1, paths
path = paths[0]
source = path.read_text()
entries = {}
for value, names in re.findall(r"^\s*(0x[0-9a-fA-F]+) = \[([^]]+)\];", source, re.M):
    for name in names.split(","):
        name = name.strip()
        assert name not in entries, name
        entries[name] = value
assert len(entries) > 4000, len(entries)
start = source.index("                // This part is a bit of a hack")
end = source.index("\n            }", start)
replacement = """                GLYPH_LOOKUP.binary_search_by(|(glyph, _)| glyph.cmp(&name))
                    .ok().map(|index| Glyph(GLYPH_LOOKUP[index].1))"""
source = source[:start] + replacement + source[end:]
source += "\nstatic GLYPH_LOOKUP: &[(&[u8], u16)] = &[\n"
source += "".join(f'    (b"{name}", {value}),\n' for name, value in sorted(entries.items()))
source += "];\n"
path.write_text(source)
# Cargo checks vendored sources against this file even when building offline.
crate = path.parents[2]
checksum = crate / ".cargo-checksum.json"
if checksum.exists():
    data = json.loads(checksum.read_text())
    data["files"]["src/encodings/glyphnames.rs"] = hashlib.sha256(path.read_bytes()).hexdigest()
    checksum.write_text(json.dumps(data))
print(f"Preserved {len(entries)} glyph names/aliases in sorted lookup table")
