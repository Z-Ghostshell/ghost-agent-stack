// ghostctl is a CLI for the Ghost agent server (GIS).
//
// Agent create accepts optional team_id in JSON for knowledge access:
//
//	ghostctl agent create '{"id":"a1","name":"Agent","archetype":"default","team_id":"team-1"}'
//
// Knowledge grant/revoke support agent or team:
//
//	ghostctl knowledge grant <knowledge-id> read --agent <agent-id>
//	ghostctl knowledge grant <knowledge-id> write --team <team-id>
//	ghostctl knowledge revoke <knowledge-id> --agent <agent-id>
//	ghostctl knowledge revoke <knowledge-id> --team <team-id> --perm read
//
// Access list (PUT) entries may use agent_id or team_id:
//
//	ghostctl knowledge access <id> '[{"knowledge_id":"...","team_id":"t1","permission":"write"}]'
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ghostctlHTTPClient replaces http.DefaultClient (no timeouts). Slow peers and misconfigured
// HTTP proxies would otherwise hang forever.
var ghostctlHTTPClient = func() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.ExpectContinueTimeout = 1 * time.Second
	return &http.Client{
		Transport: tr,
		Timeout:   60 * time.Second,
	}
}()

func main() {
	host := flag.String("host", defaultHost(), "ghost server address")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		printUsage()
		os.Exit(1)
	}

	var err error
	switch args[0] {
	case "agent":
		err = runAgent(*host, args[1:])
	case "knowledge", "know":
		err = runKnowledge(*host, args[1:])
	case "task":
		err = runTask(*host, args[1:])
	case "memory", "mem":
		err = runMemory(*host, args[1:])
	case "skill", "sk":
		err = runSkill(*host, args[1:])
	case "tool":
		err = runTool(*host, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", args[0])
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl [--host URL] <command> [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "environment:")
	fmt.Fprintln(os.Stderr, "  LOCAL_GHOST_SERVER_URL   API base URL (fallbacks: LOCAL_GIS_API_URL, GHOST_HOST; default http://127.0.0.1:2368)")
	fmt.Fprintln(os.Stderr, "  LOCAL_GHOST_SERVER_ADMIN_KEY   X-Admin-Key for protected /api/* (fallbacks: GIS_ADMIN_API_KEY, VITE_GIS_ADMIN_KEY)")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  agent list              List all agents")
	fmt.Fprintln(os.Stderr, "  agent create <json>     Create a new dynamic agent (JSON may include \"team_id\" for knowledge access)")
	fmt.Fprintln(os.Stderr, "  agent get <id>          Get agent status")
	fmt.Fprintln(os.Stderr, "  agent start <id>        Start or resume a stopped agent")
	fmt.Fprintln(os.Stderr, "  agent stop <id>         Stop an agent (preserves data)")
	fmt.Fprintln(os.Stderr, "  agent idle <id>         Set agent to idle (warm standby)")
	fmt.Fprintln(os.Stderr, "  agent clean <id>        Wipe agent data (memory, skills)")
	fmt.Fprintln(os.Stderr, "  agent delete <id>       Permanently delete a dynamic agent")
	fmt.Fprintln(os.Stderr, "  agent brief <id>        Show agent's full briefing")
	fmt.Fprintln(os.Stderr, "  agent chat <id>         Interactive chat via WebSocket")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  knowledge (know) list                        List all knowledge entries")
	fmt.Fprintln(os.Stderr, "  knowledge (know) create <json>               Create a knowledge entry")
	fmt.Fprintln(os.Stderr, "  knowledge (know) get <id>                    Get a knowledge entry with access list")
	fmt.Fprintln(os.Stderr, "  knowledge (know) update <id> <json>          Update a knowledge entry")
	fmt.Fprintln(os.Stderr, "  knowledge (know) delete <id>                 Delete a knowledge entry")
	fmt.Fprintln(os.Stderr, "  knowledge (know) grant <id> <perm> --agent <id> | --team <id>   Grant read/write to agent or team")
	fmt.Fprintln(os.Stderr, "  knowledge (know) revoke <id> --agent <id> | --team <id> --perm <read|write>   Revoke access")
	fmt.Fprintln(os.Stderr, "  knowledge (know) access <id> <json>          Replace access list (entries: agent_id or team_id)")
	fmt.Fprintln(os.Stderr, "  knowledge (know) brief <agent-id>            Show agent's full briefing")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  memory (mem) list <agent-id>                 List memory entries (JSON)")
	fmt.Fprintln(os.Stderr, "  memory (mem) brief <agent-id>                Show memory as agent sees it")
	fmt.Fprintln(os.Stderr, "  memory (mem) stats <agent-id>                Show memory token stats")
	fmt.Fprintln(os.Stderr, "  memory (mem) clear <agent-id>                Delete all memories")
	fmt.Fprintln(os.Stderr, "  memory (mem) prune <agent-id> --keep N       Keep only the last N entries")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  skill (sk) list <agent-id>                   List agent's acquired skills")
	fmt.Fprintln(os.Stderr, "  skill (sk) brief <agent-id>                  Show <skills> briefing as agent sees it")
	fmt.Fprintln(os.Stderr, "  skill (sk) add <agent-id> <skill-id>         Acquire a skill for the agent")
	fmt.Fprintln(os.Stderr, "  skill (sk) delete <agent-id> <skill-id>      Drop a skill from the agent")
	fmt.Fprintln(os.Stderr, "  skill (sk) get <skill-id>                    Show full SKILL.md content from catalog")
	fmt.Fprintln(os.Stderr, "  skill (sk) catalog                           List all available skills")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  tool list <agent-id>                         List agent's tool names (JSON)")
	fmt.Fprintln(os.Stderr, "  tool brief <agent-id>                        Show agent's tools (name + description)")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  task list [--owner ID] [--status todo,wip]   List tasks")
	fmt.Fprintln(os.Stderr, "  task create --title T [--desc D] [flags]     Create a task")
	fmt.Fprintln(os.Stderr, "  task get <id>                                Get task details")
	fmt.Fprintln(os.Stderr, "  task update <id> [--status S] [--owner ID]   Update a task")
	fmt.Fprintln(os.Stderr, "  task wip <id>                                Shorthand: set status to wip")
	fmt.Fprintln(os.Stderr, "  task finish <id>                             Shorthand: set status to finished")
	fmt.Fprintln(os.Stderr, "  task cancel <id>                             Cancel a task")
	fmt.Fprintln(os.Stderr, "  task brief <agent-id>                        Show agent's task queue briefing")
}

// acquireToken calls POST /api/sessions to get a session token for the
// agent. If the server has sessions disabled (503) it returns "" with no
// error so the caller can connect without a token.
func acquireToken(host, agentID string) (string, error) {
	body := fmt.Sprintf(`{"agent_id":%q}`, agentID)
	req, err := http.NewRequest(http.MethodPost, host+"/api/sessions", strings.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("session request failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("session request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusServiceUnavailable {
		return "", nil
	}

	var result struct {
		Token string `json:"token"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("failed to parse session response: %w", err)
	}
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("session error: %s", result.Error)
	}
	return result.Token, nil
}

func runChat(host, agentID string) error {
	token, err := acquireToken(host, agentID)
	if err != nil {
		return err
	}

	wsURL := strings.Replace(host, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)
	wsURL += "/ws/agents/" + agentID
	if token != "" {
		wsURL += "?token=" + token
	}

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			return fmt.Errorf("websocket connect failed (status %d): %s", resp.StatusCode, string(body))
		}
		return fmt.Errorf("websocket connect failed: %w", err)
	}
	defer func() { _ = conn.Close() }()

	fmt.Printf("Connected to agent %q. Type your message and press Enter.\n", agentID)
	fmt.Println("Press Ctrl+C or type /quit to exit.")
	fmt.Println(strings.Repeat("-", 50))

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)

	done := make(chan struct{})
	var closeOnce sync.Once
	closeDone := func() { closeOnce.Do(func() { close(done) }) }

	// Read loop: receive messages from the agent and print them
	go func() {
		defer closeDone()
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
					fmt.Fprintf(os.Stderr, "\nconnection error: %v\n", err)
				}
				return
			}

			var env envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				fmt.Fprintf(os.Stderr, "\nparse error: %v\n", err)
				continue
			}

			switch env.Message.Role {
			case "assistant":
				fmt.Printf("\n\033[1;36mghost>\033[0m %s\n", env.Message.Content)
			case "tool":
				fmt.Printf("\n\033[1;33m[tool]\033[0m %s\n", env.Message.Content)
			default:
				fmt.Printf("\n[%s] %s\n", env.Message.Role, env.Message.Content)
			}

			if env.Done {
				fmt.Print("\nyou> ")
			}
		}
	}()

	// Write loop: read from stdin and send to agent
	go func() {
		defer closeDone()
		scanner := bufio.NewScanner(os.Stdin)
		fmt.Print("you> ")
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				fmt.Print("you> ")
				continue
			}
			if line == "/quit" || line == "/exit" {
				_ = conn.WriteMessage(
					websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
				)
				return
			}

			msg, _ := json.Marshal(map[string]string{"content": line})
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				fmt.Fprintf(os.Stderr, "\nsend error: %v\n", err)
				return
			}
		}
	}()

	select {
	case <-done:
	case <-interrupt:
		fmt.Println("\nInterrupted. Closing connection...")
		_ = conn.WriteMessage(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}

	return nil
}

func printAgentUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl agent <subcommand> [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list              List all agents")
	fmt.Fprintln(os.Stderr, "  create <json>     Create a new dynamic agent (JSON may include \"team_id\" for knowledge access)")
	fmt.Fprintln(os.Stderr, "  get <id>          Get agent status")
	fmt.Fprintln(os.Stderr, "  start <id>        Start or resume a stopped agent")
	fmt.Fprintln(os.Stderr, "  stop <id>         Stop an agent (preserves data)")
	fmt.Fprintln(os.Stderr, "  idle <id>         Set agent to idle (warm standby)")
	fmt.Fprintln(os.Stderr, "  clean <id>        Wipe agent data (memory, skills)")
	fmt.Fprintln(os.Stderr, "  delete <id>       Permanently delete a dynamic agent")
	fmt.Fprintln(os.Stderr, "  brief <id>        Show agent's full briefing")
	fmt.Fprintln(os.Stderr, "  chat <id>         Interactive chat via WebSocket")
}

func runAgent(host string, args []string) error {
	if len(args) == 0 {
		printAgentUsage()
		os.Exit(1)
	}
	base := host + "/api/agents"

	switch args[0] {
	case "list":
		return doGet(base)
	case "get":
		if len(args) < 2 {
			fatal("usage: ghostctl agent get <agent-id>")
		}
		return doGet(base + "/" + args[1])
	case "create":
		if len(args) < 2 {
			fatal("usage: ghostctl agent create <json-body>")
		}
		return doPost(base, args[1])
	case "start":
		if len(args) < 2 {
			fatal("usage: ghostctl agent start <agent-id>")
		}
		return doPost(base+"/"+args[1]+"/start", "{}")
	case "stop":
		if len(args) < 2 {
			fatal("usage: ghostctl agent stop <agent-id>")
		}
		return doPost(base+"/"+args[1]+"/stop", "{}")
	case "idle":
		if len(args) < 2 {
			fatal("usage: ghostctl agent idle <agent-id>")
		}
		return doPost(base+"/"+args[1]+"/idle", "{}")
	case "clean":
		if len(args) < 2 {
			fatal("usage: ghostctl agent clean <agent-id>")
		}
		return doPost(base+"/"+args[1]+"/clean", "{}")
	case "delete":
		if len(args) < 2 {
			fatal("usage: ghostctl agent delete <agent-id>")
		}
		return doDelete(base + "/" + args[1])
	case "chat":
		if len(args) < 2 {
			fatal("usage: ghostctl agent chat <agent-id>")
		}
		return runChat(host, args[1])
	case "brief", "briefing":
		if len(args) < 2 {
			fatal("usage: ghostctl agent brief <agent-id>")
		}
		return doGetRaw(base + "/" + args[1] + "/briefing")
	default:
		fatal("unknown agent subcommand: " + args[0])
	}
	return nil
}

func printKnowledgeUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl knowledge|know <subcommand> [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list                        List all knowledge entries")
	fmt.Fprintln(os.Stderr, "  create <json>               Create a knowledge entry")
	fmt.Fprintln(os.Stderr, "  get <id>                    Get a knowledge entry with access list")
	fmt.Fprintln(os.Stderr, "  update <id> <json>          Update a knowledge entry")
	fmt.Fprintln(os.Stderr, "  delete <id>                 Delete a knowledge entry")
	fmt.Fprintln(os.Stderr, "  grant <id> <perm> --agent <id> | --team <id>")
	fmt.Fprintln(os.Stderr, "                              Grant read/write to agent or team")
	fmt.Fprintln(os.Stderr, "  revoke <id> --agent <id> | --team <id> --perm <read|write>")
	fmt.Fprintln(os.Stderr, "                              Revoke access")
	fmt.Fprintln(os.Stderr, "  access <id> <json>          Replace access list (entries: agent_id or team_id)")
	fmt.Fprintln(os.Stderr, "  brief <agent-id>            Show agent's full briefing")
}

func runKnowledge(host string, args []string) error {
	if len(args) == 0 {
		printKnowledgeUsage()
		os.Exit(1)
	}
	base := host + "/api/knowledge"

	switch args[0] {
	case "list":
		return doGet(base)
	case "create":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge create <json>")
		}
		return doPost(base, args[1])
	case "get":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge get <id>")
		}
		return doGet(base + "/" + args[1])
	case "update":
		if len(args) < 3 {
			fatal("usage: ghostctl knowledge update <id> <json>")
		}
		return doPut(base+"/"+args[1], args[2])
	case "delete":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge delete <id>")
		}
		return doDelete(base + "/" + args[1])
	case "grant":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge grant <knowledge-id> <permission> (--agent <id> | --team <id>)  OR  grant <id> <agent-id> <permission>")
		}
		knowledgeID := args[1]
		fs := flag.NewFlagSet("grant", flag.ContinueOnError)
		agentID := fs.String("agent", "", "agent ID to grant access to")
		teamID := fs.String("team", "", "team ID to grant access to")
		var perm string
		// Legacy: grant <knowledge-id> <agent-id> <permission>
		if len(args) >= 4 && !strings.HasPrefix(args[2], "-") && (args[3] == "read" || args[3] == "write") {
			*agentID = args[2]
			perm = args[3]
		} else if len(args) >= 3 {
			perm = args[2]
			_ = fs.Parse(args[3:])
		}
		if perm == "" {
			fatal("permission (read or write) is required")
		}
		if (*agentID != "") == (*teamID != "") {
			fatal("exactly one of --agent or --team is required (or use legacy: grant <id> <agent-id> <perm>)")
		}
		var body string
		if *agentID != "" {
			body = fmt.Sprintf(`{"agent_id":%q,"permission":%q}`, *agentID, perm)
		} else {
			body = fmt.Sprintf(`{"team_id":%q,"permission":%q}`, *teamID, perm)
		}
		return doPost(base+"/"+knowledgeID+"/access", body)
	case "revoke":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge revoke <knowledge-id> [<agent-id>] | (--agent <id> | --team <id> --perm <read|write>)")
		}
		knowledgeID := args[1]
		fs := flag.NewFlagSet("revoke", flag.ContinueOnError)
		agentID := fs.String("agent", "", "agent ID to revoke access for")
		teamID := fs.String("team", "", "team ID to revoke access for")
		perm := fs.String("perm", "", "permission to revoke (required with --team)")
		_ = fs.Parse(args[2:])
		// Legacy: revoke <knowledge-id> <agent-id> with no flags
		if len(args) >= 3 && !strings.HasPrefix(args[2], "-") {
			*agentID = args[2]
		}
		if (*agentID != "") == (*teamID != "") {
			fatal("exactly one of --agent or --team is required (or pass agent-id as second arg)")
		}
		if *teamID != "" {
			if *perm == "" {
				fatal("--perm is required when revoking by --team")
			}
			body := fmt.Sprintf(`{"team_id":%q,"permission":%q}`, *teamID, *perm)
			return doDeleteWithBody(base+"/"+knowledgeID+"/access/", body)
		}
		return doDelete(base + "/" + knowledgeID + "/access/" + *agentID)
	case "access":
		if len(args) < 3 {
			fatal("usage: ghostctl knowledge access <knowledge-id> <json-array>")
		}
		return doPut(base+"/"+args[1]+"/access", args[2])
	case "brief", "briefing":
		if len(args) < 2 {
			fatal("usage: ghostctl knowledge brief <agent-id>")
		}
		return doGetRaw(host + "/api/knowledge/brief/" + args[1])
	default:
		fatal("unknown knowledge subcommand: " + args[0])
	}
	return nil
}

func printTaskUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl task <subcommand> [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list [--owner ID] [--status todo,wip]   List tasks")
	fmt.Fprintln(os.Stderr, "  create --title T [--desc D] [flags]     Create a task")
	fmt.Fprintln(os.Stderr, "  get <id>                                Get task details")
	fmt.Fprintln(os.Stderr, "  update <id> [--status S] [--owner ID]   Update a task")
	fmt.Fprintln(os.Stderr, "  wip <id>                                Shorthand: set status to wip")
	fmt.Fprintln(os.Stderr, "  finish <id>                             Shorthand: set status to finished")
	fmt.Fprintln(os.Stderr, "  cancel <id>                             Cancel a task")
	fmt.Fprintln(os.Stderr, "  brief <agent-id>                        Show agent's task queue briefing")
}

func runTask(host string, args []string) error {
	if len(args) == 0 {
		printTaskUsage()
		os.Exit(1)
	}
	base := host + "/api/tasks"

	switch args[0] {
	case "list", "ls":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		owner := fs.String("owner", "", "filter by owner agent ID")
		status := fs.String("status", "", "comma-separated statuses (todo,wip,cancelled,finished)")
		_ = fs.Parse(args[1:])

		url := base
		var params []string
		if *owner != "" {
			params = append(params, "owner_id="+*owner)
		}
		if *status != "" {
			params = append(params, "status="+*status)
		}
		if len(params) > 0 {
			url += "?" + strings.Join(params, "&")
		}
		return doGet(url)

	case "create":
		fs := flag.NewFlagSet("create", flag.ExitOnError)
		title := fs.String("title", "", "task title (required)")
		desc := fs.String("desc", "", "task description")
		owner := fs.String("owner", "", "owner agent ID")
		createdBy := fs.String("created-by", "", "creator agent ID")
		worldID := fs.String("world", "", "world ID")
		priority := fs.Int("priority", 0, "priority (higher = more important)")
		_ = fs.Parse(args[1:])

		if *title == "" {
			return fmt.Errorf("--title is required")
		}

		body := map[string]any{"title": *title, "priority": *priority}
		if *desc != "" {
			body["description"] = *desc
		}
		if *owner != "" {
			body["owner_id"] = *owner
		}
		if *createdBy != "" {
			body["created_by"] = *createdBy
		}
		if *worldID != "" {
			body["world_id"] = *worldID
		}

		data, _ := json.Marshal(body)
		return doPost(base, string(data))

	case "get":
		if len(args) < 2 {
			fatal("usage: ghostctl task get <task-id>")
		}
		return doGet(base + "/" + args[1])

	case "update":
		if len(args) < 2 {
			fatal("usage: ghostctl task update <task-id> [--status S] [--owner ID] [--title T] [--desc D] [--priority N]")
		}
		id := args[1]

		fs := flag.NewFlagSet("update", flag.ExitOnError)
		status := fs.String("status", "", "new status (todo, wip, cancelled, finished)")
		owner := fs.String("owner", "", "reassign to agent ID")
		title := fs.String("title", "", "new title")
		desc := fs.String("desc", "", "new description")
		priority := fs.Int("priority", -1, "new priority")
		_ = fs.Parse(args[2:])

		body := map[string]any{}
		if *status != "" {
			body["status"] = *status
		}
		if *owner != "" {
			body["owner_id"] = *owner
		}
		if *title != "" {
			body["title"] = *title
		}
		if *desc != "" {
			body["description"] = *desc
		}
		if *priority >= 0 {
			body["priority"] = *priority
		}
		if len(body) == 0 {
			return fmt.Errorf("provide at least one field to update (--status, --owner, --title, --desc, --priority)")
		}

		data, _ := json.Marshal(body)
		return doPut(base+"/"+id, string(data))

	case "wip":
		if len(args) < 2 {
			fatal("usage: ghostctl task wip <task-id>")
		}
		data, _ := json.Marshal(map[string]string{"status": "wip"})
		return doPut(base+"/"+args[1], string(data))

	case "finish":
		if len(args) < 2 {
			fatal("usage: ghostctl task finish <task-id>")
		}
		data, _ := json.Marshal(map[string]string{"status": "finished"})
		return doPut(base+"/"+args[1], string(data))

	case "cancel":
		if len(args) < 2 {
			fatal("usage: ghostctl task cancel <task-id>")
		}
		return doDelete(base + "/" + args[1])

	case "brief", "briefing":
		if len(args) < 2 {
			fatal("usage: ghostctl task brief <agent-id>")
		}
		return doGetRaw(host + "/api/tasks/brief/" + args[1])

	default:
		fatal("unknown task subcommand: " + args[0])
	}
	return nil
}

func printMemoryUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl memory|mem <subcommand> <agent-id> [flags]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list <agent-id>                 List memory entries (JSON)")
	fmt.Fprintln(os.Stderr, "  brief <agent-id>                Show memory as agent sees it")
	fmt.Fprintln(os.Stderr, "  stats <agent-id>                Show memory token stats")
	fmt.Fprintln(os.Stderr, "  clear <agent-id>                Delete all memories")
	fmt.Fprintln(os.Stderr, "  prune <agent-id> --keep N       Keep only the last N entries")
}

func runMemory(host string, args []string) error {
	if len(args) == 0 {
		printMemoryUsage()
		os.Exit(1)
	}
	base := host + "/api/memory"

	switch args[0] {
	case "list", "ls":
		if len(args) < 2 {
			fatal("usage: ghostctl memory list <agent-id>")
		}
		return doGet(base + "/" + args[1])

	case "brief":
		if len(args) < 2 {
			fatal("usage: ghostctl memory brief <agent-id>")
		}
		return doGetRaw(base + "/" + args[1] + "/brief")

	case "stats":
		if len(args) < 2 {
			fatal("usage: ghostctl memory stats <agent-id>")
		}
		return doGet(base + "/" + args[1] + "/stats")

	case "clear":
		if len(args) < 2 {
			fatal("usage: ghostctl memory clear <agent-id>")
		}
		return doDelete(base + "/" + args[1])

	case "prune":
		if len(args) < 2 {
			fatal("usage: ghostctl memory prune <agent-id> --keep N")
		}
		agentID := args[1]
		fs := flag.NewFlagSet("prune", flag.ExitOnError)
		keep := fs.Int("keep", 10, "number of recent entries to keep")
		_ = fs.Parse(args[2:])
		body := fmt.Sprintf(`{"keep":%d}`, *keep)
		return doPost(base+"/"+agentID+"/prune", body)

	default:
		fatal("unknown memory subcommand: " + args[0])
	}
	return nil
}

func printSkillUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl skill|sk <subcommand> [args]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list <agent-id>                   List agent's acquired skills")
	fmt.Fprintln(os.Stderr, "  brief <agent-id>                  Show <skills> briefing as agent sees it")
	fmt.Fprintln(os.Stderr, "  add <agent-id> <skill-id>         Acquire a skill for the agent")
	fmt.Fprintln(os.Stderr, "  delete <agent-id> <skill-id>      Drop a skill from the agent")
	fmt.Fprintln(os.Stderr, "  get <skill-id>                    Show full SKILL.md content from catalog")
	fmt.Fprintln(os.Stderr, "  catalog                           List all available skills")
}

func runSkill(host string, args []string) error {
	if len(args) == 0 {
		printSkillUsage()
		os.Exit(1)
	}
	base := host + "/api/skills"

	switch args[0] {
	case "list", "ls":
		if len(args) < 2 {
			fatal("usage: ghostctl skill list <agent-id>")
		}
		return doGet(base + "/agent/" + args[1])

	case "brief":
		if len(args) < 2 {
			fatal("usage: ghostctl skill brief <agent-id>")
		}
		return doGetRaw(base + "/agent/" + args[1] + "/brief")

	case "add":
		if len(args) < 3 {
			fatal("usage: ghostctl skill add <agent-id> <skill-id>")
		}
		body := fmt.Sprintf(`{"skill":%q}`, args[2])
		return doPost(base+"/agent/"+args[1], body)

	case "delete", "drop", "rm":
		if len(args) < 3 {
			fatal("usage: ghostctl skill delete <agent-id> <skill-id>")
		}
		return doDelete(base + "/agent/" + args[1] + "/" + args[2])

	case "get":
		if len(args) < 2 {
			fatal("usage: ghostctl skill get <skill-id>")
		}
		return doGet(base + "/catalog/" + args[1])

	case "catalog":
		return doGet(base + "/catalog")

	default:
		fatal("unknown skill subcommand: " + args[0])
	}
	return nil
}

func printToolUsage() {
	fmt.Fprintln(os.Stderr, "usage: ghostctl tool <subcommand> <agent-id>")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "subcommands:")
	fmt.Fprintln(os.Stderr, "  list <agent-id>                         List agent's tool names (JSON)")
	fmt.Fprintln(os.Stderr, "  brief <agent-id>                        Show agent's tools (name + description)")
}

func runTool(host string, args []string) error {
	if len(args) == 0 {
		printToolUsage()
		os.Exit(1)
	}
	switch args[0] {
	case "list", "ls":
		if len(args) < 2 {
			fatal("usage: ghostctl tool list <agent-id>")
		}
		return doGet(host + "/api/agents/" + args[1] + "/tools")
	case "brief":
		if len(args) < 2 {
			fatal("usage: ghostctl tool brief <agent-id>")
		}
		return doGetRaw(host + "/api/agents/" + args[1] + "/tools/brief")
	default:
		fatal("unknown tool subcommand: " + args[0])
	}
	return nil
}

type envelope struct {
	AgentID string `json:"agent_id"`
	Message struct {
		Role      string `json:"role"`
		Content   string `json:"content"`
		Timestamp string `json:"timestamp"`
	} `json:"message"`
	Done bool `json:"done"`
}

func doGetRaw(url string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	fmt.Print(string(body))
	return nil
}

func doGet(url string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printResponse(resp)
}

func doPost(url, body string) error {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printResponse(resp)
}

func doPut(url, body string) error {
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printResponse(resp)
}

func doDelete(url string) error {
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		return err
	}
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printResponse(resp)
}

// doDeleteWithBody sends DELETE with a JSON body (e.g. for revoke by team_id).
func doDeleteWithBody(url, body string) error {
	req, err := http.NewRequest(http.MethodDelete, url, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	setAdminKey(req)
	resp, err := ghostctlHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printResponse(resp)
}

func printResponse(resp *http.Response) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var out any
	if json.Unmarshal(body, &out) == nil {
		pretty, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(pretty))
	} else {
		fmt.Println(string(body))
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func defaultHost() string {
	if v := firstNonEmptyEnv("LOCAL_GHOST_SERVER_URL", "LOCAL_GIS_API_URL"); v != "" {
		return v
	}
	return envOr("GHOST_HOST", "http://127.0.0.1:2368")
}

// adminAPIKey returns the GIS admin key for X-Admin-Key when the server protects /api/*.
// Prefer LOCAL_GHOST_SERVER_ADMIN_KEY (same as dashboard and docker/.env.ghost).
func adminAPIKey() string {
	return firstNonEmptyEnv(
		"LOCAL_GHOST_SERVER_ADMIN_KEY",
		"GIS_ADMIN_API_KEY",
		"VITE_GIS_ADMIN_KEY",
	)
}

func setAdminKey(req *http.Request) {
	if k := adminAPIKey(); k != "" {
		req.Header.Set("X-Admin-Key", k)
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
