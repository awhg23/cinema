<#
.SYNOPSIS
    备份 Double Cinema 的 SQLite 数据库与海报目录。

.DESCRIPTION
    1. 用 cinema.exe -backup-dest 通过 SQLite VACUUM INTO 生成一致性快照
       （运行中也安全，不需要安装 sqlite3）；
    2. 用系统自带 tar.exe 打包 media 目录（缺失时退回 Compress-Archive）；
    3. 生成 SHA256SUMS 方便校验；
    4. 按份数（KeepCount）与总大小（MaxTotalGB）双重上限清理旧备份，
       避免在只有 9GB 的 C 盘上写满。

    每次备份是一个目录：<BackupDir>\backup-yyyyMMdd-HHmmss\
        cinema.db          数据库快照
        media.tar.gz       海报归档
        SHA256SUMS         校验和

.EXAMPLE
    .\backup.ps1 -KeepCount 7 -MaxTotalGB 2
#>
[CmdletBinding()]
param(
    [string]$InstallDir = 'C:\cinema',
    [string]$BackupDir,
    [int]$KeepCount = 7,
    [double]$MaxTotalGB = 2,
    [string]$LogFile
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($BackupDir)) { $BackupDir = Join-Path $InstallDir 'backup' }
if ([string]::IsNullOrWhiteSpace($LogFile)) { $LogFile = Join-Path $InstallDir 'logs\backup.log' }
if ($KeepCount -lt 1) { throw 'KeepCount 至少为 1' }
if ($MaxTotalGB -le 0) { throw 'MaxTotalGB 必须大于 0' }

function Write-Log {
    param([string]$Message)
    $line = '{0} {1}' -f (Get-Date -Format 'yyyy-MM-ddTHH:mm:ssK'), $Message
    $dir = Split-Path -Parent $LogFile
    if (-not [string]::IsNullOrEmpty($dir) -and -not (Test-Path -LiteralPath $dir)) {
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
    }
    Add-Content -LiteralPath $LogFile -Value $line -Encoding UTF8
    Write-Host $line
}

function Get-DirectorySize {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return [double]0 }
    $sum = (Get-ChildItem -LiteralPath $Path -Recurse -File -ErrorAction SilentlyContinue |
        Measure-Object -Property Length -Sum).Sum
    if ($null -eq $sum) { return [double]0 }
    return [double]$sum
}

$exe = Join-Path $InstallDir 'bin\cinema.exe'
$config = Join-Path $InstallDir 'config\cinema.env'
$mediaDir = Join-Path $InstallDir 'media'

if (-not (Test-Path -LiteralPath $exe)) { throw "未找到 $exe" }
if (-not (Test-Path -LiteralPath $config)) { throw "未找到 $config" }

New-Item -ItemType Directory -Force -Path $BackupDir | Out-Null

$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$stage = Join-Path $BackupDir ".stage-$stamp"
$final = Join-Path $BackupDir "backup-$stamp"
$totalBytes = [double]0
$backups = @()

try {
    New-Item -ItemType Directory -Force -Path $stage | Out-Null
    Write-Log "开始备份 -> $final"

    # 1) 数据库：VACUUM INTO 生成一致性快照（服务运行中也安全）
    $env:CINEMA_CONFIG = $config
    $dbDest = Join-Path $stage 'cinema.db'
    & $exe -backup-dest $dbDest
    if ($LASTEXITCODE -ne 0) {
        throw "cinema.exe 数据库快照失败（退出码 $LASTEXITCODE）"
    }
    if (-not (Test-Path -LiteralPath $dbDest)) {
        throw '数据库快照未生成'
    }

    # 2) 海报目录
    if (Test-Path -LiteralPath $mediaDir) {
        $tar = Join-Path $env:SystemRoot 'System32\tar.exe'
        if (Test-Path -LiteralPath $tar) {
            & $tar @('-czf', (Join-Path $stage 'media.tar.gz'), '-C', $InstallDir, 'media')
            if ($LASTEXITCODE -ne 0) { throw "tar 打包失败（退出码 $LASTEXITCODE）" }
        } else {
            Compress-Archive -Path $mediaDir -DestinationPath (Join-Path $stage 'media.zip') -CompressionLevel Optimal
            Write-Log '未找到 tar.exe，已改用 Compress-Archive 生成 media.zip'
        }
    } else {
        Write-Log 'media 目录不存在，跳过海报归档'
    }

    # 3) 校验和
    $hashLines = @()
    foreach ($file in Get-ChildItem -LiteralPath $stage -File) {
        $hash = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
        $hashLines += ('{0}  {1}' -f $hash, $file.Name)
    }
    $hashLines | Set-Content -LiteralPath (Join-Path $stage 'SHA256SUMS') -Encoding ASCII

    Move-Item -LiteralPath $stage -Destination $final
    Write-Log ("备份完成：{0}（{1:N1} MB）" -f $final, ((Get-DirectorySize $final) / 1MB))
} catch {
    Write-Log "备份失败：$($_.Exception.Message)"
    if (Test-Path -LiteralPath $stage) {
        Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
    }
    exit 1
}

# 4) 保留策略：先按份数，再按总大小
try {
    $backups = @(Get-ChildItem -LiteralPath $BackupDir -Directory |
        Where-Object { $_.Name -like 'backup-*' } |
        Sort-Object -Property Name)

    while ($backups.Count -gt $KeepCount) {
        $victim = $backups[0]
        Write-Log ("删除超出份数上限的旧备份 {0}" -f $victim.Name)
        Remove-Item -LiteralPath $victim.FullName -Recurse -Force
        $backups = @($backups | Select-Object -Skip 1)
    }

    $maxBytes = [double]$MaxTotalGB * 1GB
    $sizes = @{}
    foreach ($b in $backups) {
        $size = Get-DirectorySize $b.FullName
        $sizes[$b.Name] = $size
        $totalBytes += $size
    }
    while ($totalBytes -gt $maxBytes -and $backups.Count -gt 1) {
        $victim = $backups[0]
        Write-Log ("删除超出总大小上限（{0} GB）的旧备份 {1}" -f $MaxTotalGB, $victim.Name)
        Remove-Item -LiteralPath $victim.FullName -Recurse -Force
        $totalBytes -= [double]$sizes[$victim.Name]
        $backups = @($backups | Select-Object -Skip 1)
    }

    if ($totalBytes -gt $maxBytes) {
        Write-Log ("警告：仅剩最新一份备份仍占用 {0:N1} MB，超过上限 {1} GB" -f ($totalBytes / 1MB), $MaxTotalGB)
    }

    # 清理异常中断留下的临时目录
    Get-ChildItem -LiteralPath $BackupDir -Directory -Filter '.stage-*' -ErrorAction SilentlyContinue |
        Where-Object { $_.LastWriteTime -lt (Get-Date).AddDays(-1) } |
        ForEach-Object {
            Write-Log ("清理残留临时目录 {0}" -f $_.Name)
            Remove-Item -LiteralPath $_.FullName -Recurse -Force -ErrorAction SilentlyContinue
        }

    Write-Log ("当前备份 {0} 份，共 {1:N1} MB（上限 {2} 份 / {3} GB）" -f $backups.Count, ($totalBytes / 1MB), $KeepCount, $MaxTotalGB)
} catch {
    Write-Log "清理旧备份时出错：$($_.Exception.Message)"
    exit 1
}
