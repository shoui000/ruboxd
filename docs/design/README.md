# Design

Direção aprovada: **B · Cantina**, paleta **Berinjela** (`#6B2D5C`). As regras estão no [SPEC §11](../SPEC.md#11-design).

## Arquivos

| Caminho | O que é |
|---|---|
| `tokens.css` | Cores, tipografia e medidas. Fonte da verdade para o CSS da aplicação. |
| `mockups/*.html` | Prévias estáticas em berinjela. Abra no navegador. Não são interativas. |
| `mockups/src/*.dc.html` | Fontes originais do canvas de design. Só renderizam dentro do canvas. |

Prévias:

- `mockups/B-hoje.html`: tela "Hoje" no celular.
- `mockups/B-avaliar.html`: formulário de avaliação no celular.
- `mockups/B-avaliar-diferente.html`: o mesmo formulário, com "comeu algo diferente" aberto.
- `mockups/B-desktop-hoje.html`: tela "Hoje" no desktop.
- `mockups/B-desktop-avaliar.html`: avaliação no desktop.
- `mockups/B-desktop-avaliar-diferente.html`: avaliação no desktop, com "comeu algo diferente" aberto.

- `mockups/B-perfil.html`: Perfil no celular.
- `mockups/B-convites.html`: convites (1 de 2 usados). `B-convites-gerado.html`: link recém-gerado. `B-convites-esgotado.html`: cota esgotada.

Os pratos, as notas e os nomes de usuário são **dados de exemplo**.

## Canvas

Versão interativa (privada, do dono do projeto): https://claude.ai/artifact/JQ3pwLJBPoy9krwAEuTDbC

Ao mudar o design no canvas, atualize `mockups/src/`, gere de novo as prévias e ajuste o SPEC §11 e o `tokens.css` no mesmo PR.

## Gerando as prévias

`render.mjs` transforma uma fonte do canvas em prévia estática (só Node 18+, sem dependências):

```sh
cd docs/design
for f in B-hoje B-avaliar B-desktop-hoje B-desktop-avaliar; do
  node render.mjs mockups/src/$f.dc.html mockups/$f.html
done
node render.mjs mockups/src/B-avaliar.dc.html mockups/B-avaliar-diferente.html '{"different":true}'
node render.mjs mockups/src/B-desktop-avaliar.dc.html mockups/B-desktop-avaliar-diferente.html '{"different":true}'
node render.mjs mockups/src/B-perfil.dc.html mockups/B-perfil.html
node render.mjs mockups/src/B-convites.dc.html mockups/B-convites.html
for st in gerado esgotado; do
  node render.mjs mockups/src/B-convites.dc.html mockups/B-convites-$st.html "{\"state\":\"$st\"}"
done
```

O terceiro argumento sobrescreve o estado inicial da tela (JSON) e o quarto, as props.
