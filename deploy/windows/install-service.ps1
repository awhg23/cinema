<#
.SYNOPSIS
    安装 / 升级 Double Cinema Windows 服务（sc.exe 原生托管，无需 NSSM）。

.DESCRIPTION
    1. 创建 C:\cinema\{bin,data,media,logs,config,backup} 目录并授予服务账户权限；
    2. 复制 cinema.exe（若已存在会先备份为 cinema.exe.bak，便于回滚）；
    3. 首次安装时生成 config\cinema.env（端口由 -Port 决定，默认 8099）；
    4. 设置机器级 CINEMA_CONFIG 环境变量，让服务读取该配置文件；
    5. 用 sc.exe 注册为自启动服务，配置失败自动重启策略；
    6. 启动并打印健康检查与防火墙提示（脚本不会修改防火墙）。

.PARAMETER InstallDir
    安装根目录，默认 C:\cinema。

.PARAMETER Port
    HTTP 监听端口，默认 8099（仅监听 127.0.0.1，由反向代理对外）。

.PARAMETER ServiceAccount
    服务运行账户，默认 NT AUTHORITY\LocalService（无密码、无网络共享权限）。
    如需访问网络共享可改为自定义低权限域/本地账户，并在“服务”管理器中设置密码。

.PARAMETER ServiceName
    服务名必须与二进制内置名称一致（cmd/cinema/service_windows.go 中的 Cinema），
    修改它需要重新编译，一般保持默认。

.PARAMETER SkipStart
    只安装不启动（便于先检查配置）。

.PARAMETER RegisterBackupTask
    安装完成后同时注册每日备份计划任务（调用 register-backup-task.ps1）。

.EXAMPLE
    .\install-service.ps1 -Port 8099 -RegisterBackupTask

.EXAMPLE
    .\install-service.ps1 -SkipStart -Verbose
#>
[CmdletBinding()]
param(
    [string]$InstallDir = 'C:\cinema',
    [int]$Port = 8099,
    [string]$ServiceName = 'Cinema',
    [string]$DisplayName = 'Double Cinema',
    [string]$ServiceAccount = 'NT AUTHORITY\LocalService',
    [string]$SourceDir = $PSScriptRoot,
    [switch]$SkipStart,
    [switch]$RegisterBackupTask,
    [string]$BackupAt = '03:30'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Assert-Administrator {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw '请以管理员身份运行 PowerShell（右键“以管理员身份运行”）。'
    }
}

function Invoke-Sc {
    param([Parameter(Mandatory = $true)][string[]]$Arguments)
    & sc.exe @Arguments | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw ("sc.exe {0} 失败，退出码 {1}" -f ($Arguments -join ' '), $LASTEXITCODE)
    }
}

function Wait-ServiceState {
    param(
        [Parameter(Mandatory = $true)][string]$Name,
        [Parameter(Mandatory = $true)][string]$State,
        [int]$TimeoutSeconds = 45
    )
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        $svc = Get-Service -Name $Name -ErrorAction SilentlyContinue
        if ($null -eq $svc) { return }
        if ($svc.Status -eq $State) { return }
        Start-Sleep -Seconds 1
    }
}

Assert-Administrator

$exeSource = Join-Path $SourceDir 'cinema.exe'
if (-not (Test-Path -LiteralPath $exeSource)) {
    throw "未找到 $exeSource。请先运行 build-windows.sh 或解压发布包到同一目录。"
}

Write-Host "==> 准备目录 $InstallDir"
foreach ($sub in @('bin', 'data', 'media', 'logs', 'config', 'backup')) {
    $path = Join-Path $InstallDir $sub
    New-Item -ItemType Directory -Force -Path $path | Out-Null
}

Write-Host "==> 授予 $ServiceAccount 对数据目录的修改权限"
foreach ($sub in @('data', 'media', 'logs', 'config')) {
    $path = Join-Path $InstallDir $sub
    & icacls $path /grant "$($ServiceAccount):(OI)(CI)M" /T /C /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "icacls 授权失败：$path" }
}

$exeTarget = Join-Path $InstallDir 'bin\cinema.exe'
$backupExe = "$exeTarget.bak"

if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
    Write-Host "==> 已存在服务 $ServiceName，先停止以便替换二进制"
    & sc.exe stop $ServiceName | Out-Null
    Wait-ServiceState -Name $ServiceName -State 'Stopped'
}

if (Test-Path -LiteralPath $exeTarget) {
    Copy-Item -LiteralPath $exeTarget -Destination $backupExe -Force
    Write-Host "==> 旧版本已备份为 $backupExe（回滚用）"
}
Copy-Item -LiteralPath $exeSource -Destination $exeTarget -Force
Write-Host "==> 已复制 cinema.exe 到 $exeTarget"

