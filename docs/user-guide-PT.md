# Guia de Uso

Este guia cobre os fluxos diários de memória, a configuração multi-máquina passo a passo e as rotinas de operação e manutenção do zarah.

## Fluxo Diário de Memória

### Escolhendo o Tipo de Evento Correto

Use `zarah append` (ou a ferramenta MCP `memory_append`) para registrar notas de engenharia concisas com um único fato (máximo de 1.024 bytes UTF-8 por entrada):

- **`DECISION`**: decisões duráveis de arquitetura, biblioteca, convenção ou ferramentas (despejadas por último; limite 25).
- **`WIP`**: trabalho ativo em progresso (expira após 14 dias; limite 10).
- **`NEXT`**: próximo passo concreto para a próxima sessão (limite 10).
- **`DEAD_END`**: abordagem que falhou e não deve ser tentada novamente (expira após 90 dias; limite 15).

```bash
zarah append --type DECISION --tag sqlite "Use modernc.org/sqlite for static CGO_ENABLED=0 builds"
zarah append --type WIP --tag auth "Refactoring session cookie verification to SHA-256 digest"
zarah append --type NEXT --tag auth "Add rate-limiting tests for POST /zarah/login"
zarah append --type DEAD_END --tag sqlite "Avoid CGO sqlite3 driver for cross-compiled releases"
```

### Substituindo Itens Ativos com `--supersedes`

Quando uma decisão ou tarefa mudar, inspecione os IDs UUIDv7 atuais e substitua o item antigo de forma determinística com `--supersedes`:

```bash
zarah state --project . --json
zarah append --type DECISION --tag http --supersedes 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f "Bind zarah-server to 127.0.0.1:7842 by default"
```

O item substituído sai imediatamente do `state.md` ativo, mas permanece preservado no log diário *append-only* em `log/YYYY-MM-DD.md`.

### Expirando e Retraindo Eventos

Associe uma expiração opcional por evento usando `--expires` (`YYYY-MM-DD`, `<N>d` entre `1` e `3650`, ou timestamp RFC3339 UTC):

```bash
zarah append --type DECISION --tag migration --expires 7d "Temporary compatibility shim"
zarah append --type NEXT --tag release --expires 2027-01-31 "Remove legacy v1 endpoint"
```

Para remover um item ativo imediatamente sem editar `state.md`, adicione um tombstone lógico `RETRACT` com `zarah forget`:

```bash
zarah forget 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f --reason "Superseded by new design"
```

O alvo sai imediatamente do `state.md`, o índice FTS5 é atualizado e o registro `RETRACT` permanece no log diário *append-only* e sincroniza entre máquinas quando `sync.enabled: true`.

### Preferências Entre Projetos com `--global`

Armazene preferências duráveis do desenvolvedor (idioma, estilo de código, invariantes de ambiente) no escopo reservado `_global` (teto de 500 tokens):

```bash
zarah append --global --type DECISION --tag style "Prefer concise idiomatic Go with wrapped errors"
zarah state --global
```

Mantenha fatos específicos de repositório dentro do escopo do projeto para que `_global` permaneça compacto em todos os repositórios.

### Pesquisando no Histórico com FTS5

O comando `zarah search` consulta o índice SQLite FTS5 derivado com ranking BM25 combinado a decaimento determinístico de recência e boost para itens ativos em `state.md`:

```bash
zarah search "sqlite"
zarah search "auth*" --type DECISION --limit 10
zarah search "sqlite" --tag sqlite --tag arch --since 2026-01-01 --until 2026-12-31
zarah search "sqlite" --raw --limit 10
zarah search "cookie" --all
zarah search "style" --global
```

Use `*` no final para busca por prefixo, `--tag` repetível (semântica AND), limites inclusivos `--since`/`--until` (`YYYY-MM-DD` ou RFC3339 UTC), `--raw` para restaurar a ordenação BM25 pura sem decaimento temporal, `--all` para pesquisar em todos os projetos locais, `--global` para restringir a `_global` e `--type` para filtrar por tipo de evento.

Para inspecionar a cadeia completa de substituição e retração contendo qualquer UUIDv7 de evento:

```bash
zarah history 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f
zarah history 0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f --json
```

Cada nó é ordenado do mais antigo ao mais novo e classificado como `active`, `superseded`, `retracted` ou `archived`.

### Fixando Repositórios Sem Remote Git

Repositórios com remote Git `origin` são identificados deterministicamente entre máquinas independentemente do caminho local. Aliases de host OpenSSH definidos em `~/.ssh/config` (por exemplo `git@github-work:org/repo.git`) são expandidos automaticamente via `ssh -G` para o hostname e porta canônicos, garantindo o mesmo `repo_id` entre estações (defina `ZARAH_NO_SSH_CONFIG=1` para desabilitar a consulta). Para repositórios apenas locais sem remote, fixe um identificador estável em `.zarah-id`:

