param([int]$DatabasePort = 55432, [int]$HTTPPort = 18080)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath (Join-Path $PSScriptRoot '..')
if (Test-Path -LiteralPath '.env') { throw '.env 已存在，未覆盖。请保留原密钥并直接启动。' }
if ($HTTPPort -lt 1024 -or $HTTPPort -gt 65535) { throw 'HTTP 端口不合法。' }
if ($DatabasePort -lt 1024 -or $DatabasePort -gt 65535) { throw '数据库端口不合法。' }
function New-RandomBytes {
    $taskBytes = New-Object byte[] 32
    $taskRng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $taskRng.GetBytes($taskBytes) } finally { $taskRng.Dispose() }
    return ,$taskBytes
}
$taskPassword = -join ((New-RandomBytes) | ForEach-Object { $_.ToString('x2') })
$taskAdmin = [Convert]::ToBase64String((New-RandomBytes))
$taskConfirmation = [Convert]::ToBase64String((New-RandomBytes))
$taskMaster = [Convert]::ToBase64String((New-RandomBytes))
$taskEnv = @"
HUB_ENV=development
PAYMENT_PROVIDER=mock
HTTP_ADDR=127.0.0.1:$HTTPPort
HTTP_PORT=$HTTPPort
POSTGRES_PORT=$DatabasePort
POSTGRES_PASSWORD=$taskPassword
DATABASE_URL=postgres://paymenthub:$taskPassword@127.0.0.1:$DatabasePort/paymenthub?sslmode=disable
ADMIN_TOKEN=$taskAdmin
ADMIN_CONFIRMATION_TOKEN=$taskConfirmation
HUB_MASTER_KEY=$taskMaster
NOTIFY_BASE_URL=http://127.0.0.1:$HTTPPort
WEB_DIR=web/admin/dist
WECHAT_CONNECTIONS_FILE=
REFUND_FUNDING=
"@
[IO.File]::WriteAllText((Join-Path $PWD '.env'), $taskEnv, [Text.UTF8Encoding]::new($false))
Write-Output '已生成 .env。管理令牌及独立操作确认令牌保存在该文件中，未打印到日志。'
