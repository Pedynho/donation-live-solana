# Revisão de segurança (jan 2027)

Revisão de leitura do commit `ea6ab79` (main) e do overlay em React (`overlay-doacoes`). Nenhuma dependência usada tem CVE conhecida na versão do projeto, e não há falha crítica. Há 2 achados de gravidade alta, 5 médios e 6 baixos. Este arquivo só descreve os problemas e as correções; a implementação fica para PRs seguintes.

## Resumo

| # | Gravidade | Achado | Onde |
| --- | --- | --- | --- |
| 1 | Alta | Chave do Helius aparece nos logs | `cmd/donations/main.go:117`, `internal/adapters/solanarpc/client.go:59` |
| 2 | Alta | API e WebSocket sem HTTPS, tokens trafegam em texto puro | `docker-compose.yml` (ports), README |
| 3 | Média | Sem limite de requisições e sem timeouts completos no servidor HTTP | `internal/adapters/httpapi/server.go:43`, `cmd/donations/main.go:99` |
| 4 | Média | Referência já paga pode ser reutilizada para repetir o nome e a mensagem de outro doador | `internal/adapters/postgres/store.go:121` |
| 5 | Média | Enxurrada de transações minúsculas faz o serviço perder doações e gastar créditos do Helius | `internal/app/ingest.go:277` |
| 6 | Média | Filtro de palavrões fácil de contornar; links passam para a tela e para a voz | `internal/domain/moderation.go:43-71` |
| 7 | Média | Tokens fracos ou de exemplo são aceitos | `cmd/donations/config.go:262` |
| 8 | Baixa | Transações da própria carteira do streamer viram alerta de doação | `internal/app/transactions.go:118-121` |
| 9 | Baixa | Token do overlay na URL; overlay aceita `ws://` sem criptografia | `internal/adapters/overlayws/hub.go:86`, `overlay-doacoes/src/config/overlayConfig.ts` |
| 10 | Baixa | Estouro de inteiro ao ler o valor da doação | `internal/domain/amount.go` (`ParseAmount`) |
| 11 | Baixa | Sandbox aberto na rede com tokens fixos; página de teste exposta em produção | `docker-compose.sandbox.yml`, `internal/adapters/httpapi/web/index.html:21` |
| 12 | Baixa | App usa o superusuário do Postgres, com senha padrão e imagens Docker sem versão fixa | `docker-compose.yml`, `Dockerfile` |
| 13 | Baixa | Áudios com a voz dos doadores ficam públicos e nunca são apagados | `internal/adapters/audiostore/disk.go:45-56` |

Já estão bem feitos: confirmação só com commitment `finalized`, valor lido da variação de saldo (não do link), mint do USDC conferido, comparação de tokens em tempo constante, SQL parametrizado, container sem root, Postgres sem porta exposta, voz recebendo texto puro (sem SSML), limite de 16 KB no corpo JSON e o React escapando nome e mensagem no overlay.

## 1. Chave do Helius aparece nos logs (Alta)

A chave fica na query da URL (`?api-key=...`). O log de início imprime a URL inteira (`main.go:117`, campo `rpc`). Qualquer falha de rede em `c.HTTP.Do` (`client.go:59`) devolve um `*url.Error` com a URL completa, gravado em `ingest.go:227` ("signature dropped") e `ingest.go:303` ("reconcile failed"). Quem lê os logs pega a chave e pode gastar os créditos.

Correção:

- No log de início, grave só o host: `u, _ := url.Parse(cfg.RPCURL); log.Info(..., "rpc", u.Host)`.
- No client, descarte a URL do erro: `if err != nil { return fmt.Errorf("rpc %s: %w", method, errors.Unwrap(err)) }`.
- Se a chave já apareceu em algum log, gere outra no painel do Helius.

## 2. API e WebSocket sem HTTPS (Alta)

`docker-compose.yml` publica a 8080 em HTTP puro em todas as interfaces, e o README não fala de HTTPS. O token de admin (Authorization) e o token do overlay (na URL do WebSocket) passam sem criptografia; quem estiver no caminho copia e dispara ou pula alertas.

Correção:

- Proxy reverso com HTTPS na frente (Caddy: `seu-dominio { reverse_proxy app:8080 }`).
- Trocar `"${APP_PORT:-8080}:8080"` por `"127.0.0.1:${APP_PORT:-8080}:8080"`.
- `PUBLIC_BASE_URL=https://...` e `wss://` no overlay; documentar no README.

## 3. Sem limite de requisições e timeouts incompletos (Média)

`POST /api/charges` (`server.go:43`) não tem limite por IP, e cada cobrança fica no banco para sempre: um script enche o disco. O `http.Server` (`main.go:99`) só define `ReadHeaderTimeout`.

Correção:

