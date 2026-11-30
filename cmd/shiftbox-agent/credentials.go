package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/secret"
	"github.com/jflatten/ShiftBox/internal/template"
)

func secretCommand(ctx context.Context, args []string, stdout, stderr io.Writer, resolve func(context.Context, string) (string, error)) int {
	if len(args) != 3 || (args[1] != "get" && args[1] != "get-secret") || !secret.ValidName(args[2]) {
		fmt.Fprintln(stderr, "usage: shiftbox secrets get <key>")
		return 2
	}
	value, err := resolve(ctx, args[2])
	switch {
	case errors.Is(err, sql.ErrNoRows):
		fmt.Fprintln(stderr, "No effective secret was found.")
		return 3
	case errors.Is(err, guest.ErrGuestUnauthorized):
		fmt.Fprintln(stderr, "Workspace secret access is denied.")
		return 4
	case err != nil:
		fmt.Fprintln(stderr, "The workspace secret service is unavailable.")
		return 5
	}
	if n, err := io.WriteString(stdout, value); err != nil || n != len(value) {
		fmt.Fprintln(stderr, "Could not write the secret.")
		return 1
	}
	return 0
}

func gitCredentialCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer,
	resolve func(context.Context, string) (string, error),
) int {
	if len(args) != 3 || args[1] != "credential" {
		return 2
	}
	switch args[2] {
	case "store", "erase":
		return 0
	case "get":
	default:
		return 2
	}
	repository, err := gitRepository(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "Invalid Git credential request.")
		return 2
	}
	if repository == "" {
		return 0
	}
	provider, username := "GitHub", "x-access-token"
	_, bitbucket := template.BitbucketRepository(repository)
	if bitbucket {
		provider, username = "Bitbucket", "x-token-auth"
	}
	token, err := resolve(ctx, repository)
	code := 4
	switch {
	case errors.Is(err, guest.ErrGuestUnauthorized):
		fmt.Fprintln(stderr, "Git credential access is denied for this repository.")
	case errors.Is(err, guest.ErrGitReconnect):
		fmt.Fprintf(stderr, "Reconnect your %s account in ShiftBox under Personal settings.\n", provider)
	case errors.Is(err, guest.ErrGitDisabled):
		fmt.Fprintf(stderr, "Ask your ShiftBox administrator to enable the %s integration.\n", provider)
	case err != nil || !guest.ValidGitAccessToken(token):
		fmt.Fprintln(stderr, "The Git credential service is unavailable. Try again.")
		code = 5
	default:
		if _, err := fmt.Fprintf(stdout, "username=%s\npassword=%s\n\n", username, token); err != nil {
			return 1
		}
		return 0
	}
	if bitbucket || errors.Is(err, guest.ErrGitReconnect) {
		// End this attempt instead of letting Git prompt for a password when
		// the workspace owner has disconnected or the authority is unavailable.
		if _, err := io.WriteString(stdout, "quit=true\n\n"); err != nil {
			return 1
		}
	}
	return code
}

func gitRepository(stdin io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(stdin, (16<<10)+1))
	defer clear(raw)
	if err != nil || len(raw) > 16<<10 {
		return "", errors.New("invalid Git credential request")
	}
	fields := map[string]string{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return "", errors.New("invalid Git credential field")
		}
		switch key {
		case "protocol", "host", "path":
			if _, duplicate := fields[key]; duplicate {
				return "", errors.New("duplicate Git credential field")
			}
			fields[key] = value
		}
	}
	// Compare only ASCII DNS names before normalizing case for Git. A Unicode
	// lookalike in a helper request must never acquire the provider token.
	if strings.ContainsFunc(fields["host"], func(r rune) bool { return r > 127 }) {
		return "", nil
	}
	host := strings.ToLower(fields["host"])
	if fields["protocol"] != "https" || (host != "github.com" && host != "bitbucket.org") || fields["path"] == "" {
		return "", nil
	}
	repository := "https://" + host + "/" + fields["path"]
	if !guest.ValidGitRepository(repository) {
		return "", errors.New("invalid Git repository")
	}
	return repository, nil
}
