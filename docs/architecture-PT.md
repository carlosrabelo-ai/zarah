# Guia de Arquitetura

Este documento descreve o design file-first do zarah, os formatos de dados, o pipeline determinístico de compactação, o protocolo de reconciliação multi-máquina, a fronteira de privacidade, o console Web opcional e as topologias de deploy.

## Justificativa de Design

O zarah é compilado como um único binário Linux estático em Go 1.24+ (`CGO_ENABLED=0`) com apenas duas dependências externas diretas:

- `gopkg.in/yaml.v3` para configuração YAML determinística e frontmatter Markdown
- `modernc.org/sqlite` para SQLite 3 pure-Go com busca textual FTS5

Esse design entrega zero dependências de runtime, cross-compilação rápida (`linux/amd64` e `linux/arm64`) e cold start inferior a 10ms, adequado para hooks síncronos de ciclo de vida de agentes.

## Fluxo de Dados

```text
Coding Agent (Antigravity / Claude Code / Codex / Gemini CLI / Cursor)
   │
   ├── stdio (JSON-RPC 2.0) ──► zarah mcp
   └── stdin/stdout (hooks) ──► zarah hook <session-start|session-end>
                                  │
                                  ▼
                   ┌──────────────────────────────┐
                   │ Local Store & Privacy Gate   │
                   │  • projects/<repo-id>/       │
                   │      state.md (<=1500 tok)   │
                   │      handoff.md (<=400 tok)  │
                   │      log/YYYY-MM-DD.md       │
                   │  • index.db (SQLite FTS5)    │◄── derived, disposable
                   │  • spool/<uuidv7>.json       │◄── offline sync queue
                   └──────────────┬───────────────┘
                                  │
                                  │ HTTP/HTTPS (localhost or any VPN)
                                  │ Authorization: Bearer <token>
                                  ▼
                   ┌──────────────────────────────┐
                   │ zarah serve (+ optional web) │
                   │  • Per-repo mutex + flock    │
                   │  • Deterministic Reduce()    │
                   │  • Debounced git auto-commit │
                   └──────────────────────────────┘
```

## Estrutura de Armazenamento e Contratos de Dados

Todo estado autoritativo reside em `<data-dir>` (padrão `~/.local/share/zarah`):

```text
<data-dir>/
├── projects/
│   ├── _global/
│   │   ├── state.md              # Perfil global entre projetos (<= 500 tokens)
│   │   └── log/YYYY-MM-DD.md
│   └── <repo-id>/
│       ├── state.md              # Memória ativa compactada (<= 1500 tokens)
│       ├── handoff.md            # Handoff único de consumo único (<= 400 tokens)
│       ├── .lock                 # Arquivo de lock consultivo flock
│       └── log/YYYY-MM-DD.md     # Log UTC append-only
├── index.db                      # Índice SQLite FTS5 derivado e descartável
├── spool/
│   ├── <uuidv7>.json             # Eventos pendentes de sync (<= 4096 bytes cada)
│   ├── corrupt/                  # Arquivos ilegíveis em quarentena
│   └── rejected/                 # Eventos rejeitados com .reason.txt
├── local-repos.yaml              # Registro persistente para repos sem remote
└── sync-state.yaml               # Cursor de pull e cache de ETag por repo
```

### Escopo Global (`_global`)

O identificador reservado `_global` armazena preferências duráveis do desenvolvedor entre projetos (idioma, estilo, invariantes de ambiente). Ele usa exatamente o mesmo formato `state.md` e `log/YYYY-MM-DD.md`, com teto mais rígido de 500 tokens (`2000` bytes).

### Documento de Estado (`state.md`)

`state.md` combina frontmatter YAML (`schema_version`, `repo_id`, `remote_url`, `updated_at`, `revision`, `token_estimate`, `token_budget`, `counts`) com três seções Markdown limitadas:

- `## Active Decisions` (`[DECISION]`, prioridade de despejo 4)
- `## Current State & Next Steps` (`[WIP]` prioridade 1, `[NEXT]` prioridade 2)
- `## Dead Ends / Do Not Retry` (`[FAILED]`, prioridade de despejo 3)

### Handoff Entre Agentes (`handoff.md`)

`handoff.md` é um snapshot de slot único limitado a 400 tokens (`1600` bytes UTF-8) com TTL padrão de 72 horas. Ele registra apenas nome da branch, até 15 caminhos de arquivos modificados obtidos via `git status --porcelain` (nunca diffs ou conteúdos), um resumo curto e a próxima ação imediata. No `session-start`, um handoff não consumido e não expirado é injetado uma única vez e marcado atomicamente como `consumed: true`.

### Logs Append-Only e `SpoolEvent`

