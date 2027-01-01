# Mantém o servidor do telão rodando. O Windows abre este arquivo ao iniciar.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

foreach ($linha in Get-Content 'culto.env' -Encoding UTF8) {
    if ($linha -match '^([A-Z_]+)=(.*)$') { Set-Item "Env:\$($Matches[1])" $Matches[2] }
}

while ($true) {
    # O registro anterior fica guardado: explica por que o programa parou.
    if (Test-Path 'culto.log') { Move-Item 'culto.log' 'culto.anterior.log' -Force }
    Start-Process (Join-Path $PSScriptRoot 'server.exe') -WorkingDirectory $PSScriptRoot -NoNewWindow -Wait `
        -RedirectStandardOutput 'culto.log' -RedirectStandardError 'culto.erros.log'
    Start-Sleep -Seconds 5
}
