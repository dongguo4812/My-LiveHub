@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

echo Checking shared screenshot selector sources...
if not exist "shared_selector_launcher.py" exit /b 1
if not exist "shared_selector_worker.py" exit /b 1
if not exist "screenshot_selector.py" exit /b 1

where python >nul 2>nul
if errorlevel 1 (
  echo Python 3.10+ is required to build the shared screenshot selector.
  exit /b 1
)
python -c "import sys; raise SystemExit(0 if sys.version_info >= (3,10) else 1)"
if errorlevel 1 exit /b 1

echo Checking selector build dependencies...
python -c "import PyInstaller, keyboard, mss, PIL, tkinter"
if errorlevel 1 (
  echo Install dependencies with: python -m pip install -r requirements.txt
  exit /b 1
)

echo Building standalone shared screenshot selector...
python -m PyInstaller --noconfirm --clean --onedir --noconsole --manifest "%~dp0screenshot_selector.manifest" --name "screenshot_selector" --distpath "dist" --workpath "build\selector" --specpath "build" --collect-all PIL --hidden-import keyboard --hidden-import mss --hidden-import tkinter "shared_selector_launcher.py"
if errorlevel 1 exit /b 1

if not exist "dist\screenshot_selector\screenshot_selector.exe" exit /b 1
if not exist "dist\screenshot_selector\_internal" exit /b 1
echo Build complete: dist\screenshot_selector\screenshot_selector.exe
