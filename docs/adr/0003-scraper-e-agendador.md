# 0003 · Scraper sem `gofeed` e agendador no pacote `importer`

**Status:** Proposta

Implementada pelo #10 (só Goiabeiras), #12 (RSS e busca HTTP), #16 (importador) e #17 (agendador). O SPEC é atualizado
em cada um deles: §3.2 no #10, §1 (sem `gofeed`) e §3.3 no #12, §9 (pacote `importer`) no #16 e a agenda do §3.3 no #17.

## Contexto

O SPEC §1 previa a biblioteca `mmcdole/gofeed` para o RSS, e o §9 colocava o agendador dentro de `internal/scraper`. Na implementação apareceram três pontos:

1. O feed do RU é RSS 2.0 simples, e a descrição de cada item é o mesmo HTML da página do dia.
2. O pacote `menus` (gravação das versões) importa o `scraper` (tipos `Menu` e `Item`, `Hash`). Se o agendador ficasse no `scraper`, ele teria que importar o `menus`, e Go não aceita importação circular.
3. O site serve as duas unidades ("Goiabeiras e Maruipe") e às vezes separa um prato por campus.

## Decisão

- **RSS com `encoding/xml`** da biblioteca padrão: são ~10 linhas, e o AGENTS.md pede para preferir a stdlib. A descrição de cada item passa pelo mesmo `ParseBody` da página do dia.
- **Pacote `internal/importer`** acima de `scraper` e `menus`:
  - `Importer` busca, grava e registra cada busca em `scrape_runs`, sempre fechando a linha, mesmo se o servidor for desligado no meio;
  - `Scheduler` decide quando buscar, seguindo a agenda do SPEC §3.3 (execução completa a cada hora, com as páginas
    de hoje e dos próximos 6 dias e depois o RSS; página de hoje a cada 15 min nas janelas de refeição). As janelas
    seguem o **horário de Brasília**, com início inclusivo e fim exclusivo. *(Pendente do #17: a ordem da execução
    completa e as janelas em horário de Brasília só entram no SPEC §3.3 com ele.)*
- **Só Goiabeiras:** linhas "Maruípe: …" ou "Maruípe - …" são descartadas, "Goiabeiras: …" perde o prefixo, e um prefixo
  que cita os dois campi é tratado como prato compartilhado. Cardápios cujo título cita só Maruípe são ignorados.
- Itens do RSS e posts da página que não são refeição (avisos como "Funcionamento do desjejum…") são ignorados e vão
  para o log. A refeição cancelada é lida da página do dia, onde aparece como aviso no corpo da própria refeição.

## Consequências

- Nenhuma dependência para o RSS. Se o RU mudar para Atom ou outro formato, o parser precisa ser revisto.
- `scraper` fica puro (HTTP + parsing, testável só com fixtures), `menus` só conhece o banco, e `importer` é o único que conhece os dois.
- Para atender Maruípe no futuro, a escolha do campus vira configuração em vez de regra fixa.
- O servidor roda em UTC no container; toda conta de horário de refeição precisa passar por `America/Sao_Paulo` (o `time/tzdata` vai embutido no binário).
