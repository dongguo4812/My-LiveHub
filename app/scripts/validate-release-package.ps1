$ErrorActionPreference = "Stop"

$packageRoot = (Resolve-Path "bin/package").Path
$installerPath = (Resolve-Path "bin/My-LiveHub-Setup.exe").Path
$portableZip = (Resolve-Path "bin/My-LiveHub-Portable.zip").Path
$standaloneZip = (Resolve-Path "bin/My-LiveHub-windows-amd64.zip").Path
$checksumFile = (Resolve-Path "bin/SHA256SUMS").Path

function Assert-RequiredFiles {
    param(
        [string]$Root,
        [string[]]$RelativePaths,
        [string]$PackageName
    )

    foreach ($relativePath in $RelativePaths) {
        $path = Join-Path $Root $relativePath
        if (!(Test-Path -LiteralPath $path -PathType Leaf)) {
            throw "$PackageName is missing required file: $relativePath"
        }
        if ((Get-Item -LiteralPath $path).Length -le 0) {
            throw "$PackageName contains an empty required file: $relativePath"
        }
    }
}

$requiredPackageFiles = @(
    "My-LiveHub.exe",
    "lxqjs.dll",
    "modules/shared/python/python.exe",
    "modules/shared/python/pythonw.exe",
    "modules/shared/ocr/runtime/worker.py",
    "modules/shared/screenshot_selector/screenshot_selector.py",
    "modules/shared/screenshot_selector/shared_selector_launcher.py",
    "modules/shared/screenshot_selector/shared_selector_worker.py",
    "modules/shared/python/Lib/site-packages/onnxruntime/capi/onnxruntime_providers_shared.dll"
)


function Assert-NoLegacyRuntimeArtifacts {
    param([string]$Root, [string]$PackageName)

    $legacyPath = Join-Path $Root "modules/lol_hex_display"
    if (Test-Path -LiteralPath $legacyPath) {
        throw "$PackageName contains the obsolete external LOL Hex module directory"
    }
    if (Test-Path -LiteralPath (Join-Path $Root "modules/ocr")) {
        throw "$PackageName contains the obsolete non-shared OCR runtime directory"
    }
    $legacyArtifacts = @(
        "modules/shared/ocr/runtime/ocr_worker.exe",
        "modules/shared/screenshot_selector/screenshot_selector.exe",
        "modules/shared/ocr/runtime/dist",
        "modules/shared/ocr/runtime/_internal",
        "modules/shared/screenshot_selector/dist",
        "modules/shared/screenshot_selector/_internal"
    )
    foreach ($relativePath in $legacyArtifacts) {
        if (Test-Path -LiteralPath (Join-Path $Root $relativePath)) {
            throw "$PackageName contains an obsolete frozen Python artifact: $relativePath"
        }
    }
}

function Assert-DirectoryMatches {
    param([string]$ExpectedRoot, [string]$ActualRoot, [string]$PackageName)

    $expectedPrefix = (Resolve-Path -LiteralPath $ExpectedRoot).Path.TrimEnd([char]92) + [char]92
    $actualPrefix = (Resolve-Path -LiteralPath $ActualRoot).Path.TrimEnd([char]92) + [char]92
    $expectedFiles = @(Get-ChildItem -LiteralPath $ExpectedRoot -Recurse -File -Force |
        ForEach-Object { $_.FullName.Substring($expectedPrefix.Length) } | Sort-Object)
    $actualFiles = @(Get-ChildItem -LiteralPath $ActualRoot -Recurse -File -Force |
        ForEach-Object { $_.FullName.Substring($actualPrefix.Length) } | Sort-Object)

    if (($expectedFiles -join "`n") -cne ($actualFiles -join "`n")) {
        throw "$PackageName runtime file list does not match the assembled modules directory"
    }
    foreach ($relativePath in $expectedFiles) {
        $expectedHash = (Get-FileHash (Join-Path $ExpectedRoot $relativePath) -Algorithm SHA256).Hash
        $actualHash = (Get-FileHash (Join-Path $ActualRoot $relativePath) -Algorithm SHA256).Hash
        if ($expectedHash -ne $actualHash) {
            throw "$PackageName runtime file differs from the assembled modules directory: $relativePath"
        }
    }
}

