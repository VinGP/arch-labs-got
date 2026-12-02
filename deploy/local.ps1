param([ValidateSet('up','down')][string]$Action='up', [ValidateRange(1,3)][int]$Shards=2)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path $PSScriptRoot -Parent
$stateRoot=Join-Path $projectRoot 'data/local'
$pidPath=Join-Path $stateRoot 'processes.json'
$binaryRoot=Join-Path $projectRoot 'bin'
New-Item -ItemType Directory -Force $stateRoot | Out-Null
if ($Action -eq 'down') {
    if (Test-Path -LiteralPath $pidPath) {
        foreach ($entry in (Get-Content -Raw $pidPath | ConvertFrom-Json)) {
            if ($entry.path -notin @((Join-Path $binaryRoot 'facade.exe'), (Join-Path $binaryRoot 'controller.exe'))) { throw 'Неверный путь в processes.json' }
            $process=Get-Process -Id $entry.id -ErrorAction SilentlyContinue
            if ($process -and $process.Path -eq $entry.path -and $process.StartTime.ToUniversalTime().Ticks -eq $entry.started) { Stop-Process -Id $entry.id }
        }
        Remove-Item -LiteralPath $pidPath
    }
    exit 0
}
if (Test-Path -LiteralPath $pidPath) { throw 'Сначала выполните deploy/local.ps1 down' }
Push-Location $projectRoot
$started=@()
try {
    New-Item -ItemType Directory -Force $binaryRoot | Out-Null
    go build -o (Join-Path $binaryRoot 'facade.exe') ./cmd/facade
    if ($LASTEXITCODE -ne 0) { throw 'Ошибка сборки фасада' }
    go build -o (Join-Path $binaryRoot 'controller.exe') ./cmd/controller
    if ($LASTEXITCODE -ne 0) { throw 'Ошибка сборки контроллера' }
    function Start-Chat([string]$Name,[string]$Binary,[hashtable]$Values) {
        $Values['GIN_MODE']='release'
        $path=Join-Path $binaryRoot $Binary
        $process=Start-Process -FilePath $path -Environment $Values -WorkingDirectory $projectRoot -WindowStyle Hidden -PassThru -RedirectStandardOutput (Join-Path $stateRoot "$Name.out.log") -RedirectStandardError (Join-Path $stateRoot "$Name.err.log")
        Start-Sleep -Milliseconds 150
        if ($process.HasExited) { throw "Не запущен $Name. Проверьте $stateRoot/$Name.err.log" }
        return @{id=$process.Id;path=$path;started=$process.StartTime.ToUniversalTime().Ticks}
    }
    for ($i=1; $i -le 3; $i++) {
        $started+=Start-Chat "shard-$i" 'controller.exe' @{RPC_ADDR="127.0.0.1:909$i";METRICS_ADDR="127.0.0.1:940$($i+2)";CHAT_DB="data/local/shard-$i.db";CHAT_STORAGE='sqlite'}
    }
    $ids=@('one','two','three')[0..($Shards-1)] -join ','
    $started+=Start-Chat 'facade' 'facade.exe' @{HTTP_ADDR='127.0.0.1:8888';METRICS_ADDR='127.0.0.1:9401';ADMIN_ADDR='127.0.0.1:9402';ACTIVE_SHARDS=$ids;TOPOLOGY_PATH='data/local/topology.json'}
    $started | ConvertTo-Json | Set-Content -LiteralPath $pidPath
    Write-Host 'Swagger: http://127.0.0.1:8888/swagger/index.html'
    Write-Host 'Шарды: http://127.0.0.1:9402/admin/shards'
} catch {
    foreach ($entry in $started) { Stop-Process -Id $entry.id -ErrorAction SilentlyContinue }
    throw
} finally { Pop-Location }
