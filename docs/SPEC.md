# ruboxd — Especificação

Site fechado (só membros) para avaliar as refeições do RU da UFES Goiabeiras.
O cardápio é importado automaticamente de https://ru.ufes.br.

## 1. Stack

| Parte | Escolha |
|---|---|
| Linguagem | Go 1.27 |
| HTTP | `net/http` (stdlib, roteamento com método e parâmetros) |
| UI | `html/template` + HTMX (sem build de frontend) |
| Gráficos | SVG gerado no servidor, sem JavaScript ([ADR 0004](adr/0004-graficos-em-svg-no-servidor.md)) |
| Banco | SQLite via `modernc.org/sqlite` (Go puro, sem CGO), modo WAL |
| Queries | `sqlc` |
| Migrations | `goose`, embutidas no binário (`embed`) |
| Sessões | `alexedwards/scs` com store no SQLite |
| Senhas | `bcrypt` |
| RSS | `encoding/xml` (stdlib; o feed é RSS 2.0 simples) |
| HTML | `PuerkitoBio/goquery` |
| Imagens | `image/jpeg`, `image/png` + `golang.org/x/image` (webp decode, resize) |
| Container | 1 serviço; imagem `distroless/static:nonroot`; named volume em `/data` |

Fuso horário fixo: `America/Sao_Paulo` (embutido com `time/tzdata`).

## 2. Usuários, login e convites

- Login por **username** + senha. Sem e-mail.
  - Username: 3 a 20 caracteres, só letras minúsculas, números, `.` e `_` (ex.: `ana.l`, `leo_ec`). Único sem diferenciar maiúsculas.
  - Senha: pelo menos 10 caracteres.
  - Erro de login é sempre "Usuário ou senha incorretos.", sem dizer qual dos dois errou. Depois do rate limit (§7),
    a mensagem é "Muitas tentativas seguidas. Espere alguns minutos e tente de novo."
  - Conta banida, com a senha certa: "Esta conta está bloqueada. Fale com quem administra o site." Com a senha errada, a
    mensagem é a de sempre, para o banimento não aparecer para quem não tem a senha.
  - Login certo troca o token da sessão (contra *session fixation*) e leva para `/`. O formulário errado mantém o usuário
    digitado, nunca a senha.
  - Cadastro: o convite é conferido **antes** de mostrar o formulário. Convite expirado, revogado ou já usado mostra
    só a explicação, sem formulário. A tela mostra quem convidou e em quanto tempo o convite expira.
    O formulário pede a senha duas vezes; cada erro aparece no seu campo. Conta criada: a pessoa já entra logada (token
    de sessão novo) e vai para `/`. Toda tentativa de cadastro conta no limite por IP (§7).
- Papéis: `admin` e `user`. O primeiro admin é criado por comando: `ruboxd createadmin <username>`.
  - No terminal, o comando pede a senha duas vezes, sem mostrar o que é digitado. Fora de um terminal, lê a senha da
    primeira linha da entrada padrão (nunca como argumento, que apareceria na lista de processos e no histórico).
  - Valem as mesmas regras de username e senha do cadastro. Username já usado (sem diferenciar maiúsculas) é recusado.
  - O comando cria outros admins do mesmo jeito: quem tem acesso ao servidor já tem acesso ao banco.
