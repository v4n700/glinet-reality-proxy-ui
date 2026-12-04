param([Parameter(Mandatory = $true)][ValidateSet('Protect', 'Unprotect')][string]$Operation)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Security

$inputStream = [Console]::OpenStandardInput()
$memory = New-Object IO.MemoryStream
$data = $null
$result = $null
try {
    $inputStream.CopyTo($memory)
    $data = $memory.ToArray()
    $scope = [Security.Cryptography.DataProtectionScope]::CurrentUser
    if ($Operation -eq 'Protect') {
        $result = [Security.Cryptography.ProtectedData]::Protect($data, $null, $scope)
    } else {
        $result = [Security.Cryptography.ProtectedData]::Unprotect($data, $null, $scope)
    }
    [Console]::OpenStandardOutput().Write($result, 0, $result.Length)
} finally {
    if ($null -ne $data) { [Array]::Clear($data, 0, $data.Length) }
    if ($null -ne $result) { [Array]::Clear($result, 0, $result.Length) }
    $backingBuffer = $memory.GetBuffer()
    [Array]::Clear($backingBuffer, 0, $backingBuffer.Length)
    $memory.Dispose()
    $inputStream.Dispose()
}
