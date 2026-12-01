package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"argus-code/internal/app"
	"argus-code/internal/bg"
	"argus-code/internal/headless"
	"argus-code/internal/modes"
	"argus-code/internal/session"
	"argus-code/internal/tui"
	"argus-code/internal/uibridge"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet(app.ProductName, flag.ContinueOnError)
	var (
		model       = fs.String("model", "", "model id")
		provider    = fs.String("provider", "", "provider override")
		mode        = fs.String("mode", "", "plan|build|auto")
		workdir     = fs.String("C", "", "working directory")
		cont        = fs.Bool("continue", false, "continue most recent session")
		resume      = fs.String("resume", "", "resume session by id/name")
		noSess      = fs.Bool("no-session", false, "disable session persistence")
		print       = fs.Bool("print", false, "headless print mode")
		p           = fs.Bool("p", false, "headless print mode (alias)")
		format      = fs.String("output-format", "text", "text|json")
		provCfg     = fs.String("providers", "", "path to providers.json")
		maxSteps    = fs.Int("max-steps", 50, "max agent steps")
		autoPush    = fs.Bool("auto-push", false, "allow pushing in auto mode")
		effort      = fs.String("effort", "medium", "model effort: low|medium|high")
		routerStdin = fs.Bool("router-credentials-stdin", false, "read desktop router credentials from stdin")
		version     = fs.Bool("version", false, "print version")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	var routerCredentials struct {
		RouterURL      string `json:"router_url"`
		ServiceKey     string `json:"service_key"`
		ApproveActions bool   `json:"approve_actions"`
	}
	if *routerStdin {
		if err := json.NewDecoder(os.Stdin).Decode(&routerCredentials); err != nil {
			return fmt.Errorf("read desktop router credentials: %w", err)
		}
		if strings.TrimSpace(routerCredentials.RouterURL) == "" || strings.TrimSpace(routerCredentials.ServiceKey) == "" {
			return fmt.Errorf("desktop router credentials are incomplete")
		}
	}
	if *version {
		fmt.Println(app.ProductName, app.Version)
		return nil
	}
	if len(fs.Args()) > 0 {
		switch fs.Args()[0] {
		case "version":
			fmt.Println(app.ProductName, app.Version)
			return nil
		case "update":
			fmt.Println("use /update inside Argus Code; set ARGUS_UPDATE_URL or ARGUS_REPO for update checks")
			return nil
		}
	}
	wd := *workdir
	if wd == "" {
		wd, _ = os.Getwd()
	}
	if len(fs.Args()) > 0 && fs.Args()[0] == "agent" {
		return agentCommand(context.Background(), fs.Args()[1:], wd, *model, *mode)
	}
	m := modes.Parse(*mode)
	opts := app.Options{
		Workspace:       wd,
		Model:           *model,
		Provider:        *provider,
		Mode:            m,
		Continue:        *cont,
		Resume:          *resume,
		NoSession:       *noSess,
		Print:           *print || *p,
		PrintFormat:     *format,
		ProvidersConfig: *provCfg,
		MaxSteps:        *maxSteps,
		AutoPush:        *autoPush,
		Effort:          *effort,
		RouterURL:       routerCredentials.RouterURL,
		ServiceKey:      routerCredentials.ServiceKey,
		ApproveActions:  routerCredentials.ApproveActions,
	}

	if opts.Print || *p {
		prompt := ""
		if len(fs.Args()) > 0 {
			prompt = join(fs.Args(), " ")
		}
		return headless.Run(opts, prompt, *format)
	}

	if len(fs.Args()) > 0 && fs.Args()[0] == "ui-bridge" {
		a, err := app.New(opts, nil, false)
		if err != nil {
			return err
		}
		return uibridge.New(a, os.Stdin, os.Stdout).Run(context.Background())
	}

	if len(fs.Args()) > 0 {
		opts.Print = false
	}
	a, err := app.New(opts, nil, false)
	if err != nil {
		return err
	}
	if len(fs.Args()) > 0 {
		term := tui.NewTerminal()
		a.SetUI(term)
		out, err := a.Process(context.Background(), join(fs.Args(), " "))
		term.Finish()
		if err != nil {
			return err
		}
		if out != "" && out != "__quit__" {
			fmt.Println(out)
		}
		return nil
	}
	if err := launchTSUI(opts, wd); err == nil {
		return nil
	} else if os.Getenv("ARGUS_UI_DEBUG") != "" {
		fmt.Fprintln(os.Stderr, "ts ui fallback:", err)
	}
	return tui.Run(a)
}

