param([Parameter(Mandatory = $true)][string]$RuntimePath)
$ErrorActionPreference = "Stop"
# Run production chord control flow with a Win32 fault-injection double.
# Real desktop acceptance is a separate native test, not inferred from these doubles.
$tokens = $null; $errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($RuntimePath, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw ($errors | Out-String) }
$names = @("Get-VirtualKey", "Resolve-KeyChordModifier", "Get-KeyChordModifierVirtualKey", "Get-KeyChord", "Assert-KeyChordForeground", "Assert-KeyChordEventTarget", "Send-KeyChord")
$functions = $ast.FindAll({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -in $names }, $true)
if ($functions.Count -ne $names.Count) { throw "Production key chord functions missing" }
foreach ($function in $functions) { Invoke-Expression $function.Extent.Text }
Add-Type -TypeDefinition @"
using System;
using System.Collections.Generic;
public static class OCUWin32 {
 public static IntPtr foreground = (IntPtr)42, root = (IntPtr)42;
 public static bool held = false;
 public static uint processId = 4242;
 public static int loseFocusAfterKey = 0;
 public static List<string> events = new List<string>();
 public static IntPtr GetForegroundWindow() { return foreground; }
 public static IntPtr GetAncestor(IntPtr w, uint f) { return root; }
 public static uint GetWindowThreadProcessId(IntPtr h, out uint pid) { pid = processId; return 1; }
 public static short GetAsyncKeyState(int k) { return held ? (short)-32768 : (short)0; }
 public static void KeyInput(int key, bool up) { events.Add("key:" + key + ":" + up); if (!up && key == loseFocusAfterKey) { foreground = (IntPtr)99; root = (IntPtr)99; } }
}
"@
function Get-TargetWindowFrame($hwnd) { [pscustomobject]@{ x = 0; y = 0; width = 400; height = 300 } }
function Assert-KeyChordTarget($hwnd) { }
function Start-Sleep { param($Milliseconds) }
function Assert($condition, $message) { if (-not $condition) { throw $message } }
function Refuses($call, $pattern) {
    $failure = $null
    try { & $call } catch { $failure = $_.Exception.Message }
    Assert ($null -ne $failure -and $failure -match $pattern) "Expected refusal '$pattern', got '$failure'"
}
function Reset {
    [OCUWin32]::foreground = [IntPtr]42; [OCUWin32]::root = [IntPtr]42
    [OCUWin32]::held = $false; [OCUWin32]::processId = 4242; [OCUWin32]::loseFocusAfterKey = 0
    [OCUWin32]::events.Clear()
}
$expected = "key:17:False,key:18:False,key:69:False,key:69:True,key:18:True,key:17:True"
Reset
$result = Send-KeyChord 42 "ctrl+alt+e"
Assert ($result.delivered -eq "delivered" -and $result.foregroundChanged -eq $false) "Delivered chord result = $result"
Assert (([OCUWin32]::events -join ",") -eq $expected) "Chord events = $([OCUWin32]::events -join ",")"
Reset
[OCUWin32]::loseFocusAfterKey = 69
$result = Send-KeyChord 42 "ctrl+alt+e"
Assert ($result.delivered -eq "delivered" -and $result.foregroundChanged -eq $true) "Post-delivery foreground change result = $result"
Assert (([OCUWin32]::events -join ",") -eq $expected) "Foreground-changed chord did not release all keys: $([OCUWin32]::events -join ",")"
Reset
[OCUWin32]::loseFocusAfterKey = 17
Refuses { Send-KeyChord 42 "ctrl+alt+e" } "not the foreground"
Assert (([OCUWin32]::events -join ",") -eq "key:17:False,key:17:True") "Mid-sequence abort events = $([OCUWin32]::events -join ",")"
Write-Output "Windows key chord control flow: delivered result, post-delivery foreground change reported without abort, mid-sequence abort preserved (Win32 fault doubles)."
