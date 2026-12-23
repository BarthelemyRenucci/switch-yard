// Command sy monitors, finds and joins Claude Code sessions from the terminal.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/doctor"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
)

const usage = `usage: sy <command>

commands:
  doctor   check the setup and list live sessions
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "doctor":
			return runDoctor(ctx, stdout, stderr)
		case "help", "-h", "--help":
			fmt.Fprint(stdout, usage)
			return 0
		}
	}
	fmt.Fprint(stderr, usage)
	return 2
}

func runDoctor(ctx context.Context, stdout, stderr io.Writer) int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(stderr, "sy:", err)
		return 1
	}
	d := doctor.Doctor{
		Layout:   layout.New(home, os.Getenv("XDG_DATA_HOME")),
		ProcRoot: "/proc",
		Run:      command.Output,
	}
	ok, err := d.Report(ctx, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "sy:", err)
	}
	if err != nil || !ok {
		return 1
	}
	return 0
}
