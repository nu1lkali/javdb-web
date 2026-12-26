package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nu1lkali/javdb-web/internal/environment"
	"github.com/nu1lkali/javdb-web/internal/i18n"
	"github.com/nu1lkali/javdb-web/internal/session"
	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
)

// NewLogin builds the auth login command. By default it fetches an App login
// captcha, shows the image path and submits the typed answer; --ocr instead
// solves the captcha locally with the ddddocr ONNX model and retries on misses.
func NewLogin(options *session.Options, streams *environment.Streams) *cobra.Command {
	var username, password string
	var use, ocr bool
	command := &cobra.Command{
		Use:   "login",
		Short: i18n.T("command.auth_login"),
		RunE: func(command *cobra.Command, args []string) error {
			listReader := bufio.NewReader(streams.In)
			var err error
			if username == "" {
				username, err = promptUsernameFrom(listReader, streams.Out)
				if err != nil {
					return err
				}
			}
			if password == "" {
				password, err = promptPasswordFrom(listReader, streams.Out)
				if err != nil {
					return err
				}
			}
			ctx := command.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			var token string
			if ocr {
				token, err = session.LoginWithCaptchaOCR(ctx, options, username, password)
			} else {
				token, err = manualCaptchaLogin(ctx, options, streams, listReader, username, password)
			}
			if err != nil {
				return &session.LoginError{Key: "auth.login_failed", Cause: err}
			}
			c, err := session.New(options, token)
			if err != nil {
				return err
			}
			userID, resolvedName, err := c.ResolveUserID(ctx)
			if err != nil {
				return fmt.Errorf(i18n.T("auth.missing_user_id"), err)
			}
			if resolvedName == "" {
				resolvedName = username
			}
			fileStore, store, err := authstore.Open()
			if err != nil {
				return err
			}
			store.Upsert(auth.Account{
				UserID:   userID,
				Username: resolvedName,
				Password: password,
				Token:    token,
			}, use)
			if err := fileStore.Commit(store); err != nil {
				return err
			}
			fmt.Fprintf(streams.Out, i18n.T("auth.signed_in"), resolvedName, userID)
			return nil
		},
	}
	command.Flags().StringVarP(&username, "username", "u", "", i18n.T("flag.username"))
	command.Flags().StringVarP(&password, "password", "p", "", i18n.T("flag.password"))
	command.Flags().BoolVar(&use, "use", true, i18n.T("flag.default_account"))
	command.Flags().BoolVar(&ocr, "ocr", false, i18n.T("flag.login_ocr"))
	return command
}

// manualCaptchaLogin fetches one captcha, shows its local image path and
// submits the user's answer using the same client/route/device.
func manualCaptchaLogin(ctx context.Context, options *session.Options, streams *environment.Streams, reader *bufio.Reader, username, password string) (string, error) {
	c, err := session.New(options, "")
	if err != nil {
		return "", err
	}
	challenge, err := c.FetchLoginCaptcha(ctx)
	if err != nil {
		return "", err
	}
	imagePath, cleanup, err := writeCaptchaImage(challenge.Image)
	if err != nil {
		return "", err
	}
	defer cleanup()
	if _, err := fmt.Fprintf(streams.Err, "验证码图片已保存到：%s\n请输入验证码：", imagePath); err != nil {
		return "", err
	}
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	answer := strings.TrimSpace(line)
	if answer == "" {
		return "", errors.New("captcha answer is required")
	}
	return c.LoginWithCaptcha(ctx, username, password, challenge.Key, answer)
}

// writeCaptchaImage stores the challenge image in a private temp file so the
// user can open it with their local image viewer.
func writeCaptchaImage(data []byte) (string, func(), error) {
	file, err := os.CreateTemp("", "javdb-captcha-*.gif")
	if err != nil {
		return "", func() {}, err
	}
	path := file.Name()
	if _, err := file.Write(data); err != nil {
		file.Close()
		os.Remove(path)
		return "", func() {}, err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", func() {}, err
	}
	return path, func() { _ = os.Remove(path) }, nil
}
