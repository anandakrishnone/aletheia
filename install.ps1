# aletheia zero-dependency Windows installer
# Installs a static aletheia.exe into %LOCALAPPDATA%\aletheia\bin (no Node, Python, Docker, or CGO).
$ErrorActionPreference = "Stop"

$Repo = if ($env:ALETHEIA_REPO) { $env:ALETHEIA_REPO } else { "anandakrishnone/aletheia" }
$InstallDir = if ($env:ALETHEIA_INSTALL_DIR) { $env:ALETHEIA_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "aletheia\bin" }
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

$ZipName = "aletheia_windows_amd64.zip"
$BaseUrl = "https://github.com/$Repo/releases/latest/download"
$ReleaseUrl = "$BaseUrl/$ZipName"
$ChecksumsUrl = "$BaseUrl/checksums.txt"
$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("aletheia-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
    $ZipPath = Join-Path $TmpDir $ZipName
    try {
        Invoke-WebRequest -Uri $ReleaseUrl -OutFile $ZipPath -UseBasicParsing
        try {
            $ChecksumsPath = Join-Path $TmpDir "checksums.txt"
            Invoke-WebRequest -Uri $ChecksumsUrl -OutFile $ChecksumsPath -UseBasicParsing
            $MatchLine = Get-Content $ChecksumsPath | Where-Object { $_ -match "\s+\*?$([regex]::Escape($ZipName))$" } | Select-Object -First 1
            if ($MatchLine) {
                $ExpectedHash = ($MatchLine -split "\s+")[0].ToLowerInvariant()
                $ActualHash = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
                if ($ActualHash -ne $ExpectedHash) {
                    throw "SHA-256 checksum mismatch for $ZipName (expected $ExpectedHash, got $ActualHash)."
                }
            }
        } catch {
            if ($_.Exception.Message -like "*checksum mismatch*") { throw }
        }
        Expand-Archive -Path $ZipPath -DestinationPath $TmpDir -Force
        $ExeSrc = Join-Path $TmpDir "aletheia.exe"
        if (Test-Path $ExeSrc) {
            Copy-Item -Path $ExeSrc -Destination (Join-Path $InstallDir "aletheia.exe") -Force
            Write-Host "Installed prebuilt binary: $(Join-Path $InstallDir 'aletheia.exe')"
        }
    } catch {
        if ($_.Exception.Message -like "*checksum mismatch*") { throw }
        if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
            throw "Failed to download prebuilt binary ($ReleaseUrl) and 'go' is not installed."
        }
        Write-Host "Building aletheia from source (CGO_ENABLED=0)..."
        $env:CGO_ENABLED = "0"
        $env:GOBIN = $InstallDir
        go install "github.com/$Repo/cmd/aletheia@latest"
        Write-Host "Installed: $(Join-Path $InstallDir 'aletheia.exe')"
    }

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($UserPath -notlike "*$InstallDir*") {
        $NewPath = if ([string]::IsNullOrWhiteSpace($UserPath)) { $InstallDir } else { "$UserPath;$InstallDir" }
        [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
        $env:Path = "$env:Path;$InstallDir"
        Write-Host "Added $InstallDir to User PATH."
    }
} finally {
    Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
