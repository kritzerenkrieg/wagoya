package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxCustomPrompt caps the mds/ text added to the agent's prompt (R9).
const maxCustomPrompt = 32000

// Customs is the owner's per-install folder for the agent (R9): mcps/ holds
// MCP server files, scripts/ executables, mds/ instructions. Its contents
// are never in git. It is read again for every task.
type Customs struct {
	Dir string
}

// Loaded is what one read of the folder gives the agent.
type Loaded struct {
	MCP      string   // merged {"mcpServers": {...}} JSON, "" if none
	Prompt   string   // the mds/ files, for the system prompt
	Scripts  []string // executable names in scripts/
	Warnings []string // files skipped, with why
}

// Load reads the folder for the owner's turns. A missing folder is not an error.
func (c Customs) Load() Loaded { return c.LoadFor(false) }

// LoadFor reads the folder for one role (O5): a guest's turn gets the MCP
// servers in mcps-guest/ instead of mcps/, and no scripts.
func (c Customs) LoadFor(guest bool) Loaded {
	var l Loaded
	if c.Dir == "" {
		return l
	}
	dir, err := filepath.Abs(c.Dir)
	if err != nil {
		l.Warnings = append(l.Warnings, err.Error())
		return l
	}
	servers := map[string]json.RawMessage{}
	mcps := "mcps"
	if guest {
		mcps = "mcps-guest"
	}
	for _, f := range files(filepath.Join(dir, mcps), ".json") {
		raw, err := os.ReadFile(f)
		if err != nil {
			l.Warnings = append(l.Warnings, fmt.Sprintf("%s: %v", filepath.Base(f), err))
			continue
		}
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.MCPServers) == 0 {
			l.Warnings = append(l.Warnings, fmt.Sprintf("%s: not an {\"mcpServers\": {...}} file", filepath.Base(f)))
			continue
		}
		for name, s := range doc.MCPServers {
			if name == "wagoya" { // O2: wagoya's own server
				l.Warnings = append(l.Warnings, fmt.Sprintf("%s: the name \"wagoya\" is reserved; skipped", filepath.Base(f)))
				continue
			}
			if _, dup := servers[name]; dup {
				l.Warnings = append(l.Warnings, fmt.Sprintf("%s: server %q is already defined; skipped", filepath.Base(f), name))
				continue
			}
			servers[name] = s
		}
	}
	if len(servers) > 0 {
		b, _ := json.Marshal(map[string]any{"mcpServers": servers})
		l.MCP = string(b)
	}

	scripts := filepath.Join(dir, "scripts")
	for _, f := range files(scripts, "") {
		if guest {
			break
		}
		if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			l.Scripts = append(l.Scripts, filepath.Base(f))
		}
	}

	var b strings.Builder
	for _, f := range files(filepath.Join(dir, "mds"), ".md") {
		raw, err := os.ReadFile(f)
		if err != nil {
			l.Warnings = append(l.Warnings, fmt.Sprintf("%s: %v", filepath.Base(f), err))
			continue
		}
		fmt.Fprintf(&b, "\n\n## %s\n\n%s", filepath.Base(f), strings.TrimSpace(string(raw)))
	}
	if len(l.Scripts) > 0 {
		fmt.Fprintf(&b, "\n\n## Scripts\n\nThe owner's scripts in %s (also on PATH): %s.", scripts, strings.Join(l.Scripts, ", "))
	}
	if b.Len() > 0 {
		p := "# The owner's customizations\n\nStanding instructions and tools the owner set up for you on this machine. Follow them like the owner's own words." + b.String()
		if r := []rune(p); len(r) > maxCustomPrompt {
			p = string(r[:maxCustomPrompt]) + "\n[cut: the mds/ files are longer than the limit]"
			l.Warnings = append(l.Warnings, fmt.Sprintf("mds/: cut to %d characters", maxCustomPrompt))
		}
		l.Prompt = p
	}
	return l
}

// files lists dir's entries ending in ext (any if ""), sorted, skipping
// hidden files such as .gitkeep.
func files(dir, ext string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, ".") || (ext != "" && !strings.HasSuffix(n, ext)) {
			continue
		}
		out = append(out, filepath.Join(dir, n))
	}
	sort.Strings(out)
	return out
}
