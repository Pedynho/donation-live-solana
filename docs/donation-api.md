# API da página de doação (versão 1)

Rotas que a página do doador chama. Tudo em JSON. Erros sempre no formato
`{"error": "…", "code": "…", "field": "…"}` (`field` só em erro de validação).

## CORS

A página pode ficar no mesmo domínio da API (sem CORS) ou em outro domínio listado em
`CORS_ALLOWED_ORIGINS` (vírgula entre origens, por exemplo
`CORS_ALLOWED_ORIGINS=https://doar.exemplo.com`).

- Vazio (padrão): a API não manda nenhum cabeçalho CORS.
- Cada origem é `https://host[:porta]`, sem caminho, sem `*` e sem `null`. No sandbox também vale
  `http://localhost` e `http://127.0.0.1` (o compose do sandbox já libera `http://localhost:5173` e
  `http://127.0.0.1:5173`; mude com `SANDBOX_CORS_ORIGINS`).
- Vale só para `GET /api/config`, `POST /api/charges` e `GET /api/charges/{id}`. As rotas
  `/api/admin/*`, o áudio, o overlay e `/healthz` não ganham CORS por aqui.
- Origem liberada recebe `Access-Control-Allow-Origin: <origem>` e `Vary: Origin`. O preflight
  (`OPTIONS`) responde 204 com `Access-Control-Allow-Methods: GET, POST`,
  `Access-Control-Allow-Headers: Content-Type` e `Access-Control-Max-Age: 600`. Sem credenciais
  (nenhuma dessas rotas usa cookie). Origem fora da lista não recebe os cabeçalhos.

## `GET /api/config`

```json
{
  "assets": ["SOL", "USDC"],
  "minimums": { "SOL": "0.1", "USDC": "5" },
  "wallet": "58fVG8zge3mzniKVgs6KZosPiAJ9UvdxDFsAxGZebJqQ",
  "maxDonorName": 30,
  "maxMessage": 200,
  "sandbox": false,
  "streamer": { "name": "Afonso", "avatarUrl": "https://cdn.exemplo.com/afonso.png" }
}
```

- `streamer.name` vem de `STREAMER_NAME` (até 60 caracteres) e `streamer.avatarUrl` de
  `STREAMER_AVATAR_URL` (endereço `https://` sem usuário e senha; no sandbox também `http://localhost`).
  Sem configuração, cada campo vem `null`; o objeto `streamer` sempre vem.
- A página mostra o nome como texto puro e carrega a foto como imagem.

## `POST /api/charges`

```json
{ "donorName": "Maria", "message": "Boa live!", "asset": "SOL", "amount": "0.5" }
```

- Doação anônima: `donorName` ausente, `null`, vazio ou só espaços. Por compatibilidade, o nome
  `"Anônimo"` (ou `anonimo`, `anônima`, `anonima`, sem diferença de maiúsculas) também vira anônima.
- Na doação anônima a mensagem é descartada: o alerta é o card de anônima, com `donorName` e
  `message` `null` no overlay e a voz "Doação anônima de …".
- `amount` aceita vírgula ou ponto; `asset` é `SOL` ou `USDC`.
- 201 com a cobrança (formato abaixo). 422 com `field` (`donorName`, `message`, `asset`, `amount`)
  quando algo não passa. 429 `rate_limited` acima de `CHARGE_RATE_LIMIT` por minuto por IP.

## `GET /api/charges/{id}`

```json
{
  "id": "01MBB67RSPM12Z8TA93DCSAQJH",
  "status": "confirming",
  "donorName": "Maria",
  "message": "Boa live!",
  "anonymous": false,
  "amount": { "value": "0.5", "asset": "SOL", "display": "0,5 SOL" },
  "reference": "GgZmvQhPHiDM61QyxdJ85JAPNnekpUEK1gZtTe5R9zT9",
  "solanaPayUrl": "solana:58fV…?amount=0.5&reference=GgZm…&label=Live%20do%20Afonso",
  "expiresAt": "2027-01-02T12:45:00Z",
  "paidAt": null,
  "signature": "",
  "payment": null
}
```

A mesma forma volta no `POST` (com `status: "pending"`).

- `donorName` e `message` vêm `null` e `anonymous: true` na doação anônima. Com nome e sem
  mensagem, `message: ""`.
- `status`:
  - `pending`: esperando o pagamento.
  - `confirming`: uma transação que cita a referência já foi vista na rede (commitment `confirmed`)
    e ainda não está finalizada. O alerta só sai depois de finalizada. Se em `FINALITY_TIMEOUT`
    (2 min) nada finalizar, volta para `pending` (ou `expired`, se já passou da validade).
  - `paid`: transação finalizada e registrada. `paidAt`, `signature` e `payment` preenchidos.
  - `expired`: passou de `expiresAt` sem pagamento visto. Pagamento atrasado ainda conta e a cobrança
    passa para `confirming` e depois `paid`.
- `payment.amount` é o que chegou de fato (o doador pode mudar o valor na carteira) e
  `payment.belowMinimum: true` quer dizer que foi gravado sem alerta.
- O `label` do link Solana Pay vem codificado com `%20` nos espaços (nunca `+`).

### Como o `confirming` é descoberto

Quando a página consulta uma cobrança ainda `pending`, a API pergunta à rede
(`getSignaturesForAddress` da referência, commitment `confirmed`) se já existe transação. Para não
gastar o limite do RPC, isso acontece no máximo uma vez a cada `CONFIRM_CHECK_INTERVAL` (3 s) por
cobrança e no máximo `CONFIRM_CHECKS_PER_SECOND` (5) vezes por segundo no serviço inteiro; acima
disso a resposta só repete o último estado conhecido. `CONFIRM_CHECKS_PER_SECOND=0` desliga a
consulta (a cobrança vai direto de `pending` para `paid`). Transação com erro não conta. A assinatura
vista já entra na fila de processamento, então o `paid` não espera o próximo ciclo do reconciliador.
Sugestão para a página: consultar a cada 2 a 3 s enquanto estiver aberta.
