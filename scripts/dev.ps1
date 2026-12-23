# Unified dev entry point (vibe-opt #4). Dependency-free on purpose: the
# project ships Windows-first, and go-task/make are not assumed.
#
#   pwsh scripts/dev.ps1 build     build bin/agenthubd.exe with real build identity
#   pwsh scripts/dev.ps1 dev       build + run in reusable-code dev mode
#   pwsh scripts/dev.ps1 test      go test ./... (+ desktop unit tests when npm is present)
#   pwsh scripts/dev.ps1 vet       go vet ./...
#   pwsh scripts/dev.ps1 android   gradle installDebug on the USB device
#   pwsh scripts/dev.ps1 e2e       scripted pairing/relay E2E (no phone)
#   pwsh scripts/dev.ps1 version   print the build identity that `build` injects
param(
  [Parameter(Position = 0)]
  [ValidateSet("build", "dev", "test", "vet", "android", "e2e", "version")]
  [string]$Command = "build",
  [switch]$NoLdflags
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

function Get-BuildIdentity {
  $version = "dev"
  try {
    $version = (git describe --tags --always --dirty 2>$null)
    if (-not $version) { $version = "dev" }
  } catch { $version = "dev" }
  $commit = "unknown"
  try { $commit = (git rev-parse HEAD 2>$null) } catch {}
  if (-not $commit) { $commit = "unknown" }
  $dirty = ""
  try {
    if (git status --porcelain 2>$null) { $dirty = "true" }
  } catch {}
  $built = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
  return @{ Version = $version; Commit = $commit; BuildTime = $built; Dirty = $dirty }
}

function Get-Ldflags {
  $id = Get-BuildIdentity
  $pkg = "github.com/agenttarmac/agenttarmac/internal/buildinfo"
  return "-X $pkg.Version=$($id.Version) -X $pkg.Commit=$($id.Commit) -X $pkg.BuildTime=$($id.BuildTime) -X $pkg.Dirty=$($id.Dirty)"
}

switch ($Command) {
  "version" {
    $id = Get-BuildIdentity
    "$($id.Version) commit=$($id.Commit) built=$($id.BuildTime) dirty=$($id.Dirty)"
  }
  "build" {
    $ld = if ($NoLdflags) { "" } else { Get-Ldflags }
    $args = @("build", "-trimpath")
    if ($ld) { $args += @("-ldflags", $ld) }
    New-Item -ItemType Directory -Force bin | Out-Null
    & go @args -o bin/agenthubd.exe ./cmd/agenthubd
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    & go @args -o bin/agenthub-relay.exe ./cmd/agenthub-relay
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $id = Get-BuildIdentity
    "built bin/agenthubd.exe ($($id.Version))"
  }
  "dev" {
    & $PSCommandPath build
    & ./bin/agenthubd.exe -dev -addr 127.0.0.1:8799 -data data
  }
  "test" {
    & go test ./... -count=1
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    if (Get-Command npm -ErrorAction SilentlyContinue) {
      Push-Location desktop
      try {
        if (Test-Path node_modules) { & npm test } else { "desktop: node_modules missing, skipping npm test" }
      } finally { Pop-Location }
    }
  }
  "vet" { & go vet ./... }
  "android" {
    Push-Location android
    try { & ./gradlew.bat :app:installDebug } finally { Pop-Location }
  }
  "e2e" { & pwsh -NoProfile -File qa/e2e-pairing.ps1 }
}
