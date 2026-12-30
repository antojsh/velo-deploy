package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"velo-deploy/internal/config"
	"velo-deploy/internal/deploy"
	"velo-deploy/internal/systemd"
	"velo-deploy/internal/tui"
	"velo-deploy/internal/webhook"
)

var version = "dev"

const (
	exitOK       = 0
	exitErr      = 1
	exitUsage    = 2
	exitNotFound = 3
	exitPerm     = 4
	exitPort     = 5
	exitGit      = 6
	exitBuild    = 7
	exitHealth   = 8
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	globals, rest, err := parseGlobals(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitUsage
	}
	if globals.help {
		if len(rest) == 0 {
			printRootHelp(os.Stdout)
		} else if rest[0] == "help" && len(rest) > 1 {
			printCommandHelp(os.Stdout, rest[1])
		} else if rest[0] == "help" {
			printRootHelp(os.Stdout)
		} else {
			printCommandHelp(os.Stdout, rest[0])
		}
		return exitOK
	}
	if globals.version {
		fmt.Println(version)
		return exitOK
	}
	if globals.configPath != "" {
		os.Setenv("VELO_CONFIG", globals.configPath)
	}
	if globals.noColor {
		os.Setenv("NO_COLOR", "1")
	}

	if len(rest) > 0 {
		cmd, cmdArgs := rest[0], rest[1:]
		if cmd == "help" {
			if len(cmdArgs) > 0 {
				printCommandHelp(os.Stdout, cmdArgs[0])
			} else {
				printRootHelp(os.Stdout)
			}
			return exitOK
		}
		if isKnownCommand(cmd) && hasHelpFlag(cmd, cmdArgs) {
			printCommandHelp(os.Stdout, cmd)
			return exitOK
		}
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		return exitErr
	}

	if len(rest) == 0 {
		if err := tui.NewProgram(cfg).Start(); err != nil {
			fmt.Fprintf(os.Stderr, "tui: %v\n", err)
			return exitErr
		}
		return exitOK
	}

	cmd := rest[0]
	cmdArgs := rest[1:]
	switch cmd {
	case "help", "-h", "--help":
		printRootHelp(os.Stdout)
		return exitOK
	case "version":
		fmt.Println(version)
		return exitOK
	case "deploy":
		return cmdDeploy(cfg, cmdArgs)
	case "add":
		return cmdAdd(cfg, cmdArgs)
	case "list":
		return cmdList(cfg, cmdArgs)
	case "restart":
		return cmdRestart(cfg, cmdArgs)
	case "stop":
		return cmdStop(cfg, cmdArgs)
	case "logs":
		return cmdLogs(cfg, cmdArgs)
	case "remove":
		return cmdRemove(cfg, cmdArgs)
	case "daemon":
		return cmdDaemon(cfg, cmdArgs)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printRootHelp(os.Stderr)
		return exitUsage
	}
}

type globalFlags struct {
	help       bool
	version    bool
	noColor    bool
	configPath string
}

func parseGlobals(args []string) (globalFlags, []string, error) {
	var g globalFlags
	i := 0
	for i < len(args) {
		arg := args[i]
		switch {
		case arg == "--":
			return g, args[i+1:], nil
		case arg == "-h" || arg == "--help":
			g.help = true
			i++
		case arg == "-V" || arg == "--version":
			g.version = true
			i++
		case arg == "--no-color":
			g.noColor = true
			i++
		case arg == "--config":
			if i+1 >= len(args) || args[i+1] == "" {
				return g, nil, errors.New("--config requires a path")
			}
			g.configPath = args[i+1]
			i += 2
		case strings.HasPrefix(arg, "--config="):
			g.configPath = strings.TrimPrefix(arg, "--config=")
			if g.configPath == "" {
				return g, nil, errors.New("--config requires a path")
			}
			i++
		default:
			if strings.HasPrefix(arg, "-") {
				return g, nil, fmt.Errorf("unknown flag: %s", arg)
			}
			return g, args[i:], nil
		}
	}
	return g, nil, nil
}

