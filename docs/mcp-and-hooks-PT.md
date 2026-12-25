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

Use `memory_get_state`, `memory_search`, `memory_append`, and `memory_handoff`.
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

Mescle os hooks em `~/.commandcode/settings.json` (ou `<project>/.commandcode/settings.json`) usando `SessionStart` e `Stop` com `"timeout": 5` e `--format claude`. No escopo de workspace, `mcpServers.zarah` é mesclado em `<project>/.mcp.json` e a skill é gravada em `<project>/.commandcode/skills/zarah-memory/SKILL.md`.

## Ferramentas MCP

O `zarah mcp` expõe quatro ferramentas via JSON-RPC 2.0 delimitado por nova linha em `stdio`:

- `memory_get_state`: retorna o `state.md` compactado (e o perfil `_global` quando `include_global` for verdadeiro).
- `memory_append`: grava um evento tipado (`DECISION`, `WIP`, `NEXT`, `DEAD_END`) com deduplicação e compactação determinísticas. Passe `global: true` para gravar em `_global`.
- `memory_search`: consulta o SQLite FTS5 com ranking BM25 e filtros opcionais `repo_id`, `all_projects`, `types` e `limit`.
- `memory_handoff`: grava, lê ou limpa o snapshot único `handoff.md` (`action`: `"write"`, `"read"`, `"clear"`).

## Fluxo de Handoff Entre Agentes

Ao alternar de um agente de programação para outro no meio de uma tarefa:

1. No agente de origem (ou via CLI), capture um snapshot limitado:

```bash
zarah handoff write --agent claude-code --summary "Refactoring auth cookies" --next "Run TestCookieExpiry"
```

2. Ou confie nos hooks `session-end`, que atualizam `handoff.md` automaticamente sempre que existirem itens ativos `WIP`/`NEXT` ou caminhos Git modificados (registrando apenas caminhos, nunca diffs ou conteúdos de arquivos).
3. Quando o próximo agente executar `session-start`, o zarah injeta o bloco `<!-- zarah:handoff ... -->` uma única vez e o marca atomicamente como `consumed: true`, evitando loops de handoffs antigos.
4. Inspecione ou descarte manualmente a qualquer momento:

```bash
zarah handoff show --json
zarah handoff clear
```

## Solução de Problemas

### Pureza do stdout no MCP

O `zarah mcp` reserva o `stdout` estritamente para frames JSON-RPC 2.0 delimitados por nova linha. Diagnósticos e avisos são sempre enviados para `stderr`. Nunca encapsule `zarah mcp` em um script shell que imprima banners ou logs no `stdout`.

### Retenção do spool offline

Quando `sync.enabled: true` e o servidor está inacessível, expira por timeout, retorna `5xx` ou `401 Unauthorized`, o zarah retém cada arquivo `<uuidv7>.json` pendente em `<data-dir>/spool/`. Execute `zarah spool status --json` para inspecionar as contagens de `pending`, `corrupt` e `rejected`, e execute `zarah sync` quando a conectividade voltar. Arquivos JSON corrompidos são movidos para quarentena em `spool/corrupt/` em vez de travar a fila.

### Reconstruindo o índice SQLite FTS5

O `index.db` é estritamente derivado dos arquivos Markdown no disco. Se as buscas parecerem desatualizadas ou o `index.db` estiver corrompido, reconstrua-o com segurança a qualquer momento:

```bash
zarah reindex --full
```

### Saída protojson estrita para Antigravity

Configure sempre os hooks do Antigravity com `--format antigravity` para que `session-start` e `session-end` emitam JSON estrito compatível com o esquema de resposta de hooks do Antigravity. Ao testar `zarah hook session-start` manualmente em um terminal, redirecione entrada vazia (`< /dev/null` ou `echo '{}' | ...`) para que stdin alcance EOF imediatamente.
