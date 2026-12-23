package main

import (
	_ "embed"
	"fmt"
	"io"
)

//go:embed completion.bash
var bashCompletion string

//go:embed completion.zsh
var zshCompletion string

func completion(shell string, stdout io.Writer) error {
	script := map[string]string{"bash": bashCompletion, "zsh": zshCompletion}[shell]
	if script == "" {
		return errUsage
	}
	_, err := fmt.Fprint(stdout, script)
	return err
}
