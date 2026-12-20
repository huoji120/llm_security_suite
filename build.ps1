param([string]$Destination = 'release')
$ErrorActionPreference = 'Stop'
$previous = @($env:CGO_ENABLED, $env:GOOS, $env:GOARCH)
Push-Location $PSScriptRoot
try {
    $env:CGO_ENABLED = '0'
    npm.cmd --prefix web run build
    if ($LASTEXITCODE) { throw 'Frontend build failed' }
    New-Item -ItemType Directory -Force $Destination | Out-Null
    function Build-Go($system, $arch, $name, $pkg) {
        $env:GOOS = $system
        $env:GOARCH = $arch
        $out = Join-Path $Destination $name
        $flags = @('-trimpath')
        if ($pkg -eq '.') { $flags += '-ldflags=-H windowsgui' }
        go build @flags -o $out $pkg
        if ($LASTEXITCODE) { throw "Build failed: $name" }
        $info = go version -m $out
        if ($LASTEXITCODE -or !($info -match 'CGO_ENABLED=0$')) { throw "Not a pure-Go build: $name" }
        Write-Host "$name : CGO_ENABLED=0"
    }
    Build-Go windows amd64 'code-review-agent.exe' '.'
    Build-Go windows amd64 'review-client.exe' './cmd/client'
    Build-Go linux amd64 'review-client-linux-amd64' './cmd/client'
    Build-Go darwin arm64 'review-client-darwin-arm64' './cmd/client'
    # The command copied from the desk runs .\review-client.exe at the repo root.
    if ((Resolve-Path -LiteralPath $Destination).Path -eq (Join-Path $PSScriptRoot 'release')) {
        $source = Join-Path $PSScriptRoot 'release\review-client.exe'
        $client = Join-Path $PSScriptRoot 'review-client.exe'
        $hash = (Get-FileHash -LiteralPath $source).Hash
        if (!(Test-Path -LiteralPath $client) -or (Get-FileHash -LiteralPath $client).Hash -ne $hash) {
            $stage = "$client.$([guid]::NewGuid()).tmp"
            try {
                [IO.File]::Copy($source, $stage)
                if ([IO.File]::Exists($client)) {
                    [IO.File]::Replace($stage, $client, "$stage.bak")
                    [IO.File]::Delete("$stage.bak")
                } else {
                    [IO.File]::Move($stage, $client)
                }
            } finally {
                [IO.File]::Delete($stage)
            }
        }
        if ((Get-FileHash -LiteralPath $client).Hash -ne $hash) { throw 'Root client sync failed' }
        Write-Host 'Root review-client.exe matches release'
    }
} finally {
    $env:CGO_ENABLED, $env:GOOS, $env:GOARCH = $previous
    Pop-Location
}
