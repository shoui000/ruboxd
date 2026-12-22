# Deploy

Como pôr o ruboxd no ar num servidor com Docker. O app é um binário só, num container sem root e com o sistema de
arquivos somente leitura; tudo que muda fica no volume `/data`.

> Testado em 1º/12/2026 com Docker 29.9 e Compose 5.8, num repositório recém-clonado: subir, `createadmin`, login,
> `.env`, Caddy (no servidor e em container), `RUBOXD_TRUSTED_PROXIES` e o backup completo com restauração. As cópias
> automáticas, o `ruboxd backup` e a restauração de uma cópia foram testados em 20/12/2026, com Docker 29.10 e
> Compose 5.8. Ainda não rodou num servidor de produção com domínio e HTTPS de verdade. Se algo não funcionar como
> descrito, abra uma issue.

## O que precisa

- Um servidor com Docker e o plugin `compose`.
- Um domínio apontando para o servidor.
- Um proxy reverso com HTTPS na frente (exemplo com Caddy abaixo). O ruboxd só fala HTTP: o HTTPS é do proxy.

## Passo a passo

```sh
git clone https://github.com/shoui000/ruboxd.git
cd ruboxd
cp .env.example .env
# edite o .env (veja "Variáveis")
docker compose up -d --build
docker compose exec ruboxd /ruboxd createadmin <usuario>   # pede a senha duas vezes
```

O `serve` aplica as migrations ao subir e começa a importar o cardápio do site do RU.

Se um admin esquecer a senha, gere o link de troca no servidor (pela tela, um admin não gera o link de outro):

```sh
docker compose exec ruboxd /ruboxd resetlink <usuario>   # imprime o link, que vale 24 h
```

## Variáveis