function Assert-SharedPythonRuntime {
    param([string]$Root, [string]$PackageName)

    $pythonRoot = Join-Path $Root "modules/shared/python"
    $python = Join-Path $pythonRoot "python.exe"
    $pythonw = Join-Path $pythonRoot "pythonw.exe"
    if (!(Test-Path -LiteralPath $python -PathType Leaf) -or !(Test-Path -LiteralPath $pythonw -PathType Leaf)) {
        throw "$PackageName is missing the bundled CPython interpreter pair"
    }
    $sitePackages = Join-Path $pythonRoot "Lib/site-packages"
    $dllRoot = Join-Path $pythonRoot "DLLs"
    $tkinterModule = @(Get-ChildItem -LiteralPath $dllRoot -File -Filter "_tkinter*.pyd")
    $tclLibraries = @(Get-ChildItem -LiteralPath $dllRoot -File -Filter "tcl*.dll")
    $tkLibraries = @(Get-ChildItem -LiteralPath $dllRoot -File -Filter "tk*.dll")
    if ($tkinterModule.Count -lt 1 -or $tclLibraries.Count -lt 1 -or $tkLibraries.Count -lt 1) {
        throw "$PackageName is missing the CPython Tk/Tcl native runtime files"
    }
    $models = @(Get-ChildItem -LiteralPath $sitePackages -Recurse -File -Filter "*.onnx")
    if ($models.Count -lt 2) {
        throw "$PackageName is missing the bundled OCR ONNX models"
    }
    $nativeRuntime = Join-Path $sitePackages "onnxruntime/capi/onnxruntime_providers_shared.dll"
    if (!(Test-Path -LiteralPath $nativeRuntime -PathType Leaf)) {
        throw "$PackageName is missing the ONNX Runtime native dependency"
    }

    $pythonEnvironmentNames = @(
        "PYTHONHOME",
        "PYTHONPATH",
        "PYTHONUSERBASE",
        "PYTHONNOUSERSITE",
        "PYTHONDONTWRITEBYTECODE"
    )
    $previousPythonEnvironment = @{}
    foreach ($name in $pythonEnvironmentNames) {
        $previousPythonEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, "Process")
    }
    try {
        $env:PYTHONHOME = $pythonRoot
        Remove-Item Env:PYTHONPATH -ErrorAction SilentlyContinue
        Remove-Item Env:PYTHONUSERBASE -ErrorAction SilentlyContinue
        $env:PYTHONNOUSERSITE = "1"
        $env:PYTHONDONTWRITEBYTECODE = "1"

        & $python -c "import sys, tkinter; assert sys.version_info[:3] == (3, 12, 10); tkinter.Tcl(); import PIL, mss, keyboard, rapidocr_onnxruntime, onnxruntime"
        if ($LASTEXITCODE -ne 0) {
            throw "$PackageName bundled CPython cannot import Tk/Tcl and the shared Python dependencies"
        }
        $pythonwProcess = Start-Process -FilePath $pythonw -ArgumentList '-c "import tkinter; tkinter.Tcl(); import keyboard"' -Wait -PassThru -WindowStyle Hidden
        if ($pythonwProcess.ExitCode -ne 0) {
            throw "$PackageName bundled pythonw.exe failed its hidden interpreter smoke test"
        }
        & $python (Join-Path $PSScriptRoot "validate_shared_python_runtime.py") --python-root $pythonRoot --ocr-worker (Join-Path $Root "modules/shared/ocr/runtime/worker.py") --screenshot-root (Join-Path $Root "modules/shared/screenshot_selector")
        if ($LASTEXITCODE -ne 0) {
            throw "$PackageName bundled Python OCR worker failed its startup/health/shutdown smoke test"
        }
    } finally {
        foreach ($name in $pythonEnvironmentNames) {
            $previousValue = $previousPythonEnvironment[$name]
            if ($null -eq $previousValue) {
                Remove-Item "Env:$name" -ErrorAction SilentlyContinue
            } else {
                Set-Item "Env:$name" -Value $previousValue
            }
        }
    }
}

Assert-RequiredFiles -Root $packageRoot -RelativePaths $requiredPackageFiles -PackageName "Assembled package"
Assert-SharedPythonRuntime -Root $packageRoot -PackageName "Assembled package"
Assert-NoLegacyRuntimeArtifacts -Root $packageRoot -PackageName "Assembled package"

$expectedAssets = @(
    "My-LiveHub-Portable.zip",
    "My-LiveHub-Setup.exe",
    "My-LiveHub-windows-amd64.zip"
)
$checksumLines = Get-Content -LiteralPath $checksumFile
if ($checksumLines.Count -ne $expectedAssets.Count) {
    throw "SHA256SUMS must contain exactly $($expectedAssets.Count) asset entries"
}
foreach ($assetName in $expectedAssets) {
    $matches = @($checksumLines | Where-Object { $_ -match ("^[0-9a-fA-F]{64}\s+" + [regex]::Escape($assetName) + "$") })
    if ($matches.Count -ne 1) {
        throw "SHA256SUMS must contain exactly one valid entry for $assetName"
    }
    $expectedHash = ($matches[0] -split "\s+")[0].ToLowerInvariant()
    $actualHash = (Get-FileHash (Join-Path "bin" $assetName) -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $expectedHash) {
        throw "SHA256 mismatch for $assetName"
    }
}

