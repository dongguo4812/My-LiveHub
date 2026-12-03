# -*- coding: utf-8 -*-
"""Standalone elevated launcher for the shared screenshot selector.

This entry point intentionally has no dependency on the retired Hex Flask
backend. It only requests elevation and starts the shared selector worker.
"""
from __future__ import annotations

import ctypes
import json
import os
import subprocess
import sys
from pathlib import Path


def _write_failure_status(args: list[str], message: str) -> None:
    try:
        index = args.index("--status-file")
        path = Path(args[index + 1])
        temporary = path.with_suffix(path.suffix + ".tmp")
        path.parent.mkdir(parents=True, exist_ok=True)
        temporary.write_text(
            json.dumps({"state": "failed", "message": message}, ensure_ascii=False),
            encoding="utf-8",
        )
        os.replace(temporary, path)
    except (ValueError, IndexError, OSError):
        pass


def _shell_execute_independent(
    shell_execute, executable: str, parameters: str, working_directory: str
):
    """Launch a new elevated PyInstaller process with an independent _MEI dir.

    ShellExecuteW inherits the caller's environment. Without resetting
    PyInstaller's private bootloader variables, the elevated instance can be
    mistaken for a child of this onefile process and reuse its extraction
    directory. The parent then races the elevated process when cleaning _MEI.
    """
    inherited = {
        key: value
        for key, value in os.environ.items()
        if key.upper().startswith("_PYI_")
        or key.upper() in {"_MEIPASS2", "PYINSTALLER_RESET_ENVIRONMENT"}
    }
    for key in inherited:
        os.environ.pop(key, None)
    os.environ["PYINSTALLER_RESET_ENVIRONMENT"] = "1"
    try:
        return shell_execute(
            None, "runas", executable, parameters, working_directory, 0
        )
    finally:
        os.environ.pop("PYINSTALLER_RESET_ENVIRONMENT", None)
        os.environ.update(inherited)


def _request_elevation(args: list[str]) -> int:
    shell32 = ctypes.WinDLL("shell32", use_last_error=True)
    is_user_an_admin = shell32.IsUserAnAdmin
    is_user_an_admin.restype = ctypes.c_int
    if is_user_an_admin():
        return -1

    if getattr(sys, "frozen", False):
        executable = sys.executable
        parameters = subprocess.list2cmdline(args)
    else:
        executable = sys.executable
        script = str(Path(__file__).resolve())
        parameters = subprocess.list2cmdline([script, *args])

    shell_execute = ctypes.windll.shell32.ShellExecuteW
    shell_execute.restype = ctypes.c_void_p
    result = _shell_execute_independent(
        shell_execute, executable, parameters, str(Path(__file__).resolve().parent)
    )
    if result and result > 32:
        # The Go host waits for the worker status file and owns its lifetime.
        return 0

    error_code = int(result or 0)
    if ctypes.get_last_error() == 1223 or error_code == 1223:
        _write_failure_status(args, "用户取消了共享截图选择器的管理员权限请求")
        return 1223
    if error_code == 5:
        _write_failure_status(args, "Windows 管理员权限请求失败")
        return 1
    _write_failure_status(args, f"Windows 管理员启动失败，ShellExecuteW 返回：{error_code}")
    return 1


def main() -> int:
    args = list(sys.argv[1:])
    if "--shared-selector-worker" in args:
        args.remove("--shared-selector-worker")

    if os.name != "nt":
        _write_failure_status(args, "共享截图选择器仅支持 Windows")
        return 1

    try:
        elevation_result = _request_elevation(args)
        if elevation_result >= 0:
            return elevation_result
        from shared_selector_worker import main as run_worker
        return int(run_worker(args) or 0)
    except Exception as exc:
        _write_failure_status(args, f"{type(exc).__name__}: {exc}")
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
