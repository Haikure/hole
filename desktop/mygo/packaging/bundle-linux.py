#!/usr/bin/env python3
"""Bundle native UI libraries, including MyGo's dlopen-only dependencies."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

# Keep the host's glibc, loader and graphics drivers together. The build host
# determines the minimum glibc version supported by the resulting AppImage.
HOST_LIBS = re.compile(
    r"(?:ld-linux.*|lib(?:c|m|dl|pthread|rt|resolv|util|anl)\.so\..*|"
    r"lib(?:GL|EGL|GLX|GLdispatch|OpenGL)\.so\..*)\Z"
)
REQUIRED = (
    "libglib-2.0.so.0", "libgobject-2.0.so.0", "libgio-2.0.so.0",
    "libgdk-3.so.0", "libgtk-3.so.0", "libcairo.so.2",
    "libgdk_pixbuf-2.0.so.0", "libpango-1.0.so.0", "libasound.so.2",
)


def output(*args):
    return subprocess.check_output(args, text=True, env={**os.environ, "LC_ALL": "C"})


def pkg(package, variable):
    value = output("pkg-config", f"--variable={variable}", package).strip()
    if not value:
        raise RuntimeError(f"pkg-config 缺少 {package} 的 {variable}")
    return Path(value)


class Bundle:
    def __init__(self, appdir):
        self.appdir = appdir
        self.libdir = appdir / "usr/lib"
        self.libdir.mkdir(parents=True)
        self.seen = set()

    def dependencies(self, source):
        listing = output("ldd", str(source))
        if "=> not found" in listing:
            raise RuntimeError(f"缺少运行库：{source}\n{listing}")
        for name, location in re.findall(r"^\s*(\S+) => (/\S+)", listing, re.MULTILINE):
            if not HOST_LIBS.fullmatch(name):
                self.library(Path(location), name)

    def library(self, source, name=None):
        name = name or source.name
        if name in self.seen:
            return
        self.seen.add(name)
        shutil.copy2(source, self.libdir / name)
        self.dependencies(source)

    def modules(self, source, relative, cache=None):
        if not source.is_dir():
            return
        destination = self.libdir / relative
        destination.mkdir(parents=True, exist_ok=True)
        for module in sorted(source.glob("*.so")):
            shutil.copy2(module, destination / module.name)
            self.dependencies(module)
        if cache and cache.is_file():
            text = cache.read_text().replace(str(source), "@HOLE_APPDIR@/usr/lib/" + relative)
            (destination.parent / cache.name).write_text(text)

    def build(self):
        paths = {}
        # purego and miniaudio load these at runtime; ldd on the executable
        # alone cannot discover them.
        for name, location in re.findall(r"^\s*(\S+) .* => (/\S+)", output("ldconfig", "-p"), re.MULTILINE):
            paths.setdefault(name, Path(location))
        for name in REQUIRED:
            if name not in paths:
                raise RuntimeError(f"缺少桌面运行库：{name}")
            self.library(paths[name], name)
        indicator = next((name for name in ("libayatana-appindicator3.so.1", "libappindicator3.so.1") if name in paths), None)
        if not indicator:
            raise RuntimeError("缺少托盘运行库：请安装 libayatana-appindicator3-1")
        self.library(paths[indicator], indicator)
        self.dependencies(self.appdir / "usr/bin/hole")

        gtk = pkg("gtk+-3.0", "libdir") / "gtk-3.0/3.0.0"
        self.modules(gtk / "immodules", "gtk-3.0/3.0.0/immodules", gtk / "immodules.cache")
        pixbuf = pkg("gdk-pixbuf-2.0", "gdk_pixbuf_moduledir")
        self.modules(pixbuf, "gdk-pixbuf-2.0/2.10.0/loaders", pixbuf.parent / "loaders.cache")
        self.modules(pkg("gio-2.0", "giomoduledir"), "gio/modules")
        schemas = pkg("gio-2.0", "datadir") / "glib-2.0/schemas"
        shutil.copytree(schemas, self.appdir / "usr/share/glib-2.0/schemas")
        if not (self.appdir / "usr/share/glib-2.0/schemas/gschemas.compiled").is_file():
            raise RuntimeError("缺少编译后的 GSettings schemas")
        print(f"已打包 GTK、托盘和音频运行库（{len(self.seen)} 个共享库）")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("Usage: bundle-linux.py APPDIR")
    Bundle(Path(sys.argv[1]).resolve()).build()
