# 0002 · Versionamento do cardápio por hash do conteúdo

**Status:** Proposta (#7 na `main`; #10, #14 e #15 abertos)

## Contexto

O RU troca pratos em cima da hora ("trocaram o peixe pelo frango às 11h"), e quem avaliou precisa avaliar o que comeu de fato. O scraper lê o mesmo cardápio várias vezes por hora, de duas fontes (RSS e página do dia), e as duas trazem diferenças cosméticas: maiúsculas, acentos, espaços e até espaço não separável (NBSP) nos títulos.

Precisamos detectar troca de verdade sem criar uma versão nova a cada leitura.

## Decisão

- Cada leitura gera os itens normalizados da refeição. O **hash** (SHA-256) é calculado sobre componente, chave normalizada do prato (minúsculas, sem acentos, espaços colapsados), tags e **ordem**, com separadores de campo para dois pratos não virarem um.
- Hash **igual ao da versão atual** → só atualiza `last_seen_at`. Hash diferente → nova versão `N+1`, que vira a atual; as anteriores ficam guardadas.
- A comparação é só com a versão **atual**. Se o cardápio for A → B → A, nasce a v3 igual à v1. É mais simples e mostra que houve duas trocas.
- No máximo uma versão atual por refeição, garantido pelo banco com um índice único parcial (`WHERE is_current = 1`).
- **Página sem pratos** (refeição cancelada ou ainda não publicada): guarda só o aviso em `meals.notice` e **não cria versão**. Se já havia uma, ela continua atual, para as avaliações não ficarem apontando para um cardápio vazio.
- A gravação acontece numa única transação; se qualquer passo falha, nada fica pela metade.

## Consequências

- Diferenças cosméticas entre RSS e página não geram versões falsas; trocas reais geram, com horário (`created_at`) para mostrar "cardápio alterado às HH:MM".
- Mudar a normalização (por exemplo, uma tag nova) muda o hash de **todos** os cardápios na próxima leitura e cria uma versão nova para cada refeição ainda publicada. Mudanças desse tipo precisam de cuidado: rodar fora do horário das refeições ou migrar os hashes junto.
- Cancelamento depois de publicado não apaga nada: a refeição mostra o aviso e mantém a versão.