- Esqueci a senha: o admin gera um link de redefinição de uso único (expira em 24h), pelo menu da pessoa na aba
  Usuários. O link aparece uma vez só e abre `/redefinir` (pública, como o cadastro, e com o mesmo limite de tentativas
  por IP). Trocar a senha encerra todas as sessões abertas da conta e fecha os outros links ainda abertos dela.
  - O link de **outro admin** não sai pela tela (quem vê o link entra como a pessoa; decisão da #112): vem só do comando
    `ruboxd resetlink <usuario>` no servidor, que imprime o link no terminal (nunca no log) e vale para qualquer conta
    não banida. O `audit_log` registra `"via": "cli"`.
- **Convites**
  - Um link `/cadastro?convite=<token>`, de uso único. O token tem 32 bytes aleatórios em base64url.
  - Admin: ilimitados. Usuário: **2 no total** (convites revogados não devolvem a cota).
  - Expiram em 14 dias (configurável).
  - Registra-se quem convidou quem (árvore de convites visível ao admin).
- **Tela de convites** (pelo Perfil): a cota usada ("1 de 2"), o botão "Gerar convite" (desativado quando a cota acaba,
  com a explicação) e a lista dos convites com o estado: pendente (com a data de expiração), usado (por quem),
  expirado ou revogado. O link aparece **uma vez só**, logo depois de gerado, num campo somente leitura com o botão
  "Copiar link" (o único JavaScript da tela; sem ele, o campo continua selecionável). O usuário comum não revoga:
  a tela diz para falar com o admin.
- **Perfil**: quem convidou e desde quando, números pessoais (avaliações, média dada, % acompanhado), as marcações
  recebidas com o botão "Não estava" (desmarcar, §4), "com quem mais comeu" (§5), o atalho para os convites e as
  próprias avaliações com o estado (validada, pendente) e o link para editar (as 50 mais recentes; "Ver avaliações
  mais antigas" leva a `/perfil/avaliacoes`, 50 por página, paginadas pela data e refeição da última da página). "Sair da conta" é um POST.
  - "% acompanhado": das próprias reviews que contam (não invalidadas), quantas têm alguém marcado ou pessoas sem conta.
  - "Te marcaram": as 20 marcações recebidas mais recentes, cada uma com "Não estava" (`POST /marcacoes/{review}/desmarcar`).
  - "Com quem mais comeu": as 3 pessoas com mais refeições juntas, contando quem você marcou e quem marcou você, uma vez
    por refeição; a barra é relativa à primeira.
- **Moderação (admin)**: revogar convites, apagar comentários/fotos/reviews, banir usuários.
  - Banir encerra as sessões do usuário e **revoga os convites dele ainda não usados** (os expirados ficam como estão).
    Exige um motivo (até 500 caracteres), gravado no `audit_log`. Admin não bane a si mesmo nem outro admin;
    banir de novo não muda nada.
  - Usuários já cadastrados pelos convites do banido não são afetados.
  - Apagar o comentário mantém a nota e o resto da review. Apagar a review leva junto as notas por prato, a companhia, as
    fotos e as curtidas, e o autor pode avaliar a refeição de novo. Os dois pedem um motivo (até 500 caracteres), gravado
    no `audit_log` com o autor e a refeição; o texto apagado não vai para o log.
    Na tela Hoje, cada avaliação tem o link "Moderar" (só para admins), que abre `/admin/avaliacoes/{id}`: a avaliação,
    o campo do motivo e os botões "Apagar comentário" (quando há comentário) e "Apagar avaliação". Depois volta para a
    refeição na tela Hoje.
- Gerar convite: o link aparece na resposta do próprio pedido, nunca depois (só o hash fica guardado). Cada formulário de
  "Gerar convite" tem um id de uso único, gravado com o convite (`invites.request_key`, único): reenviar o formulário ou
  tocar duas vezes no botão cria um convite só.
- Toda ação de moderação vai para o `audit_log`.
- **Telas de admin** (`/admin`, acessível pelo Perfil só para admin; o papel é conferido no servidor), em abas:
  - **Pendentes**: uma card por review `pending`, com o comentário e uma tabela componente × cardápio oficial × relatado
    (o que difere em `--accent`), quantas outras reviews da mesma refeição relataram o mesmo (um prato relatado no
    lugar do cardápio, no mesmo componente, em review que não foi invalidada), e as ações
    "Validar com o que foi relatado", "Promover a cardápio oficial e validar" e "Invalidar" (§4). É a primeira aba
    (`/admin` abre nela, `/admin/pendentes`), com a contagem no título; uma review que outro admin já decidiu só some
    da lista.
  - **Usuários**: a árvore de convites (indentada por quem convidou), com contagem de avaliações e de convites, pílulas
    `admin`/`banido` e um menu por usuário: gerar link de redefinição de senha, revogar convites pendentes e banir.
  - **Banir** pede confirmação numa tela que lista as consequências (sessões encerradas, convites não usados revogados,
    convidados e avaliações mantidos) e exige um motivo, gravado no `audit_log`. O botão usa `--danger`.
  - **Convites** (do menu) lista os convites do usuário com o estado de cada um; os que aguardam cadastro têm o botão
    "Revogar", que age na hora (o convite não volta para a cota) e grava `invite.revoke` no `audit_log`.
  - **Pratos** (`/admin/pratos`): juntar duplicatas (§3.5). Dois `<select>` com todos os pratos ("Prato que sai" e
    "Juntar em"), uma página de confirmação que lista as consequências (não dá para desfazer) e, depois, a página do
    prato que fica. Editar o cardápio à mão também fica nesta aba (dia + refeição, ou o link "Editar cardápio" na página
    da refeição): um campo com um prato por linha, `Componente: Prato (tags)`, já preenchido com o cardápio atual, e o
    aviso. Seção desconhecida se escreve `Outro (Título): prato`; componente com erro de digitação é recusado com o
    número da linha. Salva com fonte `admin` (§3.4), até 40 pratos, e vai para o `audit_log` (`menu.edit`).

## 3. Cardápio

### 3.1 Fontes
1. **RSS** `https://ru.ufes.br/rss.xml`: almoço e jantar da semana publicada.
2. **HTML** `https://ru.ufes.br/cardapio/YYYY-MM-DD`: dia completo, incluindo o desjejum.
   Usado para o desjejum, para os dias que não estão no RSS e como verificação.

O site é Drupal 7. Cada refeição tem seções em `<p><strong>Seção</strong></p>`,
seguidas de um `<p>` por prato. Cardápio compartilhado "Goiabeiras e Maruípe".

### 3.2 Componentes
- Desjejum: `pao`, `complemento`, `bebida`, `suco`, `fruta`
- Almoço/Jantar: `salada`, `prato_principal`, `opcao`, `acompanhamento`, `guarnicao`, `sobremesa`, `suco`

Seção desconhecida → salva como `outro` com o título original e gera um aviso no log.
O título da seção é comparado sem maiúsculas, acentos nem plural: "Saladas", "SALADA" e "Pratos Principais" são
seções conhecidas. O editor de cardápio do admin aceita os mesmos títulos.

Casos que aparecem nas páginas reais (fixtures em `internal/scraper/testdata/`):
- Títulos de seção com espaço não separável (NBSP), espaço ou `:` sobrando ("Opção ", "Salada:"),
  ou divididos em vários `<strong>`/`<b>`.
- Título de seção sem negrito (`<p>Complemento</p>`): vale como título se a linha for só o nome de uma seção que a refeição
  ainda não tem, estiver entre dois pratos e na posição usual entre as seções vizinhas. Senão, é prato.
  "Suco" nunca vira título assim, porque também é prato de "Bebida".
- Vários pratos na mesma seção, um `<p>` cada ("Café" e "Café com Leite") ou separados por `<br>` no mesmo `<p>`.
- Linhas por campus ("Goiabeiras: Melancia", "Maruípe - Pé de Moleque"): fica só a de Goiabeiras.
  Um prefixo que cita os dois campi ("Goiabeiras e Maruípe: …") é removido e o prato fica. O campus também pode vir depois do
  prato, na mesma linha: de "Caju (Goiabeiras) / Abacaxi (Maruipe)" e "Melancia em Goiabeiras e Cocada em Maruípe" ficam
  "Caju" e "Melancia". Se alguma parte da linha não for entendida, ela fica inteira, para nenhum prato sumir.
- Notas de rodapé têm o formato "asteriscos, espaço, texto" (`*** Preparação vegana.`) e vêm depois de um `<p>` vazio
  ou têm o texto de uma legenda conhecida ("Cardápio sujeito a alterações", "Informamos…", "Preparação…"). Elas encerram
  o cardápio: tudo depois delas é ignorado, inclusive títulos em negrito. Fora disso, uma linha que começa com `*`
  ("*Lasanha", "* Lasanha", "***Lasanha") é prato.
- Refeição cancelada: o corpo não tem nenhum título de seção conhecido (pode ter texto em negrito). Ele é guardado como
  aviso da refeição, sem pratos. Por isso um corpo só com seções desconhecidas também vira aviso.
  Texto antes das seções de um cardápio completo ("Cardápio especial de Natal") não é aviso.
- Aviso da refeição (`meals.notice`, até 2000 caracteres):
  - **gravado** quando a importação traz um aviso;
  - **exibido** na tela Hoje no lugar do cardápio, ou acima dele se ainda houver uma versão atual;
  - **limpo** quando uma importação traz pratos sem aviso. Uma importação sem pratos e sem aviso (corpo vazio) não mexe nele;
  - o aviso guarda a fonte que o gravou (`meals.notice_source`): uma fonte de prioridade menor (§3.4) nunca grava nem limpa
    o aviso de uma maior. Depois de limpo, qualquer fonte pode avisar de novo, menos o RSS numa refeição cujo cardápio
    veio da página do dia ou de cima: a página é a autoridade sobre cancelamentos (decisão da #33).
- Posts que não são cardápio (avisos de funcionamento) e cardápios só de Maruípe são ignorados e registrados no log.
- Data: a do atributo `content` da página, convertida para America/Sao_Paulo; se faltar ou for inválida, a do título
  (`d/m/aa` ou `dd/mm/aaaa`).

### 3.3 Agenda do scraper (goroutine dentro do app)
- A cada 60 min: RSS + HTML de hoje e dos próximos 6 dias.
- A cada 15 min nas janelas 06:30–09:00, 10:00–13:30 e 16:00–19:30: HTML de hoje.
  As janelas valem no horário de Brasília e incluem o início, mas não o fim (09:00 já está fora).
- Toda busca vira uma linha em `scrape_runs` (`ok`/`error`/`cancelled`, versões criadas; `url` guarda o caminho no site, como
  `/rss.xml`). Página de dia futuro ainda não publicada (404) conta como `ok` sem versões. A execução completa lê as
  páginas do dia antes do RSS. Linhas que ficaram `running` porque o processo morreu no meio viram `error`
  ("interrupted") quando o app sobe e a cada execução completa, desde que tenham começado há mais de 10 min (uma busca
  mais nova pode ser de outro processo, como o `serve` enquanto alguém roda o `scrape-once`). Busca interrompida por um desligamento normal fica `cancelled`, que não conta como
  falha. Falhas não param o agendador, e ele só começa depois que o servidor ocupa a porta.
- `ruboxd scrape-once` roda uma passada completa e sai; `RUBOXD_SCRAPE_ENABLED=false` desliga o agendador do `serve`.
- Requisições com timeout (20 s por busca, corpo incluído), User-Agent genérico, corpo de no máximo 4 MB e no máximo
  1 req/s ao site do RU. Redirecionamentos contam como requisições (passam pelo mesmo limite), até 5 por busca; a espera
  do limite não conta nos 20 s. A página do dia é lida no charset que o servidor declarar.
- O RSS mistura cardápios e avisos; itens cujo título não é uma refeição (ou que são só de Maruípe), sem data, ou sem
  pratos nem aviso são ignorados e registrados no log, sem atrapalhar os outros itens. Refeição cancelada é lida da
  página do dia, onde aparece como aviso da refeição.

### 3.4 Versionamento
- Cada importação gera o conjunto normalizado de itens da refeição e calcula um hash (SHA-256)
  sobre componente, chave do prato, tags e ordem. Diferenças só de maiúsculas, acentos ou espaços (no nome ou nas tags)
  não geram versão nova. O aviso da refeição não entra no hash: ele só existe em refeição sem pratos, que não gera
  versão, e é gravado direto em `meals.notice` a cada leitura (um aviso novo substitui o anterior).
- Hash igual ao da versão atual: só atualiza `last_seen_at`.
- Hash diferente: cria uma **nova versão** (a anterior continua guardada), marcada como atual.
  A página da refeição mostra "cardápio alterado às HH:MM".
- Fontes de versão: `rss`, `html`, `admin` (edição manual), `report` (relato de usuário promovido pelo admin).
  Versões `admin` e `report` guardam quem as criou (`created_by`).
- **Prioridade das fontes:** `rss` < `html` < `admin` = `report`. Uma fonte nunca substitui a versão atual de uma fonte
  de prioridade maior: o scraper não desfaz a correção do admin, e um RSS atrasado não fica alternando com a página do dia.
  Se o conteúdo for igual, só atualiza `last_seen_at`; se for diferente, a importação é descartada.
  Consequência: se o site mudar o cardápio depois de uma correção do admin, a mudança não aparece até o admin
  refazer a correção; e o RSS nunca substitui uma versão vinda da página do dia, mesmo que o RSS esteja mais novo.
- O hash ignora grafia. Com o mesmo hash, uma correção do admin (ou a página do dia sobre uma versão do RSS)
  corrige o nome exibido dos pratos sem criar versão. A página do dia segue a regra da data abaixo (não renomeia um prato
  publicado numa refeição mais nova); a correção do admin renomeia sempre.
- Página sem pratos (refeição cancelada ou ainda não publicada): guarda só o aviso em `meals.notice` e não cria versão.
  Se já havia uma versão, ela continua atual, para as avaliações seguirem apontando para o que foi publicado.
  Página sem pratos e sem aviso não muda nada.
- O prato é resolvido primeiro por `dish_aliases` (junções feitas pelo admin), depois pela chave normalizada; se não existir, é criado.
  O hash usa a chave já resolvida, então dois nomes do mesmo prato não geram versão nova.
- Tags e nome exibido do prato (`dishes.tags`, `dishes.display_name`) acompanham a publicação mais recente pela **data da
  refeição**: corrigir o cardápio da semana passada não desfaz as tags de hoje. Um prato achado por alias só atualiza as tags.

### 3.5 Normalização de pratos
- O texto do prato é separado em nome e tags. Tags vêm de parênteses com restrição alimentar (ex.: "não contém glúten",
  "sem lactose", "vegana") e de asteriscos em qualquer posição.
  O significado dos asteriscos vem da legenda no fim de cada refeição, porque muda de uma para outra: "Preparação vegana" ou
  "vegetariana" vira a tag `vegano` ou `vegetariano`; "Será ofertada opção vegetariana da preparação" (ou "uma cuba") vira
  `tem opção vegetariana` (ou `tem opção vegana`), porque o prato em si pode ter carne. Asteriscos que a legenda não explica
  saem do nome e vão para o log, sem tag. Num prato digitado (editor do admin, relatos), `***` = vegano e `****` = vegetariano.
- Parênteses que não são restrição alimentar fazem parte do nome: "Suco (Caju)" e "Suco (Goiaba)" são pratos diferentes,
  assim como "Café" e "Café (sem açúcar)". Num parêntese misto ("contém glúten / Caju"), só a restrição vira tag.
- Prato marcado como vegano que também "contém lactose" (ou leite, ovo…) perde a tag `vegano`, e a contradição vai para o log.
  O site publica isso às vezes, e um "vegano" errado é pior do que um que falta (decisão da #200).
- Tags com grafias diferentes ("nao contem gluten", "vegetariana") viram uma só, na forma canônica.
- Chave normalizada: minúsculas, sem acentos, espaços colapsados, sem tags.
- `dishes` guarda um prato por chave. `dish_aliases` permite que o admin junte duplicatas
  ("Frango grelhado" + "Filé de frango grelhado").
- Juntar o prato B no prato A, numa transação só: cardápios, notas prato a prato e relatos que citavam B passam a citar A
  (se uma review deu nota aos dois no mesmo componente, fica a de A); a chave de B e os aliases dele viram aliases de A,
  e o alias guarda o nome de exibição de B ("Também aparece como"); B é apagado. O `content_hash` das versões que tinham B
  é recalculado com as chaves novas, para que ler o mesmo cardápio de novo não crie versão (#32). Vai para o
  `audit_log` (`dish.merge`).

### 3.6 Avisos do RU
- Os itens do RSS que não são cardápio ("RU realiza semana de formação… horário especial de recesso") aparecem no topo da tela
  Hoje, só com o título e o link para o site do RU, em hoje e nos dias seguintes: até 3, do mais novo para o mais antigo.
- Fica de fora o aviso cujo **título** cita outro campus (Maruípe, Alegre, São Mateus, Jerônimo Monteiro) e não cita
  Goiabeiras. O texto não conta: um aviso geral cita todos. Aparece o título que fala dos RUs em geral ou cita o
  outro campus como exceção ("RUs fecham, exceto Alegre"). Também ficam de fora itens sem data ou com link para outro site.
- O aviso some 30 dias depois de publicado. Uma data no título não muda isso: pode ser começo, fim ou um dia só.
- Ele também some quando o RU o retira. O RSS só tem os 10 itens mais novos, e os cardápios da semana empurram os avisos para
  fora: um aviso ausente só conta como retirado se o RSS ainda tiver itens mais velhos que ele.

## 4. Reviews

- **Uma review por usuário por refeição**, editável. Ela abre a partir do início da refeição
  (padrões configuráveis em `RUBOXD_MEAL_OPENS`: desjejum 06:45, almoço 11:00, jantar 17:15, o horário do período letivo) e não
  tem prazo para fechar. No sábado o almoço abre às 11:30 (ou na hora configurada, se for mais tarde). Horários de férias,
  recesso e a hora de fechar não são cadastrados (decisão da #172).
  O início vale no horário de Brasília e é inclusivo: às 11:00 o almoço já está aberto. Refeição de dia passado fica aberta;
  de dia futuro, fechada.
  A tela Hoje abre na aba da última refeição que já começou (antes das 06:45, no desjejum).
- **Nota geral obrigatória**: 0,5 a 5 em passos de 0,5 (guardada como inteiro 1–10). Na tela, toda nota sai com uma casa
  decimal ("4,0", "3,5"); o leitor de tela ouve "4 estrelas".
- Formulário (`/avaliar/{id}`): a escolha da versão do cardápio são links que remontam o formulário com os pratos daquela
  versão (funciona sem JavaScript). Erro mantém o que foi preenchido; salvar volta para a tela Hoje da refeição.
  Refeição que ainda não abriu leva de volta à tela Hoje, que mostra "abre às HH:MM".
- **Avaliação rápida opcional por componente**: mesma escala, um valor por prato servido.
- **Comentário** opcional (até 2000 caracteres).
- **Fotos**: até 3 por review (ver §6).
- **Curtidas** em reviews: tocar de novo desfaz; ninguém curte a própria review. A contagem aparece na lista e no perfil.
- **Página da refeição** (`/refeicoes/{id}`): cardápio, média e todas as reviews da refeição, das mais recentes para as
  mais antigas, 30 por página (`?pagina=`). A tela Hoje lista só as 10 mais recentes de cada refeição e, quando há mais,
  mostra o link "Ver todas as N avaliações do almoço". Curtir numa página volta para a mesma página.
- **Versão do cardápio**: vem selecionada a versão atual, e o usuário pode escolher uma anterior
  (por exemplo, o cardápio trocou no meio do almoço). Não precisa de aprovação.
- **"Foi servido algo diferente"**
  - O usuário marca a opção e informa o que foi servido em cada componente (texto livre com sugestões de pratos já conhecidos).
  - A review fica com status `pending` e **não entra nas estatísticas**.
  - O relato vai em `review_served_items`: componente, texto (até 200 caracteres, no máximo 20 pratos) e a nota prato a
    prato daquele prato, se houver. O texto é ligado ao prato conhecido de mesma chave (ou alias); prato que o site não
    conhece fica sem `dish_id`. As notas prato a prato da versão escolhida são descartadas, porque não foi isso que a
    pessoa comeu.
  - Editar a review refaz o status: com relato, `pending`; sem relato, `valid`. Uma review `invalid` continua `invalid`
    (só o admin muda isso). Por isso, uma review validada pelo admin que é editada mantendo o relato volta para a fila.
  - O admin pode:
    - `valid`: conta nas estatísticas usando os itens relatados. As notas dos pratos relatados que o site já conhece
      (pela chave ou por alias) viram as notas prato a prato da review; prato que o site não conhece só entra se o
      admin promover o relato;
    - `invalid`: continua visível, mas fica fora das estatísticas;
    - promover o relato a uma nova versão oficial (fonte `report`) e validar. A versão nova tem os pratos relatados (os
      que o site não conhecia viram pratos) e as seções desconhecidas da versão escolhida, que o relato não consegue
      citar; se ela for igual à atual (grafia à parte), não há versão nova. A review passa a apontar para a versão atual
      e todas as notas relatadas contam. Os outros relatos da refeição continuam pendentes. O `audit_log` registra a
      decisão (`review.promote`) e a versão (`menu.promote_report`).
- **Companhia**
  - O usuário marca outros usuários. O rótulo depende da refeição: "tomou café com", "almoçou com", "jantou com".
  - Também pode informar `+N pessoas sem conta`.
  - A pessoa marcada vê a marcação no perfil e pode se desmarcar ("Não estava"). Depois disso, o autor não consegue
    marcá-la de novo naquela review (`review_companion_declines`); a review segue editável sem ela.
  - Até 10 pessoas marcadas e de 0 a 20 sem conta. Username que não existe ou é de conta banida recusa a review e diz
    quais nomes; marcar a si mesmo é ignorado. Os nomes podem vir com `@`, separados por vírgula ou espaço.

Status de uma review: `valid` (padrão), `pending` (relatou diferença), `invalid` (admin).

## 5. Estatísticas (só reviews `valid`)

- Ranking de pratos: média da avaliação por componente; mínimo de N avaliações para entrar (padrão 3).
- Ranking por média da nota geral das refeições em que o prato apareceu.
  - O prato entra no ranking uma vez por componente: o grão-de-bico servido como opção e como prato principal tem duas
    linhas, cada uma com as suas notas.
  - "Servido N vezes" e "último" contam as refeições até hoje cujo cardápio **atual** tinha o prato, ou cuja versão
    antiga foi escolhida numa review `valid` (quem avaliou diz que foi aquela a servida). As tags são as da última vez.
  - A nota da refeição usa a versão do cardápio que quem avaliou escolheu: o prato conta nas reviews daquela versão.
  - O mínimo de N vale para a nota escolhida: na nota da refeição, conta o número de reviews dessas refeições.
  - Empate: mais avaliações primeiro, depois o nome. Os pratos abaixo de N ficam no fim, sem posição, dos mais avaliados
    para os menos.
  - A busca ignora maiúsculas, acentos e espaços extras.
  - Tela Pratos (`/pratos`): busca (`?q=`), filtro por componente (`?componente=`, só os que já foram servidos) e a
    ordem pela nota do prato ou pela nota da refeição (`?ordem=refeicao`). Funciona sem JavaScript: os filtros e a
    ordem são links que mantêm as outras escolhas.
- Nota média por dia da semana e por tipo de refeição.
- Evolução da nota média (semanal) ao longo do tempo.
- Página de cada prato: histórico de quando foi servido, notas e distribuição.
  - Mostra a média do prato, a média das refeições em que ele apareceu e a posição no ranking do componente.
  - Distribuição em 5 faixas (★ 1 a ★ 5); meia estrela conta na faixa de cima (4,5 entra em ★ 5).
  - Histórico: data, refeição, média e contagem daquele dia, e se o prato veio de uma troca de cardápio.
  - Lista os outros nomes do prato ("Também aparece como", o nome dos pratos juntados nele; aliases antigos, sem nome
    guardado, não aparecem) e as 10 avaliações
    `valid` mais recentes com comentário que deram nota ao prato.
  - A página é de um prato **num componente** (`/pratos/{id}?componente=`); sem componente, vale o da última vez que
    foi servido. A posição é a do ranking pela nota do prato naquele componente.
  - No histórico, uma refeição aparece uma vez, com a versão do cardápio que tinha o prato (a atual, se tinha). A lista
    mostra as 20 mais recentes e conta as outras; a média do dia aparece a partir de N reviews, como no ranking.
  - Com menos de N avaliações não há média: a página explica que a nota aparece a partir de N, e na lista o prato fica
    no fim, sem posição.
- Social: nota média sozinho vs. acompanhado; "com quem mais comeu" (no próprio perfil).
- Regras da tela Estatísticas: tudo conta só refeições até hoje. A semana vai de segunda a domingo; a evolução mostra as
  12 últimas, a atual inclusive, e uma semana sem reviews fica sem ponto. "Acompanhado" é a review com alguém marcado
  ou com pessoas sem conta, como no perfil. O melhor e o pior prato da semana são por componente, com pelo menos N
  notas prato a prato desde segunda; empate vai para o mais avaliado e depois para o nome, e o pior nunca é o mesmo
  prato que o melhor (com um prato só, não há pior).
- Tela Estatísticas (celular, de cima para baixo): média por refeição (3 cards), média por dia da semana (barras),
  evolução semanal das últimas 12 semanas (linha), sozinho × acompanhado e o melhor e o pior prato da semana
  (só entre pratos com pelo menos N avaliações na semana), com link para o ranking completo em Pratos.

## 6. Fotos e armazenamento

- Upload via `multipart` limitado com `http.MaxBytesReader`: **8 MB por foto**, 3 fotos por review,
  **30 fotos/dia por usuário**. O corpo do envio vai até 16 MB, lido todo em memória: uma foto de 8 a 16 MB recebe
  a mensagem na própria página, e acima disso a resposta é 413. Só quem está logado tem esse limite, com no máximo 2 envios
  ao mesmo tempo por usuário (o terceiro recebe 429 na hora) e 8 no total (acima disso, 503 na hora).
- Validação:
  - `image.DecodeConfig` antes de decodificar, rejeitando acima de 40 MP;
  - só JPEG, PNG e WebP;
  - qualquer falha de decodificação → rejeitar.
- Processamento:
  - redimensiona para no máximo 1600 px no lado maior (imagem menor não é ampliada);
  - transparência (PNG, WebP) vira fundo branco, porque o JPEG não tem canal alfa;
  - gira a foto conforme a orientação do EXIF do JPEG (foto de celular gravada "deitada");
  - **recodifica para JPEG** com qualidade 82 (o EXIF/GPS some, junto com qualquer conteúdo embutido);
  - gera uma miniatura de 400 px.
- Nome do arquivo: chave aleatória gerada pelo servidor, nunca o nome original. Caminho: `/data/uploads/ab/cd/<chave>.jpg`.
- Servido só para usuários logados, com `Content-Type: image/jpeg`, `X-Content-Type-Options: nosniff`
  e cache privado.
- O armazenamento fica atrás da interface `Storage` (`Put/Open/Delete`), para trocar por S3/R2 no futuro.
- Na tela de avaliar, a seção "Fotos" aparece depois que a avaliação foi enviada: uma foto por envio, até 3, cada uma com
  "Remover". As fotos ficam em `/fotos/<chave>` (cache privado; a chave nunca se repete).
- Na tela Hoje, a avaliação mostra as miniaturas das fotos (72 px), que abrem a foto. Na moderação de uma avaliação, cada
  foto tem "Apagar esta foto", com o mesmo motivo obrigatório.
- No máximo 2 fotos são decodificadas ao mesmo tempo; as outras esperam a vez (um PNG de 16 bits com 40 MP ocupa
  ~320 MB ao decodificar; decisão da #71).
- A foto entra numa review já salva (a própria). Os limites são conferidos de novo na transação, então dois envios ao
  mesmo tempo não passam juntos de um limite. O limite diário conta as fotos guardadas desde a meia-noite de Brasília.
- Quem escreveu a review apaga as próprias fotos sem motivo. O admin apaga a foto de outra pessoa com motivo, gravado no
  `audit_log` (`review.photo_delete`). Apagar a review (moderação) apaga também os arquivos das fotos. Se o disco falhar
  depois do banco, a ação vale do mesmo jeito e o log avisa dos arquivos que sobraram.

## 7. Segurança

- Cookies de sessão `HttpOnly`, `SameSite=Lax` e `Secure` (configurável para desenvolvimento local).
- Toda rota exige usuário logado, menos `/login`, `/cadastro` (e o que estiver abaixo de `/cadastro/`), `/static/` e
  `/healthz`; a regra é "nega tudo" e as públicas são a exceção. Sem sessão: redireciona para `/login` (pedido HTMX
  recebe 401 com `HX-Redirect: /login`). `/admin` e o que estiver abaixo exigem papel `admin`, conferido no servidor
  (senão, 403). O usuário é relido do banco a cada pedido: banido ou removido perde a sessão na hora. "Sair da conta"
  é `POST /sair`.
  - Cookie `ruboxd_session`; a sessão dura 30 dias (a maioria entra pelo celular, na fila) e fica na tabela `sessions`.
  - `/static/` e `/healthz` não abrem sessão.
  - As sessões vencidas são apagadas quando o app sobe e depois de hora em hora.
- CSRF: token por sessão (32 bytes aleatórios) em todo POST, no campo `csrf_token` dos formulários ou no cabeçalho
  `X-CSRF-Token` do HTMX (via `hx-headers`). Sem o token certo, a resposta é 403.
- Corpo de todo POST limitado, venha o token no formulário ou no cabeçalho: 1 MB nos formulários e 16 MB no envio de
  foto (§6). Acima do limite, a resposta é 413.
- Rate limit no login e no cadastro (por IP e por username), em memória, com janela deslizante:
  - login: 5 falhas por username e 50 por IP a cada 15 min. O limite por IP é folgado porque muita gente sai pelo mesmo
    IP (Wi-Fi do campus, NAT da operadora); o por username é o que segura tentativa de senha. Um login certo zera o
    contador do username;
  - cadastro: 10 tentativas por IP por hora;
  - o IP é o da conexão; atrás de um proxy listado em `RUBOXD_TRUSTED_PROXIES`, é o primeiro endereço do
    `X-Forwarded-For`, lido da direita, que não é um desses proxies (o que o cliente escreve no cabeçalho fica à esquerda
    e é ignorado);
  - o limite por IP conta o endereço IPv4 inteiro, mas o IPv6 pelo /64: quem tem um /64 inteiro conta como um só;
  - os contadores guardam no máximo 100 mil chaves. Com o mapa cheio, uma chave nova conta como bloqueada e o app
    registra um aviso no log (no máximo um por minuto);
  - bloqueado, a resposta diz quanto tempo falta e não confere a senha. Reiniciar o app zera os contadores;
  - custo aceito: 5 senhas erradas de qualquer pessoa bloqueiam o login daquele username por 15 min. Para um site
    fechado e pequeno isso é melhor do que deixar adivinhar senha de vários IPs;
  - a memória tem teto: cada chave guarda só as últimas falhas que importam, e acima de 100 mil chaves (IPs ou
    usernames) uma chave nova é tratada como bloqueada até a limpeza das antigas.
- Senhas com bcrypt de custo 12, entre 10 caracteres e **72 bytes** (acima disso o bcrypt cortaria a senha sem avisar,
  então ela é recusada). Um hash com custo menor é refeito no próximo login. Login com usuário inexistente gasta o mesmo
  tempo de um bcrypt real, para não revelar quais usuários existem. O username é normalizado para minúsculas antes de validar.
- Cabeçalhos: CSP restritiva (self + CDN do HTMX com SRI; estilos e fontes só do próprio site, §11.1), `Referrer-Policy`, `X-Frame-Options: DENY`.
  - HTMX 2.0.11 do jsDelivr, com SRI; a CSP libera só aquele arquivo. Sem script nem estilo inline: o HTMX roda com
    `includeIndicatorStyles` e `allowEval` desligados.
- Container: usuário não-root, sistema de arquivos somente leitura, escrita só em `/data`.

### 7.1 Licença e código-fonte
- Licença **AGPL-3.0**. Toda página tem no rodapé um link "Código-fonte" para o repositório (configurável em `RUBOXD_SOURCE_URL`), cumprindo o §13 da licença.
- O rodapé também mostra o aviso "Projeto independente, sem vínculo com a UFES".

## 8. Esquema do banco

A versão em vigor é a das migrations em `internal/db/migrations/`. Resumo:

- Tokens de convite e de redefinição de senha **não são guardados**: só o SHA-256 deles (`token_hash`).
  O link vai para o usuário uma vez; um vazamento do banco não entrega convites válidos.
- No máximo uma versão atual por refeição (índice único parcial em `menu_versions`).
- `section_title` guarda o título original quando `component = 'outro'` (§3.2).
- Apagar uma review apaga em cascata curtidas, fotos, companhia e notas por prato.
- O app abre o SQLite com WAL, `foreign_keys`, `busy_timeout` e transações `IMMEDIATE`, e aplica as migrations ao subir (`ruboxd serve`) ou com `ruboxd migrate`.


```sql
users(id, username UNIQUE COLLATE NOCASE, password_hash, role, invited_by -> users,
      banned_at, created_at)
invites(id, token_hash UNIQUE, created_by -> users, created_at, expires_at,
        used_by -> users, used_at, revoked_at)
password_resets(id, token_hash UNIQUE, user_id, created_by, created_at, expires_at, used_at)
sessions(token PK, data, expiry)                       -- scs

meals(id, date, kind CHECK IN ('desjejum','almoco','jantar'), notice, UNIQUE(date, kind))
menu_versions(id, meal_id, version_no, content_hash, source, created_at, last_seen_at,
              created_by NULL, is_current, UNIQUE(meal_id, version_no))
menu_items(id, menu_version_id, component, section_title NULL, dish_id, position, tags)
dishes(id, norm_key UNIQUE, display_name, tags, created_at)
dish_aliases(norm_key UNIQUE, dish_id)

reviews(id, user_id, meal_id, menu_version_id, rating_x2 CHECK 1..10, comment,
        served_different, status, moderated_by, moderated_at, extra_companions,
        created_at, updated_at, UNIQUE(user_id, meal_id))
review_served_items(id, review_id, component, dish_id NULL, raw_text, position)
review_item_ratings(review_id, component, dish_id, rating_x2, PK(review_id, component, dish_id))
review_companions(review_id, user_id, PK(review_id, user_id))
review_photos(id, review_id, storage_key, thumb_key, width, height, bytes, created_at)
review_likes(review_id, user_id, created_at, PK(review_id, user_id))

audit_log(id, actor_id, action, target_type, target_id, data JSON, created_at)
scrape_runs(id, started_at, finished_at, source, url, status, error, versions_created)
ru_notices(url PK, title, published_at, last_day)          -- §3.6
```

## 9. Estrutura do projeto

```
cmd/ruboxd/            binário único; comandos (ruboxd help lista):
                         serve (padrão), migrate, createadmin <usuario>, scrape-once,
                         backup <arquivo>, resetlink <usuario>, healthcheck
internal/config/       configuração a partir das variáveis de ambiente (§10)
internal/clock/        interface Clock, para não chamar time.Now na lógica
internal/db/           abre o SQLite e aplica as migrations embutidas;
                         migrations/*.sql (goose), queries/*.sql, dbq/ (gerado pelo sqlc)
internal/scraper/      lê o cardápio do site do RU: cliente HTTP, RSS, HTML, parse, normalize
internal/menus/        versões do cardápio no banco (§3.4) e junção de pratos (§3.5)
internal/importer/     agendador: scraper → menus, registra scrape_runs (ADR 0003)
internal/notices/      avisos do site do RU para a tela Hoje (§3.6)
internal/meals/        quando cada refeição abre para reviews, em America/Sao_Paulo
internal/auth/         regras de conta: usuário e senha, bcrypt, sessões, CSRF, limite de tentativas
internal/accounts/     contas no banco: admin, convites, cadastro, login, troca de senha, banimento
internal/reviews/      reviews: notas, o que foi servido, fotos, acompanhantes, curtidas,
                         pendentes e moderação
internal/today/        dados da página Hoje
internal/profile/      dados da página Perfil
internal/stats/        estatísticas (§5): visão geral, ranking e página de prato
internal/photos/       valida o upload e gera o JPEG e a miniatura (§6)
internal/storage/      interface Storage + implementação em disco
internal/backup/       cópia do banco com VACUUM INTO, automática no serve ou pelo comando backup
internal/web/          servidor HTTP: handlers, middlewares (sessão, CSRF, limite do corpo),
                         gráficos SVG, templates/, static/
docs/                  SPEC.md, deploy.md, adr/ (decisões), design/ (tokens.css e mockups)
tools/                 módulo Go à parte só para o sqlc (make generate, make check)
.github/workflows/     CI: roda make check em todo PR e em todo push na main
Makefile               alvos principais: check, generate, build, run
sqlc.yaml
Dockerfile
docker-compose.yml
.env.example           nomes das variáveis de ambiente, com valores de exemplo
```

## 10. Configuração (env)

`RUBOXD_ADDR` (:8080), `RUBOXD_DATA_DIR` (/data), `RUBOXD_SECURE_COOKIES` (true),
`RUBOXD_BASE_URL`, `RUBOXD_SOURCE_URL` (https://github.com/shoui000/ruboxd), `RUBOXD_INVITE_TTL` (336h), `RUBOXD_SCRAPE_ENABLED` (true),
`RUBOXD_MEAL_OPENS` (06:45,11:00,17:15: início do desjejum, do almoço e do jantar, em horário de Brasília e em ordem crescente),
`RUBOXD_TRUSTED_PROXIES` (vazio: proxies reversos, IPs ou CIDRs, cujo `X-Forwarded-For` vale para o IP do limite de tentativas),
`RUBOXD_BACKUP_INTERVAL` (24h: de quanto em quanto tempo o `serve` copia o banco para `<data>/backups`, com `VACUUM INTO`;
no mínimo 1m, e `0` desliga), `RUBOXD_BACKUP_KEEP` (7: quantas cópias automáticas manter).
`ruboxd backup <arquivo>` faz uma cópia na hora, com o servidor rodando.

## 11. Design

Direção aprovada: **"Cantina"**, paleta **Berinjela**.
Mockups em [`docs/design/`](design/README.md). Os tokens estão em [`docs/design/tokens.css`](design/tokens.css), que é a fonte da verdade:
o CSS da aplicação usa só esses tokens, nunca cores soltas.

### 11.1 Identidade
- Visual de cardápio impresso: papel claro, cards brancos com borda fina, cantos quase retos (4px).
- Cor de destaque: berinjela `#6B2D5C`. Ela é usada em ações principais, notas, estrelas e no item ativo da navegação, e em nenhum outro lugar.
- Tipografia:
  - **Fraunces** (serifa) para títulos, nomes de pratos e números de nota;
  - **Work Sans** para o resto;
  - as duas servidas pelo próprio site (`internal/web/static/fonts/`, WOFF2 variável, subset latin, licença SIL OFL 1.1
    ao lado dos arquivos), com `font-display: swap`. Nada de Google Fonts em produção: o navegador do visitante não faz
    requisição a terceiros para carregar as fontes, e a CSP só libera `'self'` em `font-src` e `style-src`. Os mockups
    em `docs/design/` ainda usam o Google Fonts, por serem só referência visual.
- Rótulos de componente ("SALADA", "PRATO PRINCIPAL") em maiúsculas, 11px, `letter-spacing: 1.5px`, cor `--muted`.
- Sem gradientes, sem emoji e sem sombras pesadas. Ícones em traço (stroke 2px).

| Token | Claro | Escuro | Uso |
|---|---|---|---|
| `--accent` | `#6B2D5C` | `#D9A2CB` | ações, notas, estrelas cheias |
| `--accent-strong` | `#521F46` | `#E8C1DD` | hover/pressed |
| `--accent-soft` | `#F2E6EF` | `#3A2734` | fundo do item ativo, trilho de barras |
| `--on-accent` | `#FFFFFF` | `#22161D` | texto sobre `--accent` |
| `--paper` | `#FAF6F3` | `#1C1619` | fundo da página |
| `--surface` | `#FFFFFF` | `#261E22` | cards, inputs |
| `--ink` | `#26191F` | `#F3ECEF` | texto |
| `--muted` | `#6B5A60` | `#B9A9B1` | texto secundário |
| `--line` | `#E6DAD6` | `#3A2E34` | bordas |
| `--dot` | `#D2C2BF` | `#4E3F46` | pontilhado do cardápio (decorativo) |
| `--star-empty` | `#9A858D` | `#7D6A73` | estrela vazia, radio desmarcado (≥ 3:1 sobre o fundo) |
| `--tag-veg` | `#3E5520` | `#A9C88A` | tags de restrição alimentar |
| `--danger` | `#A3302A` | `#F0A39C` | erros (texto, borda do campo inválido) |
| `--danger-soft` | `#FBEDEA` | `#3A2224` | fundo da mensagem de erro |

O modo escuro segue `prefers-color-scheme` e pode ser forçado com `data-theme` no `<html>`. Ele foi validado em
[`docs/design/mockups/B-temas.html`](design/mockups/B-temas.html): todos os pares de texto passam no AA (≥ 4,5:1) nos
dois temas, e a estrela vazia e o radio desmarcado passam nos 3:1 de componentes (WCAG 1.4.11). Por isso o `--dot`
ficou só para o pontilhado decorativo, e a estrela vazia ganhou o `--star-empty`.

### 11.2 Componentes
- **Item do cardápio**: rótulo do componente em cima; embaixo, nome do prato (Fraunces 17px), um pontilhado
  que preenche a linha e a média do prato em `--accent`. As tags dietéticas ficam numa linha abaixo, em itálico, com `--tag-veg`.
  A média é a mesma da tela Pratos e da página do prato (§5): a das notas prato a prato daquele prato **naquele
  componente**, em qualquer refeição, e só a partir de N notas. Abaixo de N, no lugar da média aparece "—".
- **Nota (entrada)**: 5 estrelas, cada uma com duas áreas de toque (metade esquerda = x,5 e metade direita = x,0).
  - Nota geral: estrelas de 44px com o número grande ao lado ou em cima.
  - Avaliação rápida: estrelas de 22–24px numa linha por componente, com área de toque de 44px de altura e 24px de largura por meia estrela (WCAG 2.2 2.5.8). Para isso, cada estrela fica na junção de dois alvos de 24px, e o vão entre as estrelas fica maior que na nota geral (decisão da #72). Para limpar, a linha tem a opção "Sem nota" no fim, que funciona sem JavaScript (decisão da #58).
  - No HTML real, use um grupo de `radio` (10 valores) estilizado como estrelas, acessível por teclado e funcionando sem JavaScript.
- **Escolha da versão do cardápio**: cards de rádio em lista (desktop: lado a lado), com a versão atual primeiro.
- **"Comeu algo diferente das versões acima?"**:
  - É um **link discreto** (texto `--muted` sublinhado) logo abaixo da escolha de versão. Nunca um card ou checkbox em destaque.
  - Ao abrir, mostra os campos por componente numa lista compacta com borda à esquerda e um aviso pequeno de que a avaliação fica pendente.
  - O botão de enviar passa a dizer "Enviar para revisão".
- **Companhia**: chips `@usuario` removíveis, um botão "+ marcar pessoa" tracejado em `--accent` e um contador "+N pessoas sem conta".
  Sem JavaScript: cada chip é um checkbox marcado (desmarcar tira a pessoa), "+ marcar pessoa" é um campo com sugestões
  (`datalist`) que aceita vários nomes, e o contador é um campo numérico de 0 a 20.
- **Fotos**: grade de 3 espaços quadrados, sendo o de adicionar tracejado em `--accent`.
- **Botão principal**: pílula em `--accent`, texto branco e 52px de altura no celular.
- **Campo de texto**: rótulo em cima no estilo dos rótulos de componente (11px, maiúsculas, `--muted`), input de 48px com
  borda `--line` e cantos de 4px, texto de 17px (evita o zoom automático do iOS). Ajuda embaixo, 13px `--muted`, ligada por `aria-describedby`.
- **Erro**:
  - de um campo: borda do input em `--danger` e a mensagem logo abaixo, com ícone, em `--danger` (`role="alert"`);
  - do formulário (ex.: login errado): faixa no topo do card com fundo `--danger-soft`, borda à esquerda e texto em `--danger`;
  - de página (ex.: convite inválido): card com borda à esquerda em `--danger`, título em Fraunces e a explicação.
  - Depois de um erro, o formulário mantém o que o usuário digitou, menos as senhas.
- **Telas sem sessão** (login, cadastro): sem navegação; logo grande em cima, um card com o formulário e o rodapé.
- **Rodapé**: em toda página, depois do conteúdo, separado por uma linha `--line`, texto 12–13px em `--muted`:
  "Projeto independente, sem vínculo com a UFES." e o link sublinhado "Código-fonte" com "AGPL-3.0" (§7.1).
  No celular fica acima da navegação inferior; no desktop, alinhado à largura do conteúdo.
- **Filtro (chips)**: pílulas de 36px numa linha com rolagem horizontal; a ativa tem fundo `--accent-soft`, borda e texto `--accent`.
- **Alternância (controle segmentado)**: grupo de `radio` em duas metades dentro de um card; a escolhida fica em `--accent`
  com texto branco. Uma linha 12px `--muted` embaixo explica o que a opção escolhida mede.
- **Lista ranqueada** (Pratos): card único com uma linha por prato: posição em Fraunces `--muted`, rótulo do componente,
  nome em Fraunces, "servido N vezes · último DD mmm." e a tag; à direita, a média em Fraunces 22px `--accent` e a contagem.
- **Barras de distribuição**: trilho `--accent-soft` com 10px de altura e cantos arredondados, preenchimento `--accent`,
  rótulo da faixa à esquerda e a contagem à direita.
- **Gráfico de linha** (evolução semanal): SVG feito no servidor (§1, ADR 0004) com uma linha `--accent` de 2px, grade
  horizontal em `--line` só em 1, 3 e 5, sem legenda, e o último valor destacado com ponto e rótulo. A escala é fixa de
  1 a 5, e uma semana sem avaliações quebra a linha. O `<svg>` tem `aria-label` com o resumo da série, e uma tabela
  `sr-only` traz os mesmos dados para leitores de tela.
- **Barras horizontais** (média por dia da semana): trilho `--accent-soft` de 10px, preenchimento `--accent` com a escala
  começando em 1, rótulo à esquerda e o valor à direita.
- **Pílula de estado**: 26px, texto 12px 600. Estado que pede atenção (ex.: convite pendente) em `--accent-soft` com texto
  `--accent`; estados encerrados (usado, expirado, revogado) em `--surface` com borda `--line` e texto `--muted`.
- **Segredo mostrado uma vez** (link de convite, link de redefinição): card `--accent-soft` com borda `--accent`, campo
  somente leitura em fonte monoespaçada, botão de copiar e o aviso em negrito de que o link não aparece de novo.
- **Avaliação na lista**: nome do usuário, nota em `--accent`, comentário entre aspas em Fraunces itálico e a linha "almoçou com …" ("almoçou com @ana.l, @bia_m e mais 2 pessoas"; só pessoas sem conta: "almoçou com 2 pessoas sem conta"). A foto aparece como miniatura; na tela Hoje do desktop, à esquerda do texto, com 96px (a segunda e a terceira ficam menores, embaixo dela).

### 11.3 Layout
- **Celular (padrão, mobile first)**:
  - margem lateral de 16px e alvos de toque de pelo menos 44px;
  - navegação inferior fixa com Hoje, Pratos, Estatísticas e Perfil;
  - na tela "Hoje", as refeições são abas (Desjejum, Almoço, Jantar).
- **Desktop (≥ 960px)**:
  - barra superior com o logo, a navegação (Hoje, Pratos, Estatísticas, Convites) e o avatar; conteúdo com no máximo 1200px;
  - **Hoje**:
    - os dias da semana viram botões no topo;
    - as 3 refeições aparecem lado a lado como cardápios, com média, contagem e o botão "Avaliar". Se a refeição ainda não abriu, aparece "abre às HH:MM"; sem cardápio publicado, o card não mostra horário e diz "Sem cardápio publicado para esta refeição.";
    - embaixo, as avaliações recentes das três refeições numa lista só, da mais nova para a mais antiga, com o nome da refeição ao lado do autor ("ana.l · almoço"), e, ao lado, "Destaques da semana": os 5 pratos de melhor média prato a prato
      na semana do dia mostrado (segunda até o dia), com pelo menos N notas, com barra e link para a página do prato.
      Só aparece no desktop.
  - **Avaliar**: duas colunas. À esquerda, versão, nota geral e prato a prato. À direita, companhia, comentário, fotos e o botão de enviar.
  - **Telas de uma coluna estreita** (admin, perfil, Pratos, página do prato, página da refeição, Minhas avaliações, Convites, estatísticas): a coluna fica centralizada na largura do cabeçalho e do rodapé, sem layout lado a lado.
- Entre os dois tamanhos, o layout quebra para uma coluna com `flex-wrap`/`auto-fit`, sem scroll horizontal.
