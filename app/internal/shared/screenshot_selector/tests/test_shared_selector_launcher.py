"""Regression tests for the standalone shared screenshot selector launcher."""

import os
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

    def test_elevated_process_gets_independent_pyinstaller_environment(self):
        inherited = {
            "_PYI_APPLICATION_HOME_DIR": r"C:\Temp\_MEI_PARENT",
            "_PYI_PARENT_PROCESS_LEVEL": "1",
            "_MEIPASS2": r"C:\Temp\_MEIPASS_PARENT",
            "PYINSTALLER_RESET_ENVIRONMENT": "0",
        }
        observed = {}

        def shell_execute(*args):
            observed.update({
                key: value
                for key, value in os.environ.items()
                if key.upper().startswith("_PYI_")
                or key.upper() in {"_MEIPASS2", "PYINSTALLER_RESET_ENVIRONMENT"}
            })
            return 33

        with mock.patch.dict(os.environ, inherited, clear=False):
            result = launcher._shell_execute_independent(
                shell_execute, "selector.exe", "--worker", r"C:\app"
            )
            self.assertEqual(result, 33)
            self.assertEqual(observed, {"PYINSTALLER_RESET_ENVIRONMENT": "1"})
            for key, value in inherited.items():
                self.assertEqual(os.environ.get(key), value)

    def test_pyinstaller_environment_is_restored_when_shell_execute_raises(self):
        inherited = {"_PYI_APPLICATION_HOME_DIR": r"C:\Temp\_MEI_PARENT"}

        def fail(*args):
            self.assertNotIn("_PYI_APPLICATION_HOME_DIR", os.environ)
            self.assertEqual(os.environ.get("PYINSTALLER_RESET_ENVIRONMENT"), "1")
            raise OSError("launch failed")

        with mock.patch.dict(os.environ, inherited, clear=False):
            with self.assertRaisesRegex(OSError, "launch failed"):
                launcher._shell_execute_independent(fail, "selector.exe", "", "")
            self.assertEqual(os.environ.get("_PYI_APPLICATION_HOME_DIR"), inherited["_PYI_APPLICATION_HOME_DIR"])
            self.assertNotIn("PYINSTALLER_RESET_ENVIRONMENT", os.environ)


if __name__ == "__main__":
    unittest.main()
