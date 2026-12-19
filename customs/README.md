# customs

The owner's per-install customizations for the agent (R9). Only this layout is in git; what you put inside stays on the machine.

The agent reads the folder again before every task, so changes apply on the next one.

- `mcps/`: MCP servers, one or more per JSON file, in Claude Code's format: `{"mcpServers": {"name": {"command": "...", "args": [...]}}}`. Files are merged; a server name defined twice is skipped.
- `scripts/`: executables the agent can run. Their names are listed in its prompt, and the launcher puts the folder on its PATH.
- `mds/`: Markdown instructions, added to the agent's system prompt in file-name order (up to 32,000 characters in all).

Files starting with `.` are ignored. The bot itself (chat replies) does not read this folder.

The MCP config is passed on the agent's command line, so other users on the machine can see it in the process list: keep secrets in each server's own files, not in its `env`.
