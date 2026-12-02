package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/b7r-dev/gitlab-todo-watch/internal/config"
	"github.com/b7r-dev/gitlab-todo-watch/internal/gitlab"
	"github.com/b7r-dev/gitlab-todo-watch/internal/setup"
	"github.com/b7r-dev/gitlab-todo-watch/internal/ui"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	var (
		state    = flag.String("state", "pending", "to-do state: pending, done, all")
		action   = flag.String("action", "", "only show a given action: assigned, mentioned, build_failed, marked, approval_required, directly_addressed, review_requested, unmergeable")
		typ      = flag.String("type", "", "only show a target type: Issue or MergeRequest")
		interval = flag.Duration("interval", 5*time.Minute, "auto-refresh interval (0 disables)")
		plain    = flag.Bool("plain", false, "print the list once and exit (automatic when stdout is not a terminal)")
		doSetup  = flag.Bool("setup", false, "configure GitLab host and token, then exit")
		ver      = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *ver {
		fmt.Printf("gitlab-todo-watch %s (commit %s, built %s)\n", version, commit, date)
		return
	}

	if err := validate(*state, *action, *typ); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if *interval < 0 {
		*interval = 0
	}

	cfg, cfgErr := config.Load()
	if *doSetup || errors.Is(cfgErr, config.ErrNotConfigured) {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			if *doSetup {
				fmt.Fprintln(os.Stderr, "error: --setup needs an interactive terminal")
			} else {
				printSetupHint(cfgErr)
			}
			os.Exit(1)
		}

		defaultHost := "https://gitlab.com"
		if cfgErr == nil {
			defaultHost = cfg.Host
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cfg, cfgErr = setup.Run(ctx, setup.Options{
			In:          os.Stdin,
			Out:         os.Stderr,
			DefaultHost: defaultHost,
		})
		cancel()
		if cfgErr != nil {
			fmt.Fprintln(os.Stderr, "setup failed:", cfgErr)
			os.Exit(1)
		}
		if *doSetup {
			return
		}
	} else if cfgErr != nil {
		fmt.Fprintf(os.Stderr, "Could not load configuration: %v\n", cfgErr)
		fmt.Fprintf(os.Stderr, "Run `%s --setup` to fix it.\n", os.Args[0])
		os.Exit(1)
	}

	client, err := gitlab.New(cfg.Host, cfg.Token, gitlab.Options{
		State:   *state,
		Action:  *action,
		Type:    *typ,
		PerPage: gitlab.DefaultPerPage,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	// Keep the command useful in pipes and CI: no TTY means no TUI.
	if *plain || !term.IsTerminal(int(os.Stdout.Fd())) {
		if err := runPlain(client); err != nil {
			printError(err)
			os.Exit(1)
		}
		return
	}

	program := tea.NewProgram(ui.New(client, *interval), tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func validate(state, action, typ string) error {
	switch state {
	case "pending", "done", "all":
	default:
		return fmt.Errorf("invalid --state %q: use pending, done, or all", state)
	}

	if action != "" {
		switch action {
		case "assigned", "mentioned", "build_failed", "marked", "approval_required",
			"directly_addressed", "review_requested", "unmergeable":
		default:
			return fmt.Errorf("invalid --action %q: use assigned, mentioned, build_failed, marked, approval_required, directly_addressed, review_requested, or unmergeable", action)
		}
	}

	switch typ {
	case "", "Issue", "MergeRequest":
	default:
		return fmt.Errorf("invalid --type %q: use Issue or MergeRequest", typ)
	}
	return nil
}

func runPlain(client *gitlab.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := client.Check(ctx); err != nil {
		return err
	}
	todos, err := client.List(ctx)
	if err != nil {
		return err
	}

	if len(todos) == 0 {
		fmt.Fprintln(os.Stderr, "No to-do items.")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tACTION\tTYPE\tTITLE\tPROJECT\tCREATED")
	for _, todo := range todos {
		created := ""
		if todo.CreatedAt != nil {
			created = todo.CreatedAt.Local().Format("2006-01-02 15:04")
		}
		title := strings.Join(strings.Fields(todo.Title()), " ")
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n",
			todo.ID, todo.ActionName, todo.TargetType, title, todo.ProjectPath(), created)
	}
	return w.Flush()
}

func printSetupHint(loadErr error) {
	path, _ := config.Path()
	if loadErr != nil && !errors.Is(loadErr, config.ErrNotConfigured) {
		fmt.Fprintf(os.Stderr, "Could not load configuration: %v\n", loadErr)
	}
	fmt.Fprintf(os.Stderr, "No configuration found at %s.\n", path)
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Run this once in an interactive terminal to import a glab token or paste one:")
	fmt.Fprintln(os.Stderr, "  gitlab-todo-watch")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Or create the file yourself:")
	fmt.Fprintf(os.Stderr, "  {\"host\": \"https://gitlab.com\", \"token\": \"glpat-...\"}\n")
}

func printError(err error) {
	var setupErr *gitlab.SetupError
	if errors.As(err, &setupErr) {
		fmt.Fprintln(os.Stderr, setupErr.Summary)
		if setupErr.Hint != "" {
			fmt.Fprintln(os.Stderr, setupErr.Hint)
		}
		if setupErr.Detail != "" {
			fmt.Fprintln(os.Stderr)
			fmt.Fprintln(os.Stderr, setupErr.Detail)
		}
		return
	}
	fmt.Fprintln(os.Stderr, err)
}
