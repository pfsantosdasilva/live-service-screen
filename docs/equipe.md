# Guia da equipe

Para quem prepara e comanda o telão nos cultos. A instalação do notebook da igreja está em [local.md](local.md).

| Onde | Para quê | Quem usa |
| --- | --- | --- |
| App **Controle** (Android) ou a página `/controle` | Passar os slides | Líder e reserva |
| Páginas `/musicas` e `/cultos` | Cadastrar músicas e preparar o culto | Líder e reserva |
| Página `/historico` | Ver o que passou em cada dia | Líder e reserva |
| Notebook, em `http://127.0.0.1:8086/telao` | Projetor | Equipe técnica |
| App **Culto** (Android) ou a página `/ao-vivo` | Acompanhar no celular | Todos, sem senha |

O site é <https://idpbpp-culto.paulofsantos.com>. Ao abrir as páginas de preparo, ele pode pedir antes um código
enviado por e-mail.

## Durante a semana: preparar o culto

### 1. Cadastrar as músicas

Em **Músicas**, toque em **Nova música** e cole a letra. Uma linha em branco começa um novo slide, e cada slide tem no
máximo 4 linhas. **Como vai aparecer** mostra o resultado antes de salvar.

**Só aparecem nas telas músicas em domínio público.** O autor e o tradutor precisam ter morrido há mais de 70 anos.
Preencha o autor, o tradutor e **Onde foi verificado**, use o texto antigo do hino e marque **Confirmo que a letra está
em domínio público**. Na dúvida, não marque: a música fica guardada, mas não entra no culto.

### 2. Montar o culto

1. Em **Cultos**, preencha título e data em **Novo culto** e toque em **Criar culto**.
2. Adicione músicas, versículos (por exemplo `João 3:16` ou `Sl 23`) e avisos.
3. Coloque os itens na ordem e toque em **Salvar**.
4. Toque em **Usar este culto**. Sem isso, o controle continua no culto anterior.

Para aproveitar um culto antigo, abra-o e toque em **Repetir este culto**.

## No dia: antes de começar

- [ ] Notebook ligado, no Wi-Fi da igreja e no projetor, com o telão em tela cheia (tecla F11).
- [ ] Celular do líder carregado, com o app Controle aberto e já dentro da conta.
- [ ] A **Programação** no controle é a do culto de hoje.
- [ ] Toque em **Próximo** uma vez e veja se o projetor muda.
- [ ] Toque em **Apagar tela** até a hora de começar.

## Durante o culto

- **Próximo** e **Anterior** passam os slides. **A seguir** mostra o que vem depois.
- **Apagar tela** escurece todas as telas. **Mostrar tela** volta ao mesmo slide.
- Para pular, toque no slide desejado em **Programação**.

Líder e reserva podem estar conectados ao mesmo tempo. Se os dois tocarem juntos, só o primeiro toque vale, e o outro
celular avisa que a tela mudou.

## Se algo der errado

| O que acontece | O que fazer |
| --- | --- |
| A internet caiu | O projetor continua com o último slide. Siga [Se a internet cair](local.md#se-a-internet-cair). |
| O controle mostra **Reconectando…** | Espere alguns segundos. Se não voltar, confira a internet do celular. |
| **Nenhum culto escolhido** | Em **Cultos**, abra o culto e toque em **Usar este culto**. |
| Uma música não aparece na **Programação** | Falta a confirmação de domínio público em **Músicas**. |
| **Conta ou senha incorreta** | Confira a conta (Líder ou Reserva). Depois de 10 erros é preciso esperar até 15 minutos. |
| O celular do líder parou | A reserva entra com a própria conta e continua. |
| Um celular com o Controle foi perdido | Peça à equipe técnica para trocar a senha daquela conta na hora. |

## Ensaio antes do primeiro culto

Faça na igreja, com o projetor e a rede de verdade:

1. Prepare um culto com uma música, um versículo e um aviso, e passe todos os slides.
2. Acompanhe por um Android com o app Culto e por um iPhone em `/ao-vivo`.
3. Bloqueie um desses celulares por um minuto e desbloqueie: ele precisa voltar ao slide atual.
4. **Desligue a internet do roteador, com o Wi-Fi ligado.** O projetor precisa continuar com o slide.
5. No Wi-Fi da igreja, comande pelo endereço do notebook e passe mais alguns slides.
6. Ligue a internet de novo, espere um minuto e volte ao site. O próximo toque precisa mudar o projetor.
7. Em **Histórico**, confira se aparece também o que passou sem internet.
