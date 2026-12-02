"""Standalone application-scoped RapidOCR worker; no game-specific imports."""
from __future__ import annotations

import ctypes
import hmac
import json
import logging
import os
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

log = logging.getLogger("my_livehub.ocr")
_ENGINE = None
_ENGINE_LOCK = threading.Lock()
_TOKEN = ""


class Handler(BaseHTTPRequestHandler):
    server_version = "MyLiveHubOCR/1"

    def _authorized(self) -> bool:
        supplied = self.headers.get("Authorization", "")
        return hmac.compare_digest(supplied, "Bearer " + _TOKEN)

    def _json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:
        if self.path != "/health":
            self._json(404, {"error": "not found"})
        elif not self._authorized():
            self._json(401, {"error": "unauthorized"})
        else:
            self._json(200, {"status": "ready"})

    def do_POST(self) -> None:
        if not self._authorized():
            self._json(401, {"error": "unauthorized"})
            return
        if self.path == "/shutdown":
            self._json(200, {"status": "stopping"})
            threading.Thread(target=self.server.shutdown, daemon=True).start()
            return
        if self.path != "/recognize":
            self._json(404, {"error": "not found"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if length <= 0 or length > 1024 * 1024:
                self._json(413, {"text": "", "lines": [], "error": "invalid request size"})
                return
            payload = json.loads(self.rfile.read(length))
            image_path = Path(str(payload.get("image_path") or "")).expanduser()
            if not image_path.is_absolute() or not image_path.is_file():
                self._json(400, {"text": "", "lines": [], "error": "图片文件不存在或路径无效"})
                return
            with _ENGINE_LOCK:
                rows, _ = _ENGINE(str(image_path))
            lines = []
            for row in rows or []:
                if len(row) < 3:
                    continue
                text = str(row[1]).strip()
                if not text:
                    continue
                try:
                    confidence = float(row[2])
                    points = [{"x": float(point[0]), "y": float(point[1])} for point in row[0]]
                except (TypeError, ValueError, IndexError):
                    continue
                lines.append({"text": text, "confidence": confidence, "box": points})
            lines.sort(key=lambda item: (
                round(sum(point["y"] for point in item["box"]) / max(1, len(item["box"])) / 12),
                min(point["x"] for point in item["box"]),
            ))
            if not lines:
                self._json(200, {"text": "", "lines": [], "error": "未识别到文字"})
                return
            self._json(200, {
                "text": "".join(item["text"] for item in lines),
                "lines": lines,
                "error": "",
            })
        except Exception as exc:
            log.exception("OCR recognition failed")
            self._json(500, {"text": "", "lines": [], "error": f"{type(exc).__name__}: {exc}"})

    def log_message(self, fmt: str, *args) -> None:
        log.info("%s - %s", self.address_string(), fmt % args)


def _parent_is_running(pid: int) -> bool:
    if pid <= 0:
        return True
    if os.name == "nt":
        from ctypes import wintypes
        kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel32.OpenProcess.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
        kernel32.OpenProcess.restype = wintypes.HANDLE
        kernel32.GetExitCodeProcess.argtypes = (wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD))
        kernel32.GetExitCodeProcess.restype = wintypes.BOOL
        kernel32.CloseHandle.argtypes = (wintypes.HANDLE,)
        handle = kernel32.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
        if not handle:
            return ctypes.get_last_error() != 87  # ERROR_INVALID_PARAMETER means the PID exited
        exit_code = wintypes.DWORD()
        ok = kernel32.GetExitCodeProcess(handle, ctypes.byref(exit_code))
        kernel32.CloseHandle(handle)
        return not ok or exit_code.value == 259  # STILL_ACTIVE
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True


def _watch_parent_process(pid: int, stop_event: threading.Event) -> None:
    if pid <= 0:
        return
    while not stop_event.wait(0.25):
        if not _parent_is_running(pid):
            log.warning("parent application exited; terminating orphaned OCR worker")
            # No parent remains to receive a graceful response. Exit the
            # worker process so its OS handles and listener socket are closed.
            os._exit(0)


def main() -> int:
    global _ENGINE, _TOKEN
    host = os.environ.get("MY_LIVEHUB_OCR_WORKER_HOST", "")
    port = int(os.environ.get("MY_LIVEHUB_OCR_WORKER_PORT", "0"))
    _TOKEN = os.environ.get("MY_LIVEHUB_OCR_WORKER_TOKEN", "")
    if host != "127.0.0.1" or not 1 <= port <= 65535 or not _TOKEN:
        raise RuntimeError("invalid OCR worker startup settings")
    parent_pid = int(os.environ.get("MY_LIVEHUB_OCR_WORKER_PARENT_PID", "0"))
    parent_watch_stop = threading.Event()
    parent_watch = threading.Thread(
        target=_watch_parent_process,
        args=(parent_pid, parent_watch_stop),
        name="my-livehub-ocr-parent-watch",
        daemon=True,
    )
    parent_watch.start()
    server = None
    try:
        from rapidocr_onnxruntime import RapidOCR
        cpu_count = os.cpu_count() or 1
        intra = min(cpu_count, max(1, int(os.environ.get("MY_LIVEHUB_OCR_INTRA_THREADS", "2"))))
        inter = min(cpu_count, max(1, int(os.environ.get("MY_LIVEHUB_OCR_INTER_THREADS", "1"))))
        _ENGINE = RapidOCR(intra_op_num_threads=intra, inter_op_num_threads=inter)
        server = ThreadingHTTPServer((host, port), Handler)
        server.daemon_threads = False
        log.info("shared RapidOCR engine ready on 127.0.0.1:%d", port)
        server.serve_forever(poll_interval=0.2)
    finally:
        parent_watch_stop.set()
        parent_watch.join(timeout=1.0)
        if server is not None:
            server.server_close()
    return 0


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    raise SystemExit(main())
