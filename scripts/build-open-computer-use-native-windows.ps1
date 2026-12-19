#requires -Version 7.0
<#
.SYNOPSIS
Builds the Windows native helper (ocu-native-helper.exe) using vswhere, vcvars64.bat,
CMake and MSVC.

.DESCRIPTION
Produces dist/windows/<arch>/ocu-native-helper.exe by default. Only PowerShell is used;
no Bash/macOS tooling is required. The VS installation is located with vswhere and the
build environment is initialized with vcvars64.bat (vcvarsamd64_arm64.bat for arm64).
#>
[CmdletBinding()]
param(
    [ValidateSet('amd64', 'arm64')]
    [string]$Arch = 'amd64',

    [string]$OutputDir = '',

    [switch]$Clean
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
$sourceDir = Join-Path $repoRoot 'apps\OpenComputerUseNativeWindows'

if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $repoRoot "dist\windows\$Arch"
}

$cmakeArch = switch ($Arch) {
    'amd64' { 'x64' }
    'arm64' { 'arm64' }
    default { throw "Unsupported architecture: $Arch" }
}

function Write-Step([string]$Message) {
    Write-Host "[build-native-helper] $Message"
}

function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [Parameter(Mandatory = $true)][string[]]$ArgumentList
    )
    Write-Step ("run: {0} {1}" -f $FilePath, ($ArgumentList -join ' '))
    & $FilePath @ArgumentList
    if ($LASTEXITCODE -ne 0) {
        throw "Command failed with exit code ${LASTEXITCODE}: $FilePath"
    }
}

