# 0003 · Scraper sem `gofeed` e agendador no pacote `importer`

**Status:** Proposta (#12, #16 e #17 abertos)

## Contexto

O SPEC §1 previa a biblioteca `mmcdole/gofeed` para o RSS, e o §9 colocava o agendador dentro de `internal/scraper`. Na implementação apareceram três pontos:

1. O feed do RU é RSS 2.0 simples, e a descrição de cada item é o mesmo HTML da página do dia.
2. O pacote `menus` (gravação das versões) importa o `scraper` (tipos `Menu` e `Item`, `Hash`). Se o agendador ficasse no `scraper`, ele teria que importar o `menus`, e Go não aceita importação circular.
3. O site serve as duas unidades ("Goiabeiras e Maruipe") e às vezes separa um prato por campus.

## Decisão

- **RSS com `encoding/xml`** da biblioteca padrão: são ~10 linhas, e o AGENTS.md pede para preferir a stdlib. A descrição de cada item passa pelo mesmo `ParseBody` da página do dia.
- **Pacote `internal/importer`** acima de `scraper` e `menus`:
  - `Importer` busca, grava e registra cada busca em `scrape_runs`, sempre fechando a linha, mesmo se o servidor for desligado no meio;
  - `Scheduler` decide quando buscar: completa a cada hora; página de hoje a cada 15 min nas janelas de refeição, em **horário de Brasília** (início inclusivo, fim exclusivo).
- **Só Goiabeiras:** linhas "Maruípe: …" são descartadas e "Goiabeiras: …" perde o prefixo.
- Itens do RSS que não são refeição (avisos como "Funcionamento do desjejum…") são ignorados.

## Consequências

- Nenhuma dependência para o RSS. Se o RU mudar para Atom ou outro formato, o parser precisa ser revisto.
- `scraper` fica puro (HTTP + parsing, testável só com fixtures), `menus` só conhece o banco, e `importer` é o único que conhece os dois.
- Para atender Maruípe no futuro, a escolha do campus vira configuração em vez de regra fixa.
- O servidor roda em UTC no container; toda conta de horário de refeição precisa passar por `America/Sao_Paulo` (o `time/tzdata` vai embutido no binário).
