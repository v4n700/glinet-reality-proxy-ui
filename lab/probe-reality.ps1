param([switch]$Remember)

$ErrorActionPreference = 'Stop'

$secret = Read-Host -AsSecureString 'HTTPS subscription URL or vless:// share link'
$pointer = [IntPtr]::Zero
$process = $null
try {
    $probe = Join-Path $PSScriptRoot 'probe-reality.mjs'
    $start = New-Object Diagnostics.ProcessStartInfo
    $start.FileName = (Get-Command node.exe -ErrorAction Stop).Source
    $start.Arguments = '"' + $probe + '"'
    if ($Remember) { $start.Arguments += ' --remember' }
    $start.UseShellExecute = $false
    $start.RedirectStandardInput = $true
    $process = [Diagnostics.Process]::Start($start)
    $pointer = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secret)
    $process.StandardInput.WriteLine([Runtime.InteropServices.Marshal]::PtrToStringBSTR($pointer))
    $process.StandardInput.Close()
    [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($pointer)
    $pointer = [IntPtr]::Zero
    $process.WaitForExit()
    exit $process.ExitCode
} finally {
    if ($pointer -ne [IntPtr]::Zero) { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($pointer) }
    $secret.Dispose()
    if ($null -ne $process) { $process.Dispose() }
}
