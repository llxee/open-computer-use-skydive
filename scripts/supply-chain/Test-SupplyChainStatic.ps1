#requires -Version 7.0
<#
.SYNOPSIS
Static validation for the MD-6 Windows packaging and supply-chain foundations.

.DESCRIPTION
Runs only static checks:
  - PowerShell parser validation for scripts under scripts/supply-chain and packaging/windows
  - XML well-formedness and structural checks for packaging/windows/AppxManifest.xml
  - JSON structural checks for packaging/windows/package-layout.json
  - basic workflow YAML checks for .github/workflows/windows-static-supply-chain.yml
  - documentation presence checks for packaging/windows/README.md

It does not package, sign, install, or launch any application or helper binary.
#>
[CmdletBinding()]
param(
    [string]$RepoRoot = ''
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($RepoRoot)) {
    $RepoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
}
$RepoRoot = [System.IO.Path]::GetFullPath($RepoRoot)

$script:Passed = New-Object System.Collections.Generic.List[string]
$script:Failures = New-Object System.Collections.Generic.List[string]

function Add-Check {
    param(
        [string]$Name,
        [bool]$Condition,
        [string]$Detail = ''
    )
    if ($Condition) {
        $script:Passed.Add($Name)
    } else {
        if ([string]::IsNullOrWhiteSpace($Detail)) {
            $script:Failures.Add("FAIL $Name")
        } else {
            $script:Failures.Add(("FAIL {0}: {1}" -f $Name, $Detail))
        }
    }
}

