# -*- coding: utf-8 -*-
"""Standalone host for the shared Hex-compatible screenshot selector."""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
import json
import logging
import os
import sys
import threading
import time
from pathlib import Path

from screenshot_selector import ScreenshotSelector


def _write_json(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(json.dumps(payload, ensure_ascii=False), encoding="utf-8")
    os.replace(temporary, path)


def _parent_is_running(pid: int) -> bool:
    if pid <= 0:
        return True
    try:
        kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel32.OpenProcess.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
        kernel32.OpenProcess.restype = wintypes.HANDLE
        kernel32.GetExitCodeProcess.argtypes = (wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD))
        kernel32.GetExitCodeProcess.restype = wintypes.BOOL
        kernel32.CloseHandle.argtypes = (wintypes.HANDLE,)
        handle = kernel32.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
        if not handle:
            return ctypes.get_last_error() != 87  # invalid PID means the host exited
        exit_code = wintypes.DWORD()
        ok = kernel32.GetExitCodeProcess(handle, ctypes.byref(exit_code))
        kernel32.CloseHandle(handle)
        return not ok or exit_code.value == 259  # STILL_ACTIVE
    except Exception:
        return True


def _shutdown_watchdog(args, stop_event: threading.Event, finished_event: threading.Event) -> None:
    shutdown_deadline = None
    while not finished_event.wait(0.1):
        shutdown_requested = (
            stop_event.is_set()
            or args.stop_file.exists()
            or not _parent_is_running(args.parent_pid)
            or not _parent_is_running(args.launcher_pid)
        )
        if not shutdown_requested:
            continue
        stop_event.set()
        if shutdown_deadline is None:
            shutdown_deadline = time.monotonic() + 8.0
        elif time.monotonic() >= shutdown_deadline:
            # A stuck selector/native hook must not leave an elevated worker
            # orphaned. The OS closes its handles and the PyInstaller parent
            # can finish its onefile _MEI cleanup after this process exits.
            os._exit(1)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--output-dir", required=True, type=Path)
    parser.add_argument("--event-dir", required=True, type=Path)
    parser.add_argument("--status-file", required=True, type=Path)
    parser.add_argument("--stop-file", required=True, type=Path)
    parser.add_argument("--trigger-file", required=True, type=Path)
    parser.add_argument("--parent-pid", type=int, default=0)
    parser.add_argument("--launcher-pid", type=int, default=0)
    args = parser.parse_args(argv)

    if args.launcher_pid <= 0 and getattr(sys, "frozen", False):
        # PyInstaller onefile keeps this bootloader parent alive until the
        # extracted child exits and the parent removes its _MEI directory.
        args.launcher_pid = os.getppid()

    if os.name != "nt":
        _write_json(args.status_file, {"state": "failed", "message": "截图选择器仅支持 Windows"})
        return 1
    if not ctypes.windll.shell32.IsUserAnAdmin():
        _write_json(args.status_file, {"state": "failed", "message": "截图选择器进程未获得 Windows 管理员权限"})
        return 1

    args.output_dir.mkdir(parents=True, exist_ok=True)
    args.event_dir.mkdir(parents=True, exist_ok=True)
    stop_event = threading.Event()
    finished_event = threading.Event()
    logger = logging.getLogger("my_livehub.shared_screenshot")

    def on_saved(path: Path) -> None:
        event = args.event_dir / (path.stem + ".json")
        _write_json(event, {"path": str(path)})

    selector = ScreenshotSelector(stop_event, logger, lambda: args.output_dir, on_saved)
    watchdog = threading.Thread(
        target=_shutdown_watchdog,
        args=(args, stop_event, finished_event),
        name="shared-screenshot-shutdown-watchdog",
        daemon=True,
    )
    watchdog.start()
    hotkey = None
    failure_message = ""
    try:
        import keyboard
        hotkey = keyboard.add_hotkey(
            "F1", selector.toggle, suppress=True, trigger_on_release=False
        )
        if hotkey is None:
            raise RuntimeError("keyboard 未返回有效的 F1 热键句柄")
        _write_json(args.status_file, {"state": "ready", "pid": os.getpid(), "launcher_pid": args.launcher_pid})
        while not stop_event.is_set():
            if (
                args.stop_file.exists()
                or not _parent_is_running(args.parent_pid)
                or not _parent_is_running(args.launcher_pid)
            ):
                break
            if args.trigger_file.exists():
                try:
                    args.trigger_file.unlink()
                except OSError:
                    pass
                selector.toggle()
            time.sleep(0.05)
    except Exception as exc:
        failure_message = f"{type(exc).__name__}: {exc}"
        return 1
    finally:
        stop_event.set()
        try:
            selector.cancel()
        except Exception:
            logger.exception("取消截图窗口失败")
        if hotkey is not None:
            try:
                import keyboard
                keyboard.remove_hotkey(hotkey)
            except Exception:
                logger.exception("注销共享 F1 热键失败")
        thread = selector.thread
        if thread is not None and thread.is_alive():
            thread.join(timeout=10.0)
            if thread.is_alive():
                failure_message = failure_message or "截图选择线程未能在 10 秒内结束"
        final_status = {"state": "failed", "message": failure_message, "pid": os.getpid(), "launcher_pid": args.launcher_pid} if failure_message else {"state": "stopped", "pid": os.getpid(), "launcher_pid": args.launcher_pid}
        _write_json(args.status_file, final_status)
        if thread is None or not thread.is_alive():
            finished_event.set()
    return 1 if failure_message else 0


if __name__ == "__main__":
    raise SystemExit(main())
