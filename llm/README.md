# spolia for LLM agents

This directory lets an AI assistant run spolia for you: preview a link, download it,
fetch what is new from the creators you follow.

It holds one skill, [`skills/spolia/`](skills/spolia/SKILL.md), in the
[Agent Skills](https://agentskills.io) format: a `SKILL.md` file with a short header,
which Claude, OpenAI Codex, Grok Build and most open-source coding agents read.

The assistant needs a shell on a machine where `spolia` is
[installed](../README.md#install). The skill tells it to use `--format json`
([json-output.md](../docs/json-output.md)) and to ask you first before a large
download, one into a folder that already holds files, `--no-resume`, `sync`, `follow`, `unfollow`,
`config init --force`, and any use of a password or cookies.

Apps that support local MCP servers can use `spolia mcp`, with or without the skill.
It never replaces or deletes a file, and changes the follow list only if your config allows it and after a
preview. See [mcp.md](../docs/mcp.md).

## Installing the skill

Run these in a copy of this repository, and start a new session afterwards.

| Assistant | Command |
|---|---|
| Claude Code | `mkdir -p ~/.claude/skills && cp -r llm/skills/spolia ~/.claude/skills/` |
| OpenAI Codex | `mkdir -p ~/.agents/skills && cp -r llm/skills/spolia ~/.agents/skills/` |
| Grok Build | `mkdir -p ~/.grok/skills && cp -r llm/skills/spolia ~/.grok/skills/` |
| OpenCode | nothing more if it is installed for Claude Code or Codex, since it reads both folders; else `mkdir -p ~/.config/opencode/skills && cp -r llm/skills/spolia ~/.config/opencode/skills/` |

Other agents that read `SKILL.md` folders take the same folder in their own place. For
one project only, use `.claude/skills` or `.agents/skills` inside it. The assistant
picks the skill up when you ask about its subject. To call it by name, type
`/spolia` in Claude Code and Grok Build, or `$spolia` in Codex.

**Claude desktop and claude.ai.** Zip the folder
(`cd llm/skills && zip -r spolia.zip spolia`) and upload it under Customize → Skills.
There it cannot run a program on your computer; it can only explain output that you
paste. In Claude desktop, the MCP server above does work.

## Local models

A model without an agent around it (Ollama, llama.cpp, vLLM, LM Studio) needs two things
from you:

1. A system prompt: the body of [`SKILL.md`](skills/spolia/SKILL.md), everything
   below the second `---`.
2. A tool to call: [`tools.json`](tools.json) defines one function, `run_spolia`, in
   OpenAI's function-calling format. Your program runs `spolia` with the arguments
   the model asks for, as a list and never through a shell, and sends back stdout,
   stderr and the exit code.

Before running a call, check the arguments yourself: refuse `--force`, `--no-resume`,
`--cookies` and `--password` unless you have confirmed them with the person, and
run a new link with `--dry-run` first. Small models follow the skill's "ask first"
rules less reliably than large ones. Use a model trained for tool calling.

A test (`TestLLMDocs`) fails when something named in this directory stops existing.