function Import-VsEnvironment {
    param(
        [Parameter(Mandatory = $true)][string]$VsDevCmd
    )
    Write-Step "vcvars: $VsDevCmd"
    $lines = & cmd.exe /d /c "call `"$VsDevCmd`" >nul 2>&1 && set"
    if ($LASTEXITCODE -ne 0) {
        throw "vcvars failed with exit code ${LASTEXITCODE}: $VsDevCmd"
    }
    $count = 0
    foreach ($line in $lines) {
        if ($line -match '^([^=]+)=(.*)$') {
            Set-Item -Path ("Env:" + $Matches[1]) -Value $Matches[2]
            $count++
        }
    }
    if ($count -eq 0) {
        throw "vcvars produced no environment variables: $VsDevCmd"
    }
    Write-Step "vcvars environment loaded ($count variables)"
}

if (-not (Test-Path -LiteralPath $sourceDir -PathType Container)) {
    throw "Native helper source directory not found: $sourceDir"
}

# 1) Locate Visual Studio with the C++ toolchain via vswhere.
$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
if (-not (Test-Path -LiteralPath $vswhere -PathType Leaf)) {
    throw "vswhere.exe not found at: $vswhere"
}

$vsPath = (& $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath | Select-Object -First 1)
if ([string]::IsNullOrWhiteSpace($vsPath) -or -not (Test-Path -LiteralPath $vsPath -PathType Container)) {
    throw 'No Visual Studio installation with MSVC C++ tools (x86/x64) was found by vswhere.'
}
$vsVersion = (& $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationVersion | Select-Object -First 1)
Write-Step "Visual Studio: $vsPath ($vsVersion)"

$vcvars = Join-Path $vsPath 'VC\Auxiliary\Build\vcvars64.bat'
if ($Arch -eq 'amd64') {
    if (-not (Test-Path -LiteralPath $vcvars -PathType Leaf)) {
        throw "vcvars64.bat not found at: $vcvars"
    }
} else {
    $vcvars = Join-Path $vsPath 'VC\Auxiliary\Build\vcvarsamd64_arm64.bat'
    $msvcRoot = Join-Path $vsPath 'VC\Tools\MSVC'
    $arm64Compiler = Get-ChildItem -Path $msvcRoot -Directory -ErrorAction SilentlyContinue |
        ForEach-Object { Join-Path $_.FullName 'bin\Hostx64\arm64\cl.exe' } |
        Where-Object { Test-Path -LiteralPath $_ -PathType Leaf } |
        Select-Object -First 1
    if (-not (Test-Path -LiteralPath $vcvars -PathType Leaf) -or -not $arm64Compiler) {
        throw "arm64 native toolchain is not installed in this Visual Studio ($vsPath). Use -Arch amd64 or install the MSVC ARM64 build tools."
    }
}

# 2) Locate CMake (PATH, VS-bundled, then default install path).
$cmake = $null
$cmakeCommand = Get-Command cmake.exe -ErrorAction SilentlyContinue
if ($cmakeCommand) {
    $cmake = $cmakeCommand.Source
}
if (-not $cmake) {
    $bundled = Join-Path $vsPath 'Common7\IDE\CommonExtensions\Microsoft\CMake\CMake\bin\cmake.exe'
    if (Test-Path -LiteralPath $bundled -PathType Leaf) { $cmake = $bundled }
}
if (-not $cmake) {
    $defaultCmake = Join-Path $env:ProgramFiles 'CMake\bin\cmake.exe'
    if (Test-Path -LiteralPath $defaultCmake -PathType Leaf) { $cmake = $defaultCmake }
}
if (-not $cmake) {
    throw 'cmake.exe was not found in PATH, the Visual Studio installation, or Program Files\CMake.'
}
$cmakeVersion = (& $cmake --version | Select-Object -First 1)
Write-Step "CMake: $cmake ($cmakeVersion)"

# 3) Pick the Visual Studio generator supported by this CMake.
$helpText = (& $cmake --help) -join "`n"
$generator = $null
$generatorMatches = [regex]::Matches($helpText, '^\s*\*?\s*(Visual Studio \d+ \d{4})\s*=', [System.Text.RegularExpressions.RegexOptions]::Multiline)
if ($generatorMatches.Count -gt 0) {
    $bestNum = -1
    foreach ($m in $generatorMatches) {
        $g = $m.Groups[1].Value
        if ($g -match 'Visual Studio (\d+)') {
            $num = [int]$Matches[1]
            if ($num -gt $bestNum) {
                $bestNum = $num
                $generator = $g
            }
        }
    }
}
if (-not $generator) {
    $major = 0
    if ($vsVersion -match '^(\d+)') { $major = [int]$Matches[1] }
    $generator = switch ($major) {
        18 { 'Visual Studio 18 2026' }
        17 { 'Visual Studio 17 2022' }
        16 { 'Visual Studio 16 2019' }
        default { throw "Could not determine a CMake Visual Studio generator for VS $vsVersion." }
    }
}
Write-Step "Generator: $generator ($cmakeArch)"

# 4) Configure and build.
$buildDir = Join-Path $sourceDir "build\$Arch"
if ($Clean -and (Test-Path -LiteralPath $buildDir)) {
    Write-Step "Removing build directory: $buildDir"
    Remove-Item -LiteralPath $buildDir -Recurse -Force
}
New-Item -ItemType Directory -Path $buildDir -Force | Out-Null

Import-VsEnvironment -VsDevCmd $vcvars

$configureArgs = @(
    '-S', $sourceDir,
    '-B', $buildDir,
    '-G', $generator,
    '-A', $cmakeArch,
    '-DCMAKE_BUILD_TYPE=Release',
    '-DOCU_BUILD_SYNTHETIC_TESTS=ON'
)
Invoke-Native -FilePath $cmake -ArgumentList $configureArgs

$buildArgs = @(
    '--build', $buildDir,
    '--config', 'Release',
    '--target', 'ocu-native-helper',
    '--parallel'
)
Invoke-Native -FilePath $cmake -ArgumentList $buildArgs

$builtExe = Join-Path $buildDir 'Release\ocu-native-helper.exe'
if (-not (Test-Path -LiteralPath $builtExe -PathType Leaf)) {
    throw "Build succeeded but expected executable is missing: $builtExe"
}

# 5) Copy into output directory.
New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null
$outputExe = Join-Path $OutputDir 'ocu-native-helper.exe'
Copy-Item -LiteralPath $builtExe -Destination $outputExe -Force
$hash = (Get-FileHash -LiteralPath $outputExe -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Step "Output: $outputExe"
Write-Step "SHA256: $hash"
