# Is Windows Hello set up for this Windows user? Prints "yes" or "no". Creates, opens and asks for nothing.
# Runs in Windows PowerShell 5.1 (powershell.exe), not in pwsh 7: WinRT types.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
[void][Windows.Security.Credentials.KeyCredentialManager, Windows.Security.Credentials, ContentType = WindowsRuntime]
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
  })[0]
$task = $asTask.MakeGenericMethod([bool]).Invoke($null, @([Windows.Security.Credentials.KeyCredentialManager]::IsSupportedAsync()))
if (-not $task.Wait(10000)) { throw 'Windows does not say whether Windows Hello is set up.' }
if ($task.Result) { 'yes' } else { 'no' }
