param(
    [Parameter(Mandatory = $true)][string]$Destination
)

$ErrorActionPreference = 'Stop'
$platform = if ($IsWindows) { 'windows' } elseif ($IsMacOS) { 'macos' } else { 'linux' }
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
    X64 { 'x86_64' }
    Arm64 { 'aarch64' }
    default { throw 'The pinned tools have no archive for this architecture.' }
}

New-Item -ItemType Directory -Path $Destination -Force | Out-Null
$toolSpecs = @(
    @{ Name = 'wasm-tools'; Tag = 'v1.264.0'; File = 'wasm-tools-1.264.0'; UnixExtension = 'tar.gz' },
    @{ Name = 'wasmtime'; Tag = 'v48.0.11'; File = 'wasmtime-v48.0.11'; UnixExtension = 'tar.xz' }
)
foreach ($spec in $toolSpecs) {
    $extension = if ($IsWindows) { 'zip' } else { $spec.UnixExtension }
    $folder = "$($spec.File)-$arch-$platform"
    $archiveName = "$folder.$extension"
    $archive = Join-Path $Destination $archiveName
    $url = "https://github.com/bytecodealliance/$($spec.Name)/releases/download/$($spec.Tag)/$archiveName"
    Invoke-WebRequest -Uri $url -OutFile $archive
    if ($IsWindows) {
        Expand-Archive -LiteralPath $archive -DestinationPath $Destination -Force
    } else {
        tar -xf $archive -C $Destination
        if ($LASTEXITCODE) { throw "Could not extract $archiveName" }
    }
    $bin = Join-Path $Destination $folder
    if ($env:GITHUB_PATH) {
        Add-Content -LiteralPath $env:GITHUB_PATH -Value $bin -Encoding utf8
    }
    Write-Output $bin
}
