# Contrato backend ↔ overlay (versão 1)

O overlay é uma página aberta como Browser Source no OBS. O backend decide o que toca e quando;
o overlay desenha, toca o áudio e avisa quando terminou. Tudo em JSON, uma mensagem por frame.

## Conexão

`wss://<domínio>/overlay/ws` (no sandbox: `ws://localhost:8080/overlay/ws`). Fora do sandbox o
backend só existe em HTTPS, então o overlay deve usar `wss://`; `ws://` só para `localhost`/`127.0.0.1`.

O token vai de preferência no `hello` (campo `token`), para não aparecer na URL, nas configurações do
OBS nem em logs de proxy. Sem `?token=` na URL, o backend espera o `hello` com o token certo por 3 s;
token errado, ausente ou primeira mensagem que não é `hello` fecha a conexão com código **1008**
(`invalid overlay token`). Quem ficar calado é desconectado.

Ainda aceito, por compatibilidade: `wss://<domínio>/overlay/ws?token=<OVERLAY_TOKEN>`; token errado
na URL recebe HTTP 401 antes do upgrade.

O overlay reconecta sozinho com espera crescente (1 s, 2 s, 4 s, até 30 s). Depois de um 1008 não
adianta reconectar com o mesmo token: mostrar o erro.

## Overlay → backend

| type | campos | quando |
|---|---|---|
| `hello` | `version: 1`, `token` (obrigatório se a URL não tiver `?token=`), `lastEndedAlertId` (opcional) | logo ao conectar, sempre a primeira mensagem. Se `lastEndedAlertId` for o alerta que o backend ainda considera tocando, o backend o marca como tocado e não reenvia. |
| `alert.started` | `alertId` | quando o card aparece. Reinicia o tempo limite. |
| `alert.ended` | `alertId` | quando o card some. É o que libera o próximo alerta. |
| `alert.error` | `alertId`, `reason` | informativo: o backend registra e **continua esperando** `alert.ended` ou o tempo limite. `reason` é texto livre; valores conhecidos: `audio_error`, `audio_blocked`, `audio_cut`. |
| `pong` | — | resposta ao `ping`. |

Toda mensagem leva `version: 1`; mensagem sem `version` é lida como versão 1.

## Backend → overlay

### `alert.play`

```json
{
  "type": "alert.play",
  "version": 1,
  "alertId": "01MB97DE00KBDGRAHEPJ8WQCJD",
  "donorName": "Fulano",
  "message": "Salve, manda um abraço!",
  "amount": { "value": "0.5", "asset": "SOL", "display": "0,5 SOL" },
  "audio": { "url": "https://<domínio>/audio/01MB97DE00KBDGRAHEPJ8WQCJD.wav", "mime": "audio/wav", "durationMs": 2760 },
  "tier": "default",
  "createdAt": "2027-01-01T20:15:03Z"
}
```

- `amount.display` sempre vem (pt-BR, vírgula decimal). `value` usa ponto.
- `donorName` até 30 caracteres, `message` até 200, já moderados e limpos (sem caracteres invisíveis
  nem de controle, além de quebra de linha). Links, @perfis, e-mails e telefones chegam como `***`.
  Mostrar sempre como texto puro.
- Doação anônima (cobrança aberta sem nome, transferência sem referência, ou paga em outra moeda):
  `donorName: null` e `message: null`. Uma doação sem nome nunca chega como `"Anônimo"`.
- Doação com nome e sem mensagem: `message: ""`.
- `audio` é `null` só quando a voz falhou no Google e no Piper.
- `mime` vem `audio/wav` no MVP (Google em LINEAR16, Piper e voz falsa do sandbox geram WAV).
- `tier` é `default` por enquanto.
- O áudio é servido com `Access-Control-Allow-Origin: *` e cache de uma hora, e é apagado depois de
  7 dias (`AUDIO_RETENTION`).

### `alert.skip`

`{"type":"alert.skip","version":1,"alertId":"…"}`: o streamer pulou; parar o áudio e sumir com o card.
O backend não espera `alert.ended` depois de um skip.

### `ping`

`{"type":"ping","version":1}` a cada 20 s. Responder `{"type":"pong","version":1}`.

## Regras

- Um alerta por vez. O backend manda o próximo depois de `alert.ended` ou do tempo limite.
- Tempo limite: `max(durationMs, 6000) + 5000` ms, contado a partir de `alert.started`
  (ou do envio, se `alert.started` não chegar). Sem áudio, conta como `durationMs = 0`.
- Se o overlay reconectar no meio de um alerta, o backend manda o mesmo alerta de novo;
  o overlay ignora um `alertId` que já tocou. O `lastEndedAlertId` do `hello` evita o reenvio
  quando a página foi recarregada depois de terminar o alerta.
- Com mais de uma página conectada (OBS e página de teste), todas recebem; o primeiro `alert.ended` vale.

## Alerta de teste

`POST /api/admin/alerts/test` com `Authorization: Bearer <ADMIN_TOKEN>` (no sandbox: `sandbox-admin`).
Corpo opcional, todos os campos opcionais: `{"donorName":"Teste","message":"…","asset":"SOL","amount":"0.5"}`.
Responde 202 e o alerta passa pela voz e pela fila como um real. Funciona em qualquer modo, sempre com o token.

Pular um alerta: `POST /api/admin/alerts/{id}/skip` (mesmo token). 204 se pulou, 409 se já terminou.
