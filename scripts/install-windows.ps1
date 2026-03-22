$ErrorActionPreference = "Stop"

$RepoUrl = $env:REPO_URL
if ([string]::IsNullOrWhiteSpace($RepoUrl)) {
  $RepoUrl = "https://github.com/ymymssss/bigbigproxy.git"
}

$InstallDir = $env:INSTALL_DIR
if ([string]::IsNullOrWhiteSpace($InstallDir)) {
  $InstallDir = Join-Path $env:USERPROFILE "proxy-pool"
}

$ConfigPath = $env:CONFIG_PATH
if ([string]::IsNullOrWhiteSpace($ConfigPath)) {
  $ConfigPath = Join-Path $env:APPDATA "proxy-pool\config.yaml"
}

function Say($msg) { Write-Host $msg }

function Ask($prompt) {
  if ($env:AUTO_YES -eq "1") { return $true }
  $ans = Read-Host "$prompt [Y/n]"
  if ([string]::IsNullOrWhiteSpace($ans)) { return $true }
  return @("y","Y","yes","YES") -contains $ans
}

function Ensure-Winget {
  if (Get-Command winget -ErrorAction SilentlyContinue) { return }
  Say "未检测到 winget。Windows 自动安装依赖需要 winget。"
  Say "请在 Microsoft Store 安装 'App Installer' 后重试。"
  throw "winget not found"
}

function Ensure-Git {
  if (Get-Command git -ErrorAction SilentlyContinue) { return }
  Ensure-Winget
  if (-not (Ask "未检测到 git，是否自动安装？")) { throw "git required" }
  winget install --id Git.Git -e --source winget
}

function Ensure-Go {
  if (Get-Command go -ErrorAction SilentlyContinue) { return }
  Ensure-Winget
  if (-not (Ask "未检测到 Go，是否自动安装 Go？")) { throw "go required" }
  winget install --id GoLang.Go -e --source winget
}

function Ensure-MSYS2 {
  if (Test-Path "C:\msys64\usr\bin\bash.exe") { return }
  Ensure-Winget
  if (-not (Ask "未检测到 MSYS2（用于 gcc/CGO），是否自动安装？")) { throw "gcc required" }
  winget install --id MSYS2.MSYS2 -e --source winget
}

function Ensure-Gcc {
  Ensure-MSYS2
  $bash = "C:\msys64\usr\bin\bash.exe"
  & $bash -lc "pacman -Sy --noconfirm --needed mingw-w64-ucrt-x86_64-gcc" | Out-Host

  $gccPath = "C:\msys64\ucrt64\bin"
  if (-not ($env:Path -split ';' | Where-Object { $_ -eq $gccPath })) {
    $env:Path = "$gccPath;" + $env:Path
  }
}

Say "开始安装 proxy-pool..."
Say "- 仓库: $RepoUrl"
Say "- 目录: $InstallDir"
Say "- 配置: $ConfigPath"

Ensure-Git
Ensure-Go
Ensure-Gcc

if (-not (Test-Path $InstallDir)) {
  New-Item -ItemType Directory -Path $InstallDir | Out-Null
}

if (-not (Test-Path (Join-Path $InstallDir ".git"))) {
  git clone $RepoUrl $InstallDir
} else {
  git -C $InstallDir pull --ff-only
}

$configDir = Split-Path $ConfigPath -Parent
if (-not (Test-Path $configDir)) {
  New-Item -ItemType Directory -Path $configDir | Out-Null
}

if (-not (Test-Path $ConfigPath)) {
  Copy-Item (Join-Path $InstallDir "config.example.yaml") $ConfigPath
  Say "已生成配置文件: $ConfigPath"
}

Push-Location $InstallDir
$env:CGO_ENABLED = "1"
go build -o proxy-pool.exe .\cmd\server
Pop-Location

Say "安装完成。你可以运行："
Say "  $InstallDir\proxy-pool.exe -c $ConfigPath"
Say "然后访问：http://localhost:8080/"

Say "提示：如果端口 8080/1080 被占用，请修改配置后再启动。"
