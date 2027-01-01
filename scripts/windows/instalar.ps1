# Instala o modo local no notebook ligado ao projetor (Windows 10 ou 11, 64 bits).
# Abra com dois cliques em instalar.cmd. Rodar de novo atualiza o programa e
# mantém as senhas e a cópia das músicas.
param([string]$SenhaParaTeste = '')
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2

$pacote = $PSScriptRoot
$pasta = Join-Path $env:LOCALAPPDATA 'Culto'
$servidor = Join-Path $pasta 'server.exe'
$porta = 8086

function Read-Senha($texto) {
    $segura = Read-Host $texto -AsSecureString
    (New-Object System.Net.NetworkCredential('', $segura)).Password
}

if (-not [Environment]::Is64BitOperatingSystem -or [Environment]::OSVersion.Version.Major -lt 10) {
    throw 'Este programa precisa do Windows 10 ou 11 de 64 bits.'
}
foreach ($nome in 'server.exe', 'iniciar.ps1', 'culto.ico', 'culto.env') {
    if (-not (Test-Path (Join-Path $pacote $nome))) { throw "Falta o arquivo $nome no pacote." }
}

# Uma versão que já esteja rodando: primeiro quem a reinicia, depois o servidor.
Get-CimInstance Win32_Process -Filter "Name = 'powershell.exe'" |
    Where-Object { $_.CommandLine -and $_.CommandLine.Contains((Join-Path $pasta 'iniciar.ps1')) } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Get-Process -Name server -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $servidor } |
    ForEach-Object { Stop-Process -Id $_.Id -Force; $_.WaitForExit(5000) | Out-Null }

New-Item -ItemType Directory -Force -Path (Join-Path $pasta 'dados') | Out-Null
foreach ($nome in 'server.exe', 'iniciar.ps1', 'culto.ico', 'culto.env') {
    Copy-Item (Join-Path $pacote $nome) $pasta -Force
    Unblock-File (Join-Path $pasta $nome)
}

# As senhas vão pela entrada do programa, nunca na linha de comando.
$OutputEncoding = New-Object System.Text.UTF8Encoding $false
Push-Location $pasta
$env:DB_PATH = 'dados/culto.db'
foreach ($conta in 'lider', 'reserva') {
    $feita = Join-Path $pasta "dados\.senha-$conta"
    while (-not (Test-Path $feita)) {
        if ($SenhaParaTeste) {
            $senha = $SenhaParaTeste
        } else {
            Write-Host "`nCrie a senha do NOTEBOOK para a conta $conta (12 ou mais letras, diferente da senha do site)."
            $senha = Read-Senha 'Senha'
            if ($senha -cne (Read-Senha 'Repita')) { Write-Host 'As senhas são diferentes.'; continue }
        }
        if ([Text.Encoding]::UTF8.GetByteCount($senha) -lt 12) { Write-Host 'A senha é curta demais.'; continue }
        # No Windows PowerShell, o que um programa escreve no canal de erros viraria uma exceção.
        $ErrorActionPreference = 'Continue'
        $senha | & $servidor -set-password $conta 2>&1 | Out-Null
        $ErrorActionPreference = 'Stop'
        if ($LASTEXITCODE -ne 0) { throw "Não foi possível guardar a senha da conta $conta." }
        New-Item -ItemType File -Path $feita | Out-Null
    }
}
Remove-Item Env:\DB_PATH
Pop-Location

# Antes de iniciar, para o Windows não perguntar. Só a rede local entra.
$regra = @"
Get-NetFirewallRule -DisplayName 'Culto (telao)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'Culto (telao)' -Direction Inbound -Action Allow -Protocol TCP -LocalPort $porta -Program '$($servidor.Replace("'", "''"))' -RemoteAddress LocalSubnet -Profile Any | Out-Null
"@
$codificada = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($regra))
Write-Host "`nO Windows vai pedir permissão para liberar a rede local. Escolha Sim."
try {
    Start-Process powershell.exe -Verb RunAs -Wait -WindowStyle Hidden -ArgumentList '-NoProfile', '-EncodedCommand', $codificada
} catch {
    Write-Warning 'A rede local não foi liberada: sem internet, o celular não vai conseguir comandar. Rode de novo e escolha Sim.'
}

# Iniciar sozinho quando alguém entra no Windows, sem janela.
$shell = New-Object -ComObject WScript.Shell
$iniciar = Join-Path $pasta 'iniciar.ps1'
$argumentos = "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$iniciar`""
$atalho = $shell.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Startup')) 'Culto.lnk'))
$atalho.TargetPath = Join-Path $PSHOME 'powershell.exe'
$atalho.Arguments = $argumentos
$atalho.WorkingDirectory = $pasta
$atalho.WindowStyle = 7
$atalho.Save()

# O telão em tela cheia, com um perfil próprio do navegador.
$navegador = @(
    "$env:ProgramFiles\Google\Chrome\Application\chrome.exe"
    "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe"
    "$env:LOCALAPPDATA\Google\Chrome\Application\chrome.exe"
    "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
    "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe"
) | Where-Object { Test-Path $_ } | Select-Object -First 1
$telao = "http://127.0.0.1:$porta/telao"
if ($navegador) {
    $atalho = $shell.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Desktop')) 'Telao do culto.lnk'))
    $atalho.TargetPath = $navegador
    $atalho.Arguments = "--kiosk $telao --edge-kiosk-type=fullscreen --no-first-run --user-data-dir=`"$(Join-Path $pasta 'navegador')`""
    $atalho.IconLocation = "$(Join-Path $pasta 'culto.ico'),0"
    $atalho.Save()
}

Start-Process (Join-Path $PSHOME 'powershell.exe') -ArgumentList $argumentos -WorkingDirectory $pasta -WindowStyle Hidden

$pronto = $false
foreach ($i in 1..30) {
    Start-Sleep -Seconds 1
    try {
        Invoke-WebRequest "http://127.0.0.1:$porta/readyz" -UseBasicParsing -TimeoutSec 2 | Out-Null
        $pronto = $true
        break
    } catch { }
}
if (-not $pronto) { throw "O programa não iniciou. Veja $pasta\culto.log" }

Write-Host "`nLigação com o site:"
Start-Sleep -Seconds 6
Get-Content (Join-Path $pasta 'culto.log') -Encoding UTF8 |
    Select-String '"msg":"[^"]*(online|offline)[^"]*"' | Select-Object -Last 6 |
    ForEach-Object { Write-Host "  $($_.Matches[0].Value)" }

# O endereço deste notebook na rede. Connect em UDP só escolhe a placa: nada é enviado.
$ip = 'ENDERECO-DO-NOTEBOOK'
$udp = New-Object System.Net.Sockets.UdpClient
try {
    $udp.Connect('1.1.1.1', 53)
    $ip = $udp.Client.LocalEndPoint.Address.ToString()
} catch { } finally { $udp.Close() }
Write-Host ''
if ($navegador) { Write-Host 'Telão: abra "Telao do culto" na área de trabalho. Para sair: Alt+F4.' }
else { Write-Host "Telão: abra $telao no navegador e aperte F11." }
Write-Host "Se a internet cair, no navegador do celular do líder: http://${ip}:$porta/controle"
