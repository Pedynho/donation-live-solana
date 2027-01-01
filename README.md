# donation-live-solana

Doações em SOL e USDC direto na carteira do streamer (padrão Solana Pay), confirmadas na Solana
com a transação **finalizada**, viram um alerta com voz no overlay do OBS.

MVP para rodar local: Go com arquitetura hexagonal, Postgres, Docker Compose e Make, com um
**modo sandbox** em que a blockchain e a voz são simuladas. Nada de conta, chave ou dinheiro.

## Rodar o sandbox

Precisa só de Docker com Compose e `make`.

```sh
make sandbox            # sobe Postgres, o serviço e um nó Solana falso
make e2e                # roda o fluxo inteiro e confere cada passo até o alert.play
make simulate-donation  # cria uma cobrança e paga na blockchain falsa
make simulate-donation NAME=Maria MESSAGE="Boa live" ASSET=USDC AMOUNT=10
make simulate-donation AMOUNT=0.5 PAY=0.05   # doador paga menos: gravada, sem alerta
make simulate-anon ASSET=SOL AMOUNT=0.3      # transferência sem referência: doação anônima
make test-alert         # alerta de teste pelo painel
make watch              # conecta como overlay no terminal e mostra os alertas
make sandbox-logs
make sandbox-down       # derruba e apaga os dados do sandbox
```

Para ver e ouvir o alerta no navegador, abra http://localhost:8080/overlay/test/, clique em
**Conectar** (token `sandbox-overlay`) e rode `make simulate-donation`. A voz do sandbox é uma
sequência de bipes com a duração proporcional ao texto.

### O que o sandbox simula

- **Nó Solana falso** (`cmd/mocksolana`): responde `getSignaturesForAddress` e `getTransaction`
  no mesmo formato JSON de um nó real (jsonParsed), e só mostra a transação como finalizada depois
  de 3 s (`SANDBOX_FINALITY_DELAY`). O serviço usa o **mesmo adaptador RPC** do modo real.
- **Voz falsa**: WAV de bipes. Para testar a reserva, `SANDBOX_TTS_VOICES=fake-fail,fake make sandbox`
  (a primeira voz falha e a segunda assume); `SANDBOX_TTS_VOICES=fake-fail` manda alerta sem áudio.
- **Tokens fixos**: overlay `sandbox-overlay`, painel `sandbox-admin`.

## Modo real

```sh
cp .env.example .env   # preencha RPC, carteira, conta USDC, chave do Google e tokens
make up
make logs
make down
```

## Testes

```sh
make test               # unitários, BDD e integração com Postgres, tudo em containers
make test-unit
make test-bdd           # cenários em português em features/doacao.feature (godog)
make test-integration   # contrato do adaptador Postgres contra um Postgres real
make test-local         # com Go instalado: go test -race ./...
```

## Arquitetura

```
cmd/donations/            monta os adaptadores e sobe HTTP, reconciliador, worker de voz e despachante
cmd/mocksolana/           nó Solana falso do sandbox
cmd/sandboxctl/           simula doações, age como overlay de teste, roda o e2e
internal/domain/          cobrança, doação, alerta, valores, mínimos, moderação (sem rede nem banco)
internal/app/             casos de uso e portas (ChainReader, Store, SpeechSynthesizer, AudioStore, OverlaySender)
internal/adapters/        solanarpc, postgres, memory, tts/{google,piper,fake}, audiostore, overlayws, httpapi, system
internal/sandbox/         o ledger falso usado pelo mocksolana
features/                 cenários BDD
docs/overlay-contract.md  contrato do WebSocket com o overlay
```

Fluxo: `POST /api/charges` gera a referência e o link Solana Pay → o reconciliador lista as
assinaturas novas da carteira e da conta USDC → `getTransaction` com `finalized` (tenta de novo até
2 min) → valida a referência, a moeda e o valor pela diferença de saldo → grava doação, cobrança paga
e alerta (outbox) numa transação só, com a assinatura como chave única → o worker de voz gera o áudio
(Google, depois Piper, senão sem áudio) → o despachante manda um alerta por vez ao overlay.

## API

| Método | Rota | O que faz |
|---|---|---|
| POST | `/api/charges` | `{"donorName","message","asset":"SOL|USDC","amount":"0.5"}` → link Solana Pay, referência, validade |
| GET | `/api/charges/{id}` | status (`pending`, `paid`, `expired`) e `payment.belowMinimum` |
| GET | `/api/config` | moedas, mínimos, limites de texto |
| POST | `/api/admin/alerts/test` | alerta de teste (Bearer `ADMIN_TOKEN`) |
| POST | `/api/admin/alerts/{id}/skip` | pula o alerta (Bearer `ADMIN_TOKEN`) |
| GET | `/api/admin/alerts` | alertas na fila (Bearer `ADMIN_TOKEN`) |
| GET | `/overlay/ws?token=` | WebSocket do overlay ([contrato](docs/overlay-contract.md)) |
| GET | `/overlay/test/` | página simples que escuta o WebSocket |
| GET | `/audio/{arquivo}` | áudio dos alertas |
| GET | `/healthz` | saúde |

## Limites conhecidos do MVP

- A escuta é só pelo reconciliador (polling de `getSignaturesForAddress` a cada 30 s no modo real,
  2 s no sandbox). A assinatura `logsSubscribe` por WebSocket do plano ainda não foi feita, então o
  alerta real pode atrasar até um ciclo do reconciliador além da finalização.
- Uma assinatura que não finaliza em 2 min é descartada com log de erro.
- O adaptador do Google usa REST com chave de API e o do Piper espera o servidor HTTP do piper1-gpl;
  nenhum dos dois foi testado contra o serviço real, só contra respostas simuladas.
- Não há página de doação nem painel visual; a API já atende os dois.
