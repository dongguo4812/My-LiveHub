@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"
if not exist "worker.py" exit /b 1
where python >nul 2>nul
if errorlevel 1 (
  echo Python 3.10+ is required.
  exit /b 1
)
python -c "import sys; raise SystemExit(0 if sys.version_info >= (3,10) else 1)"
if errorlevel 1 exit /b 1
python -c "import PyInstaller, rapidocr_onnxruntime, onnxruntime"
if errorlevel 1 (
  echo Install dependencies with: python -m pip install -r requirements.txt
  exit /b 1
)
python -m PyInstaller --noconfirm --clean --onedir --console --name "ocr_worker" --collect-all rapidocr_onnxruntime --collect-all onnxruntime "worker.py"
if errorlevel 1 exit /b 1
if not exist "dist\ocr_worker\ocr_worker.exe" exit /b 1
echo Build complete: dist\ocr_worker\ocr_worker.exe
