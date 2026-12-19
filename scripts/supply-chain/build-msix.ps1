#requires -Version 7.0
<#
.SYNOPSIS
Builds (or statically validates) a per-user MSIX package layout for the Windows realtime MVP.

.DESCRIPTION
Stages already-built artifacts from dist/windows/<arch> together with the MSIX manifest,
placeholder logo assets and the Electron reference host sources, then calls makeappx.exe and
signtool.exe when available. This script never downloads tools, never stores secrets, and
requires an explicit code-signing certificate for any signed package. Pass -Unsigned only for
an explicitly unsigned development package, and -ValidateOnly for static checks that do not
invoke makeappx.exe or signtool.exe.

The staged Electron reference host contains the application sources only; the Electron runtime
binary is not bundled by this script. The native helper (ocu-native-helper.exe) is staged
side-by-side with open-computer-use.exe, matching the dist/windows/<arch> layout.
#>
[CmdletBinding()]
param(
    [ValidateSet('amd64', 'arm64')]
    [string]$Arch = 'amd64',

    [string]$DistDir = '',

    [string]$OutDir = '',

    [string]$StageDir = '',

    [string]$Version = '',

    [string]$Publisher = '',

    [string]$CertThumbprint = '',

    [string]$CertPath = '',

    [string]$CertPasswordEnvVar = 'OCU_MSIX_CERT_PASSWORD',

    [string]$TimestampUrl = '',

    [switch]$Unsigned,

    [switch]$ValidateOnly,

    [switch]$Clean
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Write-Step([string]$Message) {
    Write-Host "[build-msix] $Message"
}

function Fail([string]$Message) {
    throw $Message
}

function Assert-Condition {
    param(
        [bool]$Condition,
        [string]$Message
    )
    if (-not $Condition) {
        Fail $Message
    }
}

function Get-MsixVersion {
    param([string]$RawVersion)
    if ($RawVersion -notmatch '^(\d+)\.(\d+)\.(\d+)(?:\.(\d+))?$') {
        Fail "Version '$RawVersion' is not a valid MSIX version (expected MAJOR.MINOR.PATCH or MAJOR.MINOR.PATCH.BUILD)."
    }
    $build = 0
    if ($Matches.ContainsKey(4) -and -not [string]::IsNullOrWhiteSpace($Matches[4])) {
        $build = [int]$Matches[4]
    }
    $parts = @([int]$Matches[1], [int]$Matches[2], [int]$Matches[3], $build)
    foreach ($part in $parts) {
        if ($part -lt 0 -or $part -gt 65535) {
            Fail "MSIX version component out of range (0-65535): $RawVersion"
        }
    }
    return ($parts -join '.')
}

function Assert-RelativeStagePath {
    param(
        [string]$RelativePath,
        [string]$Label
    )
    Assert-Condition (-not [string]::IsNullOrWhiteSpace($RelativePath)) "$Label must not be empty."
    Assert-Condition (-not [System.IO.Path]::IsPathRooted($RelativePath)) "$Label must be a relative path."
    $segments = $RelativePath -split '[\\/]+'
    Assert-Condition (-not ($segments -contains '..')) "$Label must not contain '..'."
}

function Find-SdkTool {
    param([Parameter(Mandatory = $true)][string]$ToolName)
    $command = Get-Command $ToolName -ErrorAction SilentlyContinue
    if ($null -ne $command) {
        return $command.Source
    }
    $programFilesX86 = [Environment]::GetFolderPath([Environment+SpecialFolder]::ProgramFilesX86)
    $binRoot = Join-Path $programFilesX86 'Windows Kits\10\bin'
    if (Test-Path -LiteralPath $binRoot -PathType Container) {
        $directories = Get-ChildItem -LiteralPath $binRoot -Directory | Sort-Object Name -Descending
        foreach ($directory in $directories) {
            $candidate = Join-Path $directory.FullName ("x64\" + $ToolName)
            if (Test-Path -LiteralPath $candidate -PathType Leaf) {
                return $candidate
            }
        }
    }
    return $null
}

function Get-ManifestAssetPaths {
    param([System.Xml.XmlDocument]$Document)
    $attributeNames = @('Logo', 'Square150x150Logo', 'Square44x44Logo', 'Wide310x150Logo', 'Square310x310Logo', 'StoreLogo')
    $result = New-Object System.Collections.Generic.List[string]
    foreach ($node in $Document.SelectNodes('//*')) {
        foreach ($attributeName in $attributeNames) {
            $value = $node.GetAttribute($attributeName)
            if (-not [string]::IsNullOrWhiteSpace($value)) {
                $result.Add(($value -replace '/', '\'))
            }
        }
    }
    return @($result | Sort-Object -Unique)
}

function Get-ElectronHostFiles {
    param(
        [string]$SourceDir,
        [string[]]$ExcludedDirectories
    )
    $excluded = @($ExcludedDirectories | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    $files = New-Object System.Collections.Generic.List[object]
    foreach ($file in Get-ChildItem -LiteralPath $SourceDir -Recurse -File -Force | Sort-Object FullName) {
        $relative = [System.IO.Path]::GetRelativePath($SourceDir, $file.FullName).Replace('\', '/')
        $skip = $false
        foreach ($part in $relative.Split('/')) {
            if ($excluded -contains $part) {
                $skip = $true
                break
            }
        }
        if ($skip) {
            continue
        }
        $files.Add([pscustomobject]@{ Relative = $relative; Source = $file.FullName })
    }
    return $files
}

function Resolve-SigningCertificate {
    param(
        [string]$Thumbprint,
        [string]$Path,
        [string]$PasswordEnvVar
    )
    if (-not [string]::IsNullOrWhiteSpace($Path)) {
        $resolved = [System.IO.Path]::GetFullPath($Path)
        Assert-Condition (Test-Path -LiteralPath $resolved -PathType Leaf) "Certificate file not found: $Path"
        # The PFX password is read from the environment as a SecureString and
        # used only for Import-PfxCertificate. It is never placed on signtool's
        # argv; signtool signs by /sha1 thumbprint from CurrentUser\My.
        $password = [Environment]::GetEnvironmentVariable($PasswordEnvVar)
        Assert-Condition (-not [string]::IsNullOrWhiteSpace($password)) "Environment variable $PasswordEnvVar must contain the PFX password for -CertPath."
        $securePassword = $null
        try {
            $securePassword = ConvertTo-SecureString -String $password -AsPlainText -Force
        } catch {
            Fail ("Unable to convert the PFX password from {0} to a SecureString." -f $PasswordEnvVar)
        }
        $imported = $null
        try {
            $imported = Import-PfxCertificate -FilePath $resolved -CertStoreLocation 'Cert:\CurrentUser\My' -Password $securePassword -ErrorAction Stop
        } catch {
            Fail ("Unable to import PFX certificate from {0}: {1}" -f $Path, $_.Exception.Message)
        }
        $importedThumbprint = ([string]$imported.Thumbprint).Replace(' ', '').ToUpperInvariant()
        if (-not $imported.HasPrivateKey) {
            try {
                Remove-Item -LiteralPath ("Cert:\CurrentUser\My\" + $importedThumbprint) -Force -ErrorAction SilentlyContinue
            } catch {
                # Best-effort cleanup before failing closed.
            }
            Fail 'Certificate imported from -CertPath does not contain a private key.'
        }
        return [pscustomobject]@{
            Certificate = $imported
            Thumbprint = $importedThumbprint
            ImportedThumbprint = $importedThumbprint
        }
    }
    $normalized = $Thumbprint.Replace(' ', '').ToUpperInvariant()
    Assert-Condition ($normalized -match '^[0-9A-F]{40}$') 'CertThumbprint must be a 40-character SHA-1 thumbprint.'
    $certificate = Get-Item -LiteralPath ("Cert:\CurrentUser\My\" + $normalized) -ErrorAction SilentlyContinue
    Assert-Condition ($null -ne $certificate) "Code-signing certificate $normalized was not found in Cert:\CurrentUser\My."
    if (-not $certificate.HasPrivateKey) {
        Fail "Certificate $normalized does not contain a private key."
    }
    return [pscustomobject]@{
        Certificate = $certificate
        Thumbprint = $normalized
        ImportedThumbprint = $null
    }
}

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$layoutPath = Join-Path $repoRoot 'packaging\windows\package-layout.json'
$manifestTemplatePath = Join-Path $repoRoot 'packaging\windows\AppxManifest.xml'
$assetsSourceDir = Join-Path $repoRoot 'packaging\windows\Assets'
$pluginManifestPath = Join-Path $repoRoot 'plugins\open-computer-use\.codex-plugin\plugin.json'

Assert-Condition (Test-Path -LiteralPath $layoutPath -PathType Leaf) "Package layout definition not found: $layoutPath"
Assert-Condition (Test-Path -LiteralPath $manifestTemplatePath -PathType Leaf) "MSIX manifest template not found: $manifestTemplatePath"
Assert-Condition (Test-Path -LiteralPath $assetsSourceDir -PathType Container) "MSIX logo assets directory not found: $assetsSourceDir"

if ([string]::IsNullOrWhiteSpace($DistDir)) {
    $DistDir = Join-Path $repoRoot "dist\windows\$Arch"
}
if ([string]::IsNullOrWhiteSpace($OutDir)) {
    $OutDir = Join-Path $repoRoot "dist\msix\$Arch"
}
if ([string]::IsNullOrWhiteSpace($StageDir)) {
    $StageDir = Join-Path $OutDir 'stage'
}
$DistDir = [System.IO.Path]::GetFullPath($DistDir)
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
$StageDir = [System.IO.Path]::GetFullPath($StageDir)

$layout = Get-Content -LiteralPath $layoutPath -Raw | ConvertFrom-Json
$layoutIdentityName = [string]$layout.identityName
Assert-Condition (-not [string]::IsNullOrWhiteSpace($layoutIdentityName)) 'package-layout.json is missing identityName.'
$archProperty = $layout.msixArchitectureMap.PSObject.Properties[$Arch]
Assert-Condition ($null -ne $archProperty) "package-layout.json has no MSIX architecture mapping for $Arch."
$msixArch = [string]$archProperty.Value
Assert-Condition ($msixArch -in @('x64', 'arm64')) "Unsupported MSIX architecture mapping: $msixArch"

if ([string]::IsNullOrWhiteSpace($Version)) {
    Assert-Condition (Test-Path -LiteralPath $pluginManifestPath -PathType Leaf) "Plugin manifest not found: $pluginManifestPath"
    $plugin = Get-Content -LiteralPath $pluginManifestPath -Raw | ConvertFrom-Json
    $Version = [string]$plugin.version
}
$msixVersion = Get-MsixVersion $Version

$manifestDoc = [System.Xml.XmlDocument]::new()
$manifestDoc.Load($manifestTemplatePath)

$identity = $manifestDoc.SelectSingleNode("/*[local-name()='Package']/*[local-name()='Identity']")
Assert-Condition ($null -ne $identity) 'AppxManifest.xml is missing Package/Identity.'
Assert-Condition ($identity.GetAttribute('Name') -eq $layoutIdentityName) 'AppxManifest.xml Identity Name does not match package-layout.json.'
$identity.SetAttribute('Version', $msixVersion)
$identity.SetAttribute('ProcessorArchitecture', $msixArch)
if (-not [string]::IsNullOrWhiteSpace($Publisher)) {
    $identity.SetAttribute('Publisher', $Publisher.Trim())
}
Assert-Condition (-not [string]::IsNullOrWhiteSpace($identity.GetAttribute('Publisher'))) 'AppxManifest.xml Identity Publisher must not be empty.'

$appNode = $manifestDoc.SelectSingleNode("/*[local-name()='Package']/*[local-name()='Applications']/*[local-name()='Application']")
Assert-Condition ($null -ne $appNode) 'AppxManifest.xml is missing Applications/Application.'
Assert-Condition ($appNode.GetAttribute('Executable') -eq 'open-computer-use.exe') 'AppxManifest.xml Application Executable must be open-computer-use.exe.'
Assert-Condition ($appNode.GetAttribute('EntryPoint') -eq 'Windows.FullTrustApplication') 'AppxManifest.xml Application EntryPoint must be Windows.FullTrustApplication.'

$manifestAliases = @($manifestDoc.SelectNodes("//*[local-name()='ExecutionAlias']") | ForEach-Object { $_.GetAttribute('Alias') } | Sort-Object)
$layoutAliases = @($layout.aliases | ForEach-Object { [string]$_.alias } | Sort-Object)
Assert-Condition (($manifestAliases -join ',') -eq ($layoutAliases -join ',')) 'AppxManifest.xml execution aliases do not match package-layout.json.'
Assert-Condition ($manifestAliases -contains 'open-computer-use.exe') 'AppxManifest.xml must declare the open-computer-use.exe execution alias to preserve legacy CLI arguments such as mcp and runtime.'

$capabilityNames = @($manifestDoc.SelectNodes("//*[local-name()='Capability']") | ForEach-Object { $_.GetAttribute('Name') })
Assert-Condition ($capabilityNames -contains 'runFullTrust') 'AppxManifest.xml must declare the runFullTrust restricted capability.'

$manifestAssetPaths = @(Get-ManifestAssetPaths $manifestDoc)
Assert-Condition ($manifestAssetPaths.Count -gt 0) 'AppxManifest.xml does not reference any logo assets.'
$packagingWindowsDir = Join-Path $repoRoot 'packaging\windows'
foreach ($assetRelative in $manifestAssetPaths) {
    $assetSource = Join-Path $packagingWindowsDir $assetRelative
    Assert-Condition (Test-Path -LiteralPath $assetSource -PathType Leaf) "Manifest asset is missing from packaging/windows: $assetRelative"
}

$artifactSources = New-Object System.Collections.Generic.List[object]
foreach ($artifact in $layout.artifacts) {
    $relative = [string]$artifact.path
    Assert-RelativeStagePath $relative 'artifact path'
    $source = Join-Path $DistDir $relative
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) {
        if ([bool]$artifact.required) {
            Fail ("Required artifact missing in {0}: {1}" -f $DistDir, $relative)
        }
        Write-Warning "Optional artifact missing in ${DistDir}: $relative"
        continue
    }
    $item = Get-Item -LiteralPath $source
    if ($item.Length -le 0) {
        Fail "Artifact is empty: $relative"
    }
    $hash = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant()
    Write-Step ("artifact {0}: {1} bytes sha256={2}" -f $relative, $item.Length, $hash)
    $artifactSources.Add([pscustomobject]@{ Path = $relative; Source = $source })
}

$electronStageRelative = [string]$layout.electronHost.stagePath
Assert-RelativeStagePath $electronStageRelative 'electronHost.stagePath'
$electronSourceRelative = [string]$layout.electronHost.sourcePath
$electronSourcePath = Join-Path $repoRoot $electronSourceRelative
Assert-Condition (Test-Path -LiteralPath $electronSourcePath -PathType Container) "Electron reference host source directory not found: $electronSourceRelative"
$excludedDirectories = @($layout.electronHost.excludedDirectories | ForEach-Object { [string]$_ })

if ($ValidateOnly) {
    $makeAppxTool = Find-SdkTool 'makeappx.exe'
    $signToolFound = Find-SdkTool 'signtool.exe'
    $electronFiles = @(Get-ElectronHostFiles -SourceDir $electronSourcePath -ExcludedDirectories $excludedDirectories)
    Write-Step ("validate-only: arch={0} msixArch={1} version={2}" -f $Arch, $msixArch, $msixVersion)
    Write-Step ("validate-only: artifacts present in {0}: {1}" -f $DistDir, (($artifactSources | ForEach-Object { $_.Path }) -join ', '))
    Write-Step ("validate-only: Electron reference host files to stage: {0} ({1} -> {2}; Electron runtime not bundled)" -f $electronFiles.Count, $electronSourceRelative, $electronStageRelative)
    Write-Step ("validate-only: manifest assets present: {0}" -f ($manifestAssetPaths -join ', '))
    $makeAppxState = if ($null -ne $makeAppxTool) { 'available' } else { 'not found (packaging would fail until the Windows SDK is installed)' }
    $signToolState = if ($null -ne $signToolFound) { 'available' } else { 'not found (signed packaging would fail until the Windows SDK is installed)' }
    Write-Step ("validate-only: makeappx.exe {0}; signtool.exe {1}" -f $makeAppxState, $signToolState)
    Write-Host '[build-msix] validate-only checks passed; no files were staged, packed or signed.'
    return
}

$signing = $null
$signingCert = $null
$signingThumbprint = ''
$signingMode = 'unsigned'
try {
if (-not $Unsigned) {
    Assert-Condition (-not [string]::IsNullOrWhiteSpace($CertThumbprint) -or -not [string]::IsNullOrWhiteSpace($CertPath)) "No code-signing certificate configured. Pass -CertThumbprint <sha1> or -CertPath <pfx> (password via environment variable $CertPasswordEnvVar; imported into Cert:\CurrentUser\My only for signing), or pass -Unsigned for an explicitly unsigned development package."
    Assert-Condition ([string]::IsNullOrWhiteSpace($CertThumbprint) -or [string]::IsNullOrWhiteSpace($CertPath)) 'Pass either -CertThumbprint or -CertPath, not both.'
    $signing = Resolve-SigningCertificate -Thumbprint $CertThumbprint -Path $CertPath -PasswordEnvVar $CertPasswordEnvVar
    $signingCert = $signing.Certificate
    $signingThumbprint = [string]$signing.Thumbprint
    $signingMode = 'signed'
    $certSubject = [string]$signingCert.Subject
    Assert-Condition (-not [string]::IsNullOrWhiteSpace($certSubject)) 'Signing certificate has an empty Subject; cannot derive the manifest Publisher.'
    if ([string]::IsNullOrWhiteSpace($Publisher)) {
        $identity.SetAttribute('Publisher', $certSubject)
        Write-Step ("publisher from certificate: {0}" -f $certSubject)
    } else {
        Assert-Condition ($Publisher.Trim() -eq $certSubject) "Publisher ($($Publisher.Trim())) must match the signing certificate subject ($certSubject)."
    }
}

$makeAppxTool = Find-SdkTool 'makeappx.exe'
Assert-Condition (-not [string]::IsNullOrWhiteSpace($makeAppxTool)) 'makeappx.exe was not found in PATH or the Windows Kits directory; install the Windows SDK or run with -ValidateOnly.'
$signTool = $null
if ($signingMode -eq 'signed') {
    $signTool = Find-SdkTool 'signtool.exe'
    Assert-Condition (-not [string]::IsNullOrWhiteSpace($signTool)) 'signtool.exe was not found in PATH or the Windows Kits directory; install the Windows SDK or pass -Unsigned for an explicitly unsigned development package.'
}

if (Test-Path -LiteralPath $StageDir) {
    if ($Clean) {
        Write-Step ("removing stage directory: {0}" -f $StageDir)
        Remove-Item -LiteralPath $StageDir -Recurse -Force
    } else {
        Fail "Stage directory already exists: $StageDir. Pass -Clean to recreate it."
    }
}
New-Item -ItemType Directory -Path $StageDir -Force | Out-Null

foreach ($artifact in $artifactSources) {
    $destination = Join-Path $StageDir $artifact.Path
    New-Item -ItemType Directory -Path (Split-Path -Parent $destination) -Force | Out-Null
    Copy-Item -LiteralPath $artifact.Source -Destination $destination -Force
}

$stagedAssetsDir = Join-Path $StageDir 'Assets'
New-Item -ItemType Directory -Path $stagedAssetsDir -Force | Out-Null
foreach ($assetFile in Get-ChildItem -LiteralPath $assetsSourceDir -File | Sort-Object Name) {
    Copy-Item -LiteralPath $assetFile.FullName -Destination (Join-Path $stagedAssetsDir $assetFile.Name) -Force
}

$electronStageRoot = Join-Path $StageDir ($electronStageRelative -replace '/', '\')
New-Item -ItemType Directory -Path $electronStageRoot -Force | Out-Null
$electronHostFiles = @(Get-ElectronHostFiles -SourceDir $electronSourcePath -ExcludedDirectories $excludedDirectories)
foreach ($electronFile in $electronHostFiles) {
    $destination = Join-Path $electronStageRoot ($electronFile.Relative -replace '/', '\')
    New-Item -ItemType Directory -Path (Split-Path -Parent $destination) -Force | Out-Null
    Copy-Item -LiteralPath $electronFile.Source -Destination $destination -Force
}
Write-Step ("staged {0} Electron reference host file(s) -> {1} (Electron runtime not bundled)" -f $electronHostFiles.Count, $electronStageRelative)

$stagedManifestPath = Join-Path $StageDir 'AppxManifest.xml'
$writerSettings = [System.Xml.XmlWriterSettings]::new()
$writerSettings.Indent = $true
$writerSettings.OmitXmlDeclaration = $false
$writerSettings.Encoding = [System.Text.UTF8Encoding]::new($false)
$writerSettings.NewLineChars = "`n"
$writerSettings.NewLineHandling = [System.Xml.NewLineHandling]::Replace
$writer = [System.Xml.XmlWriter]::Create($stagedManifestPath, $writerSettings)
try {
    $manifestDoc.Save($writer)
} finally {
    $writer.Dispose()
}

foreach ($artifact in $artifactSources) {
    Assert-Condition (Test-Path -LiteralPath (Join-Path $StageDir $artifact.Path) -PathType Leaf) "Staged artifact missing: $($artifact.Path)"
}
foreach ($assetRelative in $manifestAssetPaths) {
    Assert-Condition (Test-Path -LiteralPath (Join-Path $StageDir $assetRelative) -PathType Leaf) "Staged manifest asset missing: $assetRelative"
}

New-Item -ItemType Directory -Path $OutDir -Force | Out-Null
$msixName = "OpenComputerUse-{0}-{1}.msix" -f $msixVersion, $Arch
$msixPath = Join-Path $OutDir $msixName
Write-Step ("makeappx pack: {0}" -f $msixPath)
& $makeAppxTool pack /d $StageDir /p $msixPath /o
if ($LASTEXITCODE -ne 0) {
    Fail "makeappx.exe failed with exit code $LASTEXITCODE."
}
Assert-Condition (Test-Path -LiteralPath $msixPath -PathType Leaf) "makeappx.exe did not produce $msixPath"

if ($signingMode -eq 'signed') {
    # Sign only by certificate thumbprint from Cert:\CurrentUser\My. The PFX
    # password is never passed on the signtool command line; an imported PFX
    # certificate is removed from CurrentUser\My in the finally block below.
    $signArguments = @('sign', '/fd', 'SHA256', '/sha1', $signingThumbprint)
    if (-not [string]::IsNullOrWhiteSpace($TimestampUrl)) {
        $signArguments += @('/tr', $TimestampUrl, '/td', 'SHA256')
    }
    $signArguments += $msixPath
    Write-Step ("signtool {0}" -f ($signArguments -join ' '))
    & $signTool @signArguments
    if ($LASTEXITCODE -ne 0) {
        Fail "signtool.exe failed with exit code $LASTEXITCODE."
    }
    $signingLabel = 'signed'
} else {
    Write-Warning 'Producing an UNSIGNED development MSIX. It is not installable on a normal machine without sideloading/developer mode or a trusted certificate; release builds must be signed with a real certificate.'
    $signingLabel = 'unsigned'
}

$msixHash = (Get-FileHash -LiteralPath $msixPath -Algorithm SHA256).Hash.ToLowerInvariant()
$msixSize = (Get-Item -LiteralPath $msixPath).Length
Write-Step ("package: {0} ({1} bytes)" -f $msixPath, $msixSize)
Write-Step ("sha256: {0}" -f $msixHash)
Write-Step ("signing: {0} (a certificate is required for release; none is stored in the repository)" -f $signingLabel)
} finally {
    if ($null -ne $signing -and -not [string]::IsNullOrWhiteSpace($signing.ImportedThumbprint)) {
        try {
            Remove-Item -LiteralPath ("Cert:\CurrentUser\My\" + $signing.ImportedThumbprint) -Force -ErrorAction SilentlyContinue
        } catch {
            Write-Warning ("Unable to remove imported signing certificate {0} from Cert:\CurrentUser\My." -f $signing.ImportedThumbprint)
        }
    }
    if ($null -ne $signingCert) {
        $signingCert.Dispose()
    }
}
