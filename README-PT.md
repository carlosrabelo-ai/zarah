# zarah

Sistema persistente de memória em Markdown (file-first) para agentes de programação com compactação determinística zero-LLM, busca local SQLite FTS5 e sincronização HTTP/REST agnóstica de VPN.

## Destaques

- Armazenar a memória autoritativa do projeto em arquivos Markdown simples versionados com Git
- Manter cada pipeline de captura, deduplicação, compactação e busca 100% determinístico e zero-LLM
- Compartilhar o contexto do projeto entre estações usando identidade agnóstica de caminho via remote Git com normalização de aliases OpenSSH
- Manter um perfil global entre projetos em `_global` com teto rígido de 500 tokens
- Inicializar repositórios existentes automaticamente com `zarah bootstrap` sem modificar arquivos do repo
- Transferir contexto ativo entre agentes usando snapshots `handoff.md` de consumo único
- Pesquisar logs e estado ativo localmente via SQLite FTS5 BM25 com decaimento de recência, filtros, expiração e histórico de retração
- Instalar plugins não destrutivos para Antigravity, Claude Code, Gemini CLI, Codex CLI, Cursor e Command Code
- Sincronizar filas offline UUIDv7 em localhost ou qualquer VPN via HTTP/REST autenticado por Bearer
- Inspecionar projetos, logs, handoffs, buscas e timelines de eventos em um console Web somente leitura embutido sob `/zarah/`

## Visão Geral

O zarah oferece aos agentes de programação uma memória durável e limitada em tokens entre sessões, sem depender de APIs externas de LLM ou serviços em nuvem. Todos os dados autoritativos residem em disco como Markdown em `projects/<repo-id>/` (`state.md`, `handoff.md` e `log/YYYY-MM-DD.md` *append-only*), enquanto o SQLite FTS5 (`index.db`) atua estritamente como um índice secundário descartável.

Uma fronteira rígida de privacidade garante que transcrições brutas, históricos de prompts, saídas de ferramentas e segredos nunca saiam da máquina local. A sincronização multi-máquina opcional funciona via `localhost`, WireGuard, Tailscale, OpenVPN, ZeroTier, túneis SSH ou proxy reverso TLS usando um único binário Linux estático (`CGO_ENABLED=0`). Consulte o [Guia de Uso](docs/user-guide-PT.md), o [Guia de Arquitetura](docs/architecture-PT.md) e o [Guia de MCP, Hooks e Plugins](docs/mcp-and-hooks-PT.md) para fluxos diários, configuração e detalhes técnicos.

## Pré-requisitos