```bash
zarah id --project . --pin
cat .zarah-id
```

Não coloque `_global` dentro de `.zarah-id`; esse identificador é reservado para preferências globais do desenvolvedor.

## Guia Passo a Passo de Configuração Multi-Máquina

### Compilar e Instalar o Pacote do Servidor

Em uma máquina de build com Go 1.24+ e `dpkg-deb`, compile o binário Linux estático e gere os dois pacotes `.deb`:

```bash
make build-linux
make package
```

Copie `dist/zarah-server_<version>_<arch>.deb` para o servidor e instale:

```bash
sudo dpkg -i dist/zarah-server_*.deb
sudo systemctl status zarah
```

O pacote cria o usuário de sistema `zarah`, prepara `/var/lib/zarah` (`0750`), instala a unit systemd endurecida em `/lib/systemd/system/zarah.service` e gera automaticamente um `ZARAH_SERVER_TOKEN` hexadecimal de 32 bytes em `/etc/zarah/server.env` (`0600`).

Para automatizar instalações e upgrades remotos via `.deb` por SSH (preservando `/etc/zarah/server.env` com `--force-confold`), use `make deploy`:

```bash
# Primeira instalação definindo o endereço de escuta e habilitando o console Web
make deploy HOST=<server-ip> LISTEN=<server-ip>:7842 WEB=1

# Upgrade de rotina preservando o server.env existente
make deploy HOST=<server-ip>
```

### Configurar `/etc/zarah/server.env`

Por padrão, o `zarah-server` escuta com segurança em `127.0.0.1:7842` com o console Web desabilitado. Inspecione a configuração gerada:

```bash
sudo cat /etc/zarah/server.env
```

Escolha como as estações de trabalho alcançarão o servidor:

- **Interface VPN** (WireGuard, Tailscale, OpenVPN, ZeroTier): defina `ZARAH_LISTEN=10.8.0.1:7842` (substitua pelo IP VPN do servidor).
- **Proxy reverso TLS** (Caddy, nginx, Traefik): mantenha `ZARAH_LISTEN=127.0.0.1:7842` e termine HTTPS na frente dele.

Aplique alterações reiniciando o serviço:

```bash
sudo systemctl restart zarah
curl -sf http://127.0.0.1:7842/v1/health
```

Se alterar `ZARAH_DATA_DIR`, atualize também `ReadWritePaths` em um drop-in do systemd (`sudo systemctl edit zarah.service`).

### Configurar as Estações de Trabalho

Em cada estação, instale o `zarah` (`make install` ou `sudo dpkg -i dist/zarah_*.deb`) e gere uma configuração minimalista `0600` com `zarah init`:

```bash
zarah init --server-url http://10.8.0.1:7842 --token-stdin
```

O comando `zarah init` grava apenas overrides não-padrão de forma atômica com modo `0600`, verifica `/v1/health` e `/v1/status` (pule com `--no-verify`), recusa sobrescrever arquivos existentes sem `--force` e nunca exibe o token. O `~/.config/zarah/config.yaml` gerado fica assim:

```yaml
sync:
  enabled: true
  server_url: http://10.8.0.1:7842
  token: "<paste-ZARAH_SERVER_TOKEN>"
```

Todas as demais opções (`data_dir`, `machine_id`, `include_global`, `sync.timeout_ms`, tetos de tokens e TTLs) herdam valores padrão internos e só precisam ser adicionadas caso queira sobrescrevê-las.

Se criar ou editar o arquivo manualmente, proteja-o porque ele armazena seu token Bearer:

```bash
chmod 600 ~/.config/zarah/config.yaml
```

### Executar Bootstrap e Sincronização

Semeie um repositório existente localmente e depois sincronize tanto o projeto quanto a memória global:

```bash
zarah bootstrap --project .
zarah sync --project . --json
zarah sync --global --json
```

Com `sync.enabled: true` configurado, `zarah append`, `memory_append`, `zarah bootstrap` e hooks `session-end` enfileiram novos eventos automaticamente no spool offline.

### Habilitar o Console Web Opcional

Para habilitar o console Web somente leitura embutido em `/zarah/`, defina `ZARAH_EXTRA_ARGS` em `/etc/zarah/server.env`. Por padrão, os horários são exibidos no fuso horário local do servidor (`time.Local`); para sobrescrever, use `--timezone <IANA>`, `ZARAH_TIMEZONE` ou `server.timezone` em `config.yaml`:

