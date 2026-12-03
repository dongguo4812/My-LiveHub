param(
    [Parameter(Mandatory = $true)]
    [string]$TargetRoot
)

$ErrorActionPreference = 'Stop'
$appRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$installerPath = Join-Path $appRoot 'cache/python-3.12.10-amd64.exe'
$installerUrl = 'https://www.python.org/ftp/python/3.12.10/python-3.12.10-amd64.exe'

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
    if ((Get-PythonVersion $targetPython) -ne '3.12.10') { return $false }
    if (!(Test-Path -LiteralPath $targetPythonw -PathType Leaf)) { return $false }
    foreach ($relative in @('DLLs/_tkinter.pyd', 'tcl', 'Lib/ensurepip', 'Lib/site-packages')) {
        if (!(Test-Path -LiteralPath (Join-Path $TargetRoot $relative))) { return $false }
    }
    return $true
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
$expectedMarker = "3.12.10|$requirementsHash"

if (!(Test-FullPythonRuntime)) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $installerPath) | Out-Null
    if (!(Test-Path -LiteralPath $installerPath -PathType Leaf)) {
        $downloadPath = "$installerPath.download"
        try {
            Invoke-WebRequest -Uri $installerUrl -OutFile $downloadPath -UseBasicParsing
            Move-Item -LiteralPath $downloadPath -Destination $installerPath -Force
        } catch {
            Remove-Item -LiteralPath $downloadPath -Force -ErrorAction SilentlyContinue
            throw "Unable to download official CPython 3.12.10 installer: $($_.Exception.Message)"
        }
    }

    # The previous bootstrap implementation registered its temporary runtime
    # as the machine's per-user CPython 3.12 installation. The official
    # installer then enters Modify mode and ignores TargetDir. Remove only
    # that exact obsolete My-LiveHub registration before installing the
    # runtime into the final directory.
    $pythonRegistryPath = 'HKCU:\Software\Python\PythonCore\3.12\InstallPath'
    $legacyRuntimeRoot = [IO.Path]::GetFullPath((Join-Path $appRoot 'cache/python-bootstrap/cpython-3.12.10')).TrimEnd('\')
    if (Test-Path -LiteralPath $pythonRegistryPath) {
        $registeredInstallPath = [string](Get-Item -LiteralPath $pythonRegistryPath).GetValue('')
        if (![string]::IsNullOrWhiteSpace($registeredInstallPath)) {
            $registeredInstallPath = [IO.Path]::GetFullPath($registeredInstallPath).TrimEnd('\')
            if ([string]::Equals($registeredInstallPath, $legacyRuntimeRoot, [StringComparison]::OrdinalIgnoreCase)) {
                Write-Host "Removing obsolete My-LiveHub Python registration: $registeredInstallPath" -ForegroundColor Yellow
                $uninstallLog = Join-Path $appRoot 'cache/python-3.12.10-uninstall.log'
                $uninstallArguments = '/uninstall /quiet /log "' + $uninstallLog + '"'
                $uninstallProcess = Start-Process -FilePath $installerPath -ArgumentList $uninstallArguments -Wait -PassThru
                if ($uninstallProcess.ExitCode -ne 0) {
                    throw "Unable to uninstall the obsolete My-LiveHub CPython registration (exit code $($uninstallProcess.ExitCode)). See $uninstallLog"
                }
                if (Test-Path -LiteralPath $pythonRegistryPath) {
                    $remainingInstallPath = [string](Get-Item -LiteralPath $pythonRegistryPath).GetValue('')
                    if (![string]::IsNullOrWhiteSpace($remainingInstallPath) -and
                        [string]::Equals([IO.Path]::GetFullPath($remainingInstallPath).TrimEnd('\'), $legacyRuntimeRoot, [StringComparison]::OrdinalIgnoreCase)) {
                        throw "The obsolete My-LiveHub CPython registration remains after uninstall. See $uninstallLog"
                    }
                }
                if (Test-Path -LiteralPath $legacyRuntimeRoot) {
                    Remove-Item -LiteralPath $legacyRuntimeRoot -Recurse -Force
                }
            }
        }
    }

    Write-Host "Installing official CPython 3.12.10 directly into the final runtime directory: $TargetRoot" -ForegroundColor Cyan
    if (Test-Path -LiteralPath $TargetRoot) {
        Remove-Item -LiteralPath $TargetRoot -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $TargetRoot | Out-Null
    $arguments = @(
        '/quiet',
        'InstallAllUsers=0',
        ('TargetDir="' + $TargetRoot + '"'),
        'Include_pip=1',
        'Include_tcltk=1',
        'Include_launcher=0',
        'Include_test=0',
        'PrependPath=0',
        'Shortcuts=0'
    ) -join ' '
    $process = Start-Process -FilePath $installerPath -ArgumentList $arguments -Wait -PassThru
    if ($process.ExitCode -ne 0) {
        throw "CPython 3.12.10 installation failed with exit code $($process.ExitCode)."
    }
    if (!(Test-FullPythonRuntime)) {
        throw "CPython 3.12.10 installation in the final runtime directory is incomplete: $TargetRoot"
    }
    Remove-Item -LiteralPath $installerPath -Force -ErrorAction SilentlyContinue
    Write-Host 'Removed temporary CPython installer after successful installation.' -ForegroundColor DarkGray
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
