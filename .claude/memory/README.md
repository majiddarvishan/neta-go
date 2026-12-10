# Knowledge-graph memory (MCP Memory Server)

`knowledge-graph.jsonl` is the project's knowledge graph (entities, observations, relations),
stored by the official MCP Memory Server `@modelcontextprotocol/server-memory` (v2.2.3).
It is version-controlled so the knowledge travels with the repo.

## Setup (once per machine)

```bash
mkdir -p ~/.local/share/mcp-memory-server && cd ~/.local/share/mcp-memory-server
npm install --no-audit --no-fund @modelcontextprotocol/server-memory@2.2.3
# If npm is configured with an unreachable proxy, add: --proxy=null --https-proxy=null
```

The repo-root `.mcp.json` registers the server as `memory`. It expects the install path above and
the repo at `~/workspace/mine/neta-go`; edit `.mcp.json` if your paths differ. Claude Code asks you
to approve project MCP servers the first time; approve `memory`.

## Tools

`read_graph`, `search_nodes`, `open_nodes` (read); `create_entities`, `create_relations`,
`add_observations`, `delete_entities`, `delete_observations`, `delete_relations` (write).

## Conventions

- Entity names: `neta-go`, `Pinex`, `wire-protocol`, `runtime-model`, `Phase Q`,
  `governance-rules`, `open-owner-decisions`, `dev-commands`, `.codex`, `.claude`, `project-owner`.
- Observations are short, dated facts when time-sensitive ("As of YYYY-MM-DD …").
- `.codex/` stays authoritative; update the graph when TASKS/HANDOFF status changes.
- Never store secrets or credentials here.
