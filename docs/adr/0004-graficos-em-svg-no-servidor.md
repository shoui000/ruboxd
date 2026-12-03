# 0004 · Gráficos em SVG feito no servidor, sem Chart.js

**Status:** Aceita

## Contexto

O SPEC §1 previa o Chart.js (CDN, versão fixa) para o gráfico de evolução semanal da tela Estatísticas, com um
`<canvas>`, `aria-label` e uma tabela com os mesmos dados. Ao implementar a tela:

1. O mockup aprovado (`B-estatisticas`) já desenha o gráfico como **SVG inline**: uma linha, grade em 1, 3 e 5 e o último
   valor destacado. Não há interação (zoom, tooltip) que justifique uma biblioteca.
2. O Chart.js exigiria JavaScript, um script externo com SRI, mudar a CSP (`script-src` do CDN) e uma tabela à parte
   para quem está sem JavaScript.
3. O AGENTS.md pede HTML renderizado no servidor e JavaScript só quando não houver alternativa.

## Decisão

- O gráfico é **SVG gerado pelo servidor** em `html/template` (`internal/web/statspage.go`): só números entram nos
  atributos (`points`, `cx`, `cy`), e os textos passam pelo escape do template.
- As **cores vêm do CSS** por classes (`stroke: var(--accent)`, `fill: var(--muted)`), então seguem os tokens e o modo
  escuro. Não há `style=` (a CSP continua sem `unsafe-inline`).
- Acessibilidade: o `<svg role="img">` tem um `aria-label` com o resumo, e uma tabela `sr-only` traz os mesmos valores.
- Uma semana sem avaliações quebra a linha em vez de ligar os vizinhos.

## Consequências

- Nenhuma dependência nova, nenhum JavaScript, e a CSP não muda. O gráfico aparece igual sem JavaScript e é coberto por
  testes de Go (`TestChartOf`).
- Gráficos interativos (tooltip, zoom) exigiriam rever esta decisão.
- O SPEC §1, §7 e §11 e o AGENTS.md deixam de citar o Chart.js.
