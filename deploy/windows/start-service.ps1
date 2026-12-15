<#
.SYNOPSIS
    启动 Double Cinema 服务并显示状态。

.EXAMPLE
    .\start-service.ps1
#>
[CmdletBinding()]
param(
    [string]$ServiceName = 'Cinema',
    [int]$Port = 8099
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($null -eq $svc) {
    throw "服务 $ServiceName 未安装，请先运行 install-service.ps1。"
}

if ($svc.Status -eq 'Running') {
    Write-Host "服务 $ServiceName 已在运行。"
} else {
    Write-Host "==> 启动服务 $ServiceName"
    & sc.exe start $ServiceName | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "sc.exe start 失败，退出码 $LASTEXITCODE（详见事件查看器与 logs\cinema.log）"
    }
    Start-Sleep -Seconds 2
}

$svc = Get-Service -Name $ServiceName
Write-Host ("状态：{0} / 启动类型：{1}" -f $svc.Status, $svc.StartType)

try {
    $response = Invoke-WebRequest -Uri "http://127.0.0.1:$Port/healthz" -UseBasicParsing -TimeoutSec 5
    Write-Host ("健康检查：HTTP {0}" -f $response.StatusCode)
} catch {
    Write-Warning "健康检查失败：$($_.Exception.Message)"
}
