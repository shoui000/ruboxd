package main

import (
	"bufio"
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
func readPassword(in io.Reader, prompt io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return readTerminalPassword(int(f.Fd()), prompt)
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}

func readTerminalPassword(fd int, prompt io.Writer) (string, error) {
	read := func(label string) (string, error) {
		_, _ = io.WriteString(prompt, label)
		b, err := term.ReadPassword(fd)
		_, _ = io.WriteString(prompt, "\n")
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		return string(b), nil
	}
	p, err := read("Senha: ")
	if err != nil {
		return "", err
	}
	again, err := read("Repita a senha: ")
	if err != nil {
		return "", err
	}
	if p != again {
		return "", errPasswordMismatch
	}
	return p, nil
}
