param(
    [Parameter(Mandatory = $true)]
    [string]$TargetRoot
)

$ErrorActionPreference = 'Stop'
$appRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
# Remove artifacts left by the superseded python.org Windows installer flow.
$legacyInstallerCache = @(
    (Join-Path $appRoot 'cache/python-3.12.10-amd64.exe'),
    (Join-Path $appRoot 'cache/python-3.12.10-amd64.exe.download'),
    (Join-Path $appRoot 'cache/python-3.12.10-uninstall.log'),
    (Join-Path $appRoot 'cache/python-install.log')
)
foreach ($legacyArtifact in $legacyInstallerCache) {
    Remove-Item -LiteralPath $legacyArtifact -Force -ErrorAction SilentlyContinue
}
$pythonVersion = '3.12.10'
$pythonBuildDate = '20250409'
$archiveName = "cpython-$pythonVersion+$pythonBuildDate-x86_64-pc-windows-msvc-install_only_stripped.tar.gz"
$archiveUrl = "https://github.com/astral-sh/python-build-standalone/releases/download/$pythonBuildDate/$archiveName"
$checksumUrl = "$archiveUrl.sha256"

if (![IO.Path]::IsPathRooted($TargetRoot)) {
    $TargetRoot = Join-Path $appRoot $TargetRoot
}
$TargetRoot = [IO.Path]::GetFullPath($TargetRoot)
$targetPython = Join-Path $TargetRoot 'python.exe'
$targetPythonw = Join-Path $TargetRoot 'pythonw.exe'
$markerPath = Join-Path $TargetRoot '.my-livehub-python-runtime'
$ocrRequirements = Join-Path $appRoot 'internal/shared/ocr/runtime/requirements.txt'
$selectorRequirements = Join-Path $appRoot 'internal/shared/screenshot_selector/requirements.txt'

function Get-PythonVersion([string]$PythonPath) {
    if (!(Test-Path -LiteralPath $PythonPath -PathType Leaf)) { return '' }
    $version = (& $PythonPath -E -c "import sys; print('.'.join(map(str, sys.version_info[:3])))" 2>$null)
    if ($LASTEXITCODE -ne 0) { return '' }
    return ([string]$version).Trim()
}

function Test-FullPythonRuntime {
    if ((Get-PythonVersion $targetPython) -ne $pythonVersion) { return $false }
    if (!(Test-Path -LiteralPath $targetPythonw -PathType Leaf)) { return $false }
    foreach ($relative in @('DLLs/_tkinter.pyd', 'Lib/site-packages/pip/__init__.py')) {
        if (!(Test-Path -LiteralPath (Join-Path $TargetRoot $relative) -PathType Leaf)) { return $false }
    }
    if (!(Test-Path -LiteralPath (Join-Path $TargetRoot 'tcl') -PathType Container)) { return $false }
    & $targetPython -E -c "import tkinter; tkinter.Tcl(); import pip"
    return ($LASTEXITCODE -eq 0)
}

foreach ($required in @($ocrRequirements, $selectorRequirements)) {
    if (!(Test-Path -LiteralPath $required -PathType Leaf)) {
        throw "Shared Python dependency manifest is missing: $required"
    }
}

$requirementsText = (Get-Content -LiteralPath $ocrRequirements -Raw) + "`n" + (Get-Content -LiteralPath $selectorRequirements -Raw)
$sha = [Security.Cryptography.SHA256]::Create()
try {
    $requirementsHash = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($requirementsText))).Replace('-', '').ToLowerInvariant()
} finally {
    $sha.Dispose()
}
$expectedMarker = "$pythonVersion|$requirementsHash"