$tempRoot = Join-Path $env:RUNNER_TEMP ("mylivehub-package-validation-" + [guid]::NewGuid().ToString("N"))
$portableRoot = Join-Path $tempRoot "portable"
$installRoot = Join-Path $tempRoot "installed"
New-Item -ItemType Directory -Force -Path $portableRoot, $installRoot | Out-Null

try {
    Expand-Archive -LiteralPath $portableZip -DestinationPath $portableRoot -Force
    $portableAppRoot = Join-Path $portableRoot "My-LiveHub"
    if (!(Test-Path -LiteralPath (Join-Path $portableAppRoot ".my-livehub-portable") -PathType Leaf)) {
        throw "Portable ZIP is missing its package marker or has an unexpected root directory"
    }
    Assert-RequiredFiles -Root $portableAppRoot -RelativePaths $requiredPackageFiles -PackageName "Portable ZIP"
    Assert-SharedPythonRuntime -Root $portableAppRoot -PackageName "Portable ZIP"
    Assert-NoLegacyRuntimeArtifacts -Root $portableAppRoot -PackageName "Portable ZIP"

    $standaloneExtractRoot = Join-Path $tempRoot "standalone"
    New-Item -ItemType Directory -Force -Path $standaloneExtractRoot | Out-Null
    Expand-Archive -LiteralPath $standaloneZip -DestinationPath $standaloneExtractRoot -Force
    $standaloneAppRoot = Join-Path $standaloneExtractRoot "My-LiveHub"
    if (!(Test-Path -LiteralPath (Join-Path $standaloneAppRoot ".my-livehub-standalone") -PathType Leaf)) {
        throw "Standalone runtime ZIP is missing its package marker or has an unexpected root directory"
    }
    Assert-RequiredFiles -Root $standaloneAppRoot -RelativePaths $requiredPackageFiles -PackageName "Standalone runtime ZIP"
    Assert-SharedPythonRuntime -Root $standaloneAppRoot -PackageName "Standalone runtime ZIP"
    Assert-NoLegacyRuntimeArtifacts -Root $standaloneAppRoot -PackageName "Standalone runtime ZIP"
    Assert-DirectoryMatches -ExpectedRoot (Join-Path $packageRoot "modules") -ActualRoot (Join-Path $standaloneAppRoot "modules") -PackageName "Standalone runtime ZIP"
    if ((Get-FileHash (Join-Path $packageRoot "My-LiveHub.exe") -Algorithm SHA256).Hash -ne
        (Get-FileHash (Join-Path $standaloneAppRoot "My-LiveHub.exe") -Algorithm SHA256).Hash) {
        throw "Standalone ZIP executable does not match the assembled executable"
    }
    if ((Get-FileHash (Join-Path $packageRoot "lxqjs.dll") -Algorithm SHA256).Hash -ne
        (Get-FileHash (Join-Path $standaloneAppRoot "lxqjs.dll") -Algorithm SHA256).Hash) {
        throw "Standalone ZIP QuickJS runtime does not match the assembled runtime"
    }

    $installProcess = Start-Process -FilePath $installerPath -ArgumentList @(
        "/VERYSILENT",
        "/SUPPRESSMSGBOXES",
        "/NORESTART",
        "/SP-",
        "/DIR=$installRoot"
    ) -Wait -PassThru
    if ($installProcess.ExitCode -ne 0) {
        throw "Silent installer validation failed with exit code $($installProcess.ExitCode)"
    }

    Assert-RequiredFiles -Root $installRoot -RelativePaths $requiredPackageFiles -PackageName "Installed application"
    Assert-SharedPythonRuntime -Root $installRoot -PackageName "Installed application"
    Assert-NoLegacyRuntimeArtifacts -Root $installRoot -PackageName "Installed application"
    if (!(Test-Path -LiteralPath (Join-Path $installRoot ".my-livehub-installed") -PathType Leaf)) {
        throw "Installer did not complete its post-install marker step"
    }

    Write-Host "Release package validation passed: assembled directory, portable ZIP, standalone runtime ZIP, installer contents, and SHA256SUMS."
}
finally {
    Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
}
