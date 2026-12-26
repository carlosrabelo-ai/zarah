# Guia de MCP, Hooks e Plugins

Este guia cobre a instalação automatizada de plugins, snippets manuais de configuração para os agentes suportados, handoffs entre agentes e solução de problemas.

## Instalação Automatizada de Plugins

O comando `zarah plugin` instala pacotes isolados ou mescla entradas gerenciadas de forma não destrutiva (criando backups antes de editar e preservando configurações existentes do usuário):

```bash
# Inspecionar ferramentas detectadas e status de instalação
zarah plugin list

# Instalar para uma ferramenta específica ou todas detectadas
zarah plugin install antigravity
zarah plugin install claude
zarah plugin install gemini
zarah plugin install codex
zarah plugin install cursor
zarah plugin install commandcode
zarah plugin install all

# Visualizar mudanças sem gravar no disco
zarah plugin install claude --dry-run

# Exportar pacote standalone compartilhável
zarah plugin export --tool antigravity --out ./zarah-antigravity-plugin
zarah plugin export --tool claude --out ./zarah-claude-plugin
zarah plugin export --tool commandcode --out ./zarah-commandcode-plugin

# Remover apenas entradas gerenciadas pelo zarah
zarah plugin uninstall cursor
```

Os escopos suportados são `--scope user` (padrão) e `--scope workspace` quando aplicável.

Em um terminal interativo sem `--bin`, `zarah plugin install` lista os executáveis `zarah` detectados (`PATH`, `/usr/local/bin/zarah`, `~/.local/bin/zarah`, `/usr/bin/zarah` e o binário em execução) além de `"zarah"` (resolvido via `PATH`) e pede para confirmar ou informar um caminho customizado. Passe `--bin <path|zarah>`, `--yes` ou `--json` para pular o prompt em scripts e CI.

## Referência de Configuração Manual

### Antigravity

Estrutura isolada do plugin em `~/.gemini/config/plugins/zarah/` (ou `<project>/.agents/plugins/zarah/`).

`mcp_config.json`:

```json
{
  "mcpServers": {
    "zarah": {
      "command": "/usr/bin/zarah",
      "args": ["mcp"]
    }
  }
}
```

`hooks.json`:

```json
{
  "zarah-memory": {
    "SessionStart": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-start --format antigravity",
        "timeout": 5
      }
    ],
    "Stop": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-end --format antigravity",
        "timeout": 5
      }
    ]
  }
}
```

### Claude Code

Mescle `mcpServers.zarah` em `~/.claude.json` (ou `<project>/.mcp.json`):

```json
{
  "mcpServers": {
    "zarah": {
      "command": "/usr/bin/zarah",
      "args": ["mcp"]
    }
  }
}
```

Mescle os hooks em `~/.claude/settings.json` (ou `<project>/.claude/settings.json`) usando `"Stop"` (não `"SessionEnd"`) com `"timeout": 5`:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-start --format claude",
            "timeout": 5
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-end --format claude",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
```

### OpenAI Codex CLI

Adicione blocos gerenciados em `~/.codex/config.toml` (ou `<project>/.codex/config.toml`):

```toml
# BEGIN ZARAH MANAGED
[mcp_servers.zarah]
command = "/usr/bin/zarah"
args = ["mcp"]
# END ZARAH MANAGED
```

E em `~/.codex/AGENTS.md` (ou `<project>/AGENTS.md`):

```markdown
<!-- BEGIN ZARAH MANAGED -->
# zarah Persistent Memory

Use `memory_get_state`, `memory_search`, `memory_append`, `memory_forget`, and `memory_handoff`.
Never store raw transcripts, prompt histories, tool outputs, or secrets.
<!-- END ZARAH MANAGED -->
```

### Gemini CLI

Estrutura da extensão em `~/.gemini/extensions/zarah/` (ou `<project>/.gemini/extensions/zarah/`) com `gemini-extension.json`, `GEMINI.md` e `hooks/hooks.json`:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-start --format claude",
        "timeout": 5
      }
    ],
    "SessionEnd": [
      {
        "type": "command",
        "command": "/usr/bin/zarah hook session-end --format claude",
        "timeout": 5
      }
    ]
  }
}
```

### Cursor

Mescle `mcpServers.zarah` em `~/.cursor/mcp.json` (ou `<project>/.cursor/mcp.json`), mantenha o arquivo de regra `rules/zarah-memory.mdc` com `alwaysApply: true` e mescle os hooks em `~/.cursor/hooks.json` (ou `<project>/.cursor/hooks.json`):

