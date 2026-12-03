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
    "modules/ocr/dist/ocr_worker/ocr_worker.exe",
    "modules/ocr/dist/ocr_worker/_internal/onnxruntime/capi/onnxruntime_providers_shared.dll",
    "modules/shared/screenshot_selector/dist/screenshot_selector/screenshot_selector.exe"
)


function Assert-NoLegacyHexModuleDirectory {
    param([string]$Root, [string]$PackageName)

    $legacyPath = Join-Path $Root "modules/lol_hex_display"
    if (Test-Path -LiteralPath $legacyPath) {
        throw "$PackageName contains the obsolete external LOL Hex module directory"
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

function Assert-OCRRuntime {
    param([string]$Root, [string]$PackageName)

    $workerRoot = Join-Path $Root "modules/ocr/dist/ocr_worker"
    $internalRoot = Join-Path $workerRoot "_internal"
    if (!(Test-Path -LiteralPath $internalRoot -PathType Container)) {
        throw "$PackageName is missing the OCR Worker PyInstaller runtime directory"
    }
    $models = @(Get-ChildItem -LiteralPath $internalRoot -Recurse -File -Filter "*.onnx")
    if ($models.Count -lt 2) {
        throw "$PackageName is missing the bundled OCR ONNX models"
    }
    $nativeRuntime = Join-Path $internalRoot "onnxruntime/capi/onnxruntime_providers_shared.dll"
    if (!(Test-Path -LiteralPath $nativeRuntime -PathType Leaf)) {
        throw "$PackageName is missing the ONNX Runtime native dependency"
    }
}

Assert-RequiredFiles -Root $packageRoot -RelativePaths $requiredPackageFiles -PackageName "Assembled package"
Assert-OCRRuntime -Root $packageRoot -PackageName "Assembled package"
$selectorRuntime = Join-Path $packageRoot "modules/shared/screenshot_selector/dist/screenshot_selector"
if (!(Test-Path -LiteralPath (Join-Path $selectorRuntime "_internal") -PathType Container)) {
    throw "Assembled package is missing the screenshot selector PyInstaller onedir runtime"
}
Assert-NoLegacyHexModuleDirectory -Root $packageRoot -PackageName "Assembled package"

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
    Assert-OCRRuntime -Root $portableAppRoot -PackageName "Portable ZIP"
    Assert-NoLegacyHexModuleDirectory -Root $portableAppRoot -PackageName "Portable ZIP"

    $standaloneExtractRoot = Join-Path $tempRoot "standalone"
    New-Item -ItemType Directory -Force -Path $standaloneExtractRoot | Out-Null
    Expand-Archive -LiteralPath $standaloneZip -DestinationPath $standaloneExtractRoot -Force
    $standaloneAppRoot = Join-Path $standaloneExtractRoot "My-LiveHub"
    if (!(Test-Path -LiteralPath (Join-Path $standaloneAppRoot ".my-livehub-standalone") -PathType Leaf)) {
        throw "Standalone runtime ZIP is missing its package marker or has an unexpected root directory"
    }
    Assert-RequiredFiles -Root $standaloneAppRoot -RelativePaths $requiredPackageFiles -PackageName "Standalone runtime ZIP"
    Assert-OCRRuntime -Root $standaloneAppRoot -PackageName "Standalone runtime ZIP"
    Assert-NoLegacyHexModuleDirectory -Root $standaloneAppRoot -PackageName "Standalone runtime ZIP"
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
    Assert-OCRRuntime -Root $installRoot -PackageName "Installed application"
    Assert-NoLegacyHexModuleDirectory -Root $installRoot -PackageName "Installed application"
    if (!(Test-Path -LiteralPath (Join-Path $installRoot ".my-livehub-installed") -PathType Leaf)) {
        throw "Installer did not complete its post-install marker step"
    }

    Write-Host "Release package validation passed: assembled directory, portable ZIP, standalone runtime ZIP, installer contents, and SHA256SUMS."
}
finally {
    Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
}
