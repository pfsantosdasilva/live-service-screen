# O notebook da igreja (modo local)

O notebook que fica ligado ao projetor roda o mesmo programa do site. Enquanto há internet, ele copia as músicas e os
cultos do site e mostra no projetor o mesmo slide que o líder escolhe. **Se a internet cair, o projetor continua
funcionando**, e o líder passa a comandar pelo endereço do notebook, no Wi-Fi da igreja.

O projetor abre sempre o endereço do notebook, com ou sem internet.

## No dia do culto

1. Ligue o notebook no Wi-Fi da igreja e no projetor. O programa inicia sozinho.
2. No navegador do notebook, abra `http://127.0.0.1:8086/telao` e coloque em tela cheia (tecla F11).
3. O líder usa o site pelo celular, como sempre.

### Se a internet cair

Não mexa no projetor: o último slide continua na tela.

1. No notebook, abra o terminal e digite `hostname -I`. O primeiro número (por exemplo `192.168.0.20`) é o endereço
   do notebook.
2. No celular do líder, **conectado ao Wi-Fi da igreja**, abra `http://192.168.0.20:8086/controle` (com o seu número).
   Se o celular avisar que o Wi-Fi não tem internet, escolha continuar conectado. Se a página não abrir, desligue os
   dados móveis.
3. Entre com a **senha do notebook** (diferente da senha do site) e continue o culto.

Quem estiver no Wi-Fi da igreja pode acompanhar em `http://192.168.0.20:8086/ao-vivo`.

### Quando a internet voltar

Não precisa fazer nada. O projetor continua com o slide escolhido no notebook. Na próxima vez que o líder tocar em
alguma coisa **no site**, o projetor volta a seguir o site. Por isso, volte a usar o site: quem acompanha pela
internet não vê o que é feito no notebook.

O que foi mostrado sem internet vai sozinho para o histórico do site, em até um minuto depois que a internet volta,
sem repetir o que já estava lá. Se o notebook for desligado antes, o envio acontece na próxima vez que ele for ligado
com internet.

### Músicas e cultos

**São editados somente no site.** No notebook dá para escolher qual culto usar e passar os slides, mas não dá para
criar, alterar ou apagar. Prepare tudo antes, com internet; o notebook copia as mudanças em poucos segundos.

## Primeira instalação

Parte para quem cuida da parte técnica. O notebook precisa de Linux ou de Windows 10 ou 11 de 64 bits.

### No servidor

No arquivo `.env` do servidor, preencha `SYNC_TOKEN` com um valor aleatório de pelo menos 32 caracteres (por exemplo,
o resultado de `openssl rand -hex 32`) e rode `make public`. Uma instalação nova já vem com um valor, criado por
`scripts/init_env.sh`.

Se o site estiver atrás do Cloudflare Access, crie um *service token* e uma política **Service Auth** que o permita na
aplicação.

### No notebook com Windows

1. Em um computador com o repositório, gere o programa e junte em uma pasta:

   ```sh
   mkdir -p pacote
   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o pacote/server.exe ./cmd/server
   cp scripts/windows/instalar.* scripts/windows/iniciar.ps1 scripts/windows/culto.ico pacote/
   ```

2. Crie nela o arquivo `culto.env` com o conteúdo mostrado abaixo, na parte do Linux. Ele tem segredos: leve a pasta em
   um pendrive e apague-a depois de instalar.
3. No notebook, abra `instalar.cmd` com dois cliques. Ele pede as senhas do notebook, libera a porta só para a rede
   local, faz o programa iniciar quando alguém entra no Windows e cria **Telao do culto** na área de trabalho, com o logo da igreja.

O programa fica em `%LOCALAPPDATA%\Culto`, com o registro em `culto.log`. Abrir o instalador de novo atualiza o
programa e mantém as senhas.

### No notebook com Linux

1. No repositório, rode `make build` e copie o programa:

   ```sh
   mkdir -p -m 700 ~/culto
   cp dist/server ~/culto/
   ```

2. Crie o arquivo de configuração, que só o seu usuário pode ler:

   ```sh
   cd ~/culto
   install -m 600 /dev/null culto.env
   nano culto.env
   ```

   Com este conteúdo:

   ```sh
   HTTP_ADDR=0.0.0.0:8086
   COOKIE_SECURE=false
   DB_PATH=dados/culto.db
   UPSTREAM_URL=https://idpbpp-culto.paulofsantos.com
   # Cole depois do sinal de igual o mesmo valor do servidor.
   SYNC_TOKEN=
   # Somente se o site estiver atrás do Cloudflare Access:
   CF_ACCESS_CLIENT_ID=
   CF_ACCESS_CLIENT_SECRET=
   ```

3. Defina as senhas do notebook. **Use senhas diferentes das do site**: no Wi-Fi da igreja o acesso é por `http`, sem
   criptografia, e alguém na mesma rede poderia ler o que passa. Cada senha tem de 12 a 128 caracteres. Repita para
   `lider` e `reserva`:

   ```sh
   cd ~/culto
   read -rs -p "Senha: " SENHA; echo
   printf '%s' "$SENHA" | (set -a; . ./culto.env; exec ./server -set-password lider)
   unset SENHA
   ```

4. Faça o programa iniciar sozinho. Crie `~/.config/systemd/user/culto.service`:

   ```ini
   [Unit]
   Description=Tela do culto (modo local)

   [Service]
   WorkingDirectory=%h/culto
   EnvironmentFile=%h/culto/culto.env
   ExecStart=%h/culto/server
   Restart=always
   RestartSec=5

   [Install]
   WantedBy=default.target
   ```

   E ative:

   ```sh
   systemctl --user daemon-reload
   systemctl --user enable --now culto
   loginctl enable-linger "$USER"
   ```

5. Se o notebook usa firewall (`ufw`), libere a porta só para a rede local:
   `sudo ufw allow from 192.168.0.0/16 to any port 8086 proto tcp`.
6. Desligue a suspensão automática do notebook, e, se o roteador permitir, reserve para ele um endereço fixo.

### Conferir

`journalctl --user -u culto` mostra o que o programa está fazendo. `library copy: online` e `live mirror: online` dizem
que a cópia está funcionando. Antes do primeiro culto, desligue a internet do roteador e faça um ensaio.

Se o notebook for reiniciado sem internet, ele abre com a última cópia, mas a tela começa vazia: o líder escolhe o
slide de novo.
