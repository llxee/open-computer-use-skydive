param(
    [string]$PidList = '',
    [switch]$IncludeElectronChildren,
    [switch]$IncludeHelper
)

# Enumerates UDP endpoints and TCP connections owned by the given PIDs.
# -IncludeElectronChildren adds every process named "electron".
# -IncludeHelper adds processes named "ocu-native-helper" and "open-computer-use".
# Outputs a single JSON object; never prints tokens or config contents.

$ErrorActionPreference = 'SilentlyContinue'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

$Pids = @()
if ($PidList.Length -gt 0) {
    $Pids = @($PidList.Split(',') | Where-Object { $_.Trim().Length -gt 0 } | ForEach-Object { [int]$_.Trim() })
}

$targetPids = New-Object System.Collections.Generic.List[int]
foreach ($p in $Pids) {
    if ($p -gt 0 -and -not $targetPids.Contains($p)) { $targetPids.Add($p) }
}
if ($IncludeElectronChildren) {
    foreach ($proc in @(Get-Process -Name 'electron')) {
        if (-not $targetPids.Contains([int]$proc.Id)) { $targetPids.Add([int]$proc.Id) }
    }
}
if ($IncludeHelper) {
    foreach ($name in @('ocu-native-helper', 'open-computer-use')) {
        foreach ($proc in @(Get-Process -Name $name)) {
            if (-not $targetPids.Contains([int]$proc.Id)) { $targetPids.Add([int]$proc.Id) }
        }
    }
}

$isAdmin = $false
try {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    $isAdmin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
} catch { }

$processes = @()
foreach ($pidValue in $targetPids) {
    $proc = Get-Process -Id $pidValue -ErrorAction SilentlyContinue
    if ($null -ne $proc) {
        $path = ''
        try { $path = $proc.Path } catch { }
        $processes += [ordered]@{ pid = [int]$proc.Id; name = $proc.ProcessName; path = $path }
    } else {
        $processes += [ordered]@{ pid = $pidValue; name = $null; path = $null }
    }
}

$udp = @()
foreach ($ep in @(Get-NetUDPEndpoint -ErrorAction SilentlyContinue)) {
    if ($targetPids.Contains([int]$ep.OwningProcess)) {
        $udp += [ordered]@{
            pid = [int]$ep.OwningProcess
            localAddress = [string]$ep.LocalAddress
            localPort = [int]$ep.LocalPort
        }
    }
}

$tcp = @()
foreach ($conn in @(Get-NetTCPConnection -ErrorAction SilentlyContinue)) {
    if ($targetPids.Contains([int]$conn.OwningProcess)) {
        $tcp += [ordered]@{
            pid = [int]$conn.OwningProcess
            localAddress = [string]$conn.LocalAddress
            localPort = [int]$conn.LocalPort
            remoteAddress = [string]$conn.RemoteAddress
            remotePort = [int]$conn.RemotePort
            state = [string]$conn.State
        }
    }
}

$result = [ordered]@{
    generatedAt = (Get-Date).ToUniversalTime().ToString('o')
    isAdministrator = $isAdmin
    requestedPids = @($Pids)
    includedPids = @($targetPids)
    processes = @($processes)
    udpEndpoints = @($udp)
    tcpConnections = @($tcp)
}
$result | ConvertTo-Json -Depth 8 -Compress
