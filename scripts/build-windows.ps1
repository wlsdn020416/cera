# Builds the unsigned Windows installer: dist\Cera-<arch>-installer.exe
# Needs Go, Node.js (npm), the Wails v2 CLI and NSIS 3 (makensis).
# Keep this file ASCII: Windows PowerShell 5.1 misreads UTF-8 scripts without a BOM.
param(
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64"
)
$ErrorActionPreference = "Stop"

function Invoke-Checked([string]$What, [scriptblock]$Command) {
    Write-Host "==> $What"
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$What failed (exit code $LASTEXITCODE)" }
}

$root = Split-Path -Parent $PSScriptRoot
# The NSIS installer does not add itself to PATH, and wails may only be in GOPATH\bin.
$env:PATH += ";${env:ProgramFiles(x86)}\NSIS;$env:ProgramFiles\NSIS;$env:USERPROFILE\go\bin"
foreach ($tool in "go", "npm", "wails", "makensis") {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
        throw "$tool was not found. See the README for the build requirements."
    }
}

$version = (Get-Content -Raw -Encoding UTF8 "$root\app\wails.json" | ConvertFrom-Json).info.productVersion
$bin = "$root\app\build\bin"
$installer = "$bin\Cera-$Arch-installer.exe"
$nsh = "$root\app\build\windows\installer\wails_tools.nsh"
if (Test-Path $installer) { Remove-Item $installer }

$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
# wails writes this project's values into the tracked template, so put the template back afterwards.
$template = [IO.File]::ReadAllBytes($nsh)
Push-Location $root
try {
    # project.nsi picks the CLI up from bin\cli. It is not next to the app, so a development app
    # keeps using the repository's bin\cera.exe.
    $env:GOOS = "windows"; $env:GOARCH = $Arch; $env:CGO_ENABLED = "0"
    Invoke-Checked "cera CLI $version ($Arch)" {
        go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$bin\cli\cera.exe" ./cmd/cera
    }
    $env:GOOS = $saved.GOOS; $env:GOARCH = $saved.GOARCH; $env:CGO_ENABLED = $saved.CGO_ENABLED

    Set-Location "$root\app"
    # -webview2 download: if the runtime is still missing when the app starts, the app offers to install it.
    Invoke-Checked "app and installer" {
        wails build -platform "windows/$Arch" -nsis -installscope user -webview2 download -trimpath -m -ldflags "-X main.version=$version"
    }
} finally {
    Pop-Location
    [IO.File]::WriteAllBytes($nsh, $template)
    $env:GOOS = $saved.GOOS; $env:GOARCH = $saved.GOARCH; $env:CGO_ENABLED = $saved.CGO_ENABLED
}

if (-not (Test-Path $installer)) { throw "wails did not create $installer" }
New-Item -ItemType Directory -Force "$root\dist" | Out-Null
Copy-Item -Force $installer "$root\dist\"
Write-Host "Done: $root\dist\Cera-$Arch-installer.exe"
Write-Host "Sign the update list before publishing: go run ./scripts/update-sign help"