func agentCommand(ctx context.Context, args []string, wd, model, mode string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: argus agent start|send|status|transcript|result|log|monitor|wait|stop|list|run")
	}
	sub := args[0]
	switch sub {
	case "start":
		dir := wd
		prompt := ""
		m := mode
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--dir":
				if i+1 < len(args) {
					dir = args[i+1]
					i++
				}
			case "--prompt":
				if i+1 < len(args) {
					prompt = args[i+1]
					i++
				}
			case "--mode":
				if i+1 < len(args) {
					m = args[i+1]
					i++
				}
			case "--model":
				if i+1 < len(args) {
					model = args[i+1]
					i++
				}
			}
		}
		id, err := bg.Start(dir, prompt, model, m)
		if err != nil {
			return err
		}
		fmt.Println(id)
		return nil
	case "run":
		id, dir, prompt, m := "", wd, "", mode
		idle := 30
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--session":
				if i+1 < len(args) {
					id = args[i+1]
					i++
				}
			case "--dir":
				if i+1 < len(args) {
					dir = args[i+1]
					i++
				}
			case "--prompt":
				if i+1 < len(args) {
					prompt = args[i+1]
					i++
				}
			case "--mode":
				if i+1 < len(args) {
					m = args[i+1]
					i++
				}
			case "--model":
				if i+1 < len(args) {
					model = args[i+1]
					i++
				}
			case "--idle-timeout":
				if i+1 < len(args) {
					fmt.Sscanf(args[i+1], "%d", &idle)
					i++
				}
			}
		}
		if id == "" {
			return fmt.Errorf("agent run requires --session <id>")
		}
		if strings.TrimSpace(prompt) != "" {
			if _, err := session.EnqueueBGPrompt(id, prompt); err != nil {
				return err
			}
		}
		return bg.DrainAndRun(ctx, id, dir, model, m, time.Duration(idle)*time.Second)
	case "send":
		if len(args) < 3 {
			return fmt.Errorf("usage: argus agent send <id> <prompt>")
		}
		return bg.Send(args[1], join(args[2:], " "))
	case "status":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent status <id>")
		}
		st, err := bg.GetStatus(args[1])
		if err != nil {
			return err
		}
		fmt.Println(bg.JSON(st))
		return nil
	case "transcript":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent transcript <id>")
		}
		out, err := bg.Transcript(args[1])
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "result", "report":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent result <id>")
		}
		out, err := bg.Result(args[1])
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "log":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent log <id>")
		}
		data, err := os.ReadFile(bg.LogPath(args[1]))
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "monitor":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent monitor <id> [--interval 1s] [--json]")
		}
		id := args[1]
		interval := 1 * time.Second
		asJSON := false
		for i := 2; i < len(args); i++ {
			if args[i] == "--json" {
				asJSON = true
			}
			if args[i] == "--interval" && i+1 < len(args) {
				if d, err := time.ParseDuration(args[i+1]); err == nil {
					interval = d
				}
				i++
			}
		}
		_, err := bg.Monitor(ctx, id, interval, func(st bg.Status) {
			if asJSON {
				fmt.Println(bg.JSON(st))
				return
			}
			fmt.Printf("[%s] %s pending=%d messages=%d alive=%v\n", st.ID, st.RunStatus, st.Pending, st.Messages, st.Alive)
			if st.LastText != "" {
				fmt.Printf("  %s: %s\n", st.LastRole, st.LastText)
			}
			if st.RunError != "" {
				fmt.Printf("  error: %s\n", st.RunError)
			}
		})
		return err
	case "wait":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent wait <id> [--timeout 60s]")
		}
		id := args[1]
		timeout := 60 * time.Second
		for i := 2; i < len(args); i++ {
			if args[i] == "--timeout" && i+1 < len(args) {
				if d, err := time.ParseDuration(args[i+1]); err == nil {
					timeout = d
				}
				i++
			}
		}
		st, err := bg.Wait(id, timeout, 500*time.Millisecond)
		if err != nil {
			fmt.Println(bg.JSON(st))
			return err
		}
		fmt.Println(bg.JSON(st))
		return nil
	case "stop":
		if len(args) < 2 {
			return fmt.Errorf("usage: argus agent stop <id>")
		}
		return bg.Stop(args[1])
	case "list":
		infos, err := bg.List()
		if err != nil {
			return err
		}
		fmt.Println(bg.JSON(infos))
		return nil
	}
	return fmt.Errorf("unknown agent subcommand %q", sub)
}

func join(s []string, sep string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += sep
		}
		out += x
	}
	return out
}

func launchTSUI(opts app.Options, wd string) error {
	if os.Getenv("ARGUS_UI") == "legacy" {
		return fmt.Errorf("legacy ui requested")
	}
	if _, err := exec.LookPath("node"); err != nil {
		return err
	}
	uiDir := filepath.Join(wd, "ui")
	if _, err := os.Stat(filepath.Join(uiDir, "src", "main.tsx")); err != nil {
		if exe, err2 := os.Executable(); err2 == nil {
			uiDir = filepath.Join(filepath.Dir(exe), "ui")
		}
	}
	main := filepath.Join(uiDir, "src", "main.tsx")
	if _, err := os.Stat(main); err != nil {
		return err
	}
	exe, _ := os.Executable()
	bridgeCmd := exe
	if bridgeCmd == "" {
		bridgeCmd = os.Args[0]
	}
	args := []string{main, "--cwd", wd, "--bridge-cmd", bridgeCmd, "--bridge-args", "ui-bridge"}
	tsx := filepath.Join(uiDir, "node_modules", ".bin", "tsx")
	var cmd *exec.Cmd
	if _, err := os.Stat(tsx); err == nil {
		cmd = exec.Command(tsx, args...)
	} else {
		cmd = exec.Command("npx", append([]string{"tsx"}, args...)...)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = uiDir
	cmd.Env = append(os.Environ(), "ARGUS_UI_MODE=ts")
	return cmd.Run()
}
