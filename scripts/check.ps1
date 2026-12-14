$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath (Join-Path $PSScriptRoot '..')
New-Item -ItemType Directory -Force -Path '.cache\go-build','.cache\gomod','.cache\tmp','.cache\npm' | Out-Null
$env:GOCACHE = Join-Path $PWD '.cache\go-build'
$env:GOMODCACHE = Join-Path $PWD '.cache\gomod'
$env:GOTMPDIR = Join-Path $PWD '.cache\tmp'
$env:npm_config_cache = Join-Path $PWD '.cache\npm'
go test ./...
if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
go vet ./...
if ($LASTEXITCODE -ne 0) { throw 'Go vet failed' }
npm --prefix web/admin run build
if ($LASTEXITCODE -ne 0) { throw 'Admin build failed' }
node --test sdk/typescript/index.test.ts
if ($LASTEXITCODE -ne 0) { throw 'TypeScript SDK tests failed' }