```json
{
  "version": 1,
  "hooks": {
    "sessionStart": [
      {
        "command": "/usr/bin/zarah hook session-start --format text",
        "timeout": 5
      }
    ],
    "stop": [
      {
        "command": "/usr/bin/zarah hook session-end --format text",
        "timeout": 5
      }
    ]
  }
}
```

### Command Code

No escopo de usuário é instalado um bundle Agent Plugins 1.0.0 em `~/.commandcode/plugins/zarah/` (`plugin.json`, `mcp.json` e `skills/zarah-memory/SKILL.md`), ou instale um bundle exportado via `cmd plugins add ./zarah-commandcode-plugin`:

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "zarah",
  "version": "0.1.0-dev",
  "description": "Persistent file-first Markdown memory with zero-LLM compaction, FTS5 search, and cross-project _global profiles."
}
```

O `mcp.json` incluído segue o esquema MCP Agent Plugins 1.0.0 (`command` usa `"zarah"` resolvido via `PATH` porque o Agent Plugins 1.0.0 proíbe caminhos absolutos, e `cwd` é omitido intencionalmente porque manifestos portáteis de plugin restringem `cwd` a `${PLUGIN_ROOT}`/`${PLUGIN_DATA}`):

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
  "mcpServers": {
    "zarah": {
      "type": "stdio",
      "command": "zarah",
      "args": ["mcp"]
    }
  }
}
```

Mescle os hooks em `~/.commandcode/settings.json` (ou `<project>/.commandcode/settings.json`) usando `SessionStart` e `Stop` com `"timeout": 5` e `--format claude`. Os hooks e todos os demais plugins (além do `<project>/.mcp.json` de workspace no Command Code) usam o executável selecionado via `--bin`, pelo prompt interativo ou por detecção automática. No escopo de workspace, `mcpServers.zarah` é mesclado em `<project>/.mcp.json` e a skill é gravada em `<project>/.commandcode/skills/zarah-memory/SKILL.md`.

## Ferramentas MCP

O `zarah mcp` expõe cinco ferramentas via JSON-RPC 2.0 delimitado por nova linha em `stdio`:

- `memory_get_state`: retorna o `state.md` compactado (e o perfil `_global` quando `include_global` for verdadeiro).
- `memory_append`: grava um evento tipado (`DECISION`, `WIP`, `NEXT`, `DEAD_END`) com deduplicação e compactação determinísticas. Parâmetros opcionais: `tags` (até 8 tags em minúsculas), `supersedes` (UUIDv7), `expires_at` (`YYYY-MM-DD`, `<N>d` entre `1` e `3650`, ou timestamp RFC3339 UTC), `project_path`, `repo_id` e `global: true` para gravar em `_global`.
- `memory_forget`: retrai logicamente um evento ativo via registro `RETRACT` *append-only*. Exige `event_id` (UUIDv7); parâmetros opcionais: `reason` (até 1.024 bytes), `project_path`, `repo_id` e `global: true`.
- `memory_search`: consulta o SQLite FTS5 com ranking BM25 combinado a decaimento determinístico de recência e boost para itens ativos por padrão. Parâmetros opcionais: `project_path`, `repo_id`, `all_projects`, `types`, `tags` (correspondência exata AND em minúsculas), `since` e `until` (limites inclusivos `YYYY-MM-DD` ou RFC3339 UTC), `raw` (`true` desabilita o decaimento e retorna a ordenação BM25 pura) e `limit` (`1`–`50`, padrão `10`).
- `memory_handoff`: grava, lê ou limpa o snapshot único `handoff.md` (`action`: `"write"`, `"read"`, `"clear"`).

Exemplos de argumentos para as ferramentas:

```json
{
  "memory_append": {
    "type": "DECISION",
    "content": "Temporary compatibility shim during migration",
    "tags": ["migration"],
    "expires_at": "7d"
  },
  "memory_forget": {
    "event_id": "0194b8c2-7f1a-7000-8000-1a2b3c4d5e6f",
    "reason": "Superseded by new design",
    "global": false
  },
  "memory_search": {
    "query": "sqlite",
    "tags": ["sqlite", "arch"],
    "since": "2026-01-01",
    "until": "2026-12-31",
    "raw": false,
    "limit": 10
  }
}
```

## Fluxo de Handoff Entre Agentes

