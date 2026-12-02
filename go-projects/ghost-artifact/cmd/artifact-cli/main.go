package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func main() {
	host := flag.String("host", defaultHost(), "artifact-system API base URL")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 {
		printUsage()
		os.Exit(1)
	}

	base := strings.TrimRight(*host, "/")
	var err error

	switch args[0] {
	case "list":
		err = doGet(base + "/api/v1/repos")

	case "init":
		err = cmdInit(base, args[1:])

	case "delete":
		if len(args) < 2 {
			fatal("usage: artifact-cli delete <repo-id>")
		}
		err = doDelete(base + "/api/v1/repos/" + args[1])

	case "status":
		if len(args) < 2 {
			fatal("usage: artifact-cli status <repo-id>")
		}
		err = doGet(base + "/api/v1/repos/" + args[1] + "/status")

	case "tree":
		err = cmdTree(base, args[1:])

	case "file":
		err = cmdFile(base, args[1:])

	case "log":
		err = cmdLog(base, args[1:])

	case "show":
		if len(args) < 3 {
			fatal("usage: artifact-cli show <repo-id> <sha>")
		}
		err = doGet(base + "/api/v1/repos/" + args[1] + "/commits/" + args[2])

	case "diff":
		err = cmdDiff(base, args[1:])

	case "rollback":
		if len(args) < 3 {
			fatal("usage: artifact-cli rollback <repo-id> <target-sha>")
		}
		body := fmt.Sprintf(`{"target_sha":%q}`, args[2])
		err = doPost(base+"/api/v1/repos/"+args[1]+"/rollback", body)

	case "commit":
		err = cmdCommit(base, args[1:])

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
	w := os.Stderr
	_, _ = fmt.Fprintln(w, "usage: artifact-cli [--host URL] <command> [args]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "commands:")
	_, _ = fmt.Fprintln(w, "  list                                 List all repos")
	_, _ = fmt.Fprintln(w, "  init <repo-id> [--template name]     Create repo from template")
	_, _ = fmt.Fprintln(w, "  delete <repo-id>                     Delete repo permanently")
	_, _ = fmt.Fprintln(w, "  status <repo-id>                     Show HEAD sha, file count, last commit")
	_, _ = fmt.Fprintln(w, "  tree <repo-id> [--ref sha]           List files at a given ref")
	_, _ = fmt.Fprintln(w, "  file <repo-id> <path> [--ref sha]    Print file content")
	_, _ = fmt.Fprintln(w, "  log <repo-id> [--limit N] [--offset N] [--path file]")
	_, _ = fmt.Fprintln(w, "                                       Show commit history")
	_, _ = fmt.Fprintln(w, "  show <repo-id> <sha>                 Show commit details")
	_, _ = fmt.Fprintln(w, "  diff <repo-id> --from sha [--to sha] Diff between two commits")
	_, _ = fmt.Fprintln(w, "  rollback <repo-id> <target-sha>      Revert repo to a previous commit")
	_, _ = fmt.Fprintln(w, "  commit <repo-id> -m msg [-a author]  Commit file changes (JSON on stdin)")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "environment:")
	_, _ = fmt.Fprintln(w, "  LOCAL_ARTIFACT_API_URL    Base URL (default http://localhost:2369)")
}

// --- subcommand handlers with flags ---

func cmdInit(base string, args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	tmpl := fs.String("template", "default-business", "template name")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fatal("usage: artifact-cli init <repo-id> [--template name]")
	}
	repoID := fs.Arg(0)
	body := fmt.Sprintf(`{"repo_id":%q,"template":%q}`, repoID, *tmpl)
	return doPost(base+"/api/v1/repos", body)
}

