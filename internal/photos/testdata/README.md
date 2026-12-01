# Fixtures de imagem

Nada aqui é foto real (AGENTS.md). As outras imagens dos testes são geradas pelo próprio teste.

- `gradiente-64x48.webp` (2026-12-01): degradê sintético de 64×48, WebP sem perdas, gerado com Pillow
  (`Image.new("RGB", (64, 48))`, pixel `(x*4, y*5, 128)`, `save(..., "WEBP", lossless=True)`). O Go só decodifica WebP,
  então o teste não consegue gerar este formato sozinho.
