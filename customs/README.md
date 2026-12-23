# customs

The owner's per-install customizations for Claude Code: the owner's agent tasks (R9) and, on the `claudecode` provider, every reply turn (O1). Only this layout is in git; what you put inside stays on the machine.

The agent reads the folder again before every task, so changes apply on the next one.

- `mcps/`: MCP servers for the owner's turns, one or more per JSON file, in Claude Code's format: `{"mcpServers": {"name": {"command": "...", "args": [...]}}}`. Files are merged; a server name defined twice is skipped.
- `mcps-guest/`: MCP servers for everyone else's turns (O5), same format. They run as the guest user, so the guest can read whatever they hold: put only servers here that are safe for anyone, such as image generation.
- `scripts/`: executables the owner's turns can run. Their names are listed in its prompt, and the launcher puts the folder on its PATH.
- `mds/`: Markdown instructions, added to the agent's system prompt in file-name order (up to 32,000 characters in all).
- `schedule.json`: daily tasks for the owner's agent (AA1), read again every 30 seconds. A list of `{"name": "...", "at": "21:00", "to": "...", "task": "..."}`: `at` is in the bot's time zone (`!time`), `to` is the whitelisted number or LID the task belongs to (optional with one whitelisted number), `task` is what the agent is told. The answer goes to that owner's DM. A new entry first runs at its next time, a missed run still starts up to 12 hours late, and each entry runs at most once per day. `!agent` lists them. The file must be readable by the user the bot runs as.

Files starting with `.` are ignored. The name `wagoya` is reserved for wagoya's own MCP server.

The MCP config is passed on the agent's command line, so other users on the machine can see it in the process list: keep secrets in each server's own files, not in its `env`.