Ficam no `.env` (nunca vai para o git). A lista completa e os padrões estão no [SPEC §10](SPEC.md#10-configuração-env).

| Variável | Em produção |
|---|---|
| `RUBOXD_SECURE_COOKIES` | **`true`**. Sem isso o cookie de sessão sai sem `Secure`. O `docker-compose.yml` usa `false` se a variável não estiver no `.env`, para o desenvolvimento local em HTTP. |
| `RUBOXD_BASE_URL` | O endereço público, com `https://` (vai nos links de convite). |
| `RUBOXD_SOURCE_URL` | O repositório **do código que está rodando**. Se você mudou o código, aponte para o seu fork: a AGPL-3.0 exige que quem usa o site tenha acesso a esse código. |
| `RUBOXD_INVITE_TTL` | Validade dos convites (padrão `336h`, 14 dias). |
| `RUBOXD_MEAL_OPENS` | Início do desjejum, almoço e jantar (padrão `06:30,10:30,17:00`). |
| `RUBOXD_SCRAPE_ENABLED` | `true`. Use `false` só para testar sem buscar o cardápio. |

## HTTPS com Caddy

Deixe a porta do ruboxd só no `localhost` e o Caddy na frente. Num `docker-compose.override.yml` (fora do git):

```yaml
services:
  ruboxd:
    ports: !override
      - "127.0.0.1:8080:8080"
```

`Caddyfile`:

```
ruboxd.example.org {
    reverse_proxy 127.0.0.1:8080
}
```

O Caddy tira e renova o certificado sozinho.

No `.env`, diga ao ruboxd que o Caddy é um proxy confiável, para o limite de tentativas por IP (SPEC §7) contar o IP
de cada pessoa e não o do proxy:

```
RUBOXD_TRUSTED_PROXIES=172.16.0.0/12
```

Com o ruboxd no Docker e o Caddy no servidor, o pedido do Caddy não chega ao container como `127.0.0.1`: chega pelo
gateway da rede do compose (um endereço como `172.18.0.1`, dentro de `172.16.0.0/12`). Confira com
`docker network inspect ruboxd_default` (campo `Gateway`) e use o endereço exato, se preferir. Sem Docker, com o
ruboxd e o Caddy na mesma máquina, é `127.0.0.1`.

> **Só confie no gateway com a porta presa ao `localhost`** (o `docker-compose.override.yml` acima). Com a porta
> publicada em `0.0.0.0`, quem acessar o ruboxd direto, sem passar pelo Caddy, também chega pelo gateway: seria tratado
> como proxy e poderia inventar o próprio IP no `X-Forwarded-For`, escapando do limite de tentativas.

### Caddy num container

Se o Caddy também roda no Docker, `127.0.0.1` dentro dele é o próprio container do Caddy, não o servidor. Ponha o Caddy
no mesmo compose, fale com o ruboxd pelo nome do serviço e não publique a porta do ruboxd. No
`docker-compose.override.yml`:

```yaml
services:
  ruboxd:
    ports: !reset []   # só o Caddy, pela rede do compose, chega ao ruboxd
  caddy:
    image: caddy:2
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy-data:/data      # certificados
      - caddy-config:/config

volumes:
  caddy-data:
  caddy-config:
```

`Caddyfile`:

```
ruboxd.example.org {
    reverse_proxy ruboxd:8080
}
```

O endereço do container do Caddy muda quando ele é recriado, então confie na sub-rede da rede do compose (campo `Subnet`
de `docker network inspect ruboxd_default`), por exemplo `RUBOXD_TRUSTED_PROXIES=172.19.0.0/16`. Como a porta do ruboxd
não está publicada, só os containers dessa rede (e o próprio servidor) chegam a ele. O Caddy troca o `X-Forwarded-For`
que o cliente mandar pelo IP que ele viu, então um cabeçalho forjado não escapa do limite.

Sem o `RUBOXD_TRUSTED_PROXIES`, todo pedido chega com o IP do Caddy e o limite de 50 tentativas de login vale para o site
inteiro. Só liste proxies seus: quem estiver na lista pode dizer qualquer IP no `X-Forwarded-For`.

## Dados e backup

O volume `ruboxd-data` (montado em `/data`) guarda:

- `ruboxd.db`, `ruboxd.db-wal` e `ruboxd.db-shm`: o banco SQLite (em modo WAL, os três juntos são o banco);
- `uploads/`: as fotos;
- `backups/`: as cópias automáticas do banco.

### Cópias automáticas

Com o app rodando, ele copia o banco para `/data/backups/ruboxd-<data e hora em UTC>.db` a cada
`RUBOXD_BACKUP_INTERVAL` (padrão: `24h`) e mantém as `RUBOXD_BACKUP_KEEP` mais novas (padrão: 7). Cada cópia é um
arquivo só, consistente, feito com `VACUUM INTO`, sem parar o app. Para restaurar, basta ele, sem `-wal` nem `-shm`.
Ao reiniciar, o app espera a cópia mais nova completar o intervalo antes de fazer outra. Assim, um loop de reinício
não troca as cópias boas por cópias de um banco quebrado. `RUBOXD_BACKUP_INTERVAL=0` desliga as cópias.

As cópias ficam **no mesmo volume** que o banco: protegem de um erro no app ou de uma migration, não de perder o
disco. Leve-as para fora do servidor, por exemplo com um cron no host:

```sh
docker compose cp ruboxd:/data/backups ./backups-ruboxd
```

Cópia na hora (antes de atualizar, por exemplo), também com o app rodando:

```sh
docker compose exec ruboxd /ruboxd backup /data/backups/manual-$(date +%F).db
```

As cópias com outro nome, como essa, não entram na rotação: apague-as quando não servirem mais.

#### Restaurar uma cópia

Isto troca o banco pelo da cópia: o que foi feito depois dela (contas, avaliações, convites) se perde. Com o app
**parado**, o banco atual (com o `-wal` e o `-shm`, se houver) vai para uma pasta `antes-da-restauracao-<data>` no
volume, a cópia vira o `ruboxd.db` e o dono passa a ser o usuário do app (uid 65532). Troque `ruboxd_ruboxd-data` pelo
nome do volume (veja `docker volume ls`) e o nome do arquivo pelo da cópia:

```sh
docker compose stop ruboxd
docker run --rm -v ruboxd_ruboxd-data:/data alpine sh -c '
  set -e
  copia=/data/backups/ruboxd-AAAAMMDDTHHMMSSZ.db
  test "$(head -c 15 "$copia")" = "SQLite format 3" || { echo "não é um banco SQLite: $copia" >&2; exit 1; }
  cd /data
  antes=antes-da-restauracao-$(date -u +%Y%m%dT%H%M%SZ)
  mkdir "$antes"
  if ls ruboxd.db* >/dev/null 2>&1; then mv ruboxd.db* "$antes"/; fi
  cp "$copia" ruboxd.db
  chown 65532:65532 ruboxd.db "$antes"
  chmod 600 ruboxd.db
  ls -ln /data'
docker compose start ruboxd
```

Para uma cópia trazida de fora do servidor (por exemplo, a que o `docker compose cp` levou), monte a pasta dela e
aponte `copia` para lá: acrescente `-v "$PWD":/backup:ro` (`:ro,z` com SELinux) ao `docker run` e use
`copia=/backup/ruboxd-AAAAMMDDTHHMMSSZ.db`. Num servidor novo, suba o app uma vez antes (`docker compose up -d`),
para o volume ser criado com o dono certo; o banco vazio que ele cria vai para a pasta `antes-da-restauracao-<data>`.

Se o arquivo não existir ou não começar como um banco SQLite, o `docker run` para antes de mexer em qualquer coisa
(diz `não é um banco SQLite` e não lista o `/data`), e o `start` sobe o app com o banco de antes.

Cuidados:

- **Não pule o `stop`.** Com o app rodando, ele continua gravando no banco antigo, que já está aberto.
- **O `-wal` e o `-shm` antigos não podem ficar** ao lado da cópia: o SQLite aplicaria a ela o WAL de outro banco.
  Por isso o `mv ruboxd.db*` leva os três juntos.
- **O dono tem de ser o uid 65532.** O `cp` dentro do `alpine` cria o arquivo como `root`, e o app, sem root, não
  conseguiria gravar nele.

Confira se voltou:

```sh
docker compose ps                      # o STATUS chega a "(healthy)" em até um minuto
docker compose logs --tail 20 ruboxd   # sem "ruboxd failed"
```

Se a cópia estiver estragada, o app não consegue abrir o banco e fica reiniciando: o `ps` mostra `Restarting` e o log
diz o motivo (por exemplo, `file is not a database`). O `/healthz` não lê o banco, então confira também entrando no
site. Se a cópia for de uma versão mais antiga, o app aplica as migrations novas ao subir.

Deu certo? Apague a pasta quando não precisar mais dela (troque o nome pelo que o `ls -ln` mostrou):

```sh
docker run --rm -v ruboxd_ruboxd-data:/data alpine rm -r /data/antes-da-restauracao-AAAAMMDDTHHMMSSZ
```

Deu errado? Ponha o banco de antes de volta:

```sh
docker compose stop ruboxd
docker run --rm -v ruboxd_ruboxd-data:/data alpine sh -c '
  set -e
  cd /data
  antes=antes-da-restauracao-AAAAMMDDTHHMMSSZ
  ls "$antes"/ruboxd.db
  rm -f ruboxd.db ruboxd.db-wal ruboxd.db-shm
  mv "$antes"/ruboxd.db* .
  rmdir "$antes"'
docker compose start ruboxd
```

As fotos não entram nas cópias: as enviadas depois da cópia ficam no `uploads/` sem avaliação que as use, e as apagadas
depois dela aparecem quebradas nas avaliações restauradas. A cópia usada continua em `backups/` e sai da rotação como
as outras; se ela importa, leve-a para fora antes.

### Backup completo (com as fotos)

As fotos não entram nas cópias do banco. Para levar tudo, com o app parado, para os três arquivos do banco ficarem
consistentes:

```sh
docker compose stop ruboxd
docker run --rm -v ruboxd_ruboxd-data:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/ruboxd-$(date +%F).tgz -C /data .
docker compose start ruboxd
```

O nome do volume leva o nome da pasta do projeto como prefixo (`ruboxd_ruboxd-data` quando a pasta é `ruboxd`);
confira com `docker volume ls`. Com o app parado, o SQLite junta o WAL ao banco, então o backup costuma ter só o
`ruboxd.db` (e o `uploads/`, quando houver fotos).

Em servidor com SELinux (Fedora, RHEL, Rocky…), o `tar` dá `Permission denied` em `/backup`. Acrescente `z` à pasta
montada, no backup e na restauração: `-v "$PWD":/backup:z` e `-v "$PWD":/backup:ro,z`.

Para restaurar um backup (isto **apaga** o que está no volume):

```sh
docker compose stop ruboxd
docker run --rm -v ruboxd_ruboxd-data:/data -v "$PWD":/backup:ro alpine \
  sh -c 'cd /data && find . -mindepth 1 -delete && tar xzf /backup/ruboxd-AAAA-MM-DD.tgz'
docker compose start ruboxd
```

O `tar` mantém o dono dos arquivos (o usuário `nonroot`, uid 65532), então o app volta a ler e gravar no volume.
Guarde os backups fora do servidor e com acesso restrito: o banco tem os dados das contas (as senhas e os tokens só
como hash).

## Atualizar

```sh
git pull
docker compose up -d --build
```

As migrations novas são aplicadas ao subir. Faça uma cópia antes (`/ruboxd backup`, acima).

### Correções de segurança do Go e das dependências

O repositório avisa quando sai uma correção:

- O workflow `govulncheck` roda o [govulncheck](https://go.dev/doc/tutorial/govulncheck) a cada PR, a cada push na
  `main` e toda segunda-feira. Ele usa o Go da linha `go` do `go.mod` (o mesmo do `Dockerfile`) e falha quando o código
  chama uma vulnerabilidade conhecida da biblioteca padrão ou de uma dependência. Localmente: `make vuln` (precisa de
  rede, para baixar a base de vulnerabilidades).
- O Dependabot (`.github/dependabot.yml`) abre PRs com as versões novas: uma vez por mês, um PR com as dependências Go
  (raiz e `tools/`), outro só com o SQLite e outro com as GitHub Actions; toda semana, as imagens do `Dockerfile`.

Quando sair uma versão nova do Go (o Dependabot abre o PR trocando `golang:1.27.5` por `golang:1.27.6`, por exemplo),
suba no mesmo PR a linha `go` do `go.mod` e do `tools/go.mod` para a mesma versão. Assim o CI testa e o govulncheck confere a
versão com que a imagem é compilada. Depois do merge, atualize o servidor como acima.