- Middleware com `golang.org/x/time/rate` por IP (ex.: 10 cobranças por minuto), ou limite no proxy reverso.
- `ReadTimeout: 15*time.Second, WriteTimeout: 30*time.Second, IdleTimeout: 60*time.Second` (o WebSocket não é afetado depois do upgrade).
- Tarefa periódica que apaga cobranças pendentes expiradas há mais de alguns dias.
- Quando a página de doação existir em outro domínio, liberar CORS só para ele.

## 4. Referência reutilizada repete nome e mensagem de outro doador (Média)

`ChargeByReference` (`postgres/store.go:121`) busca a cobrança sem olhar o status, e o `UPDATE` em `RecordDonation` só deixa de mudar o status. Depois do primeiro pagamento a referência fica pública na blockchain; qualquer pessoa manda novas transferências citando ela, e cada uma vira um alerta com o nome e a mensagem do doador original (dá para se passar por alguém). O store em memória faz o mesmo.

Correção:

- Buscar só cobrança não paga: `WHERE reference = ANY($1) AND status <> 'paid'`.
- Em `RecordDonation`, `UPDATE ... WHERE id=$1 AND status <> 'paid' RETURNING id`; sem linha, gravar como anônima.
- Cenário BDD: segunda transferência com a mesma referência vira doação anônima.

## 5. Enxurrada de transações minúsculas perde doações (Média)

A reconciliação pede no máximo 1000 assinaturas (`ingest.go:277`) e move o cursor para a mais nova (`ingest.go:289`) sem paginar. Mais de 1000 transações entre duas leituras e as antigas somem sem aviso. Um atacante manda milhares de transferências de poeira, esconde doações reais e força um `getTransaction` para cada uma, gastando o plano do Helius.

Correção:

- Paginar com `before` até chegar no cursor antigo; só então mover o cursor.
- Logar aviso quando uma página vier cheia.
- Acompanhar os créditos do Helius; considerar os webhooks dele, que já filtram por endereço.

## 6. Filtro de palavrões fácil de contornar (Média)

`moderation.go:43-71` só compara palavras inteiras. Passam: `p.o.r.r.a`, `p0rra`, letras de largura cheia (sem NFKC) e caracteres invisíveis como U+200B, que quebram a palavra para o filtro mas aparecem juntos na tela e na voz. Links, @perfis e telefones também passam. O overlay remove bidi, mas não U+200B–U+200D nem U+FEFF.

Correção:

- Antes de filtrar: `norm.NFKC`, remover a categoria Cf (`unicode.In(r, unicode.Cf)`) e guardar o texto limpo.
- Comparar também uma versão sem separadores e com 0→o, 1→i, 3→e, 4→a, 5→s, 7→t.
- Bloquear URLs/domínios, @perfis e sequências longas de dígitos.
- No overlay, incluir `\u200B-\u200D\uFEFF` em `CONTROL_CHARS` (`parseAlert.ts`).

## 7. Tokens fracos são aceitos (Média)

`config.go:262` só exige `OVERLAY_TOKEN` e `ADMIN_TOKEN` não vazios. O valor do `.env.example` (`change-me-long-random`) funciona em produção, e o repositório é público.

Correção: recusar tokens com menos de 32 caracteres ou contendo `change-me`; documentar `openssl rand -hex 32`. O mesmo para `POSTGRES_PASSWORD`.

## 8. Transações da própria carteira viram alerta (Baixa)

`credits` (`transactions.go:118-121`) conta qualquer aumento de SOL. Se o streamer trocar USDC por SOL, fechar contas de token ou sacar stake com essa carteira, aparece uma doação anônima falsa na live.

Correção: ignorar transações em que a carteira assina (`accountKeys[i].signer == true` no jsonParsed) ou usar uma carteira só para receber.

## 9. Token do overlay na URL e `ws://` aceito (Baixa)

O token vai na query (`hub.go:86`): aparece se a configuração da fonte do OBS for mostrada, no histórico e em logs de proxy. O overlay aceita `ws://` (`overlayConfig.ts`, `^wss?://`). A checagem de Origin desligada (`InsecureSkipVerify: true`) é aceitável porque a autenticação é por token, não por cookie.

Correção: no overlay, `ws://` só para `localhost`/`127.0.0.1`; trocar o token se aparecer na tela; como melhoria, mandar o token no `hello` em vez da URL.

## 10. Estouro de inteiro ao ler o valor (Baixa)

Em `ParseAmount`, `w*pow10(dec)` estoura o int64: `18446744074` SOL vira cobrança de ~0,29 SOL. O alerta usa o valor que chegou, então não há perda de dinheiro, mas cobrança e link ficam errados.

