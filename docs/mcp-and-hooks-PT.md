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
zarah plugin install all

# Visualizar mudanças sem gravar no disco
zarah plugin install claude --dry-run

# Exportar pacote standalone compartilhável
zarah plugin export antigravity --out ./zarah-antigravity-plugin
zarah plugin export claude --out ./zarah-claude-plugin

# Remover apenas entradas gerenciadas pelo zarah
zarah plugin uninstall cursor
```

Os escopos suportados são `--scope user` (padrão) e `--scope project` quando aplicável.

## Referência de Configuração Manual

### Antigravity

Estrutura isolada do plugin em `~/.gemini/config/plugins/zarah/` (ou `<repo>/.agents/`):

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

Comandos de hook usando saída protojson estrita:

```bash
zarah hook session-start --format antigravity
zarah hook session-end --format antigravity
```

### Claude Code

Mescle em `~/.claude/settings.json` (ou `.claude/settings.json`):

```json
{
  "mcpServers": {
    "zarah": {
      "command": "/usr/bin/zarah",
      "args": ["mcp"]
    }
  },
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-start --format claude"
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/zarah hook session-end --format claude"
          }
        ]
      }
    ]
  }
}
```

### OpenAI Codex CLI

Adicione um bloco gerenciado em `~/.codex/config.toml`:

```toml
[mcp_servers.zarah]
command = "/usr/bin/zarah"
args = ["mcp"]
```

### Gemini CLI

Estrutura da extensão em `~/.gemini/extensions/zarah/` com `gemini-extension.json`, `GEMINI.md` e `mcpServers.zarah` apontando para `["mcp"]`.

### Cursor

Mescle `mcpServers.zarah` em `~/.cursor/mcp.json` (ou `.cursor/mcp.json`) e mantenha o arquivo de regra `.cursor/rules/zarah-memory.mdc` com `alwaysApply: true`.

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
