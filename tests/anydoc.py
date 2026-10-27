import pathlib
import subprocess
import sys
import tempfile
import zipfile

module = pathlib.Path(sys.argv[1]).resolve()
assert module.stat().st_size <= 16 * 1024 * 1024

with tempfile.TemporaryDirectory() as directory:
    root = pathlib.Path(directory)
    (root / "input.csv").write_text("name,value\nalpha,42\n")
    (root / "input.rtf").write_text(r"{\rtf1\ansi Hello \b world\b0.}")
    with zipfile.ZipFile(root / "input.docx", "w", zipfile.ZIP_DEFLATED) as doc:
        doc.writestr("[Content_Types].xml", '''<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>''')
        doc.writestr("_rels/.rels", '''<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>''')
        doc.writestr("word/document.xml", '''<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Document fixture</w:t></w:r></w:p></w:body></w:document>''')

    def run(*args, data=None, success=True):
        result = subprocess.run(
            ["wasmtime", "run", "-C", "cache=n", "-S", "http", "-S", "inherit-network=n",
             "-S", "cwd=/work", "--dir", f"{root}::/work", str(module), *args],
            input=data, text=True, capture_output=True, timeout=30,
        )
        assert (result.returncode == 0) == success, (args, result.returncode, result.stderr)
        return result

    assert "--ocr" in run("--help").stdout
    assert "0.2.4" in run("--version").stdout
    assert "alpha" in run("input.csv").stdout
    assert "42" in run("-", "--format", "csv", data="a,b\n42,yes\n").stdout
    assert "world" in run("input.rtf").stdout
    assert "Document fixture" in run("input.docx").stdout
    assert "Document fixture" in run("input.docx", "--ocr", "hosted").stdout
    run("input.docx", "-o", "output.md")
    assert "Document fixture" in (root / "output.md").read_text()
    run("--format", "no-such-format", "input.csv", success=False)
    run("--ocr", "invalid", "input.csv", success=False)
    (root / "bad.pdf").write_bytes(b"%PDF-1.4\nnot a valid PDF")
    run("bad.pdf", "-o", "output.md", success=False)
    assert "Document fixture" in (root / "output.md").read_text()

print("Anydoc P2 local conversion, stdin, output, optional-OCR local path and errors passed")
