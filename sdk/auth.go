package javdb

import (
	"context"
	"time"
)

// LoginCaptcha is one App login image challenge. Image contains decoded image
// bytes and ExpiresIn is the validity duration reported by the server.
type LoginCaptcha struct {
	Type      string
	Key       string
	Image     []byte
	ExpiresIn time.Duration
}

// FetchLoginCaptcha fetches a challenge using this client's host and device.
// The caller presents Image to the user and submits the answer with Key.
func (c *Client) FetchLoginCaptcha(ctx context.Context) (LoginCaptcha, error) {
	challenge, err := c.api.FetchLoginCaptcha(ctx)
	return LoginCaptcha(challenge), err
}

// LoginWithCaptcha submits the user's answer with the issued challenge key.
// On success the client stores the token; persistence belongs to the caller.
// The same host, proxy and device UUID that issued the challenge must be used.
func (c *Client) LoginWithCaptcha(ctx context.Context, username, password, captchaKey, captcha string) (string, error) {
	return c.api.LoginWithCaptcha(ctx, username, password, captchaKey, captcha)
}
