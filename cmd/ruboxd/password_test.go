package main

import (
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
			got, err := readPassword(strings.NewReader(tt.in), io.Discard)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("readPassword(%q) = %q, %v; want %q, error %v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}
