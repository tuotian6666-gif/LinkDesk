"""Build the source archive and a self-contained guide from this build."""
import base64
import hashlib
import html
from pathlib import Path
import sys
import zipfile


def main(build):
    src = Path(__file__).resolve().parents[1]
    out = build / "release"
    files = [out / name for name in ("LinkDesk.exe", "LinkDesk-Mac.zip", "LinkDesk-Source.zip")]
    with zipfile.ZipFile(files[1]) as mac:
        assert mac.testzip() is None
        assert mac.getinfo("LinkDesk.app/Contents/MacOS/LinkDesk").external_attr >> 16 == 0o100755
    template = (src / "resources/guide.html").read_text(encoding="utf-8")
    for name in ("window2", "tailscale2", "layout2", "editor2", "pair2", "connected2"):
        img = (build / "previews" / (name + ".png")).read_bytes()
        assert img.startswith(b"\x89PNG\r\n\x1a\n")
        token = "{{" + name + "}}"
        assert template.count(token) == 1
        template = template.replace(token, "data:image/png;base64," + base64.b64encode(img).decode("ascii"))

    sources = [src / name for name in ("go.mod", "go.sum", "BUILD.md", "NOTICE.txt")]
    for folder in ("link", "mac", "win", "updater", "resources"):
        for p in sorted((src / folder).iterdir()):
            if p.is_file() and p.suffix in {".go", ".py", ".manifest", ".ico", ".icns", ".png", ".html"}:
                sources.append(p)
    with zipfile.ZipFile(files[2], "w", zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        for p in sources:
            archive.write(p, "LinkDesk/" + p.relative_to(src).as_posix())
    with zipfile.ZipFile(files[2]) as archive:
        assert archive.testzip() is None
        assert len(archive.namelist()) == len(sources)
    hashes = "\n\n".join(p.name + "\n" + hashlib.sha256(p.read_bytes()).hexdigest() for p in files)
    page = template.replace("{{hashes}}", hashes).replace(
        "{{licenses}}", html.escape((src / "NOTICE.txt").read_text(encoding="utf-8"))
    )
    assert "{{" not in page and page.count("data:image/png;base64,") == 6
    (out / "邻键使用指南.html").write_text(page, encoding="utf-8")
    print(hashes)


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve())
