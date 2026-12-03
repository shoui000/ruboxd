# Decisões de arquitetura (ADRs)

Cada decisão de arquitetura relevante ganha um arquivo `NNNN-titulo.md` com:

- **Status**: `Proposta` (a implementação ainda não está toda na `main`), `Aceita` (está na `main`) ou `Substituída por NNNN`.
- **Contexto**: o problema e as restrições.
- **Decisão**: o que foi escolhido.
- **Consequências**: o que fica mais fácil, o que fica mais difícil e o que precisa ser lembrado.

Uma ADR aceita não é editada para mudar de ideia: escreva uma nova que a substitua.

**Quem muda o status:** o PR que completa a implementação de uma ADR troca o status dela de `Proposta` para `Aceita`
no mesmo PR. O status fica só no arquivo da ADR, não neste índice, para haver um lugar só para editar.
Esse mesmo PR **remove as notas de estado** da ADR (PRs abertos, "ainda não existe na `main`", itens pendentes), que
deixam de valer quando ela é aceita. Depois disso a ADR não é mais editada.

| ADR | Título |
|---|---|
| [0001](0001-tokens-guardados-como-hash.md) | Tokens de convite e de redefinição guardados só como hash |
| [0002](0002-versionamento-do-cardapio.md) | Versionamento do cardápio por hash do conteúdo |
| [0003](0003-scraper-e-agendador.md) | Scraper sem `gofeed` e agendador no pacote `importer` |
| [0004](0004-graficos-em-svg-no-servidor.md) | Gráficos em SVG feito no servidor, sem Chart.js |
