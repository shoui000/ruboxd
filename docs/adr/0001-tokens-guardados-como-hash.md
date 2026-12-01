# 0001 · Tokens de convite e de redefinição guardados só como hash

**Status:** Proposta

O armazenamento (colunas `token_hash` com `CHECK` de 32 bytes) já está na `main` desde o #6. A geração do token e a busca
pelo hash vêm com o fluxo de convites, e o PR desse fluxo muda o status para Aceita.

## Contexto

O site é fechado: só entra quem recebe um link de convite (`/cadastro?convite=<token>`). O admin também gera links de redefinição de senha. Os dois funcionam como senhas temporárias, porque quem tem o link entra.

O banco é um arquivo SQLite em `/data`. Uma cópia dele pode vazar (backup mal guardado, volume copiado, acesso indevido ao servidor). Se os tokens estiverem em texto puro, quem tiver a cópia pode usar qualquer convite pendente e criar uma conta, ou trocar a senha de alguém com um reset ainda válido.

## Decisão

- O token tem 32 bytes aleatórios (`crypto/rand`) e vai para o usuário em base64url, **uma única vez**, quando é gerado.
- O banco guarda só o **SHA-256** do token (`invites.token_hash`, `password_resets.token_hash`, 32 bytes, com `CHECK` de tamanho).
- Para usar um link, o servidor calcula o SHA-256 do token recebido e procura pelo hash.

Não foi usado bcrypt/argon2: o token já tem 256 bits de entropia, então um ataque de dicionário não se aplica, e o SHA-256 permite buscar pelo índice único.

## Consequências

- Um vazamento do banco não entrega convites nem resets utilizáveis.
- O link **não pode ser mostrado de novo** depois. Se o usuário perder o link, só resta gerar outro: o usuário comum tem 2 convites **no total**, e revogar é coisa do admin (SPEC §2), que pode revogar o perdido, mas a vaga não volta. Por isso a tela de geração precisa deixar claro que o link aparece uma vez só.
- Os tokens nunca vão para o log (AGENTS.md), nem como hash.
