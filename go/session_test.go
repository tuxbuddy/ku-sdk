package kubuddy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSessionWrites(t *testing.T) {
	var count atomic.Int32
	const pass = "River!9-测试"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer human" || r.URL.RawQuery != "" {
			t.Error("unexpected method, credentials or URL parameters")
		}
		switch r.URL.Path {
		case PathLogout:
			w.WriteHeader(http.StatusOK)
		case PathUpdatePassword, "/api/auth.kubuddy.cn/v4/users/person-2/reset-password":
			var in map[string]string
			if json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 1 || in["password"] != base64.StdEncoding.EncodeToString([]byte(pass)) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				t.Error("expected a single encoded password in JSON")
			}
			_, _ = io.WriteString(w, `{"code":200,"data":"success"}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	newClient := func(opt Option) *Client {
		c, err := NewClient(WithBaseURL(srv.URL), opt)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	machine := newClient(WithAccessKey("machine", "key"))
	ctx := t.Context()
	for _, err := range []error{machine.Logout(ctx), machine.UpdatePassword(ctx, pass), machine.ResetUserPassword(ctx, "person-2", pass)} {
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatal("machine credentials cannot be used for session writes")
		}
	}
	c := newClient(WithToken("human"))
	for _, uid := range []string{"", ".", "..", "/", "%2F", "../x", "a?x=1", "a#b", " x "} {
		if err := c.ResetUserPassword(ctx, uid, pass); !errors.Is(err, ErrBadRequest) {
			t.Fatal("invalid user ID accepted")
		}
	}
	for _, value := range []string{"", strings.Repeat("界", 25), "\xff"} {
		if err := c.UpdatePassword(ctx, value); !errors.Is(err, ErrBadRequest) {
			t.Fatal("invalid password accepted")
		}
	}
	if count.Load() != 0 {
		t.Fatal("invalid request reached server")
	}
	for _, err := range []error{c.UpdatePassword(ctx, pass), c.ResetUserPassword(ctx, "person-2", pass), c.Logout(ctx)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 3 {
		t.Fatal("unexpected number of writes")
	}
}

func TestSessionRejectsMissingReceipts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case PathLogin:
			_, _ = io.WriteString(w, `{"code":200,"data":{"mfaRequired":true}}`)
		case PathLogout:
			_, _ = io.WriteString(w, "<html>proxy error</html>")
		case PathUpdatePassword:
			_, _ = io.WriteString(w, `{"code":200}`)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c, err := NewClient(WithBaseURL(srv.URL), WithToken("human"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err = c.Login(ctx, LoginRequest{Username: "test", Password: "sample"}); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing session: %v", err)
	}
	if err = c.Logout(ctx); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("logout: %v", err)
	}
	if err = c.UpdatePassword(ctx, "Sample9"); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("change: %v", err)
	}
	if err = c.ResetUserPassword(ctx, "person", "Sample9"); !errors.Is(err, ErrServer) {
		t.Fatalf("reset: %v", err)
	}
	if calls.Load() != 4 {
		t.Fatal("unexpected retry of a session write")
	}
}