$configPath = Join-Path $InstallDir 'config\cinema.env'
if (-not (Test-Path -LiteralPath $configPath)) {
    $samplePath = Join-Path $SourceDir 'cinema.env.example'
    if (-not (Test-Path -LiteralPath $samplePath)) {
        throw "缺少配置样例 $samplePath"
    }
    $content = Get-Content -LiteralPath $samplePath -Raw
    $content = [regex]::Replace($content, 'CINEMA_ADDR=127\.0\.0\.1:\d+', "CINEMA_ADDR=127.0.0.1:$Port")
    Set-Content -LiteralPath $configPath -Value $content -Encoding ASCII
    Write-Host "==> 已生成 $configPath（端口 $Port）"
} else {
    Write-Host "==> 保留已有配置 $configPath（如需改端口请编辑后重启服务）"
}

Write-Host "==> 设置机器级环境变量 CINEMA_CONFIG"
[Environment]::SetEnvironmentVariable('CINEMA_CONFIG', $configPath, 'Machine')

$binPath = '"' + $exeTarget + '"'
if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
    Invoke-Sc @('config', $ServiceName, 'binPath=', $binPath, 'start=', 'auto', 'obj=', $ServiceAccount, 'DisplayName=', $DisplayName)
} else {
    Invoke-Sc @('create', $ServiceName, 'binPath=', $binPath, 'start=', 'auto', 'obj=', $ServiceAccount, 'DisplayName=', $DisplayName, 'depend=', 'Tcpip')
}

try {
    Invoke-Sc @('description', $ServiceName, 'Double Cinema - two-person movie diary (Go + SQLite)')
} catch {
    Write-Warning "设置服务描述失败（不影响运行）：$($_.Exception.Message)"
}

Write-Host "==> 配置失败自动重启：5s / 15s / 60s，24 小时后重置计数"
Invoke-Sc @('failure', $ServiceName, 'reset=', '86400', 'actions=', 'restart/5000/restart/15000/restart/60000')

# 让计划任务使用固定路径的备份脚本
$backupScript = Join-Path $SourceDir 'backup.ps1'
if (Test-Path -LiteralPath $backupScript) {
    Copy-Item -LiteralPath $backupScript -Destination (Join-Path $InstallDir 'bin\backup.ps1') -Force
}

if (-not $SkipStart) {
    Write-Host "==> 启动服务"
    & sc.exe start $ServiceName | Out-Null
    if ($LASTEXITCODE -ne 0 -and $LASTEXITCODE -ne 1056) {
        Write-Warning "sc.exe start 返回 $LASTEXITCODE，请检查日志 $InstallDir\logs\cinema.log"
    }
    Start-Sleep -Seconds 2
    $svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($null -eq $svc) { throw '服务注册失败：Get-Service 找不到该服务' }
    Write-Host ("==> 服务状态：{0}（StartType={1}）" -f $svc.Status, $svc.StartType)
}

if ($RegisterBackupTask) {
    $registerScript = Join-Path $SourceDir 'register-backup-task.ps1'
    if (-not (Test-Path -LiteralPath $registerScript)) {
        throw "缺少 $registerScript"
    }
    Write-Host "==> 注册每日备份计划任务（$BackupAt）"
    & $registerScript -InstallDir $InstallDir -DailyAt $BackupAt
}

$health = "http://127.0.0.1:$Port/healthz"
try {
    $response = Invoke-WebRequest -Uri $health -UseBasicParsing -TimeoutSec 5
    Write-Host ("==> 健康检查 {0} -> {1}" -f $health, $response.StatusCode)
} catch {
    Write-Warning "健康检查失败（$health）：$($_.Exception.Message)。请查看 $InstallDir\logs\cinema.log"
}

Write-Host ''
Write-Host '安装完成。常用操作：'
Write-Host ("  查看状态 : sc.exe query {0}" -f $ServiceName)
Write-Host ("  启动/停止: .\start-service.ps1 / .\stop-service.ps1")
Write-Host ("  日志     : {0}\logs\cinema.log（8MB 轮转，保留 5 份）" -f $InstallDir)
Write-Host ("  配置     : {0}\config\cinema.env（改完需重启服务）" -f $InstallDir)
Write-Host ''
Write-Host '注意：本脚本不会修改防火墙。默认只监听 127.0.0.1，外部访问请通过反向代理；'
Write-Host '      若确需局域网直连，请手动放行端口（见 README 的 Windows 章节）。'