function Get-RepoRelativePath {
    param([string]$Root, [string]$Path)
    return [System.IO.Path]::GetRelativePath($Root, $Path).Replace('\', '/')
}

# 1) PowerShell parser validation and machine-path hygiene.
$psFiles = New-Object System.Collections.Generic.List[System.IO.FileInfo]
foreach ($relativeDir in @('scripts/supply-chain', 'packaging/windows')) {
    $directory = Join-Path $RepoRoot $relativeDir
    if (Test-Path -LiteralPath $directory -PathType Container) {
        foreach ($file in Get-ChildItem -LiteralPath $directory -Recurse -File -Filter '*.ps1' | Sort-Object FullName) {
            $psFiles.Add($file)
        }
    }
}
Add-Check 'powershell-scripts-found' ($psFiles.Count -ge 2) ("found $($psFiles.Count)")

foreach ($file in $psFiles) {
    $relativePath = Get-RepoRelativePath $RepoRoot $file.FullName
    $tokens = $null
    $parseErrors = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile($file.FullName, [ref]$tokens, [ref]$parseErrors)
    if ($parseErrors.Count -gt 0) {
        $messages = @($parseErrors | ForEach-Object { "line $($_.Extent.StartLineNumber): $($_.Message)" })
        Add-Check ("powershell-parse {0}" -f $relativePath) $false ($messages -join '; ')
    } else {
        Add-Check ("powershell-parse {0}" -f $relativePath) $true
    }
    $text = Get-Content -LiteralPath $file.FullName -Raw
    $hasMachinePath = $text -match '[A-Za-z]:\\(?:Users|1\\ocu)\b'
    Add-Check ("powershell-no-machine-path {0}" -f $relativePath) (-not $hasMachinePath) 'contains an absolute machine path'
}

# 1b) Signing and supply-chain honesty static checks.
$buildMsixPath = Join-Path $RepoRoot 'scripts\supply-chain\build-msix.ps1'
if (Test-Path -LiteralPath $buildMsixPath -PathType Leaf) {
    $buildMsixText = Get-Content -LiteralPath $buildMsixPath -Raw
    Add-Check 'build-msix-no-password-argv' (-not ($buildMsixText -match "'/p'\s*,")) 'signtool password /p argv must not be used'
    Add-Check 'build-msix-imports-pfx-secure' ($buildMsixText -match 'Import-PfxCertificate' -and $buildMsixText -match 'ConvertTo-SecureString') 'PFX must be imported with a SecureString password'
    Add-Check 'build-msix-signs-by-sha1' ($buildMsixText -match "'/sha1'" -and $buildMsixText -match 'Cert:\\CurrentUser\\My') 'signtool must sign by thumbprint from CurrentUser\My'
    Add-Check 'build-msix-removes-imported-cert' ($buildMsixText -match 'ImportedThumbprint' -and $buildMsixText -match 'finally') 'imported PFX certificate must be removed in finally'
}

$nodeVersionPath = Join-Path $RepoRoot 'scripts\supply-chain\node-version.txt'
Add-Check 'node-version-file-exists' (Test-Path -LiteralPath $nodeVersionPath -PathType Leaf)
if (Test-Path -LiteralPath $nodeVersionPath -PathType Leaf) {
    $nodeVersion = (Get-Content -LiteralPath $nodeVersionPath -Raw).Trim()
    Add-Check 'node-version-exact-semver' ($nodeVersion -match '^\d+\.\d+\.\d+$') $nodeVersion
}

$libPath = Join-Path $RepoRoot 'scripts\supply-chain\lib.mjs'
if (Test-Path -LiteralPath $libPath -PathType Leaf) {
    $libText = Get-Content -LiteralPath $libPath -Raw
    Add-Check 'lib-rejects-go-mod-replace-exclude' ($libText -match 'replace\|exclude' -and $libText -match 'Unsupported go\.mod directive') 'replace/exclude must be rejected'
    Add-Check 'lib-encodes-scoped-npm-purl' ($libText -match '%40' -and $libText -match 'buildNpmPurl') 'scoped npm purl must encode @ as %40'
}

$provenancePath = Join-Path $RepoRoot 'scripts\supply-chain\generate-provenance.mjs'
if (Test-Path -LiteralPath $provenancePath -PathType Leaf) {
    $provenanceText = Get-Content -LiteralPath $provenancePath -Raw
    Add-Check 'provenance-uses-process-platform' ($provenanceText -match 'os:\s*process\.platform|os:\s*buildOs' -and $provenanceText -match 'process\.platform') 'build.os must use process.platform'
    Add-Check 'provenance-marks-unsigned-static-only' ($provenanceText -match 'staticOnly' -and $provenanceText -match 'unsigned-static-only') 'provenance must mark unsigned/static-only status'
}

# 2) AppxManifest.xml structural checks.
$manifestPath = Join-Path $RepoRoot 'packaging\windows\AppxManifest.xml'
$packagingWindowsDir = Join-Path $RepoRoot 'packaging\windows'
Add-Check 'appx-manifest-exists' (Test-Path -LiteralPath $manifestPath -PathType Leaf)

$manifestDoc = $null
if (Test-Path -LiteralPath $manifestPath -PathType Leaf) {
    try {
        $manifestDoc = [System.Xml.XmlDocument]::new()
        $manifestDoc.Load($manifestPath)
        Add-Check 'appx-manifest-xml-wellformed' $true
    } catch {
        Add-Check 'appx-manifest-xml-wellformed' $false $_.Exception.Message
    }
}

if ($null -ne $manifestDoc) {
    $rootNode = $manifestDoc.SelectSingleNode("/*[local-name()='Package']")
    Add-Check 'appx-root-package' ($null -ne $rootNode)

    $identity = $manifestDoc.SelectSingleNode("/*[local-name()='Package']/*[local-name()='Identity']")
    Add-Check 'appx-identity-present' ($null -ne $identity)
    if ($null -ne $identity) {
        Add-Check 'appx-identity-name' (-not [string]::IsNullOrWhiteSpace($identity.GetAttribute('Name'))) $identity.GetAttribute('Name')
        Add-Check 'appx-identity-publisher' (-not [string]::IsNullOrWhiteSpace($identity.GetAttribute('Publisher'))) $identity.GetAttribute('Publisher')
        Add-Check 'appx-identity-version' ($identity.GetAttribute('Version') -match '^\d+\.\d+\.\d+\.\d+$') $identity.GetAttribute('Version')
        Add-Check 'appx-identity-arch' (@('x64', 'arm64') -contains $identity.GetAttribute('ProcessorArchitecture')) $identity.GetAttribute('ProcessorArchitecture')
    }

    $app = $manifestDoc.SelectSingleNode("/*[local-name()='Package']/*[local-name()='Applications']/*[local-name()='Application']")
    Add-Check 'appx-application-present' ($null -ne $app)
    if ($null -ne $app) {
        Add-Check 'appx-application-executable' ($app.GetAttribute('Executable') -eq 'open-computer-use.exe') $app.GetAttribute('Executable')
        Add-Check 'appx-application-entrypoint' ($app.GetAttribute('EntryPoint') -eq 'Windows.FullTrustApplication') $app.GetAttribute('EntryPoint')
    }

    $aliases = @($manifestDoc.SelectNodes("//*[local-name()='ExecutionAlias']") | ForEach-Object { $_.GetAttribute('Alias') })
    Add-Check 'appx-execution-alias' ($aliases -contains 'open-computer-use.exe') ($aliases -join ',')

    $capabilities = @($manifestDoc.SelectNodes("//*[local-name()='Capability']") | ForEach-Object { $_.GetAttribute('Name') })
    Add-Check 'appx-runfulltrust-capability' ($capabilities -contains 'runFullTrust') ($capabilities -join ',')

    $targetDeviceFamily = $manifestDoc.SelectSingleNode("//*[local-name()='TargetDeviceFamily']")
    Add-Check 'appx-target-device-family' ($null -ne $targetDeviceFamily -and $targetDeviceFamily.GetAttribute('Name') -eq 'Windows.Desktop')

    $assetAttributeNames = @('Logo', 'Square150x150Logo', 'Square44x44Logo', 'Wide310x150Logo', 'Square310x310Logo', 'StoreLogo')
    $referencedAssets = New-Object System.Collections.Generic.List[string]
    foreach ($node in $manifestDoc.SelectNodes('//*')) {
        foreach ($attributeName in $assetAttributeNames) {
            $value = $node.GetAttribute($attributeName)
            if (-not [string]::IsNullOrWhiteSpace($value)) {
                $referencedAssets.Add($value.Replace('/', '\'))
            }
        }
    }
    $uniqueAssets = @($referencedAssets | Sort-Object -Unique)
    Add-Check 'appx-logo-assets-declared' ($uniqueAssets.Count -ge 1)
    foreach ($assetRelative in $uniqueAssets) {
        $assetPath = Join-Path $packagingWindowsDir $assetRelative
        $exists = Test-Path -LiteralPath $assetPath -PathType Leaf
        Add-Check ("appx-asset-exists {0}" -f $assetRelative) $exists
        if ($exists) {
            $bytes = [System.IO.File]::ReadAllBytes($assetPath)
            $isPng = ($bytes.Length -ge 8 -and $bytes[0] -eq 0x89 -and $bytes[1] -eq 0x50 -and $bytes[2] -eq 0x4E -and $bytes[3] -eq 0x47)
            Add-Check ("appx-asset-png {0}" -f $assetRelative) $isPng
        }
    }
}

# 3) package-layout.json structural and cross-file checks.
$layoutPath = Join-Path $RepoRoot 'packaging\windows\package-layout.json'
Add-Check 'package-layout-exists' (Test-Path -LiteralPath $layoutPath -PathType Leaf)
$layout = $null
if (Test-Path -LiteralPath $layoutPath -PathType Leaf) {
    try {
        $layout = Get-Content -LiteralPath $layoutPath -Raw | ConvertFrom-Json
        Add-Check 'package-layout-json' $true
    } catch {
        Add-Check 'package-layout-json' $false $_.Exception.Message
    }
}

if ($null -ne $layout) {
    $architectures = @($layout.architectures | ForEach-Object { [string]$_ })
    Add-Check 'package-layout-architectures' (($architectures -contains 'amd64') -and ($architectures -contains 'arm64')) ($architectures -join ',')
    $layoutArtifacts = @($layout.artifacts | ForEach-Object { [string]$_.path })
    Add-Check 'package-layout-runtime-artifact' ($layoutArtifacts -contains 'open-computer-use.exe')
    Add-Check 'package-layout-helper-artifact' ($layoutArtifacts -contains 'ocu-native-helper.exe')
    $layoutAliases = @($layout.aliases | ForEach-Object { [string]$_.alias } | Sort-Object)
    Add-Check 'package-layout-alias' ($layoutAliases -contains 'open-computer-use.exe')

    $entryCommands = @($layout.entryPoints | ForEach-Object { @($_.command) -join ' ' })
    Add-Check 'package-layout-legacy-entry' ($entryCommands -contains 'open-computer-use.exe mcp') ($entryCommands -join '; ')
    Add-Check 'package-layout-runtime-serve-entry' ($entryCommands -contains 'open-computer-use.exe runtime serve') ($entryCommands -join '; ')

    Add-Check 'package-layout-signing-declared' ($layout.signing.requiredForRelease -eq $true -and $layout.signing.certificateInRepo -eq $false)

    if ($null -ne $manifestDoc) {
        $manifestIdentity = $manifestDoc.SelectSingleNode("/*[local-name()='Package']/*[local-name()='Identity']")
        if ($null -ne $manifestIdentity) {
            Add-Check 'package-layout-identity-matches-manifest' ([string]$layout.identityName -eq $manifestIdentity.GetAttribute('Name')) ([string]$layout.identityName)
        }
        $manifestAliases = @($manifestDoc.SelectNodes("//*[local-name()='ExecutionAlias']") | ForEach-Object { $_.GetAttribute('Alias') } | Sort-Object)
        Add-Check 'package-layout-aliases-match-manifest' (($manifestAliases -join ',') -eq ($layoutAliases -join ',')) ("manifest=$($manifestAliases -join ',') layout=$($layoutAliases -join ',')")
    }

    $electronSourceRelative = [string]$layout.electronHost.sourcePath
    $electronSourcePath = Join-Path $RepoRoot $electronSourceRelative
    Add-Check 'package-layout-electron-host-source' (Test-Path -LiteralPath $electronSourcePath -PathType Container) $electronSourceRelative
}

# 4) Basic workflow YAML checks (no YAML parser is available in the standard toolchain).
$workflowPath = Join-Path $RepoRoot '.github\workflows\windows-static-supply-chain.yml'
Add-Check 'workflow-exists' (Test-Path -LiteralPath $workflowPath -PathType Leaf)
if (Test-Path -LiteralPath $workflowPath -PathType Leaf) {
    $workflowText = Get-Content -LiteralPath $workflowPath -Raw
    $workflowLines = @(Get-Content -LiteralPath $workflowPath)
    Add-Check 'workflow-no-tabs' (-not $workflowText.Contains("`t"))
    Add-Check 'workflow-lf-only' (-not $workflowText.Contains("`r`n"))
    Add-Check 'workflow-no-pr-target' (-not ($workflowText -match 'pull_request_target'))
    Add-Check 'workflow-no-secrets' (-not ($workflowText -match 'secrets\.'))
    Add-Check 'workflow-permissions-contents-read' ($workflowText -match '(?m)^\s*contents:\s*read\s*$')

    $usesLines = @($workflowLines | Where-Object { $_ -match '^\s*(?:-\s+)?uses:\s*' })
    $unpinned = @($usesLines | Where-Object { $_ -notmatch 'uses:\s+\S+@[0-9a-f]{40}(?:\s|$)' })
    Add-Check 'workflow-actions-pinned' ($usesLines.Count -gt 0 -and $unpinned.Count -eq 0) ($unpinned -join '; ')

    $requiredSnippets = @(
        'name:',
        'workflow_dispatch:',
        'runs-on: windows-2025',
        'node-version-file: scripts/supply-chain/node-version.txt',
        'node --check',
        '.go-version',
        "scripts/build-open-computer-use-native-windows.ps1",
        'go vet ./...',
        'go test ./internal/rtcore ./internal/helperipc ./internal/rtmedia ./internal/agentbackend ./internal/localstate ./internal/overlay ./internal/input ./internal/rtproto',
        'go test ./internal/runtimecmd -run',
        'TestRuntimeStatusSnapshot',
        'TestRuntimeMetricsHistogram',
        'scripts/node-repl/*.test.mjs',
        'scripts/supply-chain/*.test.mjs',
        'Test-SupplyChainStatic.ps1',
        'generate-sbom.mjs',
        'generate-provenance.mjs',
        'build-msix.ps1',
        'actions/upload-artifact@'
    )
    foreach ($snippet in $requiredSnippets) {
        Add-Check ("workflow-contains {0}" -f $snippet) ($workflowText.Contains($snippet))
    }

    $inBlockScalar = $false
    $blockIndent = 0
    $badIndentLines = New-Object System.Collections.Generic.List[string]
    $lineNumber = 0
    foreach ($line in $workflowLines) {
        $lineNumber += 1
        if ([string]::IsNullOrWhiteSpace($line)) {
            continue
        }
        $indent = ($line -replace '^(\s*).*$', '$1').Length
        if ($inBlockScalar) {
            if ($indent -gt $blockIndent) {
                continue
            }
            $inBlockScalar = $false
        }
        if ($line -match '^\s*(?:-\s+)?[A-Za-z0-9_.-]+:\s*[|>]\s*$') {
            $inBlockScalar = $true
            $blockIndent = $indent
            continue
        }
        if ($indent % 2 -ne 0) {
            $badIndentLines.Add("line $lineNumber indent $indent")
        }
    }
    Add-Check 'workflow-even-indentation-outside-blocks' ($badIndentLines.Count -eq 0) ($badIndentLines -join '; ')
}

# 5) Documentation presence checks.
$readmePath = Join-Path $RepoRoot 'packaging\windows\README.md'
Add-Check 'readme-exists' (Test-Path -LiteralPath $readmePath -PathType Leaf)
if (Test-Path -LiteralPath $readmePath -PathType Leaf) {
    $readme = Get-Content -LiteralPath $readmePath -Raw
    $readmeTerms = @('unsigned', 'mcp', 'runtime', 'uninstall', 'upgrade', 'certificate', 'SBOM', 'provenance', 'arm64')
    foreach ($term in $readmeTerms) {
        Add-Check ("readme-mentions {0}" -f $term) ($readme -match [regex]::Escape($term))
    }
}

Write-Host ("[supply-chain-static] {0} checks passed, {1} failed" -f $script:Passed.Count, $script:Failures.Count)
if ($script:Failures.Count -gt 0) {
    foreach ($failure in $script:Failures) {
        Write-Host "  $failure"
    }
    exit 1
}
Write-Host '[supply-chain-static] static packaging and supply-chain checks passed'