Correção: recusar quando `w > (math.MaxInt64 - f) / pow10(dec)`; melhor, um valor máximo por doação (ex.: 1.000.000).

## 11. Sandbox aberto na rede e página de teste em produção (Baixa)

`docker-compose.sandbox.yml` publica 8080 e 8899 em todas as interfaces com tokens fixos (`sandbox-admin`, `sandbox-overlay`). `/overlay/test/` é servida também em produção, já preenchida com o token do sandbox (`index.html:21`).

Correção: `127.0.0.1:` nas portas do sandbox; registrar `/overlay/test/` só com `SANDBOX=true`.

## 12. Superusuário do Postgres, senha padrão e imagens sem versão fixa (Baixa)

O app usa o usuário de `POSTGRES_USER` (superusuário), e a senha cai para `donations` se faltar. O PostgreSQL 16.16 corrigiu falhas em que um usuário logado executa código (CVE-2026-120143 a CVE-2026-120154). `golang:1.27-alpine`, `alpine:3` e `postgres:16-alpine` não têm versão fixa: imagem antiga em cache mantém falhas antigas.

Correção:

- Usuário do app sem superusuário, dono só das tabelas; `${POSTGRES_PASSWORD:?defina POSTGRES_PASSWORD}`.
- `docker compose pull` e `docker compose build --pull` com frequência, ou fixar por digest.
- Garantir Go 1.27.5 ou mais novo na imagem de build.

## 13. Áudios públicos e sem limpeza (Baixa)

`/audio/` serve os arquivos para sempre, com cache imutável de um ano (`disk.go:53-54`). Os nomes são aleatórios, mas a voz com a mensagem do doador nunca é apagada e o disco cresce sem limite.

Correção: apagar áudios com mais de 7 dias numa tarefa periódica e reduzir o cache para algumas horas.

## Dependências e CVEs conhecidas

| Componente | Versão | CVEs verificadas | Situação |
| --- | --- | --- | --- |
| Go (`golang:1.27-alpine`) | 1.27.x (atual 1.27.5) | Go 1.27.5 corrigiu 6 CVEs, incl. CVE-2026-97050 (DoS em encoding/json) | Ok se a imagem for de depois de 8 dez 2026 |
| `github.com/jackc/pgx/v5` | v5.14.1 | CVE-2026-33816 (<5.9.0), CVE-2026-41889 (<5.9.2), GHSA-7jwh-3vrq-q3m8 (<5.5.4) | Não afetado |
| `github.com/coder/websocket` | v1.8.17 | Nenhum aviso para a biblioteca | Não afetado |
| `golang.org/x/text` | v0.45.0 | CVE-2026-56851 (secure/precis, não usado); CVE-2026-56852 sem versões publicadas | Confirmar com govulncheck |
| `godog` e indiretas | v0.16.0 | Só testes | Sem risco em produção |
| `postgres:16-alpine` | 16.x | 16.16 corrigiu CVE-2026-120143 a 120154 | Atualizar imagem |
| `alpine:3` | 3.x | Depende de quando foi baixada | `build --pull` |
| `react`, `react-dom` | 19.3.1 | CVEs de 2026 são dos pacotes react-server-dom-*, não usados | Não afetado |
| `vite` | 8.4.6 | CVE-2026-140097 afeta até 8.3.6; dev server só em localhost | Não afetado |
| vitest, jsdom, tailwindcss, playwright, typescript | package.json | npm audit: 0 | Só desenvolvimento |

## Não verificado

- `govulncheck` não rodou no ambiente da revisão. Rodar: `go install golang.org/x/vuln/cmd/govulncheck@latest && govulncheck ./...`.
- `npm audit` rodou sobre um lock reconstruído do `package.json`; rodar `npm audit` na pasta do overlay.
- Sem teste dinâmico (o sistema não foi subido).
- A página de doação ainda não existe; XSS e CORS do lado do doador ficam para quando for escrita.

## Fontes

- GO-2026-4772 / CVE-2026-33816: https://osv.dev/GO-2026-4772
- CVE-2026-41889: https://www.tenable.com/cve/CVE-2026-41889
- GHSA-7jwh-3vrq-q3m8: https://advisories.gitlab.com/golang/github.com/jackc/pgx/v5/GHSA-7jwh-3vrq-q3m8/
- Avisos do golang.org/x/text: https://advisories.gitlab.com/pkg/golang/golang.org/x/text/
- CVE-2026-56851: https://access.redhat.com/security/cve/CVE-2026-56851
- Go 1.27.5: https://openwall.com/lists/oss-security/2026/12/08/7
- PostgreSQL: https://postgresql.org/support/security/
- CVE-2026-140097 (Vite): https://www.ox.security/blog/cve-2026-140097-critical-vite-dev-server-flaw-exploited-to-steal-developer-credentials/
