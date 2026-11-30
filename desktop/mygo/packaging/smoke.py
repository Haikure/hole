#!/usr/bin/env python3
"""Check the delivered file, preview rendering and a real native window."""
import ctypes
import hashlib
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time


def window_visible(pid):
    if sys.platform == "win32":
        user32 = ctypes.windll.user32
        found = []
        callback_type = ctypes.WINFUNCTYPE(ctypes.c_bool, ctypes.c_void_p, ctypes.c_void_p)

        @callback_type
        def visit(window, _):
            owner = ctypes.c_ulong()
            user32.GetWindowThreadProcessId(ctypes.c_void_p(window), ctypes.byref(owner))
            if owner.value == pid and user32.IsWindowVisible(ctypes.c_void_p(window)):
                found.append(window)
            return True

        user32.EnumWindows(visit, 0)
        return bool(found)
    tree = subprocess.check_output(["xwininfo", "-root", "-tree"], text=True)
    return '"Hole"' in tree


def check(directory):
    packages = [path for path in directory.iterdir() if path.suffix in {".exe", ".AppImage"}]
    if len(packages) != 1:
        raise RuntimeError(f"需要一个桌面交付文件，实际为：{packages}")
    package = packages[0]
    checksum = package.with_name(package.name + ".sha256")
    expected = hashlib.sha256(package.read_bytes()).hexdigest()
    if checksum.read_text().split() != [expected, package.name]:
        raise RuntimeError("桌面交付校验和不匹配")
    with tempfile.TemporaryDirectory(prefix="mygo smoke ") as temporary:
        work = Path(temporary)
        env = {**os.environ, "HOLE_DESKTOP_CONFIG_DIR": str(work / "config")}
        if sys.platform == "win32":
            binary = package
            # Exercise the portable exe without any MinGW runtime on PATH.
            env["PATH"] = os.pathsep.join([os.environ["SystemRoot"], str(Path(os.environ["SystemRoot"]) / "System32")])
        else:
            package.chmod(0o755)
            subprocess.run([str(package), "--appimage-extract"], cwd=work, check=True, stdout=subprocess.DEVNULL)
            appdir = work / "squashfs-root"
            for library in ("libgtk-3.so.0", "libgdk-3.so.0", "libglib-2.0.so.0", "libasound.so.2"):
                if not (appdir / "usr/lib" / library).is_file():
                    raise RuntimeError(f"AppImage 未包含 {library}")
            binary = appdir / "AppRun"
            env.pop("APPDIR", None)
            env["GDK_BACKEND"] = "x11"
        screenshot = work / "preview.png"
        subprocess.run([str(binary), "-screenshot", str(screenshot)], env=env, cwd=work, check=True, timeout=60)
        if screenshot.read_bytes()[:8] != b"\x89PNG\r\n\x1a\n":
            raise RuntimeError("预览未生成 PNG")
        with (work / "window.log").open("w+") as log:
            process = subprocess.Popen([str(binary), "-preview"], cwd=work, env=env,
                                       stdout=log, stderr=log, start_new_session=sys.platform != "win32")
            try:
                deadline = time.monotonic() + 30
                while time.monotonic() < deadline:
                    if process.poll() is not None:
                        raise RuntimeError(f"桌面进程提前退出：{process.returncode}")
                    if window_visible(process.pid):
                        break
                    time.sleep(0.2)
                else:
                    raise RuntimeError("未出现原生窗口")
            except Exception:
                log.seek(0)
                print(log.read(), file=sys.stderr)
                raise
            finally:
                if process.poll() is None:
                    if sys.platform == "win32":
                        process.terminate()
                    else:
                        os.killpg(process.pid, signal.SIGTERM)
                    process.wait(timeout=10)
        if (work / "config").exists():
            raise RuntimeError("预览模式写入了配置")
    print(f"单文件交付、校验和、PNG 渲染和原生窗口启动通过：{package.name}")


if __name__ == "__main__":
    check(Path(sys.argv[1]).resolve())
