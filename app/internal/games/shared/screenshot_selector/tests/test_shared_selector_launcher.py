"""Regression tests for the standalone shared screenshot selector launcher."""

import sys
import types
import unittest
from pathlib import Path
from unittest import mock

RUNTIME_DIR = Path(__file__).resolve().parents[1]
if str(RUNTIME_DIR) not in sys.path:
    sys.path.insert(0, str(RUNTIME_DIR))

import shared_selector_launcher as launcher


class SharedSelectorLauncherTests(unittest.TestCase):
    def test_launcher_has_no_dependency_on_retired_hex_backend(self):
        source = Path(launcher.__file__).read_text(encoding="utf-8")
        self.assertNotIn("import main as hex_main", source)
        self.assertNotIn("bar_integration", source)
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


if __name__ == "__main__":
    unittest.main()
