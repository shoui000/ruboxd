# ruboxd

Avaliações das refeições do Restaurante Universitário da UFES (campus Goiabeiras).
O site é fechado: só entra quem recebe um convite. Os membros dão nota (com meia estrela) para cada refeição,
avaliam os pratos, comentam, postam fotos e marcam com quem comeram.
O cardápio é importado automaticamente do site do RU, e as trocas de última hora geram novas versões dele.

> **Projeto independente, sem vínculo com a UFES.** O cardápio é lido do site público do RU (https://ru.ufes.br).
> As avaliações são opiniões dos usuários.

**Status:** em desenvolvimento. Por enquanto o servidor só responde em `/healthz`.

## Stack

Go (`net/http` + `html/template` + HTMX), SQLite, em um único container Docker.

## Documentação

- [`docs/SPEC.md`](docs/SPEC.md): especificação do produto, do banco de dados e do design.
- [`docs/design/`](docs/design/README.md): mockups e tokens visuais.
- [`docs/adr/`](docs/adr/README.md): decisões de arquitetura e o motivo de cada uma.
- [`AGENTS.md`](AGENTS.md): regras de contribuição (fluxo com branch + PR, testes, padrões de código). Valem para pessoas e para agentes de IA.

## Rodando

Com Docker (plugin `compose`):

```sh
docker compose up --build
curl localhost:8080/healthz
```

Sem Docker, com Go 1.27:

```sh
make run     # compila e sobe em :8080, dados em ./data
make check   # gofmt, go vet, staticcheck, sqlc diff, testes com -race
```

Se o seu Go for mais antigo (ex.: o do Fedora), rode `go env -w GOTOOLCHAIN=auto` uma vez:
o Go baixa sozinho a versão pedida no `go.mod`.

A configuração é por variáveis de ambiente (veja [`.env.example`](.env.example) e o SPEC §10).

## Licença

[GNU AGPL-3.0](LICENSE). Quem rodar uma versão modificada deste site para outras pessoas precisa
disponibilizar o código-fonte dessa versão aos usuários.
