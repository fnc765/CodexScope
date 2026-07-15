param(
    [string]$Version = $(if ($env:VERSION) { $env:VERSION } else { (Get-Content -Raw (Join-Path $PSScriptRoot "VERSION")).Trim() }),
    [string]$Commit = $(if ($env:COMMIT) { $env:COMMIT } else { "source-build" }),
    [string]$OutDir = "dist"
)

$ErrorActionPreference = "Stop"
$BuildDate = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ")
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

go test -count=1 ./...
go vet ./...

$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
$Common = "-s -w -buildid= -X main.version=$Version -X main.commit=$Commit -X main.buildDate=$BuildDate"
$GuiPath = Join-Path $OutDir "CodexScope-v$Version-windows-x64.exe"
$ConsolePath = Join-Path $OutDir "CodexScope-v$Version-windows-x64-console.exe"

go build -trimpath -ldflags "$Common -H=windowsgui" -o $GuiPath .
go build -trimpath -ldflags "$Common" -o $ConsolePath .

$hashes = @(
    Get-FileHash -Algorithm SHA256 $GuiPath
    Get-FileHash -Algorithm SHA256 $ConsolePath
)
$hashes | ForEach-Object { "{0}  {1}" -f $_.Hash.ToLowerInvariant(), (Split-Path $_.Path -Leaf) } |
    Set-Content -Encoding ascii (Join-Path $OutDir "SHA256SUMS.txt")

Write-Host "Built $GuiPath"
Write-Host "Built $ConsolePath"
