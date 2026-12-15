<#
.SYNOPSIS
    停止 Double Cinema 服务（graceful shutdown）。

.DESCRIPTION
    通过 sc.exe 发送停止请求；应用会先关闭 HTTP 监听、再 checkpoint WAL。
    超时未停止时会提示，但不会强制结束进程。

.EXAMPLE
    .\stop-service.ps1
#>
[CmdletBinding()]
param(
    [string]$ServiceName = 'Cinema',
    [int]$TimeoutSeconds = 45
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($null -eq $svc) {
    throw "服务 $ServiceName 未安装。"
}
if ($svc.Status -eq 'Stopped') {
    Write-Host "服务 $ServiceName 已经停止。"
    return
}

Write-Host "==> 停止服务 $ServiceName"
& sc.exe stop $ServiceName | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw "sc.exe stop 失败，退出码 $LASTEXITCODE"
}

$deadline = (Get-Date).AddSeconds($TimeoutSeconds)
while ((Get-Date) -lt $deadline) {
    $svc = Get-Service -Name $ServiceName
    if ($svc.Status -eq 'Stopped') {
        Write-Host '服务已停止。'
        return
    }
    Start-Sleep -Seconds 1
}

Write-Warning "等待 $TimeoutSeconds 秒后仍未停止，请查看 logs\cinema.log 或事件查看器。"
Write-Host ("当前状态：{0}" -f (Get-Service -Name $ServiceName).Status)