```env
ZARAH_EXTRA_ARGS="--web"
ZARAH_TIMEZONE=America/Sao_Paulo
```

Reinicie o daemon e autentique usando o valor de `ZARAH_SERVER_TOKEN`:

```bash
sudo systemctl restart zarah
```

Abra `http://127.0.0.1:7842/zarah/` (ou a URL HTTPS do seu proxy reverso). Sob TLS ou `X-Forwarded-Proto: https`, os cookies de sessão incluem automaticamente o atributo `Secure`.

Você também pode abrir o console diretamente de qualquer estação configurada com `zarah ui`:

```bash
zarah ui
zarah ui --project .
zarah ui --print
```

## Operações e Manutenção

### Executando Diagnósticos com `zarah doctor`

Execute uma verificação somente leitura sobre permissões da configuração, `repo_id` resolvido, integridade do índice SQLite FTS5, fila spool, plugins instalados e conectividade/autenticação do servidor remoto:

```bash
zarah doctor --project .
zarah doctor --no-remote
zarah doctor --json
```

### Listando e Removendo Projetos Locais

Liste projetos locais armazenados com revisões, uso de tokens e data da última atualização:

```bash
zarah projects list
zarah projects list --json
```

Remova com segurança o diretório de um projeto antigo ou de teste (exige `--yes`, bloqueia a remoção de `_global` e reindexa o FTS5 automaticamente):

```bash
zarah projects rm <repo-id> --yes
```

### Backup de `/var/lib/zarah`

A fonte autoritativa no servidor é um repositório Git padrão rastreando apenas `projects/`. Crie um backup portátil usando `git bundle` ou um arquivo compactado:

```bash
sudo -u zarah git -C /var/lib/zarah bundle create /tmp/zarah-backup.bundle --all
sudo mv /tmp/zarah-backup.bundle /backup/zarah-$(date +%F).bundle
```

Você também pode espelhar `/var/lib/zarah` com `git clone --bare` para armazenamento externo. O SQLite (`index.db`) é estritamente derivado e pode ser reconstruído a qualquer momento com `zarah reindex --full`.

### Diagnóstico de Entradas Corrompidas e Rejeitadas no Spool

Verifique a saúde da fila offline a qualquer momento:

```bash
zarah spool status --json
```

Quando `corrupt` ou `rejected` for diferente de zero, inspecione os arquivos em quarentena em `~/.local/share/zarah/spool/`:

```bash
ls -la ~/.local/share/zarah/spool/corrupt/
ls -la ~/.local/share/zarah/spool/rejected/
cat ~/.local/share/zarah/spool/rejected/<event-id>.reason.txt
```

Corrija a causa raiz (por exemplo incompatibilidade de esquema ou payload acima do limite), grave novamente um evento válido se necessário e remova os arquivos resolvidos de `corrupt/` ou `rejected/`.

### Rotação de `ZARAH_SERVER_TOKEN`

Gere um novo token aleatório com pelo menos 32 bytes:

```bash
openssl rand -hex 32
```

Atualize `ZARAH_SERVER_TOKEN` em `/etc/zarah/server.env` (preservando o modo `0600`), reinicie o servidor e atualize `sync.token` em `~/.config/zarah/config.yaml` em cada estação:

```bash
sudo chmod 600 /etc/zarah/server.env
sudo systemctl restart zarah
```

Durante a rotação, estações cujo token ainda não foi atualizado recebem `401 Unauthorized` e preservam com segurança os eventos pendentes no spool local até serem atualizadas.

### Atualizações Monotônicas via `.deb`

Sem tags Git, `make package` gera versões Debian monotonicamente crescentes (`0.1.0+git.<commit-count>.<short-hash>`). Atualize no local sem perder a configuração:

```bash
sudo dpkg -i dist/zarah-server_<new-version>_<arch>.deb
sudo systemctl status zarah
```

Como `/etc/zarah/server.env` é registrado como conffile Debian, o `dpkg` preserva seu token e endereço de escuta existentes entre atualizações.

### Restauração de Backups `.zarah.bak` de Plugins

Antes de modificar um arquivo de configuração do usuário (`~/.claude.json`, `~/.claude/settings.json`, `~/.codex/config.toml`, `~/.cursor/mcp.json`, `~/.cursor/hooks.json`), `zarah plugin install` cria um backup único `<file>.zarah.bak` com modo `0600`. Para reverter um arquivo completamente:

```bash
cp ~/.claude/settings.json.zarah.bak ~/.claude/settings.json
```

Como alternativa, execute `zarah plugin uninstall <tool>` para remover apenas as entradas gerenciadas pelo zarah preservando suas demais configurações.
