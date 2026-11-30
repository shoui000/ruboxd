# ruboxd

Avaliações das refeições do Restaurante Universitário da UFES (campus Goiabeiras).
O site é fechado: só entra quem recebe um convite. Os membros dão nota (com meia estrela) para cada refeição,
avaliam os pratos, comentam, postam fotos e marcam com quem comeram.
O cardápio é importado automaticamente do site do RU, e as trocas de última hora geram novas versões dele.

> **Projeto independente, sem vínculo com a UFES.** O cardápio é lido do site público do RU (https://ru.ufes.br).
> As avaliações são opiniões dos usuários.

**Status:** em desenvolvimento. Ainda não há código executável.

## Stack

Go (`net/http` + `html/template` + HTMX), SQLite, em um único container Docker.

## Documentação

- [`docs/SPEC.md`](docs/SPEC.md): especificação do produto, do banco de dados e do design.
- [`docs/design/`](docs/design/README.md): mockups e tokens visuais.
- [`AGENTS.md`](AGENTS.md): regras de contribuição (fluxo com branch + PR, testes, padrões de código). Valem para pessoas e para agentes de IA.

## Rodando

```sh
docker compose up --build
```

(disponível quando a primeira versão do app chegar)

## Licença

[GNU AGPL-3.0](LICENSE). Quem rodar uma versão modificada deste site para outras pessoas precisa
disponibilizar o código-fonte dessa versão aos usuários.
