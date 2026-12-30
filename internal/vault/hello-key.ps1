# Windows-Hello-Schluessel fuer den Passwort-Tresor (Modus "hello").
# Der Schluessel liegt in Windows Hello (TPM). Jede Signatur loest eine Hello-Abfrage aus (PIN/Fingerabdruck/Gesicht).
# Die RSA-PKCS#1-Signatur ueber eine feste Challenge ist deterministisch; Node leitet daraus den AES-Schluessel ab.
# Aufruf nur durch vault.js: Umgebung HELLO_MODE (create|open) und HELLO_CHALLENGE (base64). Ausgabe: Signatur (base64).
# Laeuft in Windows PowerShell 5.1 (powershell.exe), nicht in pwsh 7: WinRT-Typen.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
[void][Windows.Security.Credentials.KeyCredentialManager, Windows.Security.Credentials, ContentType = WindowsRuntime]
[void][Windows.Security.Credentials.KeyCredentialCreationOption, Windows.Security.Credentials, ContentType = WindowsRuntime]
[void][Windows.Security.Credentials.KeyCredentialRetrievalResult, Windows.Security.Credentials, ContentType = WindowsRuntime]
[void][Windows.Security.Credentials.KeyCredentialOperationResult, Windows.Security.Credentials, ContentType = WindowsRuntime]
[void][Windows.Security.Cryptography.CryptographicBuffer, Windows.Security.Cryptography, ContentType = WindowsRuntime]
[void][Windows.Storage.Streams.IBuffer, Windows.Storage.Streams, ContentType = WindowsRuntime]

$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
  })[0]

function Await($operation, [Type]$resultType) {
  $task = $asTask.MakeGenericMethod($resultType).Invoke($null, @($operation))
  $task.Wait(-1) | Out-Null
  return $task.Result
}

$name = if ($env:HELLO_KEYNAME) { $env:HELLO_KEYNAME } else { 'mail-sorter' }
$supported = Await ([Windows.Security.Credentials.KeyCredentialManager]::IsSupportedAsync()) ([bool])
if (-not $supported) { throw 'Windows Hello ist auf diesem Geraet nicht eingerichtet (PIN/Biometrie in den Windows-Einstellungen anlegen).' }

if ($env:HELLO_MODE -eq 'create') {
  # Never replaces a key: every new vault has a key name of its own, and the key of another vault would be lost for good
  $keyResult = Await ([Windows.Security.Credentials.KeyCredentialManager]::RequestCreateAsync($name, [Windows.Security.Credentials.KeyCredentialCreationOption]::FailIfExists))([Windows.Security.Credentials.KeyCredentialRetrievalResult])
} else {
  $keyResult = Await ([Windows.Security.Credentials.KeyCredentialManager]::OpenAsync($name)) ([Windows.Security.Credentials.KeyCredentialRetrievalResult])
}
if ($keyResult.Status -ne 'Success') { throw "Hello-Schluessel nicht verfuegbar: $($keyResult.Status)" }

$challenge = [Convert]::FromBase64String($env:HELLO_CHALLENGE)
# Verwalteter IBuffer (der COM-Wrapper von CryptographicBuffer wird von PowerShell nicht als IBuffer akzeptiert)
$buffer = [System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions]::AsBuffer($challenge)
$signResult = Await ($keyResult.Credential.RequestSignAsync($buffer)) ([Windows.Security.Credentials.KeyCredentialOperationResult])
if ($signResult.Status -ne 'Success') { throw "Hello-Abfrage nicht bestanden: $($signResult.Status)" }

# Per Reflection aufrufen: PowerShells COM-Adapter akzeptiert das Ergebnis-IBuffer sonst nicht als Argument
$copyArgs = @($signResult.Result, $null)
[Windows.Security.Cryptography.CryptographicBuffer].GetMethod('CopyToByteArray').Invoke($null, $copyArgs) | Out-Null
$bytes = [byte[]]$copyArgs[1]
[Convert]::ToBase64String($bytes)
