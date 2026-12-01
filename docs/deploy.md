# Deploy

Como pôr o ruboxd no ar num servidor com Docker. O app é um binário só, num container sem root e com o sistema de
arquivos somente leitura; tudo que muda fica no volume `/data`.

> Nada do que está aqui foi testado com o Docker numa máquina de produção ainda. Se algo não funcionar como descrito,
> abra uma issue.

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

> Atrás de um proxy, todo pedido chega ao ruboxd com o IP do proxy. Enquanto o login não ler o IP real de um proxy
> confiável, o limite de tentativas por IP (SPEC §7) vale para o site inteiro, e não por pessoa.

## Dados e backup

O volume `ruboxd-data` (montado em `/data`) guarda:

- `ruboxd.db`, `ruboxd.db-wal` e `ruboxd.db-shm`: o banco SQLite (em modo WAL, os três juntos são o banco);
- `uploads/`: as fotos.

Backup com o app parado, para os três arquivos do banco ficarem consistentes:

```sh
docker compose stop ruboxd
docker run --rm -v ruboxd_ruboxd-data:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/ruboxd-$(date +%F).tgz -C /data .
docker compose start ruboxd
```

O nome do volume leva o nome da pasta do projeto como prefixo (`ruboxd_ruboxd-data` quando a pasta é `ruboxd`);
confira com `docker volume ls`. Guarde os backups fora do servidor e com acesso restrito: o banco tem os dados das
contas (as senhas e os tokens só como hash).

## Atualizar

```sh
git pull
docker compose up -d --build
```

As migrations novas são aplicadas ao subir. Faça um backup antes.
