package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadPasswordFromPipe(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{name: "one line", in: "senha-bem-longa\n", want: "senha-bem-longa"},
		{name: "windows line ending", in: "senha-bem-longa\r\n", want: "senha-bem-longa"},
		{name: "no final newline", in: "senha-bem-longa", want: "senha-bem-longa"},
		{name: "spaces are kept", in: " senha com espaços \n", want: " senha com espaços "},
		{name: "only the first line", in: "primeira-linha\nsegunda\n", want: "primeira-linha"},
		{name: "empty line is an empty password", in: "\n", want: ""},
		{name: "nothing to read", in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readPassword(context.Background(), strings.NewReader(tt.in), io.Discard)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("readPassword(%q) = %q, %v; want %q, error %v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestAskTwice(t *testing.T) {
	answers := func(a ...string) func() ([]byte, error) {
		return func() ([]byte, error) {
			s := a[0]
			a = a[1:]
			return []byte(s), nil
		}
	}
	t.Run("matching answers", func(t *testing.T) {
		got, err := askTwice(context.Background(), answers("senha-bem-longa", "senha-bem-longa"), func() {}, io.Discard)
		if err != nil || got != "senha-bem-longa" {
			t.Errorf("askTwice = %q, %v", got, err)
		}
	})
	t.Run("different answers", func(t *testing.T) {
		_, err := askTwice(context.Background(), answers("senha-bem-longa", "outra-senha"), func() {}, io.Discard)
		if !errors.Is(err, errPasswordMismatch) {
			t.Errorf("error = %v, want errPasswordMismatch", err)
		}
	})
	t.Run("Ctrl+C while waiting", func(t *testing.T) {
		// term.ReadPassword ignores ctx; main turns Ctrl+C into a cancelled
		// ctx, so askTwice must return without waiting for read.
		ctx, cancel := context.WithCancel(context.Background())
		block := make(chan struct{})
		defer close(block)
		read := func() ([]byte, error) {
			cancel()
			<-block
			return nil, io.EOF
		}
		restored := false
		_, err := askTwice(ctx, read, func() { restored = true }, io.Discard)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
		if !restored {
			t.Error("the terminal state was not restored")
		}
	})
}
