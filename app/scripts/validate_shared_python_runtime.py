"""Smoke-test the relocatable shared CPython runtime and OCR worker lifecycle."""
from __future__ import annotations

import argparse
import os
import secrets
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path


def _request(url: str, token: str, method: str = "GET") -> int:
    request = urllib.request.Request(
        url,
        method=method,
        headers={"Authorization": "Bearer " + token},
    )
    with urllib.request.urlopen(request, timeout=2) as response:
        return response.status


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--python-root", required=True, type=Path)
    parser.add_argument("--ocr-worker", required=True, type=Path)
    parser.add_argument("--screenshot-root", required=True, type=Path)
    args = parser.parse_args()

    python_root = args.python_root.resolve()
    if Path(sys.executable).resolve().parent != python_root:
        raise RuntimeError(f"smoke test is not running from the bundled Python directory: {sys.executable}")
    if sys.version_info[:3] != (3, 12, 10):
        raise RuntimeError(f"expected CPython 3.12.10, got {sys.version.split()[0]}")
    python_exe = python_root / "python.exe"
    pythonw_exe = python_root / "pythonw.exe"
    worker = args.ocr_worker.resolve()
    screenshot_root = args.screenshot_root.resolve()
    if not python_exe.is_file() or not pythonw_exe.is_file():
        raise RuntimeError("bundled python.exe/pythonw.exe pair is incomplete")
    if not worker.is_file():
        raise RuntimeError(f"OCR worker script is missing: {worker}")
    if not (screenshot_root / "shared_selector_launcher.py").is_file():
        raise RuntimeError("shared screenshot selector launcher is missing")

    import tkinter
    tkinter.Tcl()
    import keyboard  # noqa: F401
    import mss  # noqa: F401
    import PIL  # noqa: F401
    import onnxruntime  # noqa: F401
    import rapidocr_onnxruntime  # noqa: F401

    screenshot_path = str(screenshot_root)
    if screenshot_path not in sys.path:
        sys.path.insert(0, screenshot_path)
    from screenshot_selector import ScreenshotSelector  # noqa: F401

    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    token = secrets.token_hex(32)
    env = os.environ.copy()
    for key in ("PYTHONHOME", "PYTHONPATH", "PYTHONUSERBASE"):
        env.pop(key, None)
    env.update({
        "PYTHONHOME": str(python_root),
        "PYTHONNOUSERSITE": "1",
        "PYTHONDONTWRITEBYTECODE": "1",
        "MY_LIVEHUB_OCR_WORKER_HOST": "127.0.0.1",
        "MY_LIVEHUB_OCR_WORKER_PORT": str(port),
        "MY_LIVEHUB_OCR_WORKER_TOKEN": token,
        "MY_LIVEHUB_OCR_WORKER_PARENT_PID": str(os.getpid()),
        "PYTHONUNBUFFERED": "1",
    })
    process = subprocess.Popen(
        [str(python_exe), str(worker)],
        cwd=str(worker.parent),
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )
    base_url = f"http://127.0.0.1:{port}"
    ready = False
    try:
        deadline = time.monotonic() + 40
        while time.monotonic() < deadline:
            if process.poll() is not None:
                output = process.stdout.read() if process.stdout else ""
                raise RuntimeError(
                    f"OCR worker exited before readiness ({process.returncode}):\n{output}"
                )
            try:
                if _request(base_url + "/health", token) == 200:
                    ready = True
                    break
            except (urllib.error.URLError, TimeoutError, OSError):
                time.sleep(0.2)
        if not ready:
            raise TimeoutError("OCR worker did not report healthy within 40 seconds")
        if _request(base_url + "/shutdown", token, "POST") != 200:
            raise RuntimeError("OCR worker did not acknowledge shutdown")
        return_code = process.wait(timeout=20)
        if return_code != 0:
            output = process.stdout.read() if process.stdout else ""
            raise RuntimeError(f"OCR worker shutdown failed ({return_code}):\n{output}")
    finally:
        if process.poll() is None:
            process.kill()
            process.wait(timeout=5)
        if process.stdout:
            process.stdout.close()
    print(f"Shared CPython {sys.version.split()[0]} runtime and OCR worker lifecycle passed")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