Cada evento aceito é adicionado a `projects/<repo-id>/log/YYYY-MM-DD.md` usando sua data UTC e um identificador RFC 9562 UUIDv7, para que a ordem lexicográfica coincida com a ordem cronológica de criação. Eventos podem carregar um campo opcional `expires_at` em RFC3339 UTC (`expires=<RFC3339>` no cabeçalho do log e `[expires:<RFC3339>]` no `state.md`). Retrações lógicas usam o tipo `RETRACT` (`EventRetract`) com alvo `supersedes` UUIDv7 obrigatório. Para sincronização remota, os eventos são serializados como JSON `SpoolEvent` (`DisallowUnknownFields` estrito, máximo de 4.096 bytes, `content` máximo de 1.024 bytes e `content_hash` SHA-256 verificado no cliente e no servidor).

### Índice SQLite FTS5 Derivado

`index.db` usa `modernc.org/sqlite` pure-Go com `schema_meta`, `indexed_files`, `applied_events` e `events_fts` (ranking BM25 com peso 2.0 para `tags` e 1.0 para `content`). A busca obtém até `min(limit*4, 200)` candidatos BM25, aplica filtro exato AND de `tags` em minúsculas e limites inclusivos `[Since, Until]` em Go e, exceto quando `Raw` é `true`, reordena deterministicamente usando `decayFactor = 0.3 + 0.7 * exp(-ageDays / 30)` e `stateBoost = 1.15` para `source_kind == "state"` (`effectiveScore = bm25Score * decayFactor * stateBoost`). Se `index.db` for removido ou corrompido, o zarah o recria e reconstrói automaticamente a partir dos arquivos Markdown no disco.

## Pipeline Determinístico

### Identidade de Projeto e Normalização de Aliases OpenSSH

URLs de remote Git `origin` são normalizadas em uma chave canônica agnóstica de caminho antes do hash para `<repo-id>`. Quando um host SSH não corresponde diretamente a um host canônico conhecido, o zarah executa `ssh -G` com timeout limitado para expandir `hostname` e `port` configurados em `~/.ssh/config`, garantindo que estações com aliases SSH customizados resolvam para o mesmo `repo_id`. Definir `ZARAH_NO_SSH_CONFIG=1` desabilita a consulta ao config do OpenSSH.

### Bootstrap de Repositório

`zarah bootstrap` analisa manifestos na raiz (`go.mod`, `Cargo.toml`, `package.json`, `pyproject.toml`, `Makefile`, arquivos de container), `README.md` (removendo badges e imagens HTML), `AGENTS.md` (apenas cabeçalhos H2 de nível superior) e histórico Git recente sem merges. Nunca abre arquivos sensíveis (`.env*`, `*.key`, `*.pem`, `credentials*`, `secrets*`, incluindo symlinks que apontem para eles), descarta linhas com padrões de segredos (`AKIA`/`ASIA`, chaves `sk-` com fronteira de palavra, `ghp_`, `gho_`, `github_pat_`, `ghu_`, `ghs_`, `ghr_`, `glpat-`, `xox[bpas]-`, `AIza...`, `-----BEGIN `, `password=`, `token=`, `api_key=`, `secret=`, `authorization: bearer` e credenciais em URLs), enfileira eventos aceitos no spool offline quando `sync.enabled: true` e é idempotente em reexecuções.

Leituras somente leitura de handoff (`Load`, `Consume`, `Clear`) verificam `os.Stat` antes de adquirir lock, evitando criar diretórios vazios `projects/<repo-id>/` ou arquivos `.lock` quando `handoff.md` não existe.

### Deduplicação e Compactação

- **Canonicalização**: letras minúsculas, colapso de espaços para espaço ASCII simples e remoção de pontuação ASCII nas extremidades.
- **Deduplicação exata**: SHA-256 de `"<type>\x00<canonical content>"`.
- **Deduplicação léxica**: similaridade de Jaccard sobre tokens com limiar padrão `0.85`.
- **Estimador de tokens**: determinístico `(len(utf8_bytes) + 3) / 4`.
- **Expiração, retração e limites FIFO**: itens com `ExpiresAt <= now` são removidos de todas as seções antes dos limites FIFO e do despejo pelo teto de tokens. `EventRetract` remove qualquer item ativo cujo `ID == ev.Supersedes` sem adicionar um novo `StateItem`. `WIP` expira em 14 dias (limite 10); `NEXT` limite 10; `DEAD_END` expira em 90 dias (limite 15); `DECISION` limite 25. Sob pressão do teto de tokens, itens são despejados deterministicamente na ordem `WIP` → `NEXT` → `DEAD_END` → `DECISION`.

### Travessia de Histórico de Eventos

