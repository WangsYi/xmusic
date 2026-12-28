param(
    [ValidateSet("all", "nas", "desktop", "installer", "mobile-android")]
    [string]$Mode = "all"
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot
$mygoBin = Join-Path (go env GOPATH).Trim() "bin\mygo.exe"

Push-Location $repoRoot
try {
    if ($Mode -eq "nas" -or $Mode -eq "all") {
        Write-Host "==> [NAS] Building linux/amd64 server (CGO_ENABLED=0)" -ForegroundColor Green
        New-Item -ItemType Directory -Force -Path "build\native" | Out-Null
        $env:CGO_ENABLED = "0"
        $env:GOOS = "linux"
        $env:GOARCH = "amd64"
        go build -trimpath -ldflags "-s -w" -o "build\native\xmusic-nas-linux-amd64" .\cmd\xmusic
        if ($LASTEXITCODE -ne 0) { throw "NAS build failed" }
        Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }

    if ($Mode -eq "desktop" -or $Mode -eq "all") {
        Write-Host "==> [Desktop] Building native GPU binaries (mygo_nowebview)" -ForegroundColor Green
        New-Item -ItemType Directory -Force -Path "build\native" | Out-Null
        foreach ($t in @("windows/amd64", "darwin/arm64", "linux/amd64")) {
            $parts = $t.Split("/")
            $os = $parts[0]
            $arch = $parts[1]
            $ext = ""
            $ld = "-s -w"
            if ($os -eq "windows") { $ext = ".exe"; $ld = "-s -w -H=windowsgui" }
            $env:CGO_ENABLED = "0"
            $env:GOOS = $os
            $env:GOARCH = $arch
            $out = "build\native\xmusic-native-$os-$arch$ext"
            Write-Host "    -> $out" -ForegroundColor DarkGray
            go build -tags mygo_nowebview -trimpath -ldflags $ld -o $out .\cmd\xmusic-desktop
            if ($LASTEXITCODE -ne 0) { throw "Desktop build failed for $t" }
        }
        Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }

    if ($Mode -eq "installer" -or $Mode -eq "all") {
        Write-Host "==> [Installer] Building Windows NSIS setup installer via mygo" -ForegroundColor Green
        if (-not (Test-Path $mygoBin)) {
            $env:GOPROXY = "https://goproxy.cn,direct"
            $env:CGO_ENABLED = "0"
            go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.16
            if ($LASTEXITCODE -ne 0) { throw "mygo CLI install failed" }
        }
        $env:CGO_ENABLED = "0"
        $env:GOFLAGS = "-tags=mygo_nowebview"
        & $mygoBin build -platform windows/amd64 -skip-build-command
        if ($LASTEXITCODE -ne 0) { throw "Windows installer build failed" }
        Remove-Item Env:GOFLAGS -ErrorAction SilentlyContinue
    }

    if ($Mode -eq "mobile-android" -or $Mode -eq "all") {
        if (-not $env:ANDROID_HOME) {
            Write-Host "==> [Mobile-Android] SKIPPED (ANDROID_HOME / NDK not installed on this host)" -ForegroundColor Yellow
            Write-Host "    Install Android Studio + NDK, set ANDROID_HOME, then run:" -ForegroundColor DarkGray
            Write-Host "    .\scripts\build-all.ps1 -Mode mobile-android" -ForegroundColor DarkGray
        } else {
            Write-Host "==> [Mobile-Android] Compiling local standalone APK via mygo" -ForegroundColor Green
            $env:CGO_ENABLED = "1"
            $env:GOFLAGS = "-tags=mygo_nowebview"
            & $mygoBin build -platform android -skip-build-command
            if ($LASTEXITCODE -ne 0) { throw "Android local APK build failed" }
            Remove-Item Env:GOFLAGS -ErrorAction SilentlyContinue
        }
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:GOFLAGS -ErrorAction SilentlyContinue
    Pop-Location
}

Write-Host "==> Build pipeline complete ($Mode)" -ForegroundColor Cyan
