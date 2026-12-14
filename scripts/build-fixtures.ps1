param([switch]$TinyGo)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$fixtures = Join-Path $root 'testdata'

foreach ($source in Get-ChildItem -LiteralPath $fixtures -Filter '*.wat' -File) {
    $output = [IO.Path]::ChangeExtension($source.FullName, '.wasm')
    wasm-tools parse $source.FullName -o $output
    if ($LASTEXITCODE) { throw "Unable to assemble $($source.Name)" }
    wasm-tools validate $output
    if ($LASTEXITCODE) { throw "Invalid fixture $output" }
}

if ($TinyGo) {
    $guest = Join-Path $root 'examples/tinygo'
    $temp = Join-Path ([IO.Path]::GetTempPath()) ('wcrun-guest-' + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $temp | Out-Null
    $core = Join-Path $temp 'guest-core.wasm'
    $tagged = Join-Path $temp 'guest-tagged.wasm'
    $output = Join-Path $fixtures 'tinygo-guest.wasm'
    Push-Location -LiteralPath $guest
    try {
        wit-bindgen-go generate --world guest --package-root github.com/amritraj7237/wazero-components/examples/tinygo/bindings --out bindings wit
        if ($LASTEXITCODE) { throw 'WIT binding generation failed' }
        tinygo build -target wasm-unknown -panic trap -no-debug -o $core .
        if ($LASTEXITCODE) { throw 'TinyGo build failed' }
        wasm-tools component embed wit $core --world guest -o $tagged
        if ($LASTEXITCODE) { throw 'WIT embedding failed' }
        wasm-tools component new $tagged -o $output
        if ($LASTEXITCODE) { throw 'Component generation failed' }
        wasm-tools validate $output
        if ($LASTEXITCODE) { throw 'Invalid TinyGo component' }
    } finally {
        Pop-Location
        foreach ($file in $core, $tagged) {
            if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
        }
        Remove-Item -LiteralPath $temp
    }
}
