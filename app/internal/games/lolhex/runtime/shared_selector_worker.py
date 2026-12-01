# -*- coding: utf-8 -*-
"""Standalone host for the shared Hex-compatible screenshot selector."""
from __future__ import annotations

import argparse
import json
import logging
import os
import threading
import time
from pathlib import Path

from screenshot_selector import ScreenshotSelector


def _write_json(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(json.dumps(payload, ensure_ascii=False), encoding="utf-8")
    os.replace(temporary, path)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--output-dir", required=True, type=Path)
    parser.add_argument("--event-dir", required=True, type=Path)
    parser.add_argument("--status-file", required=True, type=Path)
    parser.add_argument("--stop-file", required=True, type=Path)
    parser.add_argument("--trigger-file", required=True, type=Path)
    args = parser.parse_args(argv)

    if os.name != "nt":
        _write_json(args.status_file, {"state": "failed", "message": "截图选择器仅支持 Windows"})
        return 1

    args.output_dir.mkdir(parents=True, exist_ok=True)
    args.event_dir.mkdir(parents=True, exist_ok=True)
    stop_event = threading.Event()
    logger = logging.getLogger("my_livehub.shared_screenshot")

    def on_saved(path: Path) -> None:
        event = args.event_dir / (path.stem + ".json")
        _write_json(event, {"path": str(path)})

    selector = ScreenshotSelector(stop_event, logger, lambda: args.output_dir, on_saved)
    hotkey = None
    failure_message = ""
    try:
        import keyboard
        hotkey = keyboard.add_hotkey(
            "F1", selector.toggle, suppress=True, trigger_on_release=False
        )
        if hotkey is None:
            raise RuntimeError("keyboard 未返回有效的 F1 热键句柄")
        _write_json(args.status_file, {"state": "ready", "pid": os.getpid()})
        while not stop_event.is_set():
            if args.stop_file.exists():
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
            thread.join(timeout=1.0)
        final_status = {"state": "failed", "message": failure_message} if failure_message else {"state": "stopped", "pid": os.getpid()}
        _write_json(args.status_file, final_status)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