- **Go 1.24+** — necessário para compilar a partir do código-fonte; [download](https://go.dev/dl/)
- **dpkg** — opcional, necessário apenas para empacotamento Debian `.deb` e instalação global
- **VPN ou proxy reverso** — opcional, recomendado ao expor `zarah serve` além de `127.0.0.1`

## Instalação

### Compilando do Código-Fonte

```bash
git clone https://github.com/carlosrabelo-ai/zarah.git
cd zarah
make build-linux
```

Instale o binário de release em `~/.local/bin` (ou defina `PREFIX` para um prefixo personalizado), ou copie para `/usr/local/bin` com `make install-system` (`sudo` apenas se necessário):

```bash
make install
make uninstall
make install-system
make uninstall-system
```

### Pacote Debian

`make package` gera tanto `dist/zarah_<version>_<arch>.deb` (CLI para estação de trabalho) quanto `dist/zarah-server_<version>_<arch>.deb` (daemon systemd autocontido de sincronização). A instalação e remoção de pacotes `.deb` são sempre manuais via `dpkg`:

```bash
make package
sudo dpkg -i dist/zarah_*.deb
sudo dpkg -r zarah
```

Para instalar o daemon servidor em um host dedicado, revise `/etc/zarah/server.env` (padrão seguro `ZARAH_LISTEN=127.0.0.1:7842` com token Bearer gerado automaticamente) e verifique o serviço:

```bash
sudo dpkg -i dist/zarah-server_*.deb
systemctl status zarah
```

## Início Rápido

```bash
make build-linux
make install
zarah plugin install antigravity
zarah bootstrap --project .
zarah state --project .
```

## Uso

### Resolver identidade do projeto e semear memória

Aliases de host SSH configurados em `~/.ssh/config` são normalizados automaticamente via `ssh -G` para que clones com aliases resolvam para o mesmo `repo_id` (defina `ZARAH_NO_SSH_CONFIG=1` para desabilitar).

```bash
zarah id --project .
zarah bootstrap --project . --dry-run --json
zarah bootstrap --project . --commits 10
```

### Adicionar, inspecionar e pesquisar memória

```bash
zarah append --type DECISION --tag sqlite "Use modernc.org/sqlite for static builds"
zarah append --type DECISION --expires 7d "Temporary migration flag"
zarah append --global --type DECISION --tag style "Prefer concise idiomatic Go"
zarah forget <event-id> --reason "Superseded"
zarah history <event-id> --json
zarah state --project .
zarah state --global
zarah search "sqlite" --type DECISION --tag sqlite --since 2026-01-01 --limit 10
zarah search "sqlite" --raw --limit 10
zarah reindex
```

### Handoffs entre agentes

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run auth tests"
zarah handoff show --json
zarah handoff clear
```

### Servidor MCP, hooks de ciclo de vida e plugins de agentes

```bash
zarah mcp --project .
zarah hook session-start --project . --format text < /dev/null
zarah hook session-end --project . --format json < /dev/null
zarah plugin list
zarah plugin install all
zarah plugin export --tool claude --out ./zarah-claude-bundle
zarah plugin uninstall cursor
```

### Spool offline e sincronização multi-máquina

```bash
zarah spool status --json
zarah sync --project . --json
zarah sync --global --json
zarah sync --project . --push-only
zarah sync --project . --pull-only
```

### Inicialização de estação, diagnósticos e administração de projetos

```bash
zarah init --server-url http://10.8.0.1:7842 --token-stdin
zarah doctor --project .
zarah projects list
zarah projects rm <repo-id> --yes
```

### Servidor de sincronização e console Web somente leitura opcional

```bash
export ZARAH_SERVER_TOKEN="replace-with-at-least-32-random-bytes"
zarah serve --listen 127.0.0.1:7842 --data-dir ~/.local/share/zarah-server
zarah serve --listen 10.8.0.1:7842 --web --commit-interval 30
zarah ui
zarah ui --project .
zarah ui --print
```

## Configuração

`~/.config/zarah/config.yaml` (ou `--config <path>` / `ZARAH_CONFIG`) é opcional. Chaves omitidas herdam os valores padrão internos, então basta declarar o que diferir do padrão. Use `zarah init` para gerar uma configuração minimalista de estação com permissão `0600` e verificação opcional do servidor.

Configuração mínima de estação cliente com sincronização habilitada:

```yaml
sync:
  enabled: true
  server_url: http://10.8.0.1:7842
  token: "<paste-ZARAH_SERVER_TOKEN>"
```

Referência completa (valores padrão exibidos; `server:` só é lido pelo `zarah serve`, e instalações via systemd usam `/etc/zarah/server.env`):

```yaml
# Diretório contendo projects/, index.db, spool/ e sync-state.yaml
data_dir: ~/.local/share/zarah

# Identificador estável da máquina gravado nos eventos (padrão: hostname sanitizado)
machine_id: workstation-01

# Tetos de tokens para state.md (estimativa de 4 bytes UTF-8 por token)
token_budget: 1500
global_token_budget: 500
include_global: true

# Configurações determinísticas de deduplicação e compactação TTL
dedup_threshold: 0.85
wip_ttl_days: 14
dead_end_ttl_days: 90

# Configurações opcionais do cliente de sincronização HTTP/REST
sync:
  enabled: false
  server_url: http://127.0.0.1:7842
  token: ""
  timeout_ms: 1500

# Configurações opcionais do servidor de sincronização HTTP/REST
server:
  listen: 127.0.0.1:7842
  token: ""
  auto_commit: true
  commit_interval_sec: 30
  web_enabled: false
```

Variáveis de ambiente suportadas:

```bash
export ZARAH_CONFIG=~/.config/zarah/config.yaml
export ZARAH_DATA_DIR=~/.local/share/zarah
export ZARAH_MACHINE_ID=workstation-01
export ZARAH_TOKEN_BUDGET=1500
export ZARAH_GLOBAL_TOKEN_BUDGET=500
export ZARAH_SYNC_ENABLED=true
export ZARAH_SERVER_URL=http://10.8.0.1:7842
export ZARAH_SYNC_TOKEN="replace-with-at-least-32-random-bytes"
export ZARAH_SERVER_TOKEN="replace-with-at-least-32-random-bytes"
export ZARAH_NO_SSH_CONFIG=1
```

## Estrutura do Projeto

```text
zarah/
├── cmd/zarah/           # Ponto de entrada da CLI (pacote main)
└── internal/            # Store, índice, MCP, hooks, plugins, bootstrap, handoff, spool, sync, server e web
target/                  # Binários compilados (target/debug/, target/release/, ignorado no git)
dist/                    # Pacotes Debian (ignorado no git)
.make/                   # Scripts de build, teste, instalação e empacotamento
.github/workflows/       # Workflow de CI no GitHub Actions (quality, race, coverage e .deb)
specs/                   # Especificações arquiteturais
docs/                    # Guias técnicos bilíngues
```

## Desenvolvimento

```bash
make build             # Build de debug em target/debug/zarah
make build-linux       # Build estático de release em target/release/zarah
make test              # Executar todos os testes
make quality           # Formatar, analisar com go vet e testar
make install           # Instalar binário de release em ~/.local/bin
make uninstall         # Remover binário de ~/.local/bin
make package           # Gerar pacotes .deb zarah e zarah-server em dist/
make install-system    # Instalar binário em /usr/local/bin (sudo apenas se necessário)
make uninstall-system  # Remover binário de /usr/local/bin (sudo apenas se necessário)
make deploy HOST=<ip>  # Compilar e instalar/atualizar o .deb zarah-server via SSH
```

O workflow de CI no GitHub Actions (`.github/workflows/ci.yml`) executa `make quality`, `go test -race ./...`, `./.make/check-coverage.sh` (cobertura ≥ 80% nos pacotes centrais) e a verificação dos pacotes `.deb`.

## Licença

Este projeto é licenciado sob a Licença MIT — veja [LICENSE](LICENSE) para mais detalhes.
