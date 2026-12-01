package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

var errPasswordMismatch = errors.New("passwords do not match")

// readPassword reads the new account's password. On a terminal it asks
// twice without echo and both answers must match. Otherwise (a pipe, as in
// `printf '%s\n' "$PASS" | ruboxd createadmin ana.l`) it reads one line, so
// the password never shows up in the process list or the shell history.
// Prompts go to prompt; nothing else is trimmed, since spaces count.
func readPassword(ctx context.Context, in io.Reader, prompt io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return readTerminalPassword(ctx, int(f.Fd()), prompt)
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func readTerminalPassword(ctx context.Context, fd int, prompt io.Writer) (string, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	read := func() ([]byte, error) { return term.ReadPassword(fd) }
	// Echo is off while term.ReadPassword waits; give it back if Ctrl+C
	// cancels ctx before it returns.
	restore := func() { _ = term.Restore(fd, state) }
	return askTwice(ctx, read, restore, prompt)
}

// askTwice asks for the password and its confirmation with read. main turns
// Ctrl+C into a cancelled ctx instead of killing the process, and read does
// not watch ctx, so it runs in a goroutine: on cancel, askTwice calls
// restore and returns at once, leaving read blocked until the process exits.
func askTwice(ctx context.Context, read func() ([]byte, error), restore func(), prompt io.Writer) (string, error) {
	ask := func(label string) (string, error) {
		_, _ = io.WriteString(prompt, label)
		type result struct {
			b   []byte
			err error
		}
		done := make(chan result, 1)
		go func() {
			b, err := read()
			done <- result{b, err}
		}()
		select {
		case <-ctx.Done():
			restore()
			_, _ = io.WriteString(prompt, "\n")
			return "", fmt.Errorf("read password: %w", ctx.Err())
		case r := <-done:
			_, _ = io.WriteString(prompt, "\n")
			if r.err != nil {
				return "", fmt.Errorf("read password: %w", r.err)
			}
			return string(r.b), nil
		}
	}
	p, err := ask("Senha: ")
	if err != nil {
		return "", err
	}
	again, err := ask("Repita a senha: ")
	if err != nil {
		return "", err
	}
	if p != again {
		return "", errPasswordMismatch
	}
	return p, nil
}
