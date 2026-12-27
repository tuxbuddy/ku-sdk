package kubuddy

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	PathLogout         = "/api/login.kubuddy.cn/v4/logout"
	PathUpdatePassword = "/api/login.kubuddy.cn/v4/login-update-password"
)

// Logout revokes the current human session. Discard this client and any
// locally stored copy of the JWT after logout. A failed POST is never retried.
func (c *Client) Logout(ctx context.Context) error {
	if c == nil || c.token == "" {
		return ErrUnauthorized
	}
	resp, err := c.Do(ctx, http.MethodPost, PathLogout, nil, nil)
	if err != nil {
		return err
	}
	// The service acknowledges revocation with an empty HTTP 200. A proxy
	// serving the console HTML must not be mistaken for a successful logout.
	if resp.StatusCode != http.StatusOK || len(resp.Body) != 0 {
		return fmt.Errorf("%w: unexpected logout response", ErrOperationFailed)
	}
	return nil
}

// UpdatePassword changes the signed-in local account's password. Provide the
// new password as plain text over a trusted TLS connection.
func (c *Client) UpdatePassword(ctx context.Context, newPassword string) error {
	return c.writePassword(ctx, PathUpdatePassword, newPassword)
}

// ResetUserPassword requires a human session with permission to reset the
// target local account. uid is the immutable user identifier.
func (c *Client) ResetUserPassword(ctx context.Context, uid, newPassword string) error {
	if uid == "" || uid == "." || uid == ".." || strings.TrimSpace(uid) != uid ||
		strings.ContainsAny(uid, "/\\?#%\r\n\t\x00") || !utf8.ValidString(uid) {
		return fmt.Errorf("%w: invalid user identifier", ErrBadRequest)
	}
	return c.writePassword(ctx, "/api/auth.kubuddy.cn/v4/users/"+url.PathEscape(uid)+"/reset-password", newPassword)
}

func (c *Client) writePassword(ctx context.Context, path, password string) error {
	if c == nil || c.token == "" {
		return ErrUnauthorized
	}
	if password == "" || !utf8.ValidString(password) || len(password) > 72 {
		return fmt.Errorf("%w: invalid password length or encoding", ErrBadRequest)
	}
	body := map[string]string{"password": base64.StdEncoding.EncodeToString([]byte(password))}
	var receipt string
	if err := c.doEnvelope(ctx, http.MethodPost, path, nil, body, &receipt); err != nil {
		return err
	}
	if receipt != "success" {
		return fmt.Errorf("%w: missing password change receipt", ErrOperationFailed)
	}
	return nil
}
