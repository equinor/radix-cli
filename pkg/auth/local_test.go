package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestLocalLoginAndRefresh(t *testing.T) {
	var challenge string
	var grants []string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, r.ParseForm())
		grant := r.Form.Get("grant_type")
		grants = append(grants, grant)
		switch grant {
		case "authorization_code":
			require.Equal(t, "test-code", r.Form.Get("code"))
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			require.Equal(t, challenge, base64.RawURLEncoding.EncodeToString(sum[:]))
			_, _ = io.WriteString(w, `{"access_token":"first","refresh_token":"refresh-one","token_type":"Bearer","expires_in":3600}`)
		case "refresh_token":
			require.Equal(t, "refresh-one", r.Form.Get("refresh_token"))
			_, _ = io.WriteString(w, `{"access_token":"second","refresh_token":"refresh-two","token_type":"Bearer","expires_in":3600}`)
		default:
			t.Errorf("unexpected grant %q", grant)
			http.Error(w, "unexpected grant", http.StatusBadRequest)
		}
	}))
	defer issuer.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	a := &Local{
		oauth: oauth2.Config{
			ClientID: "radix-cli",
			Endpoint: oauth2.Endpoint{
				AuthURL:   issuer.URL + "/authorize",
				TokenURL:  issuer.URL + "/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
			RedirectURL: "http://" + listener.Addr().String() + "/callback",
			Scopes:      []string{"openid"},
		},
		tokenFile: filepath.Join(t.TempDir(), "local.json"),
	}
	callbackErrors := make(chan error, 1)
	open := func(rawURL string) error {
		u, err := url.Parse(rawURL)
		if err != nil {
			return err
		}
		challenge = u.Query().Get("code_challenge")
		require.Equal(t, "S256", u.Query().Get("code_challenge_method"))
		go func() {
			callback := a.oauth.RedirectURL + "?code=test-code&state="
			bad, err := http.Get(callback + "invalid")
			if err != nil {
				callbackErrors <- err
				return
			}
			bad.Body.Close()
			if bad.StatusCode != http.StatusBadRequest {
				callbackErrors <- fmt.Errorf("invalid state status: %d", bad.StatusCode)
				return
			}
			good, err := http.Get(callback + url.QueryEscape(u.Query().Get("state")))
			if err != nil {
				callbackErrors <- err
				return
			}
			good.Body.Close()
			if good.StatusCode != http.StatusOK {
				callbackErrors <- fmt.Errorf("valid state status: %d", good.StatusCode)
				return
			}
			callbackErrors <- nil
		}()
		return nil
	}

	require.NoError(t, a.login(context.Background(), listener, open, io.Discard))
	require.NoError(t, <-callbackErrors)
	info, err := os.Stat(a.tokenFile)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	first, err := a.GetAccessToken(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, "first", first.Token)

	data, err := os.ReadFile(a.tokenFile)
	require.NoError(t, err)
	var expired oauth2.Token
	require.NoError(t, json.Unmarshal(data, &expired))
	expired.Expiry = time.Now().Add(-time.Minute)
	require.NoError(t, a.saveToken(&expired))
	second, err := a.GetAccessToken(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, "second", second.Token)
	require.Equal(t, []string{"authorization_code", "refresh_token"}, grants)

	data, err = os.ReadFile(a.tokenFile)
	require.NoError(t, err)
	var saved oauth2.Token
	require.NoError(t, json.Unmarshal(data, &saved))
	require.Equal(t, "refresh-two", saved.RefreshToken)
	require.NoError(t, a.Logout())
	_, err = a.GetAccessToken(context.Background(), nil)
	require.ErrorContains(t, err, "run rx login")
}

func TestLocalCredentialsErrors(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
	}{
		"malformed":             {content: "{", want: "read radix-dev credentials"},
		"missing refresh token": {content: `{"access_token":"token","expiry":"2030-01-01T00:00:00Z"}`, want: "invalid radix-dev credentials"},
		"missing expiry":        {content: `{"access_token":"token","refresh_token":"refresh"}`, want: "invalid radix-dev credentials"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a := &Local{tokenFile: filepath.Join(t.TempDir(), "local.json")}
			require.NoError(t, os.WriteFile(a.tokenFile, []byte(tt.content), 0600))
			_, err := a.GetAccessToken(context.Background(), nil)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestLocalLoginCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	a := NewLocal()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = a.login(ctx, listener, func(string) error { return nil }, io.Discard)
	require.ErrorIs(t, err, context.Canceled)
}

func TestLocalRefreshFailureIsReported(t *testing.T) {
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	defer issuer.Close()
	a := &Local{
		oauth: oauth2.Config{ClientID: "radix-cli", Endpoint: oauth2.Endpoint{
			TokenURL: issuer.URL, AuthStyle: oauth2.AuthStyleInParams,
		}},
		tokenFile: filepath.Join(t.TempDir(), "local.json"),
	}
	require.NoError(t, a.saveToken(&oauth2.Token{AccessToken: "old", RefreshToken: "expired", Expiry: time.Now().Add(-time.Minute)}))
	_, err := a.GetAccessToken(context.Background(), nil)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "run rx login"))
}
