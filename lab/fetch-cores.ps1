param([ValidateSet('windows-amd64', 'linux-arm64')][string]$Platform = 'windows-amd64')

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem

$outputName = if ($Platform -eq 'windows-amd64') { 'cores' } else { 'flint-cores' }
$outputDirectory = Join-Path (Join-Path (Split-Path -Parent $PSScriptRoot) 'out') $outputName
$manifestFile = Join-Path $PSScriptRoot 'core-assets.json'
$assets = Get-Content -Raw -LiteralPath $manifestFile | ConvertFrom-Json
New-Item -ItemType Directory -Force -Path $outputDirectory | Out-Null

foreach ($asset in ($assets | Where-Object platform -EQ $Platform)) {
    $archiveType = if ($asset.url.EndsWith('.tar.gz')) { '.tar.gz' } else { '.zip' }
    $archiveName = if ($asset.archiveName) { $asset.archiveName } else { $asset.core + '-' + $asset.version + $archiveType }
    $archive = Join-Path $outputDirectory $archiveName
    $candidate = "$archive.$PID.download"
    try {
        if (!(Test-Path -LiteralPath $archive)) {
            & curl.exe --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 120 --output $candidate $asset.url
            if ($LASTEXITCODE -ne 0) { throw "Download failed for $($asset.core)" }
            $source = $candidate
        } else {
            $source = $archive
        }

        $size = (Get-Item -LiteralPath $source).Length
        $digest = (Get-FileHash -Algorithm SHA256 -LiteralPath $source).Hash
        if ($size -ne $asset.archiveBytes -or $digest -ne $asset.sha256) {
            throw "Release size or checksum mismatch for $($asset.core)"
        }
        if ($source -eq $candidate) { Move-Item -LiteralPath $candidate -Destination $archive }

        $executableName = if ($Platform -eq 'windows-amd64') { $asset.core + '.exe' } else { $asset.core }
        $destination = Join-Path $outputDirectory $executableName
        if ($archiveType -eq '.zip') {
            $zip = [IO.Compression.ZipFile]::OpenRead($archive)
            try {
                $binary = $zip.GetEntry($asset.binary)
                if ($null -eq $binary) { throw "Release binary missing for $($asset.core)" }
                [IO.Compression.ZipFileExtensions]::ExtractToFile($binary, $destination, $true)
            } finally {
                $zip.Dispose()
            }
        } else {
            & tar.exe -xzf $archive -C $outputDirectory -- $asset.binary
            if ($LASTEXITCODE -ne 0) { throw "Extraction failed for $($asset.core)" }
            $unpacked = Join-Path $outputDirectory $asset.binary
            Move-Item -LiteralPath $unpacked -Destination $destination -Force
        }
        $executableSize = (Get-Item -LiteralPath $destination).Length
        Write-Output "$($asset.core) $($asset.version) SHA-256 verified, archive $size bytes, executable $executableSize bytes"
    } finally {
        if (Test-Path -LiteralPath $candidate) { Remove-Item -LiteralPath $candidate }
    }
}
