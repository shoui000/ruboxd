# Decisões de arquitetura (ADRs)

Cada decisão de arquitetura relevante ganha um arquivo `NNNN-titulo.md` com:

- **Status**: `Proposta` (o PR que a implementa ainda está aberto), `Aceita` (está na `main`) ou `Substituída por NNNN`.
- **Contexto**: o problema e as restrições.
- **Decisão**: o que foi escolhido.
- **Consequências**: o que fica mais fácil, o que fica mais difícil e o que precisa ser lembrado.

Uma ADR aceita não é editada para mudar de ideia: escreva uma nova que a substitua.

| ADR | Título | Status |
|---|---|---|
| [0001](0001-tokens-guardados-como-hash.md) | Tokens de convite e de redefinição guardados só como hash | Aceita |
| [0002](0002-versionamento-do-cardapio.md) | Versionamento do cardápio por hash do conteúdo | Proposta |
| [0003](0003-scraper-e-agendador.md) | Scraper sem `gofeed` e agendador no pacote `importer` | Proposta |