if (!(Test-FullPythonRuntime)) {
    $stagingRoot = Join-Path ([IO.Path]::GetTempPath()) ("My-LiveHub-CPython-" + [guid]::NewGuid().ToString('N'))
    $archivePath = Join-Path $stagingRoot $archiveName
    $checksumPath = "$archivePath.sha256"
    $extractRoot = Join-Path $stagingRoot 'extract'
    try {
        New-Item -ItemType Directory -Force -Path $stagingRoot, $extractRoot | Out-Null
        Write-Host "Downloading relocatable CPython $pythonVersion archive..." -ForegroundColor Cyan
        Invoke-WebRequest -Uri $archiveUrl -OutFile $archivePath -UseBasicParsing
        Invoke-WebRequest -Uri $checksumUrl -OutFile $checksumPath -UseBasicParsing

        $checksumText = Get-Content -LiteralPath $checksumPath -Raw
        $checksumMatch = [regex]::Match($checksumText, '(?i)\b[0-9a-f]{64}\b')
        if (!$checksumMatch.Success) {
            throw "CPython archive checksum file is invalid: $checksumUrl"
        }
        $actualHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash
        if (![string]::Equals($actualHash, $checksumMatch.Value, [StringComparison]::OrdinalIgnoreCase)) {
            throw "CPython $pythonVersion archive SHA256 verification failed."
        }

        $tar = Get-Command tar.exe -ErrorAction Stop
        & $tar.Source -xzf $archivePath -C $extractRoot
        if ($LASTEXITCODE -ne 0) {
            throw "Unable to extract relocatable CPython archive (tar exit code $LASTEXITCODE)."
        }

        $extractedPythonRoot = Join-Path $extractRoot 'python'
        if (!(Test-Path -LiteralPath (Join-Path $extractedPythonRoot 'python.exe') -PathType Leaf)) {
            throw "CPython archive does not contain the expected python/python.exe layout: $archiveName"
        }

        if (Test-Path -LiteralPath $TargetRoot) {
            Remove-Item -LiteralPath $TargetRoot -Recurse -Force
        }
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $TargetRoot) | Out-Null
        Move-Item -LiteralPath $extractedPythonRoot -Destination $TargetRoot
        if (!(Test-FullPythonRuntime)) {
            throw "Extracted CPython $pythonVersion runtime is incomplete at the final directory: $TargetRoot"
        }
        Write-Host "Relocatable CPython $pythonVersion extracted directly into its final runtime directory." -ForegroundColor Green
    } finally {
        Remove-Item -LiteralPath $stagingRoot -Recurse -Force -ErrorAction SilentlyContinue
    }
}

$existingMarker = if (Test-Path -LiteralPath $markerPath -PathType Leaf) {
    (Get-Content -LiteralPath $markerPath -Raw).Trim()
} else { '' }

if ($existingMarker -ne $expectedMarker) {
    $sitePackages = Join-Path $TargetRoot 'Lib/site-packages'
    # Keep only pip's installer bootstrap; all application dependencies are
    # recreated from the two shared-service manifests below.
    Get-ChildItem -LiteralPath $sitePackages -Force |
        Where-Object { $_.Name -notmatch '^(pip($|-)|setuptools($|-)|pkg_resources($|-)|wheel($|-))' } |
        Remove-Item -Recurse -Force

    & $targetPython -E -m pip install --upgrade --disable-pip-version-check --no-warn-script-location --target $sitePackages -r $ocrRequirements -r $selectorRequirements
    if ($LASTEXITCODE -ne 0) {
        throw 'Installing shared OCR and screenshot selector dependencies failed.'
    }

    & $targetPython -E -c "import tkinter; tkinter.Tcl(); import PIL, mss, keyboard, rapidocr_onnxruntime, onnxruntime"
    if ($LASTEXITCODE -ne 0) {
        throw 'Prepared CPython runtime failed its Tk/Tcl or shared dependency import check.'
    }
    Set-Content -LiteralPath $markerPath -Value $expectedMarker -NoNewline -Encoding ascii
}

& $targetPython -E -c "import tkinter; tkinter.Tcl(); import PIL, mss, keyboard, rapidocr_onnxruntime, onnxruntime"
if ($LASTEXITCODE -ne 0) { throw 'Shared CPython runtime validation failed.' }
if (!(Test-Path -LiteralPath $targetPythonw -PathType Leaf)) { throw 'Shared CPython runtime is missing pythonw.exe.' }
Write-Host "Shared CPython runtime ready in its final directory: $TargetRoot (Python 3.12.10)" -ForegroundColor Green