Ao alternar de um agente de programação para outro no meio de uma tarefa:

1. No agente de origem (ou via CLI), capture um snapshot limitado:

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run TestCookieExpiry"
```

2. Ou confie nos hooks `session-end`, que atualizam `handoff.md` automaticamente sempre que existirem itens ativos `WIP`/`NEXT` ou caminhos Git modificados (registrando apenas caminhos, nunca diffs ou conteúdos de arquivos).
3. Quando o próximo agente executar `session-start`, o zarah injeta o bloco `<!-- zarah:handoff ... -->` uma única vez e o marca atomicamente como `consumed: true`; com o sync habilitado, esse estado consumido é enviado ao servidor, evitando loops de handoffs antigos.
4. Inspecione ou descarte manualmente a qualquer momento (`clear` também sobrescreve o slot remoto com um tombstone consumido quando o sync está habilitado):

```bash
zarah handoff show --json
zarah handoff clear
```

## Solução de Problemas

### Pureza do stdout no MCP

O `zarah mcp` reserva o `stdout` estritamente para frames JSON-RPC 2.0 delimitados por nova linha. Diagnósticos e avisos são sempre enviados para `stderr`. Nunca encapsule `zarah mcp` em um script shell que imprima banners ou logs no `stdout`.

### Resolução de Workspace no MCP

Quando uma chamada de ferramenta omite `project_path` e `repo_id` (e `global` / `all_projects` são falsos), o `zarah mcp` resolve o repositório alvo em ordem estrita:

1. Argumentos explícitos `project_path` ou `repo_id` (um `project_path` explícito apontando para um diretório de plugin do zarah é recusado).
2. Padrões de inicialização do servidor (`zarah mcp --repo-id <id>` ou `zarah mcp --project <dir>`).
3. MCP Client Roots (`roots/list` quando o cliente anuncia `capabilities.roots`, atualizado em `notifications/roots/list_changed`, ou `initialize.params` `workspaceFolders`/`rootUri`/`rootPath`). Múltiplos roots apontando para repositórios distintos retornam erro explícito `isError: true` de ambiguidade.
4. Variáveis de ambiente de workspace (`ZARAH_PROJECT_DIR`, `CLAUDE_PROJECT_DIR`, `COMMANDCODE_WORKSPACE`, `COMMANDCODE_PROJECT_DIR`, `WORKSPACE_FOLDER`, `CURSOR_WORKSPACE_DIR`, `GEMINI_WORKSPACE_DIR`, `ANTIGRAVITY_WORKSPACE`, `INIT_CWD`).
5. CWD validado do processo (recusado se for diretório de instalação de plugin do zarah, estiver dentro de `data_dir`, for `$HOME`, `/`, diretório temporário do sistema, ou não tiver âncora `.git`/`.zarah-id`).
6. Fallback para `PWD` herdado (validado com as mesmas verificações de âncora e segurança do CWD, para hosts que executam `chdir` para `${PLUGIN_ROOT}`).

Se nenhuma dessas etapas identificar um repositório único, a ferramenta retorna `isError: true` pedindo explicitamente `project_path` ou `repo_id`, em vez de gravar silenciosamente no diretório do plugin.

### Retenção do spool offline

Quando `sync.enabled: true` e o servidor está inacessível, expira por timeout, retorna `5xx` ou `401 Unauthorized`, o zarah retém cada arquivo `<uuidv7>.json` pendente em `<data-dir>/spool/`. Execute `zarah spool status --json` para inspecionar as contagens de `pending`, `corrupt` e `rejected`, e execute `zarah sync` quando a conectividade voltar. Arquivos JSON corrompidos são movidos para quarentena em `spool/corrupt/` em vez de travar a fila.

### Reconstruindo o índice SQLite FTS5

O `index.db` é estritamente derivado dos arquivos Markdown no disco. Se as buscas parecerem desatualizadas ou o `index.db` estiver corrompido, reconstrua-o com segurança a qualquer momento:

```bash
zarah reindex --full
```

### Saída protojson estrita para Antigravity

Configure sempre os hooks do Antigravity com `--format antigravity` para que `session-start` e `session-end` emitam JSON estrito compatível com o esquema de resposta de hooks do Antigravity. Ao testar `zarah hook session-start` manualmente em um terminal, redirecione entrada vazia (`< /dev/null` ou `echo '{}' | ...`) para que stdin alcance EOF imediatamente.
