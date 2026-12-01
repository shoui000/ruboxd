# 0002 · Versionamento do cardápio por hash do conteúdo

**Status:** Proposta

Implementada pelo #10 (hash), #14 (queries e a coluna `meals.notice`) e #15 (gravação das versões). O SPEC §3.4 é
atualizado no #15. **A coluna `meals.notice` ainda não existe na `main`:** ela vem da migration `00003_meal_notice.sql` do #14.

## Contexto

O RU troca pratos em cima da hora ("trocaram o peixe pelo frango às 11h"), e quem avaliou precisa avaliar o que comeu de fato. O scraper lê o mesmo cardápio várias vezes por hora, de duas fontes (RSS e página do dia), e as duas trazem diferenças cosméticas: maiúsculas, acentos, espaços e até espaço não separável (NBSP) nos títulos.

Precisamos detectar troca de verdade sem criar uma versão nova a cada leitura.

## Decisão

- Cada leitura gera os itens normalizados da refeição. O **hash** (SHA-256) é calculado sobre componente, chave normalizada do prato (minúsculas, sem acentos, espaços colapsados), tags e **ordem**, com separadores de campo para dois pratos não virarem um.
- Hash **igual ao da versão atual** → só atualiza `last_seen_at`. Hash diferente → nova versão `N+1`, que vira a atual; as anteriores ficam guardadas.
- A comparação é só com a versão **atual**. Se o cardápio for A → B → A, nasce a v3 igual à v1. É mais simples e mostra que houve duas trocas.
- **Prioridade das fontes:** `rss` < `html` < `admin` = `report`. Uma leitura nunca substitui a versão atual de uma fonte
  de prioridade maior. Sem isso, o scraper desfaria a correção do admin 15 minutos depois, e um RSS atrasado ficaria
  alternando com a página do dia, criando uma versão a cada execução.
- No máximo uma versão atual por refeição, garantido pelo banco com um índice único parcial (`WHERE is_current = 1`).
- **Página sem pratos** (refeição cancelada ou ainda não publicada): guarda só o aviso em `meals.notice` e **não cria versão**. Se já havia uma, ela continua atual, para as avaliações não ficarem apontando para um cardápio vazio. Página sem pratos e sem aviso não muda nada.
- A gravação acontece numa única transação; se qualquer passo falha, nada fica pela metade.

## Consequências

- Diferenças cosméticas entre RSS e página não geram versões falsas; trocas reais geram, com horário (`created_at`) para mostrar "cardápio alterado às HH:MM".
- Mudar a normalização (por exemplo, uma tag nova) muda o hash de **todos** os cardápios na próxima leitura e cria uma versão nova para cada refeição ainda publicada. Mudanças desse tipo precisam de cuidado: rodar fora do horário das refeições ou migrar os hashes junto.
- Cancelamento depois de publicado não apaga nada: a refeição mostra o aviso e mantém a versão.
- Se o site corrigir o cardápio depois de uma correção do admin, a versão do site é descartada. O admin precisa refazer a correção (ou aceitar a do site) à mão.
