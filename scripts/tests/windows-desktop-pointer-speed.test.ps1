param([Parameter(Mandatory = $true)][string]$RuntimePath)
$ErrorActionPreference = "Stop"
# Run production desktop pointer travel-speed helpers with a deterministic
# Win32/Sleep double. Real desktop acceptance is a separate native E2E, not
# inferred from these doubles.
$tokens = $null; $errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($RuntimePath, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw ($errors | Out-String) }
$names = @("Get-DesktopPointerTravelDurationMs", "Move-DesktopPointerSmooth")
$functions = $ast.FindAll({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -in $names }, $true)
if ($functions.Count -ne $names.Count) { throw "Production desktop pointer speed functions missing" }
foreach ($function in $functions) { Invoke-Expression $function.Extent.Text }
Add-Type -TypeDefinition @"
using System.Collections.Generic;
public static class OCUWin32 {
  public static List<string> events = new List<string>();
  public static void MouseMoveAbsolute(int x, int y) { events.Add("move:" + x + "," + y); }
}
"@
function Start-Sleep { param($Milliseconds) [OCUWin32]::events.Add("sleep:" + [int]$Milliseconds) }
function Assert($condition, $message) { if (-not $condition) { throw $message } }
function Reset { [OCUWin32]::events.Clear() }

Assert ((Get-DesktopPointerTravelDurationMs 0 0 300 400 1000) -eq 500) "3-4-5 triangle at 1000 px/s should take 500ms"
Assert ((Get-DesktopPointerTravelDurationMs 0 0 300 400 50) -eq 10000) "3-4-5 triangle at 50 px/s should take 10000ms"
Assert ((Get-DesktopPointerTravelDurationMs 10 20 10 20 800) -eq 0) "zero distance should take 0ms"
Assert ((Get-DesktopPointerTravelDurationMs 0 0 300 400 0) -eq 0) "non-positive speed should return 0ms (handled by caller)"
Assert ((Get-DesktopPointerTravelDurationMs 0 0 1 0 3000) -eq 1) "sub-millisecond travel must round up to 1ms"
Assert ((Get-DesktopPointerTravelDurationMs -100 -50 0 0 1000) -eq 112) "negative-origin travel must be measured by distance"

Reset
Move-DesktopPointerSmooth 0 0 300 0 160
$expected = "move:30,0,sleep:16,move:60,0,sleep:16,move:90,0,sleep:16,move:120,0,sleep:16,move:150,0,sleep:16,move:180,0,sleep:16,move:210,0,sleep:16,move:240,0,sleep:16,move:270,0,sleep:16,move:300,0"
Assert (([OCUWin32]::events -join ",") -eq $expected) "Smooth 160ms move events = $([OCUWin32]::events -join ",")"

Reset
Move-DesktopPointerSmooth 10 20 10 20 0
Assert (([OCUWin32]::events -join ",") -eq "move:10,20,sleep:16,move:10,20") "Minimum two-step smooth move events = $([OCUWin32]::events -join ",")"

Reset
Move-DesktopPointerSmooth -100 -100 100 100 64
Assert (([OCUWin32]::events -join ",") -eq "move:-50,-50,sleep:16,move:0,0,sleep:16,move:50,50,sleep:16,move:100,100") "Negative-origin smooth move events = $([OCUWin32]::events -join ",")"

Write-Output "Windows desktop pointer speed helpers: travel duration bounds and smooth absolute interpolation (Win32/Sleep doubles)."
