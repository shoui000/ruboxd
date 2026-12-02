# AGENTS.md

Regras para qualquer agente (Claude Code, Codex, etc.) ou pessoa que trabalhe neste repositório.
A especificação do produto está em [`docs/SPEC.md`](docs/SPEC.md). Leia antes de mudar comportamento.

O projeto é principalmente vibecodado (veja o [README](README.md#feito-com-ia)): a maior parte do trabalho é feita por
agentes. Por isso estas regras são a principal garantia de qualidade. Siga todas, sem atalhos, e diga no PR o que não
conseguiu verificar.

## Projeto

**ruboxd**: site fechado (só por convite) para avaliar as refeições do RU da UFES Goiabeiras.
Stack: Go + `net/http` + `html/template` + HTMX + SQLite (`modernc.org/sqlite`) + `sqlc` + `goose`, em um único container Docker.

## Repositório público

Este repositório é **público** (AGPL-3.0). Tudo o que entra aqui (código, commits, mensagens, issues, PRs e comentários) fica visível para qualquer pessoa, e o histórico do git não se apaga.

- **Nunca commite segredos**: tokens, senhas, chaves, `.env` ou cookies, nem em teste, nem "só por um commit". Se vazar, considere o segredo comprometido e troque-o; apagar o commit não resolve.
- **Nunca commite dados de usuários reais**: dumps do banco, reviews, usernames, fotos enviadas, logs de produção ou IPs. Fixtures e exemplos usam dados inventados (`ana.l`, `leo_ec`…).
- Fixtures do scraper só com páginas públicas do site do RU.
- Não cole em issues ou PRs saídas de log, stack traces ou configurações sem antes conferir que não há dado sensível.
- **Vulnerabilidades de segurança** não vão para issue pública. Reporte em privado pelo "Report a vulnerability" do GitHub (aba Security).
- O que roda no servidor (variáveis de ambiente, endereço de produção, credenciais) fica fora do repositório. Documente só os nomes das variáveis, com valores de exemplo em `.env.example`.

## Fluxo de trabalho (obrigatório)

1. **Nunca commite direto na `main`.** Toda mudança vai por branch + pull request.
2. **Use git worktrees**, uma por tarefa, para não misturar trabalhos em paralelo:
   ```sh
   git fetch origin
   git worktree add .worktrees/<branch> -b <branch> origin/main
   ```
   Remova a worktree depois do merge: `git worktree remove .worktrees/<branch>`.
   As worktrees ficam **dentro do repositório**, em `.worktrees/` (já no `.gitignore`). Nunca crie worktrees fora da pasta do repo.
3. **Nomes de branch**: `<tipo>/<descricao-curta>`, ex.: `feat/scraper-rss`, `fix/convite-expirado`.
   Tipos: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `ci`, `perf`.
4. **Commits** em [Conventional Commits](https://www.conventionalcommits.org/), em português:
   `feat(scraper): versiona cardápio quando o hash muda`.
   - Commits pequenos e coesos: cada um compila e passa nos testes.
5. **Pull requests**
   - Um assunto por PR. Se passar de ~400 linhas (sem contar código gerado nem fixtures), divida.
   - Descrição com: **o quê**, **por quê**, **como testar** e screenshots se mexer na UI.
   - Abra com `gh pr create`. Marque como draft enquanto não estiver pronto.
   - Só faça merge com o CI verde. Prefira *squash merge*.
   - **Depois do merge, apague a branch**, tanto no GitHub quanto localmente, junto com a worktree:
     ```sh
     gh pr merge <n> --squash --delete-branch   # ou apague pelo botão do GitHub
     git worktree remove .worktrees/<branch>
     git branch -D <branch>
     git fetch --prune
     ```
     O repositório também apaga a branch remota sozinho depois do merge ("Automatically delete head branches").
   - Agentes **não fazem merge**: quem decide é o mantenedor.
6. Antes de abrir ou atualizar o PR, rode localmente:
   ```sh
   make check   # gofmt, go mod tidy, go vet, staticcheck, sqlc diff, go test -race ./...
   ```

## Backlog: issues do GitHub

As [issues](https://github.com/shoui000/ruboxd/issues) são o backlog do projeto. O que não estiver numa issue ou num PR aberto se perde.

- **Toda tarefa que não vai ser concluída agora vira issue, na hora**, antes de você encerrar o trabalho. Isso inclui:
  - ponto de revisão marcado como "não bloqueia" ou "para depois" que o autor não corrigiu no mesmo PR;
  - item "Para decidir" ou "Próximos PRs" de uma descrição de PR;
  - bug, dívida técnica ou melhoria encontrada fora do escopo da tarefa atual;
  - decisão que depende do mantenedor.
- Antes de criar, procure duplicatas: `gh issue list --state all --search "<palavras>"`. Se já existir, comente nela.
- Crie com `gh issue create`. O título segue o estilo `<área>: <o que fazer>` (ex.: `menus: renameDishes respeita a data da publicação`). O corpo diz:
  - o **problema** ou a tarefa, com arquivo e função quando houver;
  - um **cenário** concreto (entrada → resultado errado), se for bug;
  - uma **proposta** de solução, ou as opções a decidir;
  - a **origem** (PR, revisão ou issue em que apareceu).
- `TODO` no código só com issue: `// TODO(#42): ...`.
- O PR que resolve uma issue diz `Closes #N` na descrição, para ela fechar no merge. Quem revisa PRs confere se algum PR aberto já resolve uma issue e a fecha com um comentário apontando o PR.
- O repositório é público: issue nunca leva dado sensível (veja "Repositório público"). Vulnerabilidade vai pelo canal privado, não por issue.

## Testes

- **Toda mudança de comportamento vem com teste.** Correção de bug começa com um teste que falha.
- Testes unitários com a stdlib (`testing`). Use **table-driven tests** e `t.Run` com nomes descritivos.
- Pode usar `github.com/google/go-cmp/cmp` para comparar estruturas. Evite frameworks de asserção.
- **Os testes nunca acessam a rede.**
  - O scraper é testado com HTML/RSS reais salvos em `internal/scraper/testdata/`.
  - Para HTTP, use `httptest.Server`.
  - Ao salvar uma fixture nova, registre no topo do arquivo a data e a URL de origem.
- Banco nos testes: SQLite em arquivo temporário (`t.TempDir()`) com as migrations aplicadas. Nada de mock do banco.
- Handlers HTTP: teste com `httptest.NewRecorder`, incluindo CSRF, autenticação e permissões (usuário comum não acessa o admin, banido não loga).
- Tempo: nunca use `time.Now()` direto na lógica. Injete um `Clock` para testar janelas de refeição e expiração de convites.
- Áreas que **precisam** de cobertura alta: parser e normalização do cardápio, versionamento (hash),
  regras de convite (cota, expiração, revogação, banimento), validação de upload de imagem e estatísticas.
- Rode sempre com `-race`.

## Código Go

- `gofmt`/`goimports` sempre. `go vet` e `staticcheck` sem avisos.
- Identificadores, comentários de código e mensagens de log em **inglês**. Textos da interface em **português (pt-BR)**.
- Pacotes em `internal/`, pequenos e com responsabilidade clara. Sem pacotes `utils`/`common`.
- Erros: retorne com contexto (`fmt.Errorf("parse menu %s: %w", date, err)`), não engula erros, não use `panic` para fluxo normal.
- `context.Context` é o primeiro parâmetro de tudo que faz I/O. Respeite cancelamentos e timeouts.
- Log estruturado com `log/slog`. Nunca registre em log senha, token de convite, cookie de sessão ou hash.
- Dependências: prefira a stdlib. Dependência nova precisa de justificativa na descrição do PR.
- Fuso horário: sempre `America/Sao_Paulo` para datas de refeição. Guarde timestamps em UTC.

## Banco de dados

- Mudanças de esquema **só por migration nova** em `internal/db/migrations/` (goose).
  **Nunca edite uma migration que já está na `main`.**
- Queries SQL em `internal/db/queries/` e código gerado com `make generate` (o sqlc fica no módulo à parte `tools/go.mod`). Commite o código gerado.
  Nunca edite à mão os arquivos gerados.
- Arquivos em `internal/db/queries/` só com ASCII, inclusive nos comentários (nada de `§`, acento ou travessão).
  O sqlc 1.31 corta o fim da query gerada quando acha um caractere de mais de um byte, e o `sqlc diff` não percebe
  ([sqlc-dev/sqlc#4523](https://github.com/sqlc-dev/sqlc/issues/4523)). Um teste em `internal/db` confere.
  Quando sair uma versão do sqlc com a correção, atualize o `tools/go.mod` e tire esta regra.
- Use sempre queries parametrizadas. Nunca monte SQL concatenando strings.
- Notas são inteiros de 1 a 10 (`rating_x2`). A conversão para 0,5–5 acontece só na camada de apresentação.

## Segurança

- Todo POST exige token CSRF. Toda rota fora de `/login`, `/cadastro`, `/redefinir` (link de troca de senha) e `/static` exige sessão.
- Rotas de admin verificam o papel no servidor, nunca só escondendo o botão.
- Uploads: siga a seção §6 do SPEC (limite de tamanho, checagem de dimensões antes de decodificar, recodificação para JPEG, nome aleatório).
- Templates: use só `html/template`. `template.HTML` exige justificativa em comentário.
- Segredos só em variáveis de ambiente. Nunca commite `.env`, bancos `.db` nem uploads.
- Scraper: User-Agent genérico, timeout, no máximo 1 requisição por segundo ao site do RU.

## Frontend

- HTML renderizado no servidor, com HTMX para interações parciais. JavaScript à mão só quando não houver alternativa.
- CSS escrito à mão em `internal/web/static/`, com variáveis em `:root` e modo claro/escuro.
- **Siga o design aprovado** (`docs/SPEC.md` §11 e os mockups em `docs/design/`). Cores, fontes e medidas vêm só de `docs/design/tokens.css`: nada de hex solto no CSS.
- **Mobile first**: a maioria dos usuários vai usar no celular, na fila do RU.
- Bibliotecas externas (como o HTMX) com versão fixa e SRI. Gráficos são SVG feito no servidor (ADR 0004).
- Todo layout tem um rodapé com o link "Código-fonte" para o repositório. A licença AGPL-3.0 (§13) exige que os usuários do site tenham acesso ao código.
- Acessibilidade: labels nos campos, contraste AA e o input de nota (meia estrela) acessível por teclado.

## Docker

- Imagem multi-stage, imagem final `gcr.io/distroless/static:nonroot` e `CGO_ENABLED=0`.
- O container roda sem root, com o sistema de arquivos somente leitura. Só `/data` aceita escrita (named volume).
- `docker compose up --build` precisa funcionar com o repositório recém-clonado.

## Licença

- O projeto é AGPL-3.0. Toda dependência nova precisa ter licença compatível (MIT, BSD, Apache-2.0, MPL-2.0, LGPL, GPL-3.0 e AGPL-3.0 servem). Na dúvida, pergunte no PR.

## Documentação

- Mudou comportamento descrito no `docs/SPEC.md`? Atualize o SPEC no mesmo PR.
- Decisões de arquitetura relevantes vão em `docs/adr/NNNN-titulo.md` (contexto, decisão, consequências).
