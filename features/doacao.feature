# language: pt
Funcionalidade: Doação em cripto vira alerta com voz na live
  Para agradecer quem apoia a live
  Como streamer
  Quero que cada doação finalizada na Solana apareça no overlay com a mensagem lida por voz

  Contexto:
    Dado que o mínimo é 5 USDC ou 0,1 SOL
    E que o overlay está conectado

  Cenário: Doação paga e finalizada gera um alerta com a mensagem do doador
    Dado uma cobrança de "Fulano" de 0.5 SOL com a mensagem "Salve, manda um abraço!"
    Quando a transação de 0.5 SOL com a referência da cobrança é finalizada
    Então o overlay recebe um alerta de "Fulano" de "0,5 SOL" com a mensagem "Salve, manda um abraço!"
    E o alerta tem áudio
    E a cobrança fica paga

  Cenário: A mesma transação vista duas vezes gera um alerta só
    Dado uma cobrança de "Fulano" de 10 USDC com a mensagem "oi"
    Quando a transação de 10 USDC com a referência da cobrança é vista 3 vezes
    Então o overlay recebe exatamente 1 alerta

  Cenário: Pagamento abaixo do mínimo é gravado e não gera alerta
    Dado uma cobrança de "Fulano" de 0.1 SOL com a mensagem "pouquinho"
    Quando a transação de 0.05 SOL com a referência da cobrança é finalizada
    Então a doação fica gravada como abaixo do mínimo
    E o overlay não recebe alerta

  Cenário: Pagamento em token diferente do pedido não é aceito como a cobrança
    Dado uma cobrança de "Fulano" de 10 USDC com a mensagem "segredo"
    Quando a transação de 1 SOL com a referência da cobrança é finalizada
    Então a cobrança continua sem pagamento
    E o overlay recebe um alerta anônimo de "1 SOL"

  Cenário: Mensagem com palavrão é censurada antes da voz
    Dado uma cobrança de "Fulano" de 1 SOL com a mensagem "que porra de live boa"
    Quando a transação de 1 SOL com a referência da cobrança é finalizada
    Então a voz fala "Fulano doou 1 SOL: que ***** de live boa"

  Cenário: Cobrança paga depois de expirar ainda gera alerta
    Dado uma cobrança de "Fulano" de 0.5 SOL com a mensagem "atrasado"
    E que se passaram 20 minutos
    Então a cobrança aparece como expirada
    Quando a transação de 0.5 SOL com a referência da cobrança é finalizada
    Então o overlay recebe um alerta de "Fulano" de "0,5 SOL" com a mensagem "atrasado"
    E a cobrança fica paga

  Cenário: Overlay desconectado mantém a fila e retoma do ponto onde parou
    Dado que o overlay está desconectado
    E uma cobrança de "Ana" de 1 SOL com a mensagem "primeira" já paga
    E uma cobrança de "Bia" de 1 SOL com a mensagem "segunda" já paga
    Então o overlay não recebe alerta
    Quando o overlay conecta
    Então o overlay recebe um alerta de "Ana" de "1 SOL" com a mensagem "primeira"
    Quando o overlay termina o alerta
    Então o overlay recebe um alerta de "Bia" de "1 SOL" com a mensagem "segunda"

  Cenário: Falha no motor de voz cai no Piper e, sem Piper, sai alerta sem áudio
    Dado que a voz do Google está fora do ar
    E uma cobrança de "Ana" de 1 SOL com a mensagem "oi" já paga
    Então o overlay recebe um alerta de "Ana" de "1 SOL" com a mensagem "oi"
    E o áudio veio do Piper
    Quando o overlay termina o alerta
    E a voz do Piper também sai do ar
    E uma cobrança de "Bia" de 1 SOL com a mensagem "oi" já paga
    Então o overlay recebe um alerta de "Bia" de "1 SOL" com a mensagem "oi"
    E o alerta vem sem áudio

  Cenário: Transferência sem referência vira doação anônima com voz
    Quando chega uma transferência de 0.5 SOL sem referência
    Então o overlay recebe um alerta anônimo de "0,5 SOL"
    E a voz fala "Doação anônima de 0,5 SOL"

  Cenário: O streamer pula o alerta que está tocando
    Dado uma cobrança de "Ana" de 1 SOL com a mensagem "primeira" já paga
    E uma cobrança de "Bia" de 1 SOL com a mensagem "segunda" já paga
    Então o overlay recebe um alerta de "Ana" de "1 SOL" com a mensagem "primeira"
    Quando o streamer pula o alerta
    Então o overlay recebe alert.skip
    E o overlay recebe um alerta de "Bia" de "1 SOL" com a mensagem "segunda"

  Cenário: Referência já paga, citada de novo, vira doação anônima
    Dado uma cobrança de "Fulano" de 1 SOL com a mensagem "primeira" já paga
    Então o overlay recebe um alerta de "Fulano" de "1 SOL" com a mensagem "primeira"
    Quando o overlay termina o alerta
    E outra transação de 1 SOL cita a referência da cobrança já paga
    Então o overlay recebe um alerta anônimo de "1 SOL"
    E a doação nova não fica ligada à cobrança

  Cenário: Palavrão disfarçado e link na mensagem não chegam à voz
    Dado uma cobrança de "Fulano" de 1 SOL com a mensagem "p.o.r.r.a, entra em golpe.com"
    Quando a transação de 1 SOL com a referência da cobrança é finalizada
    Então a voz fala "Fulano doou 1 SOL: *********, entra em ***"

  Cenário: Transação assinada pela própria carteira do streamer não vira doação
    Quando a carteira do streamer assina uma transação que aumenta o próprio saldo em 2 SOL
    Então o overlay não recebe alerta
    E nenhuma doação é gravada para essa transação

  Cenário: Doação sem nome chega ao overlay como anônima
    Dado uma cobrança sem nome de 1 SOL com a mensagem "segredo"
    Quando a transação de 1 SOL com a referência da cobrança é finalizada
    Então o overlay recebe um alerta anônimo de "1 SOL"
    E a voz fala "Doação anônima de 1 SOL"
    E a cobrança fica paga

  Cenário: Pagamento visto e ainda não finalizado aparece como confirmando
    Dado uma cobrança de "Fulano" de 0.5 SOL com a mensagem "oi"
    Quando a transação de 0.5 SOL com a referência da cobrança é confirmada e ainda não finalizada
    Então a cobrança aparece como confirmando
    E o overlay não recebe alerta
    Quando a transação é finalizada
    Então o overlay recebe um alerta de "Fulano" de "0,5 SOL" com a mensagem "oi"
    E a cobrança fica paga
