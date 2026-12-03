param(
    [Parameter(Mandatory = $true)]
    [string]$TargetRoot
)

$ErrorActionPreference = 'Stop'
$appRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$sourcePythonCommand = Get-Command python.exe -ErrorAction Stop
$sourcePython = $sourcePythonCommand.Source
$sourceRoot = (& $sourcePython -c "import sys; print(sys.prefix)").Trim()
$sourceVersion = (& $sourcePython -c "import sys; print('.'.join(map(str, sys.version_info[:3])))").Trim()
if ($LASTEXITCODE -ne 0 -or $sourceVersion -ne '3.12.10') {
    throw "Shared runtime requires a full CPython 3.12.10 installation; found '$sourceVersion'."
}
if (!(Test-Path -LiteralPath (Join-Path $sourceRoot 'tcl') -PathType Container)) {
    throw "The source CPython installation does not include Tcl/Tk: $sourceRoot"
}

if (![IO.Path]::IsPathRooted($TargetRoot)) {
    $TargetRoot = Join-Path $appRoot $TargetRoot
}
$TargetRoot = [IO.Path]::GetFullPath($TargetRoot)
$targetPython = Join-Path $TargetRoot 'python.exe'
$markerPath = Join-Path $TargetRoot '.my-livehub-python-runtime'
$ocrRequirements = Join-Path $appRoot 'internal/shared/ocr/runtime/requirements.txt'
$selectorRequirements = Join-Path $appRoot 'internal/shared/screenshot_selector/requirements.txt'
$requirementsText = (Get-Content -LiteralPath $ocrRequirements -Raw) + [Environment]::NewLine + (Get-Content -LiteralPath $selectorRequirements -Raw)
$sha = [Security.Cryptography.SHA256]::Create()
try {
    $requirementsHash = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($requirementsText))).Replace('-', '').ToLowerInvariant()
} finally {
    $sha.Dispose()
}
$expectedMarker = "$sourceVersion|$requirementsHash"
$existingMarker = if (Test-Path -LiteralPath $markerPath) { Get-Content -LiteralPath $markerPath -Raw } else { '' }

if (!(Test-Path -LiteralPath $targetPython -PathType Leaf) -or $existingMarker -notlike "$sourceVersion|*") {
    if (Test-Path -LiteralPath $TargetRoot) {
        Remove-Item -LiteralPath $TargetRoot -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $TargetRoot | Out-Null
    $excluded = @(
        (Join-Path $sourceRoot 'Lib/site-packages'),
        (Join-Path $sourceRoot 'Scripts'),
        (Join-Path $sourceRoot 'Include'),
        (Join-Path $sourceRoot 'share'),
        (Join-Path $sourceRoot 'Tools'),
        (Join-Path $sourceRoot 'libs')
    )
    robocopy $sourceRoot $TargetRoot /E /XD $excluded /XF '*.pyc' /NFL /NDL /NJH /NJS /NC /NS
    $copyExitCode = $LASTEXITCODE
    if ($copyExitCode -ge 8) {
        throw "Copying CPython runtime failed with robocopy exit code $copyExitCode"
    }
    $global:LASTEXITCODE = 0
    New-Item -ItemType Directory -Force -Path (Join-Path $TargetRoot 'Lib/site-packages') | Out-Null
}

if ($existingMarker -ne $expectedMarker) {
    $sitePackages = Join-Path $TargetRoot 'Lib/site-packages'
    if (Test-Path -LiteralPath $sitePackages) {
        Remove-Item -LiteralPath $sitePackages -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $sitePackages | Out-Null
    & $sourcePython -m pip install --disable-pip-version-check --target $sitePackages -r $ocrRequirements -r $selectorRequirements
    if ($LASTEXITCODE -ne 0) {
        throw "Installing shared OCR and screenshot selector Python dependencies failed."
    }
    Set-Content -LiteralPath $markerPath -Value $expectedMarker -NoNewline -Encoding ascii
}

& $targetPython -E -c "import tkinter; tkinter.Tcl(); import PIL, mss, keyboard, rapidocr_onnxruntime, onnxruntime"
if ($LASTEXITCODE -ne 0) {
    throw "Prepared shared CPython runtime failed its Tk/Tcl or dependency import check."
}
if (!(Test-Path -LiteralPath (Join-Path $TargetRoot 'pythonw.exe') -PathType Leaf)) {
    throw "Prepared shared CPython runtime is missing pythonw.exe."
}
Write-Host "Shared CPython runtime ready: $TargetRoot (Python $sourceVersion)" -ForegroundColor Green
