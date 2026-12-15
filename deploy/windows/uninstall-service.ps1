<#
.SYNOPSIS
    卸载 Double Cinema Windows 服务。

.DESCRIPTION
    停止并删除服务，移除机器级 CINEMA_CONFIG 环境变量，删除备份计划任务。
    默认保留数据（data / media / logs / backup）；加 -Purge 才删除整个安装目录。

.PARAMETER InstallDir
    安装根目录，默认 C:\cinema。

.PARAMETER Purge
    连同数据一起删除安装目录（会二次确认，或用 -Force 跳过确认）。

.EXAMPLE
    .\uninstall-service.ps1

.EXAMPLE
    .\uninstall-service.ps1 -Purge -Force
#>
[CmdletBinding()]
param(
    [string]$InstallDir = 'C:\cinema',
    [string]$ServiceName = 'Cinema',
    [string]$TaskName = 'CinemaBackup',
    [switch]$Purge,
    [switch]$Force
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Assert-Administrator {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw '请以管理员身份运行 PowerShell。'
    }
}

Assert-Administrator

$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($null -ne $svc) {
    if ($svc.Status -ne 'Stopped') {
        Write-Host "==> 停止服务 $ServiceName"
        & sc.exe stop $ServiceName | Out-Null
        $deadline = (Get-Date).AddSeconds(45)
        while ((Get-Date) -lt $deadline) {
            $current = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
            if ($null -eq $current -or $current.Status -eq 'Stopped') { break }
            Start-Sleep -Seconds 1
        }
    }
    Write-Host "==> 删除服务 $ServiceName"
    & sc.exe delete $ServiceName | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "sc.exe delete 失败，退出码 $LASTEXITCODE"
    }
} else {
    Write-Host "==> 服务 $ServiceName 不存在，跳过"
}

$configPath = Join-Path $InstallDir 'config\cinema.env'
$current = [Environment]::GetEnvironmentVariable('CINEMA_CONFIG', 'Machine')
if ($null -ne $current -and $current -ieq $configPath) {
    Write-Host '==> 移除机器级环境变量 CINEMA_CONFIG'
    [Environment]::SetEnvironmentVariable('CINEMA_CONFIG', $null, 'Machine')
}

$task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
if ($null -ne $task) {
    Write-Host "==> 删除计划任务 $TaskName"
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
}

if ($Purge) {
    if (-not (Test-Path -LiteralPath $InstallDir)) {
        Write-Host "==> $InstallDir 不存在，无需清理"
        return
    }
    if (-not $Force) {
        $answer = Read-Host "确认删除 $InstallDir 及其中的全部数据（不可恢复）？输入 YES 继续"
        if ($answer -ne 'YES') {
            Write-Host '已取消删除，数据保留。'
            return
        }
    }
    Write-Host "==> 删除安装目录 $InstallDir"
    Remove-Item -LiteralPath $InstallDir -Recurse -Force
    Write-Host '==> 已清理'
} else {
    Write-Host ''
    Write-Host '服务已卸载，数据仍保留在：'
    Write-Host ("  {0}\data    数据库（含 -wal / -shm）" -f $InstallDir)
    Write-Host ("  {0}\media   海报" -f $InstallDir)
    Write-Host ("  {0}\backup  备份" -f $InstallDir)
    Write-Host '如确认不再需要，可加 -Purge 重新执行本脚本。'
}