func cmdTree(base string, args []string) error {
	fs := flag.NewFlagSet("tree", flag.ExitOnError)
	ref := fs.String("ref", "", "commit ref (default HEAD)")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fatal("usage: artifact-cli tree <repo-id> [--ref sha]")
	}
	u := base + "/api/v1/repos/" + fs.Arg(0) + "/tree"
	if *ref != "" {
		u += "?ref=" + url.QueryEscape(*ref)
	}
	return doGet(u)
}

func cmdFile(base string, args []string) error {
	fs := flag.NewFlagSet("file", flag.ExitOnError)
	ref := fs.String("ref", "", "commit ref (default HEAD)")
	_ = fs.Parse(args)
	if fs.NArg() < 2 {
		fatal("usage: artifact-cli file <repo-id> <path> [--ref sha]")
	}
	u := base + "/api/v1/repos/" + fs.Arg(0) + "/files/" + fs.Arg(1)
	if *ref != "" {
		u += "?ref=" + url.QueryEscape(*ref)
	}
	return doGetRaw(u)
}

func cmdLog(base string, args []string) error {
	fs := flag.NewFlagSet("log", flag.ExitOnError)
	limit := fs.Int("limit", 20, "max commits")
	offset := fs.Int("offset", 0, "skip N commits")
	path := fs.String("path", "", "filter to file path")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fatal("usage: artifact-cli log <repo-id> [--limit N] [--offset N] [--path file]")
	}
	params := url.Values{}
	params.Set("limit", fmt.Sprint(*limit))
	params.Set("offset", fmt.Sprint(*offset))
	if *path != "" {
		params.Set("path", *path)
	}
	u := base + "/api/v1/repos/" + fs.Arg(0) + "/log?" + params.Encode()
	return doGet(u)
}

func cmdDiff(base string, args []string) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	from := fs.String("from", "", "from commit sha (required)")
	to := fs.String("to", "", "to commit sha (default HEAD)")
	_ = fs.Parse(args)
	if fs.NArg() < 1 || *from == "" {
		fatal("usage: artifact-cli diff <repo-id> --from <sha> [--to <sha>]")
	}
	params := url.Values{}
	params.Set("from", *from)
	if *to != "" {
		params.Set("to", *to)
	}
	u := base + "/api/v1/repos/" + fs.Arg(0) + "/diff?" + params.Encode()
	return doGet(u)
}

func cmdCommit(base string, args []string) error {
	fs := flag.NewFlagSet("commit", flag.ExitOnError)
	msg := fs.String("m", "", "commit message")
	author := fs.String("a", "cli", "author name")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fatal("usage: artifact-cli commit <repo-id> -m <message> [-a author] < changes.json")
	}
	if *msg == "" {
		fatal("commit message (-m) is required")
	}

	changesJSON, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	var changes []any
	if err := json.Unmarshal(changesJSON, &changes); err != nil {
		return fmt.Errorf("stdin must be a JSON array of file changes: %w", err)
	}

	payload := map[string]any{
		"changes": changes,
		"message": *msg,
		"author":  *author,
	}
	body, _ := json.Marshal(payload)
	return doPost(base+"/api/v1/repos/"+fs.Arg(0)+"/commit", string(body))
}

// --- HTTP helpers ---

func doGet(u string) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printJSON(resp)
}

func doGetRaw(u string) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return printJSON(resp)
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}

func doPost(u, body string) error {
	resp, err := http.Post(u, "application/json", strings.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return printJSON(resp)
}

func doDelete(u string) error {
	req, err := http.NewRequest(http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		fmt.Println("deleted")
		return nil
	}
	return printJSON(resp)
}

func printJSON(resp *http.Response) error {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		fmt.Fprintf(os.Stderr, "HTTP %d\n", resp.StatusCode)
	}
	var out any
	if json.Unmarshal(body, &out) == nil {
		pretty, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(pretty))
	} else {
		fmt.Println(string(body))
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func defaultHost() string {
	if v := os.Getenv("LOCAL_ARTIFACT_API_URL"); v != "" {
		return v
	}
	return "http://localhost:2369"
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
