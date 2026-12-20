# ruboxd

Avaliações das refeições do Restaurante Universitário da UFES (campus Goiabeiras).
O site é fechado: só entra quem recebe um convite. Os membros dão nota (com meia estrela) para cada refeição,
avaliam os pratos, comentam, postam fotos e marcam com quem comeram.
O cardápio é importado automaticamente do site do RU, e as trocas de última hora geram novas versões dele.

> **Projeto independente, sem vínculo com a UFES.** O cardápio é lido do site público do RU (https://ru.ufes.br).
> As avaliações são opiniões dos usuários.

**Status:** tudo o que o [SPEC](docs/SPEC.md) descreve já está implementado, mas o site ainda não rodou em produção:

- importação do cardápio do site do RU, com versões quando ele muda e edição à mão pelo admin;
- login, cadastro por convite, convites e redefinição de senha;
- a tela Hoje e a página de cada refeição, com médias, avaliações, curtidas e os destaques da semana;
- avaliar uma refeição: nota geral em meia estrela, nota por prato, comentário, fotos, "comi com" e o relato de que
  foi servido algo diferente;
- as telas de Pratos (ranking e página de cada prato), Estatísticas e Perfil;
- a administração: pendentes, usuários (banir, convites, link de senha), pratos duplicados e moderação;
- cópias automáticas do banco.

O que está em aberto fica nas [issues](https://github.com/shoui000/ruboxd/issues).

## Stack

Go (`net/http` + `html/template` + HTMX), SQLite, em um único container Docker.

## Feito com IA

Este projeto é **principalmente vibecodado**: a maior parte do código, dos testes, da documentação e das revisões de PR
é escrita por agentes de IA (Claude Code, entre outros), e as pessoas decidem o que entra. Os mantenedores definem o
produto (o [SPEC](docs/SPEC.md)), aprovam o design e fazem o merge.

O que segura a qualidade são as regras do [`AGENTS.md`](AGENTS.md), que valem igual para gente e para agente: um
assunto por PR, teste para toda mudança de comportamento, `make check` e CI verdes antes do merge. Mesmo assim, leia o
código com olhar crítico. Se encontrar um bug, abra uma issue; se for de segurança, reporte em privado (aba Security).

## Documentação

- [`docs/SPEC.md`](docs/SPEC.md): especificação do produto, do banco de dados e do design.
- [`docs/design/`](docs/design/README.md): mockups e tokens visuais.
- [`docs/adr/`](docs/adr/README.md): decisões de arquitetura e o motivo de cada uma.
- [`AGENTS.md`](AGENTS.md): regras de contribuição (fluxo com branch + PR, testes, padrões de código). Valem para pessoas e para agentes de IA.

## Rodando

Com Docker (plugin `compose`):

```sh
docker compose up --build
docker compose exec ruboxd /ruboxd createadmin <usuario>   # em outro terminal; pede a senha duas vezes
```

Depois, abra http://localhost:8080 e entre com esse usuário. Para convidar mais gente, gere um convite em `/convites`.

Sem Docker, com Go 1.27:

```sh
make run     # compila e sobe em :8080, dados em ./data
make check   # gofmt, go mod tidy, go vet, staticcheck, sqlc diff, testes com -race
make vuln    # govulncheck: vulnerabilidades conhecidas que o código alcança (precisa de rede)
```

Se o seu Go for mais antigo (ex.: o do Fedora), rode `go env -w GOTOOLCHAIN=auto` uma vez:
o Go baixa sozinho a versão pedida no `go.mod`.

Para criar o primeiro administrador sem Docker:

```sh
make build && RUBOXD_DATA_DIR=./data ./bin/ruboxd createadmin <usuario>
```

A configuração é por variáveis de ambiente (veja [`.env.example`](.env.example) e o SPEC §10).

Para pôr no ar (HTTPS, backup, atualização), veja [`docs/deploy.md`](docs/deploy.md).

## Licença

[GNU AGPL-3.0](LICENSE). Quem rodar uma versão modificada deste site para outras pessoas precisa
disponibilizar o código-fonte dessa versão aos usuários.

As fontes [Fraunces](https://github.com/undercasetype/Fraunces) e [Work Sans](https://github.com/weiweihuanghuang/Work-Sans),
servidas pelo próprio site, são distribuídas sob a SIL Open Font License 1.1
(veja [`internal/web/static/fonts/`](internal/web/static/fonts/)).