func cmdDeploy(cfg *config.Config, args []string) int {
	if hasHelpFlag("deploy", args) {
		printCommandHelp(os.Stdout, "deploy")
		return exitOK
	}
	opts := deploy.DeployOptions{}
	var repo string
	var value string
	var next int
	var err error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--name":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.Name, i = value, next
		case strings.HasPrefix(arg, "--name="):
			opts.Name, err = requiredInlineValue("--name", strings.TrimPrefix(arg, "--name="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--domain":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.Domain, i = value, next
		case strings.HasPrefix(arg, "--domain="):
			opts.Domain, err = requiredInlineValue("--domain", strings.TrimPrefix(arg, "--domain="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--path":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.Path, i = value, next
		case strings.HasPrefix(arg, "--path="):
			opts.Path, err = requiredInlineValue("--path", strings.TrimPrefix(arg, "--path="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--alias":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.Alias, i = value, next
		case strings.HasPrefix(arg, "--alias="):
			opts.Alias, err = requiredInlineValue("--alias", strings.TrimPrefix(arg, "--alias="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--port":
			opts.Port, i, err = takePositiveInt(args, i)
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "--port="):
			opts.Port, err = parsePositiveInt("--port", strings.TrimPrefix(arg, "--port="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--branch":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.Branch, i = value, next
		case strings.HasPrefix(arg, "--branch="):
			opts.Branch, err = requiredInlineValue("--branch", strings.TrimPrefix(arg, "--branch="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--output-dir":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.OutputDir, i = value, next
		case strings.HasPrefix(arg, "--output-dir="):
			opts.OutputDir, err = requiredInlineValue("--output-dir", strings.TrimPrefix(arg, "--output-dir="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--build-command" || arg == "--build-cmd":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.BuildCommand, i = value, next
		case strings.HasPrefix(arg, "--build-command="):
			opts.BuildCommand, err = requiredInlineValue("--build-command", strings.TrimPrefix(arg, "--build-command="))
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "--build-cmd="):
			opts.BuildCommand, err = requiredInlineValue("--build-cmd", strings.TrimPrefix(arg, "--build-cmd="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--start-command" || arg == "--start-cmd":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			opts.StartCommand, i = value, next
		case strings.HasPrefix(arg, "--start-command="):
			opts.StartCommand, err = requiredInlineValue("--start-command", strings.TrimPrefix(arg, "--start-command="))
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "--start-cmd="):
			opts.StartCommand, err = requiredInlineValue("--start-cmd", strings.TrimPrefix(arg, "--start-cmd="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--force":
			opts.Force = true
		case arg == "--duckdns":
			opts.DuckDNS = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		default:
			if repo == "" {
				repo = arg
			} else {
				fmt.Fprintln(os.Stderr, "unexpected argument:", arg)
				return exitUsage
			}
		}
	}
	if repo == "" {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy deploy <repo-url> [flags]")
		return exitUsage
	}
	opts.RepoURL = repo
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	if err := deploy.DeployWithOptions(cfg, opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return mapErr(err)
	}
	fmt.Println("deployed")
	return exitOK
}

func cmdAdd(cfg *config.Config, args []string) int {
	if hasHelpFlag("add", args) {
		printCommandHelp(os.Stdout, "add")
		return exitOK
	}
	var name, path, domain, urlPath, alias, typeHint, outputDir string
	var port int
	duckDNS := false
	positionals := []string{}
	var value string
	var next int
	var err error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--type":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			typeHint, i = value, next
		case strings.HasPrefix(arg, "--type="):
			typeHint, err = requiredInlineValue("--type", strings.TrimPrefix(arg, "--type="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--domain":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			domain, i = value, next
		case strings.HasPrefix(arg, "--domain="):
			domain, err = requiredInlineValue("--domain", strings.TrimPrefix(arg, "--domain="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--path":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			urlPath, i = value, next
		case strings.HasPrefix(arg, "--path="):
			urlPath, err = requiredInlineValue("--path", strings.TrimPrefix(arg, "--path="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--alias":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			alias, i = value, next
		case strings.HasPrefix(arg, "--alias="):
			alias, err = requiredInlineValue("--alias", strings.TrimPrefix(arg, "--alias="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--port":
			port, i, err = takePositiveInt(args, i)
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "--port="):
			port, err = parsePositiveInt("--port", strings.TrimPrefix(arg, "--port="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--output-dir":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			outputDir, i = value, next
		case strings.HasPrefix(arg, "--output-dir="):
			outputDir, err = requiredInlineValue("--output-dir", strings.TrimPrefix(arg, "--output-dir="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--duckdns":
			duckDNS = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		default:
			positionals = append(positionals, arg)
		}
	}
	if len(positionals) < 2 {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy add <name> <path> [flags]")
		return exitUsage
	}
	name, path = positionals[0], positionals[1]
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	if err := deploy.DeployWithOptions(cfg, deploy.DeployOptions{
		Name:      name,
		LocalDir:  path,
		Domain:    domain,
		Path:      urlPath,
		Alias:     alias,
		Port:      port,
		OutputDir: outputDir,
		Type:      typeHint,
		DuckDNS:   duckDNS,
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return mapErr(err)
	}
	fmt.Println("added", name)
	return exitOK
}

func cmdList(cfg *config.Config, args []string) int {
	if hasHelpFlag("list", args) {
		printCommandHelp(os.Stdout, "list")
		return exitOK
	}
	jsonOut := false
	quiet := false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOut = true
		case "--quiet":
			quiet = true
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		}
	}
	type row struct {
		Name   string `json:"name"`
		Type   string `json:"type"`
		Domain string `json:"domain"`
		Alias  string `json:"alias"`
		Path   string `json:"path"`
		Port   int    `json:"port,omitempty"`
		Status string `json:"status"`
	}
	var rows []row
	for name, app := range cfg.Apps {
		status := "running"
		if app.Type == config.AppTypeNode {
			if systemd.IsActive(name) {
				status = "running"
			} else {
				status = "stopped"
			}
		}
		rows = append(rows, row{
			Name:   app.Name,
			Type:   app.Type,
			Domain: app.Domain,
			Alias:  app.Alias,
			Path:   app.Path,
			Port:   app.Port,
			Status: status,
		})
	}
	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rows)
		return exitOK
	}
	if quiet {
		for _, r := range rows {
			fmt.Println(r.Name)
		}
		return exitOK
	}
	fmt.Printf("%-14s %-8s %-20s %-18s %s\n", "NAME", "TYPE", "DOMAIN", "ALIAS", "STATUS")
	for _, r := range rows {
		domain := r.Domain
		if domain == "" {
			domain = "-"
		}
		fmt.Printf("%-14s %-8s %-20s %-18s %s\n", r.Name, r.Type, domain, r.Alias, r.Status)
	}
	return exitOK
}

func cmdRestart(cfg *config.Config, args []string) int {
	if hasHelpFlag("restart", args) {
		printCommandHelp(os.Stdout, "restart")
		return exitOK
	}
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy restart <name>")
		return exitUsage
	}
	app := cfg.GetApp(args[0])
	if app == nil {
		fmt.Fprintln(os.Stderr, deploy.ErrNotFound)
		return exitNotFound
	}
	if app.Type == config.AppTypeStatic {
		fmt.Println("static apps are served by Caddy; nothing to restart")
		return exitOK
	}
	if err := systemd.RestartApp(app.Name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitErr
	}
	return exitOK
}

func cmdStop(cfg *config.Config, args []string) int {
	if hasHelpFlag("stop", args) {
		printCommandHelp(os.Stdout, "stop")
		return exitOK
	}
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy stop <name>")
		return exitUsage
	}
	app := cfg.GetApp(args[0])
	if app == nil {
		fmt.Fprintln(os.Stderr, deploy.ErrNotFound)
		return exitNotFound
	}
	if err := systemd.StopApp(app.Name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitErr
	}
	return exitOK
}

func cmdLogs(cfg *config.Config, args []string) int {
	if hasHelpFlag("logs", args) {
		printCommandHelp(os.Stdout, "logs")
		return exitOK
	}
	follow := false
	lines := 200
	var name string
	var err error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-f" || arg == "--follow":
			follow = true
		case arg == "-n" || arg == "--lines":
			lines, i, err = takePositiveInt(args, i)
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "--lines="):
			lines, err = parsePositiveInt("--lines", strings.TrimPrefix(arg, "--lines="))
			if err != nil {
				return usageError(err)
			}
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		default:
			name = arg
		}
	}
	if name == "" {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy logs <name> [flags]")
		return exitUsage
	}
	if cfg.GetApp(name) == nil {
		fmt.Fprintln(os.Stderr, deploy.ErrNotFound)
		return exitNotFound
	}
	if err := systemd.ShowLogs(name, follow, lines); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitErr
	}
	return exitOK
}

func cmdRemove(cfg *config.Config, args []string) int {
	if hasHelpFlag("remove", args) {
		printCommandHelp(os.Stdout, "remove")
		return exitOK
	}
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	purge := false
	var name string
	for _, arg := range args {
		switch {
		case arg == "--purge":
			purge = true
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		default:
			name = arg
		}
	}
	if name == "" {
		fmt.Fprintln(os.Stderr, "usage: velo-deploy remove <name> [flags]")
		return exitUsage
	}
	if err := deploy.RemoveApp(cfg, name, purge); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return mapErr(err)
	}
	fmt.Println("removed", name)
	return exitOK
}

func cmdDaemon(cfg *config.Config, args []string) int {
	if hasHelpFlag("daemon", args) {
		printCommandHelp(os.Stdout, "daemon")
		return exitOK
	}
	port := cfg.DaemonPort
	if port == "" {
		port = "9999"
	}
	host := "0.0.0.0"
	var webhookSecret string
	hasWebhookSecret := false
	var value string
	var next int
	var err error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--port":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			if _, err = parsePositiveInt("--port", value); err != nil {
				return usageError(err)
			}
			port, i = value, next
		case strings.HasPrefix(arg, "--port="):
			port, err = requiredInlineValue("--port", strings.TrimPrefix(arg, "--port="))
			if err == nil {
				_, err = parsePositiveInt("--port", port)
			}
			if err != nil {
				return usageError(err)
			}
		case arg == "--host":
			value, next, err = takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			host, i = value, next
		case strings.HasPrefix(arg, "--host="):
			host, err = requiredInlineValue("--host", strings.TrimPrefix(arg, "--host="))
			if err != nil {
				return usageError(err)
			}
		case arg == "--secret":
			secret, next, err := takeValue(args, i)
			if err != nil {
				return usageError(err)
			}
			webhookSecret, hasWebhookSecret = secret, true
			i = next
		case strings.HasPrefix(arg, "--secret="):
			secret, secretErr := requiredInlineValue("--secret", strings.TrimPrefix(arg, "--secret="))
			if secretErr != nil {
				return usageError(secretErr)
			}
			webhookSecret, hasWebhookSecret = secret, true
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", arg)
			return exitUsage
		}
	}
	if err := requireRoot(); err != nil {
		return mapErr(err)
	}
	if hasWebhookSecret {
		os.Setenv("VELO_WEBHOOK_SECRET", webhookSecret)
	}
	if cfg.ResolveWebhookSecret() == "" {
		fmt.Fprintln(os.Stderr, "webhook secret is required: set VELO_WEBHOOK_SECRET or "+config.WebhookSecretFile())
		return exitErr
	}
	addr := webhook.BindAddr(host, port)
	fmt.Println("listening on", addr)
	srv := &webhook.Server{Cfg: cfg, Addr: addr}
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitErr
	}
	return exitOK
}

func requireRoot() error {
	if deploy.NeedRoot() {
		return errPerm
	}
	return nil
}

var errPerm = errors.New("permission denied: re-run as root")

func mapErr(err error) int {
	if err == nil {
		return exitOK
	}
	if errors.Is(err, errPerm) {
		return exitPerm
	}
	if errors.Is(err, deploy.ErrNotFound) {
		return exitNotFound
	}
	if errors.Is(err, deploy.ErrPort) {
		return exitPort
	}
	if errors.Is(err, deploy.ErrGit) {
		return exitGit
	}
	if errors.Is(err, deploy.ErrBuild) {
		return exitBuild
	}
	if errors.Is(err, deploy.ErrHealth) {
		return exitHealth
	}
	if errors.Is(err, deploy.ErrName) {
		return exitUsage
	}
	return exitErr
}

func takeValue(args []string, i int) (string, int, error) {
	if i+1 >= len(args) || args[i+1] == "" {
		return "", i, fmt.Errorf("%s requires a value", args[i])
	}
	return args[i+1], i + 1, nil
}

func takeInt(args []string, i int) (int, int, error) {
	value, next, err := takeValue(args, i)
	if err != nil {
		return 0, i, err
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, i, fmt.Errorf("%s must be an integer: %q", args[i], value)
	}
	return n, next, nil
}

func takePositiveInt(args []string, i int) (int, int, error) {
	n, next, err := takeInt(args, i)
	if err != nil {
		return 0, i, err
	}
	if n <= 0 {
		return 0, i, fmt.Errorf("%s must be greater than zero", args[i])
	}
	return n, next, nil
}

func requiredInlineValue(flag, value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s requires a value", flag)
	}
	return value, nil
}

func parsePositiveInt(flag, value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("%s requires a value", flag)
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %q", flag, value)
	}
	if n <= 0 {
		return 0, fmt.Errorf("%s must be greater than zero", flag)
	}
	return n, nil
}

func usageError(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return exitUsage
}

func isKnownCommand(cmd string) bool {
	switch cmd {
	case "help", "version", "deploy", "add", "list", "restart", "stop", "logs", "remove", "daemon":
		return true
	default:
		return false
	}
}

func hasHelpFlag(cmd string, args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if commandFlagTakesValue(cmd, arg) && i+1 < len(args) {
			i++
			continue
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func commandFlagTakesValue(cmd, flag string) bool {
	switch cmd {
	case "deploy":
		switch flag {
		case "--name", "--domain", "--path", "--alias", "--port", "--branch", "--output-dir", "--build-command", "--build-cmd", "--start-command", "--start-cmd":
			return true
		}
	case "add":
		switch flag {
		case "--type", "--domain", "--path", "--alias", "--port", "--output-dir":
			return true
		}
	case "logs":
		return flag == "-n" || flag == "--lines"
	case "daemon":
		return flag == "--port" || flag == "--host" || flag == "--secret"
	}
	return false
}

func printRootHelp(w io.Writer) {
	fmt.Fprintln(w, `velo-deploy — Bare Metal PaaS

Usage:
  velo-deploy [global flags] <command> [flags]

Commands:
  deploy    Clone, build and register an app from Git
  add       Register an app that already exists on disk
  list      List registered apps
  restart   Restart a Node.js app
  stop      Stop a Node.js app
  logs      Show app logs
  remove    Unregister an app
  daemon    Run the GitHub webhook listener

Global flags:
  -h, --help          Show help
  -V, --version       Print version
      --no-color      Disable ANSI colors
      --config PATH   Override config file`)
}

func printCommandHelp(w io.Writer, cmd string) {
	commands := map[string]string{
		"deploy": `Usage: velo-deploy deploy <repo-url> [flags]

Flags: --name NAME, --domain DOMAIN, --path PATH, --alias HOSTNAME, --port PORT,
       --branch BRANCH, --output-dir DIR, --build-command COMMAND,
       --start-command COMMAND, --force, --duckdns, -h/--help
`,
		"add": `Usage: velo-deploy add <name> <path> [flags]

Flags: --type TYPE, --domain DOMAIN, --path PATH, --alias HOSTNAME, --port PORT,
       --output-dir DIR, --duckdns, -h/--help
`,
		"list": `Usage: velo-deploy list [flags]

Flags: --json, --quiet, -h/--help
`,
		"restart": `Usage: velo-deploy restart <name>

Flags: -h/--help
`,
		"stop": `Usage: velo-deploy stop <name>

Flags: -h/--help
`,
		"logs": `Usage: velo-deploy logs <name> [flags]

Flags: -f/--follow, -n/--lines COUNT, -h/--help
`,
		"remove": `Usage: velo-deploy remove <name> [flags]

Flags: --purge, -h/--help
`,
		"daemon": `Usage: velo-deploy daemon [flags]

Flags: --port PORT, --host HOST, --secret SECRET, -h/--help
`,
	}
	if help, ok := commands[cmd]; ok {
		fmt.Fprint(w, help)
		return
	}
	printRootHelp(w)
}
