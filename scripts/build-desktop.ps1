param(
    [ValidateSet("current", "all", "windows/amd64", "windows/arm64", "darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64")]
    [string]$Target = "current"
)

$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $PSScriptRoot
$outDir = Join-Path $repoRoot "build\desktop"
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

$targets = @()
switch ($Target) {
    "current" {
        $goos = (go env GOOS).Trim()
        $goarch = (go env GOARCH).Trim()
        $targets = @("$goos/$goarch")
    }
    "all" {
        $targets = @(
            "windows/amd64",
            "windows/arm64",
            "darwin/arm64",
            "darwin/amd64",
            "linux/amd64",
            "linux/arm64"
        )
    }
    default {
        $targets = @($Target)
    }
}

Push-Location $repoRoot
try {
    foreach ($t in $targets) {
        $parts = $t.Split("/")
        $os = $parts[0]
        $arch = $parts[1]
        $ext = ""
        $ldflags = "-s -w"
        if ($os -eq "windows") {
            $ext = ".exe"
            $ldflags = "-s -w -H=windowsgui"
        }

        $outFile = Join-Path $outDir "xmusic-desktop-$os-$arch$ext"
        Write-Host "==> Building $os/$arch -> $outFile (CGO_ENABLED=0, -tags mygo_nowebview)" -ForegroundColor Green

        $env:CGO_ENABLED = "0"
        $env:GOOS = $os
        $env:GOARCH = $arch
        go build -tags mygo_nowebview -trimpath -ldflags $ldflags -o $outFile ./cmd/xmusic-desktop
        if ($LASTEXITCODE -ne 0) {
            throw "go build failed for $os/$arch"
        }

        $sizeMB = [math]::Round((Get-Item $outFile).Length / 1MB, 2)
        Write-Host "    OK ($sizeMB MB)" -ForegroundColor DarkGray
    }
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Pop-Location
}

Write-Host "==> Native desktop build complete: $outDir" -ForegroundColor Cyan
