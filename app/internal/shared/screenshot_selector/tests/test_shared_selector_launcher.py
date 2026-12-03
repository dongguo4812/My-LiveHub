"""Regression tests for the shared screenshot selector's CPython launcher."""

import os
import sys
import tempfile
import types
import unittest
from pathlib import Path
from unittest import mock

RUNTIME_DIR = Path(__file__).resolve().parents[1]
if str(RUNTIME_DIR) not in sys.path:
    sys.path.insert(0, str(RUNTIME_DIR))

import shared_selector_launcher as launcher


class SharedSelectorLauncherTests(unittest.TestCase):
    def test_launcher_has_no_retired_hex_or_pyinstaller_dependency(self):
        source = Path(launcher.__file__).read_text(encoding="utf-8")
        self.assertNotIn("import main as hex_main", source)
        self.assertNotIn("bar_integration", source)
        self.assertNotIn("PyInstaller", source)
        self.assertNotIn("_MEIPASS", source)
        self.assertIn("from shared_selector_worker import main as run_worker", source)

    def test_launcher_delegates_worker_without_backend_entrypoint(self):
        worker_main = mock.Mock(return_value=0)
        worker_module = types.SimpleNamespace(main=worker_main)
        argv = [
            "shared_selector_launcher.py",
            "--shared-selector-worker",
            "--output-dir", "captures",
            "--event-dir", "events",
            "--parent-pid", "42",
        ]
        with (
            mock.patch.object(launcher.os, "name", "nt"),
            mock.patch.object(launcher, "_request_elevation", return_value=-1),
            mock.patch.dict(sys.modules, {"shared_selector_worker": worker_module}),
            mock.patch.object(sys, "argv", argv),
        ):
            self.assertEqual(launcher.main(), 0)
        worker_main.assert_called_once_with([
            "--output-dir", "captures",
            "--event-dir", "events",
            "--parent-pid", "42",
        ])

    def test_elevation_failure_does_not_start_worker(self):
        worker_module = types.SimpleNamespace(main=mock.Mock(return_value=0))
        argv = ["shared_selector_launcher.py", "--status-file", "status.json"]
        with (
            mock.patch.object(launcher.os, "name", "nt"),
            mock.patch.object(launcher, "_request_elevation", return_value=1223),
            mock.patch.dict(sys.modules, {"shared_selector_worker": worker_module}),
            mock.patch.object(sys, "argv", argv),
        ):
            self.assertEqual(launcher.main(), 1223)
        worker_module.main.assert_not_called()

    def test_wait_for_worker_status_requires_registered_worker(self):
        with tempfile.TemporaryDirectory() as directory:
            status = Path(directory) / "status.json"
            args = ["--status-file", str(status)]
            status.write_text('{"state":"ready","pid":123}', encoding="utf-8")
            self.assertEqual(launcher._wait_for_worker_status(args, timeout=0.1), 0)
            status.write_text('{"state":"failed","message":"no admin"}', encoding="utf-8")
            self.assertEqual(launcher._wait_for_worker_status(args, timeout=0.1), 1)

    def test_runas_launch_preserves_environment_and_requests_elevation(self):
        inherited = {
            "MY_LIVEHUB_RUNTIME_MARKER": "preserve-me",
            "MY_LIVEHUB_RUNTIME_MODE": "shared-python",
        }
        observed = {}

        def shell_execute(*args):
            observed["args"] = args
            observed["environment"] = {
                key: value for key, value in os.environ.items()
                if key in inherited
            }
            return 33

        with mock.patch.dict(os.environ, inherited, clear=False):
            result = launcher._shell_execute_runas(
                shell_execute, r"C:\app\pythonw.exe", "--worker", r"C:\app"
            )
            self.assertEqual(result, 33)
            self.assertEqual(observed["args"][1], "runas")
            self.assertEqual(observed["environment"], inherited)
            for key, value in inherited.items():
                self.assertEqual(os.environ.get(key), value)


if __name__ == "__main__":
    unittest.main()
