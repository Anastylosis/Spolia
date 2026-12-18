package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// prompter asks for logins on a terminal. It is nil whenever nobody can
// answer: JSON output, or links read from stdin.
type prompter struct {
	in  *os.File
	out io.Writer
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) || !isTerminal(out) {
		return nil
	}
	return &prompter{in: f, out: out}
}

func (p *prompter) login(siteName, user string) (string, string, error) {
	if user == "" {
		_, _ = fmt.Fprintf(p.out, "Username for %s: ", siteName)
		line, err := bufio.NewReader(p.in).ReadString('\n')
		if err != nil && line == "" {
			return "", "", fmt.Errorf("reading the username: %w", err)
		}
		user = strings.TrimSpace(line)
	}
	_, _ = fmt.Fprintf(p.out, "Password for %s on %s: ", user, siteName)
	pw, err := term.ReadPassword(int(p.in.Fd()))
	_, _ = fmt.Fprintln(p.out)
	if err != nil {
		return "", "", fmt.Errorf("reading the password: %w", err)
	}
	if user == "" || len(pw) == 0 {
		return "", "", errors.New("no login given")
	}
	return user, string(pw), nil
}

// readsStdin reports whether links come from stdin, which then cannot also
// answer a prompt.
func readsStdin(cmd *cobra.Command, args []string) bool {
	files, _ := cmd.Flags().GetStringArray("input")
	for _, f := range append(files, args...) {
		if f == "-" {
			return true
		}
	}
	return false
}
