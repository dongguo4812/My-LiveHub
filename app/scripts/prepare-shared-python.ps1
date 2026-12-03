param(
    [Parameter(Mandatory = $true)]
    [string]$TargetRoot
)

$ErrorActionPreference = 'Stop'
$appRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$bootstrapRoot = Join-Path $appRoot 'cache/python-bootstrap/cpython-3.12.10'
$bootstrapPython = Join-Path $bootstrapRoot 'python.exe'
$installerPath = Join-Path (Split-Path $bootstrapRoot -Parent) 'python-3.12.10-amd64.exe'
$installerUrl = 'https://www.python.org/ftp/python/3.12.10/python-3.12.10-amd64.exe'

function Get-PythonVersion([string]$PythonPath) {
    if (!(Test-Path -LiteralPath $PythonPath -PathType Leaf)) { return '' }
    $version = (& $PythonPath -c "import sys; print('.'.join(map(str, sys.version_info[:3])))" 2>$null).Trim()
    if ($LASTEXITCODE -ne 0) { return '' }
    return $version
}

function Test-FullPythonRuntime([string]$PythonPath) {
    if ((Get-PythonVersion $PythonPath) -ne '3.12.10') { return $false }
    $root = (& $PythonPath -c "import sys; print(sys.prefix)" 2>$null).Trim()
    if ($LASTEXITCODE -ne 0) { return $false }
    return (Test-Path -LiteralPath (Join-Path $root 'tcl') -PathType Container)
}

# Prefer the project-managed interpreter. Never replace or modify the user's system Python.
New-Item -ItemType Directory -Force -Path (Split-Path $bootstrapRoot -Parent) | Out-Null
if (!(Test-FullPythonRuntime $bootstrapPython)) {
    $systemPythonCommand = Get-Command python.exe -ErrorAction SilentlyContinue
    $systemPython = if ($systemPythonCommand) { $systemPythonCommand.Source } else { '' }
    if ($systemPython -and (Test-FullPythonRuntime $systemPython)) {
        $sourcePython = $systemPython
    } else {
        Write-Host 'Preparing the project-managed CPython 3.12.10 runtime...' -ForegroundColor Cyan
        if (!(Test-Path -LiteralPath $installerPath -PathType Leaf)) {
            $downloadPath = "$installerPath.download"
            try {
                Invoke-WebRequest -Uri $installerUrl -OutFile $downloadPath -UseBasicParsing
                Move-Item -LiteralPath $downloadPath -Destination $installerPath -Force
            } catch {
                Remove-Item -LiteralPath $downloadPath -Force -ErrorAction SilentlyContinue
                throw "Unable to download the official CPython 3.12.10 installer. Details: $($_.Exception.Message)"
            }
        }

        if (Test-Path -LiteralPath $bootstrapRoot) {
            Remove-Item -LiteralPath $bootstrapRoot -Recurse -Force
        }
        $installArguments = @(
            '/quiet',
            'InstallAllUsers=0',
            ('TargetDir="' + $bootstrapRoot + '"'),
            'Include_pip=1',
            'Include_tcltk=1',
            'Include_launcher=0',
            'Include_test=0',
            'PrependPath=0',
            'Shortcuts=0'
        ) -join ' '
        $installer = Start-Process -FilePath $installerPath -ArgumentList $installArguments -Wait -PassThru
        if ($installer.ExitCode -ne 0) {
            throw "CPython 3.12.10 installation failed with exit code $($installer.ExitCode)."
        }
        if (!(Test-FullPythonRuntime $bootstrapPython)) {
            throw "The project-managed CPython 3.12.10 installation is incomplete or missing Tcl/Tk: $bootstrapRoot"
        }
        $sourcePython = $bootstrapPython
    }
} else {
    $sourcePython = $bootstrapPython
}

$sourceRoot = (& $sourcePython -c "import sys; print(sys.prefix)").Trim()
$sourceVersion = Get-PythonVersion $sourcePython
if ($sourceVersion -ne '3.12.10') {
    throw "Shared runtime requires CPython 3.12.10; found '$sourceVersion'."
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
