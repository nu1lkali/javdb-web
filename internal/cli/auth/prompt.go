package auth

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/nu1lkali/javdb-web/internal/i18n"
)

// PromptUsername reads a non-empty username from in (or interactive stdin).
func PromptUsername(in io.Reader, out io.Writer) (string, error) {
	if _, err := fmt.Fprint(out, i18n.T("auth.username_prompt")); err != nil {
		return "", err
	}
	sc := bufio.NewScanner(in)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", errors.New(i18n.T("auth.username_required"))
	}
	u := strings.TrimSpace(sc.Text())
	if u == "" {
		return "", errors.New(i18n.T("auth.username_required"))
	}
	return u, nil
}

// PromptPassword reads a password without echo when stdin is a TTY.
func PromptPassword(out io.Writer) (string, error) {
	if _, err := fmt.Fprint(out, i18n.T("auth.password_prompt")); err != nil {
		return "", err
	}
	fd := int(syscall.Stdin)
	if !term.IsTerminal(fd) {
		// non-TTY: read a line (scripts may pipe password)
		sc := bufio.NewScanner(os.Stdin)
		if !sc.Scan() {
			if err := sc.Err(); err != nil {
				return "", err
			}
			return "", errors.New(i18n.T("auth.password_required"))
		}
		fmt.Fprintln(out)
		return sc.Text(), nil
	}
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(out)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New(i18n.T("auth.password_required"))
	}
	return string(b), nil
}

// promptUsernameFrom reads a non-empty username from a shared buffered reader
// without consuming the following password line.
func promptUsernameFrom(in *bufio.Reader, out io.Writer) (string, error) {
	if _, err := fmt.Fprint(out, i18n.T("auth.username_prompt")); err != nil {
		return "", err
	}
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	u := strings.TrimSpace(line)
	if u == "" {
		return "", errors.New(i18n.T("auth.username_required"))
	}
	return u, nil
}

// promptPasswordFrom reads a password line from the shared reader. Terminal
// echo is disabled by term when stdin is a real terminal and the reader still
// holds unread piped input; interactive terminals without echo use ReadPassword.
func promptPasswordFrom(in *bufio.Reader, out io.Writer) (string, error) {
	if _, err := fmt.Fprint(out, i18n.T("auth.password_prompt")); err != nil {
		return "", err
	}
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	pw := strings.TrimRight(strings.TrimRight(line, "\n"), "\r")
	if pw == "" {
		return "", errors.New(i18n.T("auth.password_required"))
	}
	return pw, nil
}