`Store.EventHistory(repoID, eventID)` lê os logs diários do repositório, constrói um grafo não-direcionado sobre as arestas `Supersedes`, percorre a componente conexa contendo `eventID` via BFS e ordena os nós do mais antigo ao mais novo com `uuidv7.Compare`. Confrontando o `state.md` atual, cada nó é classificado como `retracted` (alvo de ou do tipo `RETRACT`), `superseded` (alvo de um evento mais novo não-`RETRACT`), `active` (presente em `state.md`) ou `archived` (despejado ou expirado).

### Resolução de Conflitos Multi-Máquina

No `zarah serve`, lotes com múltiplos repositórios são processados um `repo_id` por vez em ordem alfabética crescente sob mutex por repositório e `syscall.Flock` consultivo. IDs UUIDv7 já vistos retornam `"duplicate"`. Se um evento offline chegar fora de ordem (`event_id < highestExistingID`), o reconciliador executa um `memory.Reduce()` puro completo sobre os logs ordenados por `(event_id, machine_id)`, garantindo convergência idêntica de `state.md` entre todas as máquinas.

## Fronteira de Privacidade

- Transcrições brutas de sessão, arquivos `transcript_path`, históricos de prompts, saídas de ferramentas e histórico do shell são ignorados e nunca lidos ou persistidos.
- A decodificação de `SpoolEvent` impõe `DisallowUnknownFields` e rejeita payloads acima de 4.096 bytes.
- Auto-commits Git adicionam exclusivamente `projects/`, nunca `index.db*`, `spool/`, `*.lock`, `local-repos.yaml` ou `sync-state.yaml`.

## Console Web Embutido

A flag `--web` (ou `server.web_enabled: true`) monta um console somente leitura sem dependências externas em `/zarah/` usando `embed.FS` e `html/template`, que pode ser aberto diretamente das estações com `zarah ui`. Ele impõe:

- Cookie `zarah_session` assinado com HMAC-SHA256 (`HttpOnly; SameSite=Strict; Path=/zarah/`, `Secure` sob TLS ou `X-Forwarded-Proto: https`, TTL de 12h)
- `POST /zarah/login` lê token apenas do corpo do formulário (`PostFormValue`), compara digest SHA-256 em tempo constante e aplica rate limiting por IP (10 falhas / 1 min → `429 Too Many Requests`)
- `Content-Security-Policy: default-src 'self'; style-src 'self'; script-src 'none'; frame-ancestors 'none'`
- `X-Content-Type-Options: nosniff` e `Referrer-Policy: no-referrer`
- Rejeição de traversal apenas no caminho antes do mux (`400 Bad Request` em `..` ou `%2e%2e`, permitindo queries como `?q=v1..v2`), validação estrita de `repo_id`, datas `YYYY-MM-DD` e UUIDv7 `eventID`, e renderização `200 OK` para projetos apenas com handoff ativo sem `state.md`
- Busca filtrada em `GET /zarah/search` aceitando os parâmetros opcionais `tag`, `since` e `until` (`400 Bad Request` em valores inválidos ou `since > until`)
- Timeline de histórico autenticada por cookie em `GET /zarah/projects/{repoID}/history/{eventID}` (`400` para IDs inválidos, `404` quando ausente), com links a partir dos registros de log diário

## Topologias de Deploy

`zarah serve` escuta por padrão em `127.0.0.1:7842` e exige um token Bearer com pelo menos 32 bytes. Ele é completamente agnóstico de rede e pode operar em:

- Localhost (`--listen 127.0.0.1:7842`)
- IP de interface WireGuard, Tailscale, OpenVPN ou ZeroTier (`--listen 10.8.0.1:7842`)
- Túnel SSH (`ssh -L 7842:127.0.0.1:7842 user@server`)
- Proxy reverso TLS (Caddy, nginx, Traefik) encaminhando para `127.0.0.1:7842`

### Exemplo de Unit systemd

`make package` gera tanto `dist/zarah_<version>_<arch>.deb` quanto `dist/zarah-server_<version>_<arch>.deb` usando versionamento Debian monotônico (`0.1.0+git.<count>.<short-hash>[.dirty]` sem tags Git). O pacote `zarah-server` instala `/etc/zarah/server.env` (`0600`, padrão seguro `ZARAH_LISTEN=127.0.0.1:7842` com token gerado automaticamente) e esta unit endurecida em `/lib/systemd/system/zarah.service`:

```ini
[Unit]
Description=zarah persistent memory sync server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=zarah
Group=zarah
EnvironmentFile=/etc/zarah/server.env
ExecStart=/usr/bin/zarah serve --listen ${ZARAH_LISTEN} --data-dir ${ZARAH_DATA_DIR} --commit-interval ${ZARAH_COMMIT_INTERVAL} $ZARAH_EXTRA_ARGS
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/zarah

[Install]
WantedBy=multi-user.target
```
