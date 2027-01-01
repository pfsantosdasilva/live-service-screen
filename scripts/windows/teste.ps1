# Installs the church laptop on a Windows machine used only for tests (CI),
# against an online server on the same machine.
$ErrorActionPreference = 'Stop'
if (-not $env:CI) { throw 'Only for CI: it installs the program for the current user.' }
$tmp = Join-Path $env:RUNNER_TEMP 'culto teste'
$pacote = Join-Path $tmp 'pacote'
New-Item -ItemType Directory -Force $pacote | Out-Null
$env:CGO_ENABLED = '0'
go build -trimpath -o "$tmp\online.exe" ./cmd/server
go build -trimpath -o "$tmp\kvd.exe" ./cmd/kvd
if ($LASTEXITCODE) { throw 'build failed' }
Copy-Item "$tmp\online.exe" "$pacote\server.exe"
Copy-Item scripts\windows\*.ps1, scripts\windows\instalar.cmd, scripts\windows\culto.ico $pacote
$token = 'x' * 40
Set-Content "$pacote\culto.env" -Encoding Ascii -Value @(
    'HTTP_ADDR=0.0.0.0:8086', 'COOKIE_SECURE=false', 'DB_PATH=dados/culto.db',
    'UPSTREAM_URL=http://127.0.0.1:18086', "SYNC_TOKEN=$token", 'CF_ACCESS_CLIENT_ID=', 'CF_ACCESS_CLIENT_SECRET=')

$env:KV_ADDR = '127.0.0.1:16390'
$kv = Start-Process "$tmp\kvd.exe" -PassThru -WindowStyle Hidden
$env:HTTP_ADDR = '127.0.0.1:18086'; $env:DB_PATH = "$tmp\online.db"; $env:SYNC_TOKEN = $token
$online = Start-Process "$tmp\online.exe" -PassThru -WindowStyle Hidden
foreach ($n in 'KV_ADDR', 'HTTP_ADDR', 'DB_PATH', 'SYNC_TOKEN') { Remove-Item "Env:\$n" }

function Assert($ok, $what) { if (-not $ok) { throw "FAILED: $what" }; Write-Host "ok: $what" }
function Login($password) {
    $body = [Text.Encoding]::UTF8.GetBytes((@{ name = 'lider'; password = $password } | ConvertTo-Json))
    try { (Invoke-WebRequest http://127.0.0.1:8086/v1/session -Method Post -Body $body -ContentType 'application/json' -UseBasicParsing).StatusCode }
    catch { [int]$_.Exception.Response.StatusCode }
}
$pasta = Join-Path $env:LOCALAPPDATA 'Culto'
$servidor = Join-Path $pasta 'server.exe'
# An accent: the password must reach the program as UTF-8, with no line end.
$senha = 'senha-de-teste-' + [char]0xE7 + [char]0xE3 + 'o'
function Install { & powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$pacote\instalar.ps1" -SenhaParaTeste $senha; Assert ($LASTEXITCODE -eq 0) 'installer finished' }

Install
Assert ((Invoke-WebRequest http://127.0.0.1:8086/telao -UseBasicParsing).StatusCode -eq 200) 'projector page'
$status = Login $senha
Assert ($status -ge 200 -and $status -lt 300) "login with the password typed in the installer ($status)"
Assert ((Login 'senha-errada-aqui') -eq 401) 'another password is refused'
$log = Get-Content "$pasta\culto.log" -Raw
Assert ($log -match 'library copy: online') 'library copied from the online server'
Assert ($log -match 'live mirror: online') 'live slide mirrored'
Assert (Test-Path (Join-Path ([Environment]::GetFolderPath('Startup')) 'Culto.lnk')) 'starts with Windows'
Assert (Test-Path (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Telao do culto.lnk')) 'projector shortcut'
$icone = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Desktop')) 'Telao do culto.lnk')).IconLocation
Assert ($icone -eq "$pasta\culto.ico,0" -and (Test-Path "$pasta\culto.ico")) 'projector shortcut shows the church logo'
Assert ((Get-NetFirewallRule -DisplayName 'Culto (telao)' | Get-NetFirewallAddressFilter).RemoteAddress -eq 'LocalSubnet') 'firewall open to the local network only'

Get-Process server | Where-Object Path -eq $servidor | Stop-Process -Force
Start-Sleep 9
Assert ((Invoke-WebRequest http://127.0.0.1:8086/readyz -UseBasicParsing).StatusCode -eq 200) 'starts again after a crash'

Stop-Process $online, $kv -Force
Start-Sleep 2
Assert ((Invoke-WebRequest http://127.0.0.1:8086/telao -UseBasicParsing).StatusCode -eq 200) 'projector page without the online server'

Install
Assert (@(Get-Process server | Where-Object Path -eq $servidor).Count -eq 1) 'one server after installing again'
$status = Login $senha
Assert ($status -ge 200 -and $status -lt 300) "the password is kept ($status)"
