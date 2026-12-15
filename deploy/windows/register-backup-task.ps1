<#
.SYNOPSIS
    注册（或更新）每日备份计划任务。

.DESCRIPTION
    使用 Windows 自带 Task Scheduler，以 SYSTEM 身份每天运行 backup.ps1，
    无需登录会话、无需外部依赖。任务参数里固定了保留份数与总大小上限，
    调整后重新运行本脚本即可。

.PARAMETER DailyAt
    每日执行时间（HH:mm），默认 03:30。

.PARAMETER KeepCount
    保留备份份数，默认 7。

.PARAMETER MaxTotalGB
    备份目录总大小上限（GB），默认 2，超出后删除最旧的备份。

.PARAMETER RunNow
    注册完成后立即执行一次，便于验证。

.EXAMPLE
    .\register-backup-task.ps1 -DailyAt 03:30 -KeepCount 7 -MaxTotalGB 2 -RunNow
#>
[CmdletBinding()]
param(
    [string]$InstallDir = 'C:\cinema',
    [string]$TaskName = 'CinemaBackup',
    [string]$DailyAt = '03:30',
    [int]$KeepCount = 7,
    [double]$MaxTotalGB = 2,
    [string]$BackupDir,
    [string]$ScriptPath,
    [switch]$RunNow
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = New-Object Security.Principal.WindowsPrincipal($identity)
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw '请以管理员身份运行 PowerShell。'
}

# 校验时间格式
$null = [datetime]::ParseExact($DailyAt, 'HH:mm', [System.Globalization.CultureInfo]::InvariantCulture)

if ([string]::IsNullOrWhiteSpace($ScriptPath)) {
    $candidate = Join-Path $InstallDir 'bin\backup.ps1'
    if (Test-Path -LiteralPath $candidate) {
        $ScriptPath = $candidate
    } else {
        $ScriptPath = Join-Path $PSScriptRoot 'backup.ps1'
    }
}
if (-not (Test-Path -LiteralPath $ScriptPath)) {
    throw "未找到备份脚本 $ScriptPath"
}

$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $powershell)) {
    throw "未找到 $powershell"
}

$argument = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -InstallDir "{1}" -KeepCount {2} -MaxTotalGB {3}' -f `
    $ScriptPath, $InstallDir, $KeepCount, $MaxTotalGB

if (-not [string]::IsNullOrWhiteSpace($BackupDir)) {
    $argument += ' -BackupDir "{0}"' -f $BackupDir
}

$action = New-ScheduledTaskAction -Execute $powershell -Argument $argument
$trigger = New-ScheduledTaskTrigger -Daily -At $DailyAt
$settings = New-ScheduledTaskSettingsSet `
    -StartWhenAvailable `
    -ExecutionTimeLimit (New-TimeSpan -Hours 2) `
    -MultipleInstances IgnoreNew `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries
$taskPrincipal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest

Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $trigger `
    -Settings $settings `
    -Principal $taskPrincipal `
    -Description 'Daily backup of the Cinema SQLite database and poster directory' `
    -Force | Out-Null

Write-Host ("==> 已注册计划任务 {0}，每天 {1} 执行" -f $TaskName, $DailyAt)
Write-Host ("    脚本：{0}" -f $ScriptPath)
Write-Host ("    保留：{0} 份，总大小上限 {1} GB" -f $KeepCount, $MaxTotalGB)

$registered = Get-ScheduledTask -TaskName $TaskName
Write-Host ("    状态：{0}" -f $registered.State)
Write-Host ("    查看：Get-ScheduledTask -TaskName {0} | Get-ScheduledTaskInfo" -f $TaskName)

if ($RunNow) {
    Write-Host '==> 立即执行一次备份'
    Start-ScheduledTask -TaskName $TaskName
    Start-Sleep -Seconds 5
    Get-ScheduledTaskInfo -TaskName $TaskName | Format-List LastRunTime, LastTaskResult, NextRunTime
}
